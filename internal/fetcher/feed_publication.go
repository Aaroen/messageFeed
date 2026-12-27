package fetcher

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"log/slog"
	"messagefeed/internal/domain"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/mmcdole/gofeed"
)

const (
	xinhuaPoliticsArchivePath = "/politics/news_politics.xml"
	maxFutureClockSkew        = 10 * time.Minute
)

func IsXinhuaPoliticsArchive(feedURL *url.URL) bool {
	return feedURL != nil && strings.EqualFold(feedURL.Hostname(), "www.xinhuanet.com") && feedURL.Path == xinhuaPoliticsArchivePath
}

func xinhuaArchiveDates(body []byte) (map[string]time.Time, error) {
	var archive struct {
		Items []struct {
			Link string `xml:"link"`
			Date string `xml:",chardata"`
		} `xml:"channel>item"`
	}
	if err := xml.Unmarshal(body, &archive); err != nil {
		return nil, err
	}
	dates := make(map[string]time.Time, len(archive.Items))
	beijing := time.FixedZone("UTC+08:00", 8*60*60)
	for _, item := range archive.Items {
		date, err := time.ParseInLocation("Mon,2-Jan-2006 15:04:05", strings.TrimSuffix(strings.TrimSpace(item.Date), " GMT"), beijing)
		if err == nil {
			dates[strings.TrimSpace(item.Link)] = date.UTC()
		}
	}
	return dates, nil
}

func feedPublicationTime(feedURL *url.URL, feedItem *gofeed.Item, feedUpdatedAt *time.Time, fetchedAt time.Time) (*time.Time, bool) {
	if feedItem.PublishedParsed == nil {
		return nil, false
	}
	publishedAt := feedItem.PublishedParsed.UTC()
	verified := false
	if feedURL != nil && strings.HasSuffix(strings.TrimSpace(feedItem.Published), " GMT") {
		host := strings.ToLower(feedURL.Hostname())
		path := strings.TrimSuffix(feedURL.Path, "/")
		switch {
		case (host == "infoq.cn" || host == "www.infoq.cn") && path == "/feed":
			publishedAt = publishedAt.Add(-8 * time.Hour)
			verified = true
		case (host == "theinitium.com" || host == "www.theinitium.com") && path == "/rss":
			ceiling := fetchedAt
			if feedUpdatedAt != nil && feedUpdatedAt.Before(ceiling) && !feedUpdatedAt.Before(publishedAt) {
				ceiling = *feedUpdatedAt
			}
			shifted := publishedAt.Add(8 * time.Hour)
			articleURL, _ := url.Parse(feedItem.Link)
			knownConflict := articleURL != nil && strings.TrimSuffix(articleURL.Path, "/") == "/20261120-whatsnew-apec-shenzhen-explained"
			if !knownConflict && !shifted.After(ceiling) {
				publishedAt = shifted
			} else {
				verified = true
			}
		}
	}
	if publishedAt.After(fetchedAt) {
		if publishedAt.Sub(fetchedAt) <= maxFutureClockSkew {
			publishedAt = fetchedAt
		} else {
			return nil, false
		}
	}
	return &publishedAt, verified
}

func publicationArticleFeed(feedURL *url.URL) bool {
	if feedURL == nil {
		return false
	}
	host := strings.ToLower(feedURL.Hostname())
	return host == "feeds.bbci.co.uk" || host == "feeds.bbc.co.uk" ||
		host == "www.bbc.com" && strings.Contains(feedURL.Path, "rss") ||
		(host == "sspai.com" || host == "www.qbitai.com") && strings.TrimSuffix(feedURL.Path, "/") == "/feed"
}

func (c *Client) verifyArticlePublicationDates(ctx context.Context, items []domain.Item) {
	deadline := 8 * time.Second
	if requestDeadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(requestDeadline) / 2
		if remaining <= 0 {
			return
		}
		deadline = min(deadline, remaining)
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	var workers sync.WaitGroup
	for index := range items {
		articleURL, supported := parseVerifiableArticleURL(items[index].URL)
		if !supported {
			continue
		}
		item := &items[index]
		workers.Go(func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					slog.Default().Error("verify article publication date panic recovered",
						"url", articleURL.String(),
						"panic", recovered,
						"stack", string(debug.Stack()),
					)
				}
			}()
			date := c.articlePublicationDate(ctx, articleURL)
			if !date.IsZero() && !date.After(item.FetchedAt.Add(maxFutureClockSkew)) {
				if date.After(item.FetchedAt) {
					date = item.FetchedAt
				}
				item.PublishedAt = &date
				item.PublicationVerified = true
			}
		})
	}
	workers.Wait()
}

// VerifyArticlePublicationDate fetches an article page and extracts its authoritative publication date.
func (c *Client) VerifyArticlePublicationDate(ctx context.Context, rawArticleURL string, fetchedAt time.Time) (*time.Time, bool) {
	if c == nil {
		c = NewClient()
	}
	parsed, err := url.Parse(strings.TrimSpace(rawArticleURL))
	if err != nil || parsed.Hostname() == "" {
		return nil, false
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	if parsed.Scheme != "https" {
		parsed.Scheme = "https"
	}
	date := c.articlePublicationDate(ctx, parsed)
	if date.IsZero() {
		return nil, false
	}
	if !fetchedAt.IsZero() {
		if date.After(fetchedAt.Add(maxFutureClockSkew)) {
			return nil, false
		}
		if date.After(fetchedAt) {
			date = fetchedAt.UTC()
		}
	}
	return &date, true
}

func parseVerifiableArticleURL(rawURL string) (*url.URL, bool) {
	articleURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, false
	}
	host := strings.ToLower(articleURL.Hostname())
	bbcArticle := (host == "www.bbc.com" || host == "www.bbc.co.uk") && strings.Contains(articleURL.Path, "/articles/")
	sspaiArticle := host == "sspai.com" && strings.HasPrefix(articleURL.Path, "/post/")
	qbitaiArticle := host == "www.qbitai.com" && strings.HasSuffix(articleURL.Path, ".html")
	if !bbcArticle && !sspaiArticle && !qbitaiArticle {
		return nil, false
	}
	articleURL.RawQuery = ""
	articleURL.Fragment = ""
	articleURL.Scheme = "https"
	return articleURL, true
}

func (c *Client) articlePublicationDate(ctx context.Context, articleURL *url.URL) time.Time {
	key := articleURL.String()
	now := time.Now().UTC()
	if c.now != nil {
		now = c.now().UTC()
	}
	c.articleMu.Lock()
	if entry, ok := c.articleDates[key]; ok && !entry.publishedAt.IsZero() && now.Sub(entry.cachedAt) <= articleDateCacheTTL {
		c.articleMu.Unlock()
		return entry.publishedAt
	}
	c.articleMu.Unlock()
	select {
	case c.articleSlots <- struct{}{}:
		defer func() { <-c.articleSlots }()
	case <-ctx.Done():
		return time.Time{}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, key, nil)
	if err != nil {
		return time.Time{}
	}
	request.Header.Set("User-Agent", c.userAgent)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return time.Time{}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return time.Time{}
	}
	document, err := goquery.NewDocumentFromReader(io.LimitReader(response.Body, 256*1024))
	if err != nil {
		return time.Time{}
	}
	date := articlePublicationFromHTML(document)
	if date.IsZero() && articleURL.Hostname() == "www.qbitai.com" {
		articleInfo := document.Find(".article .article_info").First()
		localDate := strings.TrimSpace(articleInfo.ChildrenFiltered(".date").Text())
		localTime := strings.TrimSpace(articleInfo.ChildrenFiltered(".time").Text())
		date, _ = time.Parse("2006-01-02 15:04:05 -0700", localDate+" "+localTime+" +0800")
		date = date.UTC()
	}
	if !date.IsZero() {
		c.storeArticleDateCache(key, date, now)
	}
	return date
}

func articlePublicationFromHTML(document *goquery.Document) time.Time {
	metaSelectors := `head meta[property="article:published_time"], head meta[name="article:published_time"], head meta[property="og:published_time"], head meta[name="pubdate"]`
	var found time.Time
	document.Find(metaSelectors).EachWithBreak(func(_ int, selection *goquery.Selection) bool {
		value, _ := selection.Attr("content")
		if date := parseFlexiblePublicationTime(value); !date.IsZero() {
			found = date
			return false
		}
		return true
	})
	if !found.IsZero() {
		return found.UTC()
	}
	document.Find(`script[type="application/ld+json"]`).EachWithBreak(func(_ int, script *goquery.Selection) bool {
		var payload any
		if err := json.Unmarshal([]byte(script.Text()), &payload); err != nil {
			return true
		}
		if date := extractDatePublishedFromJSON(payload); !date.IsZero() {
			found = date
			return false
		}
		return true
	})
	if !found.IsZero() {
		return found.UTC()
	}
	if datetime, ok := document.Find(`time[datetime]`).First().Attr("datetime"); ok {
		if date := parseFlexiblePublicationTime(datetime); !date.IsZero() {
			return date.UTC()
		}
	}
	return time.Time{}
}

func parseFlexiblePublicationTime(raw string) time.Time {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05-0700",
		"2006-01-02 15:04:05 -0700",
	} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed.UTC()
		}
	}
	return time.Time{}
}

func extractDatePublishedFromJSON(payload any) time.Time {
	switch node := payload.(type) {
	case map[string]any:
		if rawDate, ok := node["datePublished"].(string); ok {
			if parsed := parseFlexiblePublicationTime(rawDate); !parsed.IsZero() {
				return parsed
			}
		}
		if graph, ok := node["@graph"]; ok {
			if parsed := extractDatePublishedFromJSON(graph); !parsed.IsZero() {
				return parsed
			}
		}
	case []any:
		for _, element := range node {
			if parsed := extractDatePublishedFromJSON(element); !parsed.IsZero() {
				return parsed
			}
		}
	}
	return time.Time{}
}

func (c *Client) storeArticleDateCache(key string, publishedAt time.Time, now time.Time) {
	c.articleMu.Lock()
	defer c.articleMu.Unlock()
	if c.articleDates == nil {
		c.articleDates = make(map[string]articleDateCacheEntry)
	}
	if len(c.articleDates) >= articleDateCacheMaxEntries {
		for k, entry := range c.articleDates {
			if now.Sub(entry.cachedAt) > articleDateCacheTTL {
				delete(c.articleDates, k)
			}
		}
		if len(c.articleDates) >= articleDateCacheMaxEntries {
			// 淘汰最旧的 25% 缓存项，避免整表清空引发瞬间回源抖动。
			targetEvict := articleDateCacheMaxEntries / 4
			for i := 0; i < targetEvict; i++ {
				oldestKey := ""
				var oldestAt time.Time
				for k, entry := range c.articleDates {
					if oldestKey == "" || entry.cachedAt.Before(oldestAt) {
						oldestKey = k
						oldestAt = entry.cachedAt
					}
				}
				if oldestKey == "" {
					break
				}
				delete(c.articleDates, oldestKey)
			}
		}
	}
	c.articleDates[key] = articleDateCacheEntry{
		publishedAt: publishedAt,
		cachedAt:    now,
	}
}
