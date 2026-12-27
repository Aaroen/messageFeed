package fetcher

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"messagefeed/internal/domain"
	"messagefeed/internal/metrics"
	"messagefeed/internal/observability"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mmcdole/gofeed"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"
)

const (
	defaultMaxBodyBytes       = 10 * 1024 * 1024
	defaultUserAgent          = "messageFeed/0.1"
	feedFetchCacheTTL         = 60 * time.Second
	feedFetchCacheMaxEntries  = 128
	feedSingleflightTimeout   = 30 * time.Second
	feedMaxConcurrencyPerHost = 2
	articleDateCacheMaxEntries = 1024
	articleDateCacheTTL       = 12 * time.Hour
)

type articleDateCacheEntry struct {
	publishedAt time.Time
	cachedAt    time.Time
}

type Client struct {
	httpClient   *http.Client
	maxBodySize  int64
	userAgent    string
	now          func() time.Time
	articleMu    sync.Mutex
	articleDates map[string]articleDateCacheEntry
	articleSlots chan struct{}
	hostMu       sync.Mutex
	hostSlots    map[string]chan struct{}
	fetchMu      sync.Mutex
	fetchCache   map[string]feedFetchCacheEntry
	fetchFlights singleflight.Group
}

type feedFetchCacheEntry struct {
	result   domain.FeedFetchResult
	storedAt time.Time
}

type Option func(*Client)

func WithHTTPClient(httpClient *http.Client) Option {
	return func(client *Client) {
		if httpClient != nil {
			client.httpClient = httpClient
		}
	}
}

func WithMaxBodySize(maxBodySize int64) Option {
	return func(client *Client) {
		if maxBodySize > 0 {
			client.maxBodySize = maxBodySize
		}
	}
}

func WithNow(now func() time.Time) Option {
	return func(client *Client) {
		if now != nil {
			client.now = now
		}
	}
}

func NewClient(options ...Option) *Client {
	client := &Client{
		httpClient:   NewPublicHTTPClient(15 * time.Second),
		maxBodySize:  defaultMaxBodyBytes,
		userAgent:    defaultUserAgent,
		now:          time.Now,
		articleDates: make(map[string]articleDateCacheEntry),
		articleSlots: make(chan struct{}, 6),
		hostSlots:    make(map[string]chan struct{}),
		fetchCache:   make(map[string]feedFetchCacheEntry),
	}
	for _, option := range options {
		option(client)
	}
	return client
}

func NewPublicHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: otelhttp.NewTransport(newFeedTransport()),
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 5 || (request.URL.Scheme != "http" && request.URL.Scheme != "https") {
				return fmt.Errorf("订阅来源重定向无效")
			}
			return nil
		},
	}
}

func (c *Client) Fetch(ctx context.Context, source domain.Source) (domain.FeedFetchResult, error) {
	ctx, span := observability.StartSpan(ctx, "fetcher.feed.fetch",
		attribute.Int64("source.id", source.ID),
		attribute.String("source.name", source.Name),
		attribute.String("feed.url", source.URL),
	)
	var fetchErr error
	defer func() {
		observability.EndSpan(span, fetchErr)
	}()

	if c == nil {
		c = NewClient()
	}

	cacheKey := feedFetchCacheKey(source)
	if cached, ok := c.lookupCachedFetch(cacheKey); ok {
		span.SetAttributes(attribute.Bool("feed.cache_hit", true), attribute.Bool("feed.not_modified", cached.NotModified))
		return cloneFeedFetchResultForSource(cached, source.ID), nil
	}

	if err := ctx.Err(); err != nil {
		fetchErr = err
		return domain.FeedFetchResult{}, fetchErr
	}

	resultChannel := c.fetchFlights.DoChan(cacheKey, func() (any, error) {
		if cached, ok := c.lookupCachedFetch(cacheKey); ok {
			return cached, nil
		}
		// 脱离首个调用者的取消/短超时上下文，避免 4s 推荐流超时连带误杀 45s 后台同步任务。
		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), feedSingleflightTimeout)
		defer cancel()
		releaseHost, slotErr := c.acquireHostSlot(flightCtx, source.URL)
		if slotErr != nil {
			return domain.FeedFetchResult{}, slotErr
		}
		defer releaseHost()
		result, err := c.fetchRemote(flightCtx, source)
		if err != nil {
			return domain.FeedFetchResult{}, err
		}
		if !result.NotModified {
			c.storeCachedFetch(cacheKey, result)
		}
		return result, nil
	})

	select {
	case <-ctx.Done():
		fetchErr = ctx.Err()
		return domain.FeedFetchResult{}, fetchErr
	case shared := <-resultChannel:
		if shared.Err != nil {
			fetchErr = shared.Err
			return domain.FeedFetchResult{}, fetchErr
		}
		sharedResult := shared.Val.(domain.FeedFetchResult)
		if sharedResult.NotModified && !fetchResultMatchesSourceValidators(source, sharedResult) {
			direct, directErr := c.fetchRemote(ctx, source)
			if directErr != nil {
				fetchErr = directErr
				return domain.FeedFetchResult{}, fetchErr
			}
			if !direct.NotModified {
				c.storeCachedFetch(cacheKey, direct)
			}
			result := cloneFeedFetchResultForSource(direct, source.ID)
			span.SetAttributes(
				attribute.Bool("feed.not_modified", result.NotModified),
				attribute.Int("feed.items", len(result.Items)),
			)
			return result, nil
		}
		result := cloneFeedFetchResultForSource(sharedResult, source.ID)
		span.SetAttributes(
			attribute.Bool("feed.not_modified", result.NotModified),
			attribute.Int("feed.items", len(result.Items)),
		)
		return result, nil
	}
}

func (c *Client) fetchRemote(ctx context.Context, source domain.Source) (domain.FeedFetchResult, error) {
	span := trace.SpanFromContext(ctx)
	var fetchErr error
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
	if err != nil {
		fetchErr = fmt.Errorf("build feed request: %w", err)
		return domain.FeedFetchResult{}, fetchErr
	}
	if request.URL.Scheme != "http" && request.URL.Scheme != "https" {
		fetchErr = fmt.Errorf("%w: feed url scheme must be http or https", domain.ErrInvalidInput)
		return domain.FeedFetchResult{}, fetchErr
	}
	request.Header.Set("User-Agent", c.userAgent)
	request.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/feed+json, application/json, application/xml, text/xml, */*")
	if strings.TrimSpace(source.ETag) != "" {
		request.Header.Set("If-None-Match", source.ETag)
	}
	if strings.TrimSpace(source.LastModified) != "" {
		request.Header.Set("If-Modified-Since", source.LastModified)
	}

	httpStartedAt := time.Now()
	response, err := c.httpClient.Do(request)
	if err != nil {
		recordExternalHTTPRequest(request.URL.Host, "error", time.Since(httpStartedAt))
		fetchErr = fmt.Errorf("fetch feed: %w", err)
		return domain.FeedFetchResult{}, fetchErr
	}
	defer response.Body.Close()
	recordExternalHTTPRequest(request.URL.Host, strconv.Itoa(response.StatusCode), time.Since(httpStartedAt))
	span.SetAttributes(attribute.Int("http.response.status_code", response.StatusCode))

	if response.StatusCode == http.StatusNotModified {
		etag := strings.TrimSpace(response.Header.Get("ETag"))
		if etag == "" {
			etag = source.ETag
		}
		lastModified := strings.TrimSpace(response.Header.Get("Last-Modified"))
		if lastModified == "" {
			lastModified = source.LastModified
		}
		span.SetAttributes(attribute.Bool("feed.not_modified", true))
		return domain.FeedFetchResult{NotModified: true, ETag: etag, LastModified: lastModified}, nil
	}

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		fetchErr = fmt.Errorf("fetch feed: unexpected status %d", response.StatusCode)
		return domain.FeedFetchResult{}, fetchErr
	}

	body, err := readLimited(response.Body, c.maxBodySize)
	if err != nil {
		fetchErr = err
		return domain.FeedFetchResult{}, fetchErr
	}
	span.SetAttributes(attribute.Int("feed.body_bytes", len(body)))

	feed, err := gofeed.NewParser().Parse(bytes.NewReader(body))
	if err != nil {
		fetchErr = fmt.Errorf("parse feed: %w", err)
		return domain.FeedFetchResult{}, fetchErr
	}

	baseURL := response.Request.URL
	var archiveDates map[string]time.Time
	if IsXinhuaPoliticsArchive(baseURL) {
		archiveDates, err = xinhuaArchiveDates(body)
		if err != nil {
			fetchErr = fmt.Errorf("parse Xinhua archive dates: %w", err)
			return domain.FeedFetchResult{}, fetchErr
		}
	}

	fetchedAt := c.now().UTC()
	items := make([]domain.Item, 0, len(feed.Items))
	for _, feedItem := range feed.Items {
		item, ok := feedItemToDomain(source.ID, baseURL, feedItem, feed.UpdatedParsed, fetchedAt)
		if !ok {
			continue
		}
		if date := archiveDates[strings.TrimSpace(feedItem.Link)]; item.PublishedAt == nil && !date.IsZero() && !date.After(fetchedAt) {
			item.PublishedAt = &date
			item.PublicationVerified = true
		}
		items = append(items, item)
	}
	if publicationArticleFeed(baseURL) {
		c.verifyArticlePublicationDates(ctx, items)
	}
	span.SetAttributes(attribute.Int("feed.items", len(items)))
	return domain.FeedFetchResult{
		Items:        items,
		ETag:         strings.TrimSpace(response.Header.Get("ETag")),
		LastModified: strings.TrimSpace(response.Header.Get("Last-Modified")),
	}, nil
}

func feedFetchCacheKey(source domain.Source) string {
	rawURL := strings.TrimSpace(source.NormalizedURL)
	if rawURL == "" {
		rawURL = strings.TrimSpace(source.URL)
	}
	normalizedURL := rawURL
	if parsed, err := url.Parse(rawURL); err == nil {
		parsed.Scheme = strings.ToLower(parsed.Scheme)
		parsed.Host = strings.ToLower(parsed.Host)
		parsed.Fragment = ""
		if parsed.Path == "/" {
			parsed.Path = ""
		}
		normalizedURL = parsed.String()
	}
	return normalizedURL
}

// fetchResultMatchesSourceValidators 判断共享抓取结果是否可直接作为当前源的 304 结果。
func fetchResultMatchesSourceValidators(source domain.Source, result domain.FeedFetchResult) bool {
	etag := strings.TrimSpace(source.ETag)
	lastModified := strings.TrimSpace(source.LastModified)
	if etag == "" && lastModified == "" {
		return false
	}
	if etag != "" && !strings.EqualFold(etag, strings.TrimSpace(result.ETag)) {
		return false
	}
	if lastModified != "" && !strings.EqualFold(lastModified, strings.TrimSpace(result.LastModified)) {
		return false
	}
	return true
}

func cloneFeedFetchResultForSource(result domain.FeedFetchResult, sourceID int64) domain.FeedFetchResult {
	cloned := result
	if len(result.Items) == 0 {
		cloned.Items = nil
		return cloned
	}
	cloned.Items = make([]domain.Item, len(result.Items))
	for index, item := range result.Items {
		item.SourceID = sourceID
		cloned.Items[index] = item
	}
	return cloned
}

func (c *Client) lookupCachedFetch(key string) (domain.FeedFetchResult, bool) {
	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()
	entry, ok := c.fetchCache[key]
	if !ok {
		return domain.FeedFetchResult{}, false
	}
	if c.now().Sub(entry.storedAt) >= feedFetchCacheTTL {
		delete(c.fetchCache, key)
		return domain.FeedFetchResult{}, false
	}
	return entry.result, true
}

func (c *Client) storeCachedFetch(key string, result domain.FeedFetchResult) {
	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()
	if c.fetchCache == nil {
		c.fetchCache = make(map[string]feedFetchCacheEntry)
	}
	now := c.now()
	for candidate, entry := range c.fetchCache {
		if now.Sub(entry.storedAt) >= feedFetchCacheTTL {
			delete(c.fetchCache, candidate)
		}
	}
	if _, exists := c.fetchCache[key]; !exists && len(c.fetchCache) >= feedFetchCacheMaxEntries {
		oldestKey := ""
		var oldestStoredAt time.Time
		for candidate, entry := range c.fetchCache {
			if oldestKey == "" || entry.storedAt.Before(oldestStoredAt) {
				oldestKey = candidate
				oldestStoredAt = entry.storedAt
			}
		}
		if oldestKey != "" {
			delete(c.fetchCache, oldestKey)
		}
	}
	c.fetchCache[key] = feedFetchCacheEntry{result: result, storedAt: now}
}

func recordExternalHTTPRequest(host string, status string, duration time.Duration) {
	if host == "" {
		host = "unknown"
	}
	metrics.ExternalHTTPRequestsTotal.WithLabelValues("feed_fetch", host, status).Inc()
	metrics.ExternalHTTPRequestDuration.WithLabelValues("feed_fetch", host).Observe(duration.Seconds())
}

func readLimited(reader io.Reader, maxBodySize int64) ([]byte, error) {
	limited := io.LimitReader(reader, maxBodySize+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("read feed body: %w", err)
	}
	if int64(len(body)) > maxBodySize {
		return nil, fmt.Errorf("read feed body: response exceeds %d bytes", maxBodySize)
	}
	return body, nil
}

func feedItemToDomain(sourceID int64, baseURL *url.URL, feedItem *gofeed.Item, feedUpdatedAt *time.Time, fetchedAt time.Time) (domain.Item, bool) {
	if feedItem == nil {
		return domain.Item{}, false
	}

	rawGUID := validUTF8TrimSpace(feedItem.GUID)
	rawLink := validUTF8TrimSpace(feedItem.Link)
	if rawLink == "" && looksLikeAbsoluteURL(rawGUID) {
		rawLink = rawGUID
	}

	itemURL, normalizedURL, ok := resolveAndNormalizeURL(baseURL, rawLink)
	if !ok {
		return domain.Item{}, false
	}

	title := validUTF8TrimSpace(feedItem.Title)
	if title == "" {
		title = normalizedURL
	}

	content := validUTF8TrimSpace(feedItem.Content)
	if content == "" {
		content = validUTF8TrimSpace(feedItem.Description)
	}
	contentSnippet := truncate(normalizeWhitespace(content), 2000)

	var sourceUpdatedAt *time.Time
	if feedItem.UpdatedParsed != nil {
		value := feedItem.UpdatedParsed.UTC()
		sourceUpdatedAt = &value
	}
	publishedAt, publicationVerified := feedPublicationTime(baseURL, feedItem, feedUpdatedAt, fetchedAt)

	return domain.Item{
		SourceID:            sourceID,
		Title:               title,
		URL:                 itemURL,
		NormalizedURL:       normalizedURL,
		RawGUID:             rawGUID,
		ContentHash:         contentHash(title, normalizedURL, content),
		ContentSnippet:      contentSnippet,
		Author:              authorName(feedItem),
		PublishedAt:         publishedAt,
		PublicationVerified: publicationVerified,
		SourceUpdatedAt:     sourceUpdatedAt,
		FetchedAt:           fetchedAt,
	}, true
}

func resolveAndNormalizeURL(baseURL *url.URL, rawLink string) (itemURL string, normalizedURL string, ok bool) {
	trimmedLink := validUTF8TrimSpace(rawLink)
	if trimmedLink == "" {
		return "", "", false
	}

	parsed, err := url.Parse(trimmedLink)
	if err != nil {
		return "", "", false
	}
	if !parsed.IsAbs() && baseURL != nil {
		parsed = baseURL.ResolveReference(parsed)
	}

	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Fragment = ""
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", "", false
	}
	if parsed.Host == "" {
		return "", "", false
	}
	if parsed.Path == "/" {
		parsed.Path = ""
	}

	normalizedURL = parsed.String()
	return normalizedURL, normalizedURL, true
}

func looksLikeAbsoluteURL(value string) bool {
	parsed, err := url.Parse(validUTF8TrimSpace(value))
	return err == nil && parsed.IsAbs() && (parsed.Scheme == "http" || parsed.Scheme == "https")
}

func authorName(item *gofeed.Item) string {
	if item.Author == nil {
		return ""
	}
	if name := validUTF8TrimSpace(item.Author.Name); name != "" {
		return name
	}
	return validUTF8TrimSpace(item.Author.Email)
}

func contentHash(parts ...string) string {
	hash := sha256.New()
	for _, part := range parts {
		_, _ = hash.Write([]byte(part))
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func normalizeWhitespace(value string) string {
	return strings.Join(strings.Fields(strings.ToValidUTF8(value, "")), " ")
}

func validUTF8TrimSpace(value string) string {
	return strings.TrimSpace(strings.ToValidUTF8(value, ""))
}

func truncate(value string, maxLength int) string {
	value = strings.ToValidUTF8(value, "")
	if maxLength < 1 || len(value) <= maxLength {
		return value
	}
	end := 0
	for end < len(value) {
		_, size := utf8.DecodeRuneInString(value[end:])
		if size == 0 || end+size > maxLength {
			break
		}
		end += size
	}
	return value[:end]
}

func (c *Client) acquireHostSlot(ctx context.Context, rawURL string) (func(), error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return func() {}, nil
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return func() {}, nil
	}
	c.hostMu.Lock()
	if c.hostSlots == nil {
		c.hostSlots = make(map[string]chan struct{})
	}
	if len(c.hostSlots) > 512 {
		for k, ch := range c.hostSlots {
			if len(ch) == 0 {
				delete(c.hostSlots, k)
			}
		}
	}
	slot := c.hostSlots[host]
	if slot == nil {
		slot = make(chan struct{}, feedMaxConcurrencyPerHost)
		c.hostSlots[host] = slot
	}
	c.hostMu.Unlock()

	select {
	case slot <- struct{}{}:
		return func() { <-slot }, nil
	case <-ctx.Done():
		return func() {}, ctx.Err()
	}
}
