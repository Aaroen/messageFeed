package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"messagefeed/internal/fetcher"
)

const (
	googleNewsMetaCacheMaxEntries = 512
	googleNewsBatchExecuteURL     = "https://news.google.com/_/DotsSplashUi/data/batchexecute"
)

var (
	googleNewsArticleSigPattern = regexp.MustCompile(`data-n-a-sg="([^"]+)"`)
	googleNewsArticleTSPattern  = regexp.MustCompile(`data-n-a-ts="([^"]+)"`)
	googleNewsBatchPayloadHook  func(ctx context.Context, req *http.Request) (*http.Response, error)
)

type googleNewsArticleMeta struct {
	ArticleURL  string
	SourceURL   string
	SourceHost  string
	SourceName  string
	CleanTitle  string
	ResolvedURL string
	UpdatedAt   time.Time
}

type boundedGoogleNewsMetaCache struct {
	mu      sync.Mutex
	max     int
	order   []string
	entries map[string]googleNewsArticleMeta
}

func newBoundedGoogleNewsMetaCache(maxEntries int) *boundedGoogleNewsMetaCache {
	if maxEntries < 16 {
		maxEntries = googleNewsMetaCacheMaxEntries
	}
	return &boundedGoogleNewsMetaCache{
		max:     maxEntries,
		entries: make(map[string]googleNewsArticleMeta, 64),
	}
}

func (c *boundedGoogleNewsMetaCache) key(rawURL string) string {
	token := extractGoogleNewsArticleToken(rawURL)
	if token != "" {
		return "gn:" + token
	}
	return canonicalSearchURLKey(rawURL)
}

func (c *boundedGoogleNewsMetaCache) Set(rawURL string, meta googleNewsArticleMeta) {
	k := c.key(rawURL)
	if k == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if meta.UpdatedAt.IsZero() {
		meta.UpdatedAt = time.Now().UTC()
	}
	if prev, exists := c.entries[k]; exists {
		if meta.SourceURL == "" {
			meta.SourceURL = prev.SourceURL
		}
		if meta.SourceHost == "" {
			meta.SourceHost = prev.SourceHost
		}
		if meta.SourceName == "" {
			meta.SourceName = prev.SourceName
		}
		if meta.CleanTitle == "" {
			meta.CleanTitle = prev.CleanTitle
		}
		if meta.ResolvedURL == "" {
			meta.ResolvedURL = prev.ResolvedURL
		}
		c.entries[k] = meta
		return
	}
	if len(c.order) >= c.max {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
	c.order = append(c.order, k)
	c.entries[k] = meta
}

func (c *boundedGoogleNewsMetaCache) Get(rawURL string) (googleNewsArticleMeta, bool) {
	k := c.key(rawURL)
	if k == "" {
		return googleNewsArticleMeta{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	meta, ok := c.entries[k]
	return meta, ok
}

var defaultGoogleNewsMetaCache = newBoundedGoogleNewsMetaCache(googleNewsMetaCacheMaxEntries)

func isGoogleNewsArticleURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")
	if host != "news.google.com" {
		return false
	}
	p := parsed.Path
	return strings.HasPrefix(p, "/rss/articles/") || strings.HasPrefix(p, "/articles/")
}

func extractGoogleNewsArticleToken(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	host := strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")
	if host != "news.google.com" {
		return ""
	}
	trimmed := parsed.Path
	for _, prefix := range []string{"/rss/articles/", "/articles/"} {
		if strings.HasPrefix(trimmed, prefix) {
			rest := strings.TrimPrefix(trimmed, prefix)
			if idx := strings.IndexByte(rest, '/'); idx >= 0 {
				rest = rest[:idx]
			}
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

func cleanGoogleNewsTitle(title string, sourceName string) string {
	cleaned := cleanWhitespace(title)
	src := cleanWhitespace(sourceName)
	if src != "" {
		for _, sep := range []string{" - ", " – ", " — ", " | "} {
			suffix := sep + src
			if strings.HasSuffix(cleaned, suffix) {
				cleaned = strings.TrimSpace(strings.TrimSuffix(cleaned, suffix))
				break
			}
		}
	}
	return cleaned
}

func recordGoogleNewsArticleMeta(rawURL string, sourceURL string, sourceName string, title string) {
	if !isGoogleNewsArticleURL(rawURL) {
		return
	}
	sourceHost := hostNameForURL(sourceURL)
	defaultGoogleNewsMetaCache.Set(rawURL, googleNewsArticleMeta{
		ArticleURL: strings.TrimSpace(rawURL),
		SourceURL:  strings.TrimSpace(sourceURL),
		SourceHost: sourceHost,
		SourceName: cleanWhitespace(sourceName),
		CleanTitle: cleanGoogleNewsTitle(title, sourceName),
		UpdatedAt:  time.Now().UTC(),
	})
}

func hostMatchesSource(candidateURL string, sourceHost string) bool {
	candHost := strings.ToLower(hostNameForURL(candidateURL))
	srcHost := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(sourceHost)), "www.")
	if candHost == "" || srcHost == "" {
		return false
	}
	return candHost == srcHost || strings.HasSuffix(candHost, "."+srcHost)
}

func isGoogleNewsHost(rawURL string) bool {
	h := strings.ToLower(hostNameForURL(rawURL))
	return h == "news.google.com" || strings.HasSuffix(h, ".news.google.com")
}

// resolveGoogleNewsArticleURL 按需懒解析 Google News 跳转链接：
// 1. 命中缓存直接返回；
// 2. 尝试抓取文章页签名并调用 batchexecute 解码真实 URL；
// 3. 若遇 503 或解码失败，利用缓存的 <source url> + 清理标题走 site:<host> 单次反查兜底。
func resolveGoogleNewsArticleURL(
	ctx context.Context,
	rawURL string,
	fetchFn agentWebFetcher,
	searchFallbackFn func(ctx context.Context, query string) ([]agentWebSearchResult, error),
) (string, string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if !isGoogleNewsArticleURL(trimmed) {
		return trimmed, "direct", nil
	}
	meta, hasMeta := defaultGoogleNewsMetaCache.Get(trimmed)
	if hasMeta && meta.ResolvedURL != "" {
		return meta.ResolvedURL, "cache", nil
	}

	token := extractGoogleNewsArticleToken(trimmed)
	if fetchFn != nil && token != "" {
		body, finalURL, statusCode, _, fetchErr := fetchFn(ctx, trimmed)
		if fetchErr == nil && finalURL != "" && !isGoogleNewsHost(finalURL) {
			if _, vErr := validateAgentWebURL(finalURL); vErr == nil {
				meta.ResolvedURL = finalURL
				defaultGoogleNewsMetaCache.Set(trimmed, meta)
				return finalURL, "redirect", nil
			}
		}
		if fetchErr == nil && statusCode != http.StatusServiceUnavailable && len(body) > 0 {
			sgMatch := googleNewsArticleSigPattern.FindSubmatch(body)
			tsMatch := googleNewsArticleTSPattern.FindSubmatch(body)
			if len(sgMatch) == 2 && len(tsMatch) == 2 {
				decoded, decErr := callGoogleNewsBatchExecute(ctx, token, string(tsMatch[1]), string(sgMatch[1]))
				if decErr == nil && decoded != "" && !isGoogleNewsHost(decoded) {
					if _, vErr := validateAgentWebURL(decoded); vErr == nil {
						meta.ResolvedURL = decoded
						defaultGoogleNewsMetaCache.Set(trimmed, meta)
						return decoded, "batchexecute", nil
					}
				}
			}
		}
	}

	if hasMeta && meta.SourceHost != "" && meta.CleanTitle != "" && searchFallbackFn != nil {
		query := fmt.Sprintf("site:%s %s", meta.SourceHost, meta.CleanTitle)
		candidates, searchErr := searchFallbackFn(ctx, query)
		if searchErr == nil {
			for _, item := range candidates {
				candURL := strings.TrimSpace(item.URL)
				if candURL == "" || isGoogleNewsHost(candURL) || !hostMatchesSource(candURL, meta.SourceHost) {
					continue
				}
				parsed, err := validateAgentWebURL(candURL)
				if err != nil {
					continue
				}
				if _, shallow := defaultSearchShallowPaths[strings.ToLower(parsed.Path)]; shallow {
					continue
				}
				meta.ResolvedURL = parsed.String()
				defaultGoogleNewsMetaCache.Set(trimmed, meta)
				return meta.ResolvedURL, "source_site_search", nil
			}
		}
	}

	return "", "", fmt.Errorf("google_news_redirect_blocked: 无法解析 Google News 跳转链接")
}

func callGoogleNewsBatchExecute(ctx context.Context, token string, ts string, sig string) (string, error) {
	innerPayload, err := json.Marshal([]any{
		"garturlreq",
		[]any{
			[]any{"X", "X", []string{"X", "X"}, nil, nil, 1, 1, "US:en", nil, 1, nil, nil, nil, nil, nil, 0, 1},
			"X", "X", 1, []int{1, 1, 1}, 1, 1, nil, 0, 0, nil, 0,
		},
		token,
		ts,
		sig,
	})
	if err != nil {
		return "", err
	}
	outerReq, err := json.Marshal([]any{[]any{[]any{"Fbv4je", string(innerPayload), nil, "generic"}}})
	if err != nil {
		return "", err
	}
	form := url.Values{"f.req": []string{string(outerReq)}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleNewsBatchExecuteURL, strings.NewReader(form))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; messageFeed-agent/1.0)")

	var resp *http.Response
	if googleNewsBatchPayloadHook != nil {
		resp, err = googleNewsBatchPayloadHook(ctx, req)
	} else {
		client := fetcher.NewPublicHTTPClient(8 * time.Second)
		resp, err = client.Do(req)
	}
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("batchexecute HTTP %d", resp.StatusCode)
	}
	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	return parseGoogleNewsBatchExecuteResponse(rawBody)
}

func parseGoogleNewsBatchExecuteResponse(body []byte) (string, error) {
	text := strings.TrimSpace(string(body))
	if strings.HasPrefix(text, ")]}'") {
		if idx := strings.IndexByte(text, '\n'); idx >= 0 {
			text = strings.TrimSpace(text[idx+1:])
		}
	}
	lines := strings.Split(text, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "[") {
			continue
		}
		var outer [][]any
		if err := json.Unmarshal([]byte(line), &outer); err != nil {
			continue
		}
		for _, item := range outer {
			if len(item) < 3 {
				continue
			}
			tag, _ := item[0].(string)
			payloadStr, _ := item[2].(string)
			if tag != "wrb.fr" || payloadStr == "" {
				continue
			}
			var inner []any
			if err := json.Unmarshal([]byte(payloadStr), &inner); err != nil || len(inner) < 2 {
				continue
			}
			if kind, _ := inner[0].(string); kind != "garturlres" {
				continue
			}
			if targetURL, ok := inner[1].(string); ok && strings.TrimSpace(targetURL) != "" {
				return strings.TrimSpace(targetURL), nil
			}
		}
	}
	return "", fmt.Errorf("google_news_decode_failed: missing garturlres payload")
}
