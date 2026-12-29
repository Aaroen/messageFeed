package service

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"messagefeed/internal/agent/timeintent"
	"messagefeed/internal/metrics"
	"messagefeed/internal/observability"
)

// SearchProviderMode 控制 SearchOrchestrator 的执行方式，为后续并行多源聚合预留统一扩展口。
type SearchProviderMode string

const (
	SearchProviderModeSequential SearchProviderMode = "sequential"
	SearchProviderModeParallel   SearchProviderMode = "parallel"
)

// SearchProviderCapabilities 声明搜索引擎供应商的语种、时效与隔离属性。
type SearchProviderCapabilities struct {
	Name            string
	Languages       []string
	PreferredForCJK bool
	SupportsRecency bool
	IsPublic        bool
}

type searchRecencyHint string

const (
	recencyNone  searchRecencyHint = ""
	recencyDay   searchRecencyHint = "day"
	recencyWeek  searchRecencyHint = "week"
	recencyMonth searchRecencyHint = "month"
)

// SearchProviderRequest 描述单次编排器向某个搜索引擎发起的标准化请求。
type SearchProviderRequest struct {
	UserID       int64
	Query        string
	UserMessage  string
	Language     string
	Recency      searchRecencyHint
	Limit        int
	CandidateCap int
	Now          time.Time
}

// SearchProviderResponse 表示单引擎原始抓取与解析结果。
type SearchProviderResponse struct {
	Engine      string
	SourceURL   string
	StatusCode  int
	ContentType string
	Results     []agentWebSearchResult
	SoftBlocked bool
}

// SearchProvider 是可插拔搜索引擎供应商抽象，后续 Bocha/Brave/DeepSeek/Serper 可直接实现并注册。
type SearchProvider interface {
	Capabilities() SearchProviderCapabilities
	Search(ctx context.Context, req SearchProviderRequest) (SearchProviderResponse, error)
}

// SearchResultMerger 定义多源并行结果的合并策略；默认 URL 去重，后续可替换为 RRF + 外部 Rerank。
type SearchResultMerger interface {
	Merge(query string, batches []SearchProviderResponse) []agentWebSearchResult
}

type urlDedupeSearchResultMerger struct{}

func (urlDedupeSearchResultMerger) Merge(query string, batches []SearchProviderResponse) []agentWebSearchResult {
	seen := make(map[string]struct{})
	merged := make([]agentWebSearchResult, 0, defaultSearchCacheMaxResults)
	for _, batch := range batches {
		for _, item := range batch.Results {
			key := canonicalSearchURLKey(item.URL)
			if key == "" {
				continue
			}
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			merged = append(merged, item)
		}
	}
	return cleanSearchResults(query, merged)
}

// SearchOrchestrationResult 包含最终结果及缓存/降级元信息。
type SearchOrchestrationResult struct {
	Engine         string
	SourceURL      string
	StatusCode     int
	ContentType    string
	Results        []agentWebSearchResult
	TemporalCounts map[string]int
	RawCount       int
	CacheHit       bool
	Stale          bool
	CachedAt       time.Time
	Err            error
}

// SearchOrchestrator 统一管理缓存、单飞合并、清洗、时效过滤、软封禁判定、观测指标与串/并行调度。
type SearchOrchestrator struct {
	mode               SearchProviderMode
	cache              SearchCacheStore
	merger             SearchResultMerger
	parallelMaxWorkers int
	perProviderTimeout time.Duration
}

type SearchOrchestratorOption func(*SearchOrchestrator)

func WithSearchOrchestratorMode(mode SearchProviderMode) SearchOrchestratorOption {
	return func(o *SearchOrchestrator) {
		if mode == SearchProviderModeSequential || mode == SearchProviderModeParallel {
			o.mode = mode
		}
	}
}

func WithSearchOrchestratorCache(cache SearchCacheStore) SearchOrchestratorOption {
	return func(o *SearchOrchestrator) {
		o.cache = cache
	}
}

func WithSearchOrchestratorMerger(merger SearchResultMerger) SearchOrchestratorOption {
	return func(o *SearchOrchestrator) {
		if merger != nil {
			o.merger = merger
		}
	}
}

func WithSearchOrchestratorParallelLimit(maxWorkers int, timeout time.Duration) SearchOrchestratorOption {
	return func(o *SearchOrchestrator) {
		if maxWorkers > 0 {
			o.parallelMaxWorkers = maxWorkers
		}
		if timeout > 0 {
			o.perProviderTimeout = timeout
		}
	}
}

func NewSearchOrchestrator(options ...SearchOrchestratorOption) *SearchOrchestrator {
	o := &SearchOrchestrator{
		mode:               SearchProviderModeSequential,
		merger:             urlDedupeSearchResultMerger{},
		parallelMaxWorkers: 3,
		perProviderTimeout: 12 * time.Second,
	}
	for _, opt := range options {
		if opt != nil {
			opt(o)
		}
	}
	return o
}

func (o *SearchOrchestrator) Execute(ctx context.Context, req SearchProviderRequest, providers []SearchProvider) SearchOrchestrationResult {
	if len(providers) == 0 {
		return SearchOrchestrationResult{TemporalCounts: emptyTemporalCounts()}
	}
	if req.Limit < 1 {
		req.Limit = 5
	}
	if req.CandidateCap < req.Limit {
		req.CandidateCap = max(req.Limit*3, 24)
	}
	if req.Language == "" {
		req.Language = detectSearchLanguage(req.Query)
	}
	if o.mode == SearchProviderModeParallel && len(providers) > 1 {
		return o.executeParallel(ctx, req, providers)
	}
	return o.executeSequential(ctx, req, providers)
}

func (o *SearchOrchestrator) executeSequential(ctx context.Context, req SearchProviderRequest, providers []SearchProvider) SearchOrchestrationResult {
	realtime := req.Recency != recencyNone
	freshTTL, staleTTL := searchCacheTTLs(realtime)
	minValid := min(2, req.Limit)

	var (
		lastErr       error
		lastSourceURL string
		lastStatus    int
		lastCT        string
		lastRawCount  int
		lastTemporal  map[string]int
		staleFallback *SearchCacheEntry
	)

	for i, provider := range providers {
		caps := provider.Capabilities()
		engine := strings.TrimSpace(caps.Name)
		cacheKey := o.providerCacheKey(caps, req)
		if o.cache != nil && cacheKey != "" {
			entry, fresh, stale := o.cache.Get(cacheKey, req.Now)
			if fresh {
				metrics.SearchCacheHitsTotal.WithLabelValues(engine, "fresh").Inc()
				cleaned := cleanSearchResults(req.Query, entry.Results)
				filtered, temporalCounts := filterAgentWebSearchResultsByTemporalEvidence(req.Query, req.UserMessage, req.Now, cleaned)
				if len(filtered) >= minValid {
					if len(filtered) > req.Limit {
						filtered = filtered[:req.Limit]
					}
					return SearchOrchestrationResult{
						Engine:         engine,
						SourceURL:      entry.SourceURL,
						StatusCode:     entry.StatusCode,
						ContentType:    entry.ContentType,
						Results:        filtered,
						TemporalCounts: temporalCounts,
						RawCount:       len(entry.Results),
						CacheHit:       true,
						CachedAt:       entry.CachedAt,
					}
				}
			} else if stale && staleFallback == nil {
				copied := cloneSearchCacheEntry(entry)
				staleFallback = &copied
			}
			metrics.SearchCacheHitsTotal.WithLabelValues(engine, "miss").Inc()
		}

		nextEngine := "none"
		if i+1 < len(providers) {
			nextEngine = strings.TrimSpace(providers[i+1].Capabilities().Name)
		}

		var providerResp SearchProviderResponse
		entry, fetchErr := doSearchSingleflight(ctx, o.cache, cacheKey, func(flightCtx context.Context) (SearchCacheEntry, error) {
			resp, err := provider.Search(flightCtx, req)
			providerResp = resp
			if err != nil {
				return SearchCacheEntry{}, err
			}
			cleaned := cleanSearchResults(req.Query, resp.Results)
			if len(cleaned) > defaultSearchCacheMaxResults {
				cleaned = cleaned[:defaultSearchCacheMaxResults]
			}
			now := req.Now
			if now.IsZero() {
				now = time.Now().UTC()
			}
			return SearchCacheEntry{
				Results:     cleaned,
				SourceURL:   resp.SourceURL,
				StatusCode:  resp.StatusCode,
				ContentType: resp.ContentType,
				Engine:      engine,
				CachedAt:    now,
				FreshUntil:  now.Add(freshTTL),
				StaleUntil:  now.Add(staleTTL),
			}, nil
		})
		if fetchErr != nil {
			lastErr = fetchErr
			metrics.SearchRequestsTotal.WithLabelValues(engine, "http_error").Inc()
			metrics.SearchValidResultsCount.WithLabelValues(engine).Observe(0)
			if i+1 < len(providers) {
				metrics.SearchFallbackTotal.WithLabelValues(engine, nextEngine, "http_error").Inc()
			}
			continue
		}

		lastSourceURL = entry.SourceURL
		lastStatus = entry.StatusCode
		lastCT = entry.ContentType
		rawCount := len(providerResp.Results)
		if rawCount == 0 {
			rawCount = len(entry.Results)
		}
		lastRawCount = rawCount

		if providerResp.SoftBlocked {
			metrics.SearchRequestsTotal.WithLabelValues(engine, "soft_block").Inc()
			metrics.SearchValidResultsCount.WithLabelValues(engine).Observe(0)
			if i+1 < len(providers) {
				metrics.SearchFallbackTotal.WithLabelValues(engine, nextEngine, "soft_block").Inc()
			}
			continue
		}

		cleaned := cleanSearchResults(req.Query, entry.Results)
		valid, temporalCounts := filterAgentWebSearchResultsByTemporalEvidence(req.Query, req.UserMessage, req.Now, cleaned)
		lastTemporal = temporalCounts
		validCount := len(valid)
		metrics.SearchValidResultsCount.WithLabelValues(engine).Observe(float64(validCount))

		lowYield := rawCount > 0 && (float64(validCount)/float64(rawCount) < 0.30) && validCount < req.Limit
		if validCount < minValid || lowYield {
			status := "empty"
			reason := "empty"
			if rawCount > 0 {
				status = "soft_block"
				reason = "low_quality"
				if validCount == 0 && len(cleaned) > 0 {
					reason = "temporal_filtered"
				}
			}
			metrics.SearchRequestsTotal.WithLabelValues(engine, status).Inc()
			if i+1 < len(providers) {
				metrics.SearchFallbackTotal.WithLabelValues(engine, nextEngine, reason).Inc()
			}
			continue
		}

		if o.cache != nil && cacheKey != "" {
			toCache := entry
			toCache.Results = cleaned
			if len(toCache.Results) > defaultSearchCacheMaxResults {
				toCache.Results = toCache.Results[:defaultSearchCacheMaxResults]
			}
			o.cache.Set(cacheKey, toCache)
		}
		metrics.SearchRequestsTotal.WithLabelValues(engine, "ok").Inc()
		if len(valid) > req.Limit {
			valid = valid[:req.Limit]
		}
		return SearchOrchestrationResult{
			Engine:         engine,
			SourceURL:      entry.SourceURL,
			StatusCode:     entry.StatusCode,
			ContentType:    entry.ContentType,
			Results:        valid,
			TemporalCounts: temporalCounts,
			RawCount:       rawCount,
		}
	}

	if staleFallback != nil {
		cleaned := cleanSearchResults(req.Query, staleFallback.Results)
		valid, temporalCounts := filterAgentWebSearchResultsByTemporalEvidence(req.Query, req.UserMessage, req.Now, cleaned)
		if len(valid) > 0 {
			if len(valid) > req.Limit {
				valid = valid[:req.Limit]
			}
			metrics.SearchCacheHitsTotal.WithLabelValues(staleFallback.Engine, "stale").Inc()
			return SearchOrchestrationResult{
				Engine:         staleFallback.Engine,
				SourceURL:      staleFallback.SourceURL,
				StatusCode:     staleFallback.StatusCode,
				ContentType:    staleFallback.ContentType,
				Results:        valid,
				TemporalCounts: temporalCounts,
				RawCount:       len(staleFallback.Results),
				CacheHit:       true,
				Stale:          true,
				CachedAt:       staleFallback.CachedAt,
			}
		}
	}

	if lastTemporal == nil {
		lastTemporal = emptyTemporalCounts()
	}
	return SearchOrchestrationResult{
		SourceURL:      lastSourceURL,
		StatusCode:     lastStatus,
		ContentType:    lastCT,
		RawCount:       lastRawCount,
		TemporalCounts: lastTemporal,
		Err:            lastErr,
	}
}

func (o *SearchOrchestrator) executeParallel(ctx context.Context, req SearchProviderRequest, providers []SearchProvider) SearchOrchestrationResult {
	maxWorkers := o.parallelMaxWorkers
	if maxWorkers < 1 {
		maxWorkers = 1
	}
	if maxWorkers > len(providers) {
		maxWorkers = len(providers)
	}
	sem := make(chan struct{}, maxWorkers)
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		batches = make([]SearchProviderResponse, 0, len(providers))
		lastErr error
	)
loop:
	for _, provider := range providers {
		if ctx.Err() != nil {
			break loop
		}
		provider := provider
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		observability.SafeGo(nil, "service.search_orchestrator.parallel", func() {
			defer wg.Done()
			defer func() { <-sem }()
			engine := strings.TrimSpace(provider.Capabilities().Name)
			pCtx, cancel := context.WithTimeout(ctx, o.perProviderTimeout)
			defer cancel()
			resp, err := provider.Search(pCtx, req)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				lastErr = err
				metrics.SearchRequestsTotal.WithLabelValues(engine, "http_error").Inc()
				return
			}
			if resp.SoftBlocked || len(resp.Results) == 0 {
				status := "empty"
				if resp.SoftBlocked {
					status = "soft_block"
				}
				metrics.SearchRequestsTotal.WithLabelValues(engine, status).Inc()
				return
			}
			resp.Results = cleanSearchResults(req.Query, resp.Results)
			batches = append(batches, resp)
			metrics.SearchRequestsTotal.WithLabelValues(engine, "ok").Inc()
		})
	}
	wg.Wait()

	if len(batches) == 0 {
		return SearchOrchestrationResult{
			TemporalCounts: emptyTemporalCounts(),
			Err:            lastErr,
		}
	}
	merger := o.merger
	if merger == nil {
		merger = urlDedupeSearchResultMerger{}
	}
	merged := merger.Merge(req.Query, batches)
	rawCount := len(merged)
	valid, temporalCounts := filterAgentWebSearchResultsByTemporalEvidence(req.Query, req.UserMessage, req.Now, merged)
	if len(valid) > req.Limit {
		valid = valid[:req.Limit]
	}
	sources := make([]string, 0, len(batches))
	for _, batch := range batches {
		if batch.SourceURL != "" {
			sources = append(sources, batch.SourceURL)
		}
	}
	return SearchOrchestrationResult{
		Engine:         "parallel",
		SourceURL:      strings.Join(sources, ", "),
		StatusCode:     200,
		ContentType:    "application/json",
		Results:        valid,
		TemporalCounts: temporalCounts,
		RawCount:       rawCount,
	}
}

func (o *SearchOrchestrator) providerCacheKey(caps SearchProviderCapabilities, req SearchProviderRequest) string {
	if caps.IsPublic {
		return buildPublicSearchCacheKey(caps.Name, req.Query, req.Language, string(req.Recency))
	}
	return buildUserSearchCacheKey(req.UserID, caps.Name, req.Query, "", string(req.Recency))
}

func emptyTemporalCounts() map[string]int {
	return map[string]int{
		agentTemporalEvidenceFuture:       0,
		agentTemporalEvidenceStale:        0,
		agentTemporalEvidenceDateConflict: 0,
	}
}

func detectSearchLanguage(query string) string {
	for _, r := range query {
		if unicode.Is(unicode.Han, r) {
			return "zh"
		}
	}
	return "en"
}

func detectSearchRecency(query string, userMessage string, now time.Time) searchRecencyHint {
	combined := strings.ToLower(strings.TrimSpace(query + " " + userMessage))
	if combined == "" {
		return recencyNone
	}
	for _, kw := range []string{"今天", "今日", "刚刚", "突发", "today", "breaking"} {
		if strings.Contains(combined, kw) {
			return recencyDay
		}
	}
	for _, kw := range []string{"最新", "近期", "本周", "这周", "latest", "recent", "this week", "past week"} {
		if strings.Contains(combined, kw) {
			return recencyWeek
		}
	}
	for _, kw := range []string{"本月", "近一月", "这月", "this month", "past month"} {
		if strings.Contains(combined, kw) {
			return recencyMonth
		}
	}
	parsed := timeintent.Parse(combined, now, agentTimeLocation())
	if parsed.HasRange() {
		span := parsed.EndAt.Sub(parsed.StartAt)
		switch {
		case span <= 48*time.Hour:
			return recencyDay
		case span <= 8*24*time.Hour:
			return recencyWeek
		case span <= 35*24*time.Hour:
			return recencyMonth
		}
	}
	return recencyNone
}

func buildDuckDuckGoSearchURL(query string, lang string, recency searchRecencyHint) string {
	values := url.Values{"q": []string{query}}
	if lang == "zh" {
		values.Set("kl", "cn-zh")
	} else {
		values.Set("kl", "us-en")
	}
	switch recency {
	case recencyDay:
		values.Set("df", "d")
	case recencyWeek:
		values.Set("df", "w")
	case recencyMonth:
		values.Set("df", "m")
	}
	return "https://duckduckgo.com/html/?" + values.Encode()
}

func buildGoogleNewsRSSURL(query string, lang string, recency searchRecencyHint) string {
	q := strings.TrimSpace(query)
	if !strings.Contains(strings.ToLower(q), "when:") {
		switch recency {
		case recencyDay:
			q += " when:1d"
		case recencyWeek:
			q += " when:7d"
		case recencyMonth:
			q += " when:30d"
		}
	}
	values := url.Values{"q": []string{q}}
	if lang == "zh" {
		values.Set("hl", "zh-CN")
		values.Set("gl", "CN")
		values.Set("ceid", "CN:zh-Hans")
	} else {
		values.Set("hl", "en-US")
		values.Set("gl", "US")
		values.Set("ceid", "US:en")
	}
	return "https://news.google.com/rss/search?" + values.Encode()
}

func buildBingNewsRSSURL(query string, lang string) string {
	values := url.Values{
		"q":      []string{query},
		"format": []string{"rss"},
	}
	if lang == "zh" {
		values.Set("setlang", "zh-Hans")
		values.Set("mkt", "zh-CN")
	} else {
		values.Set("setlang", "en-US")
		values.Set("mkt", "en-US")
	}
	return "https://www.bing.com/news/search?" + values.Encode()
}

func buildBingWebHTMLURL(query string, lang string) string {
	values := url.Values{"q": []string{query}}
	if lang == "zh" {
		values.Set("setlang", "zh-Hans")
		values.Set("mkt", "zh-CN")
	} else {
		values.Set("setlang", "en-US")
		values.Set("mkt", "en-US")
	}
	return "https://www.bing.com/search?" + values.Encode()
}

var defaultSearchBlockedHosts = map[string]struct{}{
	"dict.cn":             {},
	"iciba.com":           {},
	"youdao.com":          {},
	"haici.com":           {},
	"zdic.net":            {},
	"baijiahao.baidu.com": {},
	"blog.csdn.net":       {},
	"csdn.net":            {},
	"kknews.cc":           {},
	"read01.com":          {},
	"jishuwen.com":        {},
	"coder.work":          {},
	"thinbug.com":         {},
	"voidcc.com":          {},
}

var defaultSearchShallowPaths = map[string]struct{}{
	"":            {},
	"/":           {},
	"/home":       {},
	"/home/":      {},
	"/index":      {},
	"/index.html": {},
	"/en":         {},
	"/en/":        {},
	"/zh":         {},
	"/zh/":        {},
	"/cn":         {},
	"/cn/":        {},
}

func isBlockedSearchResultURL(parsed *url.URL) bool {
	if parsed == nil {
		return true
	}
	host := strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")
	if host == "" {
		return true
	}
	if _, blocked := defaultSearchBlockedHosts[host]; blocked {
		return true
	}
	for blockedHost := range defaultSearchBlockedHosts {
		if strings.HasSuffix(host, "."+blockedHost) {
			return true
		}
	}
	if (host == "bing.com" || strings.HasSuffix(host, ".bing.com")) && strings.HasPrefix(strings.ToLower(parsed.Path), "/dict") {
		return true
	}
	return false
}

func canonicalSearchURLKey(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return ""
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Fragment = ""
	query := parsed.Query()
	for key := range query {
		lower := strings.ToLower(key)
		if strings.HasPrefix(lower, "utm_") || lower == "spm" || lower == "fbclid" || lower == "gclid" {
			query.Del(key)
		}
	}
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// cleanSearchResults 执行确定性去重、域名黑名单过滤及多词事件查询的浅路径首页过滤/降权。
func cleanSearchResults(query string, results []agentWebSearchResult) []agentWebSearchResult {
	if len(results) == 0 {
		return nil
	}
	queryTokens := normalizeEventTokens(query)
	multiToken := len(queryTokens) >= 2

	seen := make(map[string]struct{}, len(results))
	matched := make([]agentWebSearchResult, 0, len(results))
	demoted := make([]agentWebSearchResult, 0, len(results))

	for _, item := range results {
		item.Title = cleanWhitespace(item.Title)
		item.Snippet = cleanWhitespace(item.Snippet)
		item.URL = strings.TrimSpace(item.URL)
		if item.Title == "" || item.URL == "" {
			continue
		}
		parsed, err := url.Parse(item.URL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
			continue
		}
		if isBlockedSearchResultURL(parsed) {
			continue
		}
		key := canonicalSearchURLKey(item.URL)
		if key == "" {
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}

		if multiToken {
			contentTokens := normalizeEventTokens(item.Title + " " + item.Snippet)
			overlap := countTokenOverlap(queryTokens, contentTokens)
			_, shallow := defaultSearchShallowPaths[strings.ToLower(parsed.Path)]
			if shallow && overlap == 0 {
				continue
			}
			if overlap == 0 {
				demoted = append(demoted, item)
				continue
			}
		}
		matched = append(matched, item)
	}
	return append(matched, demoted...)
}

func countTokenOverlap(a map[string]struct{}, b map[string]struct{}) int {
	count := 0
	for token := range a {
		if _, ok := b[token]; ok {
			count++
		}
	}
	return count
}

type builtinSearchProviderAdapter struct {
	caps SearchProviderCapabilities
	fn   func(ctx context.Context, req SearchProviderRequest) (SearchProviderResponse, error)
}

func (a builtinSearchProviderAdapter) Capabilities() SearchProviderCapabilities {
	return a.caps
}

func (a builtinSearchProviderAdapter) Search(ctx context.Context, req SearchProviderRequest) (SearchProviderResponse, error) {
	return a.fn(ctx, req)
}

func (e agentP0CapabilityExecutor) builtinWebSearchProviders() []SearchProvider {
	providers := make([]SearchProvider, 0, 4)
	providers = append(providers, builtinSearchProviderAdapter{
		caps: SearchProviderCapabilities{
			Name:            "duckduckgo_html",
			Languages:       []string{"zh", "en"},
			PreferredForCJK: false,
			SupportsRecency: true,
			IsPublic:        true,
		},
		fn: func(ctx context.Context, req SearchProviderRequest) (SearchProviderResponse, error) {
			endpoint := buildDuckDuckGoSearchURL(req.Query, req.Language, req.Recency)
			body, finalURL, statusCode, contentType, err := e.fetchWebURL(ctx, endpoint)
			if err != nil {
				return SearchProviderResponse{Engine: "duckduckgo_html", SourceURL: endpoint}, err
			}
			if isDuckDuckGoSearchChallenge(body, statusCode) {
				return SearchProviderResponse{
					Engine:      "duckduckgo_html",
					SourceURL:   finalURL,
					StatusCode:  statusCode,
					ContentType: contentType,
					SoftBlocked: true,
				}, nil
			}
			return SearchProviderResponse{
				Engine:      "duckduckgo_html",
				SourceURL:   finalURL,
				StatusCode:  statusCode,
				ContentType: contentType,
				Results:     parseDuckDuckGoResults(body, req.CandidateCap),
			}, nil
		},
	})
	providers = append(providers, builtinSearchProviderAdapter{
		caps: SearchProviderCapabilities{
			Name:            "google_news_rss",
			Languages:       []string{"zh", "en"},
			PreferredForCJK: true,
			SupportsRecency: true,
			IsPublic:        true,
		},
		fn: func(ctx context.Context, req SearchProviderRequest) (SearchProviderResponse, error) {
			endpoint := buildGoogleNewsRSSURL(req.Query, req.Language, req.Recency)
			body, finalURL, statusCode, contentType, err := e.fetchWebURL(ctx, endpoint)
			if err != nil {
				return SearchProviderResponse{Engine: "google_news_rss", SourceURL: endpoint}, err
			}
			return SearchProviderResponse{
				Engine:      "google_news_rss",
				SourceURL:   finalURL,
				StatusCode:  statusCode,
				ContentType: contentType,
				Results:     parseRSSSearchResults(body, req.CandidateCap),
			}, nil
		},
	})
	if e.webSearchBingNewsRSSEnabled {
		providers = append(providers, builtinSearchProviderAdapter{
			caps: SearchProviderCapabilities{
				Name:            "bing_news_rss",
				Languages:       []string{"zh", "en"},
				PreferredForCJK: true,
				SupportsRecency: false,
				IsPublic:        true,
			},
			fn: func(ctx context.Context, req SearchProviderRequest) (SearchProviderResponse, error) {
				endpoint := buildBingNewsRSSURL(req.Query, req.Language)
				body, finalURL, statusCode, contentType, err := e.fetchWebURL(ctx, endpoint)
				if err != nil {
					return SearchProviderResponse{Engine: "bing_news_rss", SourceURL: endpoint}, err
				}
				return SearchProviderResponse{
					Engine:      "bing_news_rss",
					SourceURL:   finalURL,
					StatusCode:  statusCode,
					ContentType: contentType,
					Results:     parseRSSSearchResults(body, req.CandidateCap),
				}, nil
			},
		})
	}
	if e.webSearchBingHTMLEnabled {
		providers = append(providers, builtinSearchProviderAdapter{
			caps: SearchProviderCapabilities{
				Name:            "bing_html",
				Languages:       []string{"zh", "en"},
				PreferredForCJK: true,
				SupportsRecency: false,
				IsPublic:        true,
			},
			fn: func(ctx context.Context, req SearchProviderRequest) (SearchProviderResponse, error) {
				endpoint := buildBingWebHTMLURL(req.Query, req.Language)
				body, finalURL, statusCode, contentType, err := e.fetchWebURL(ctx, endpoint)
				if err != nil {
					return SearchProviderResponse{Engine: "bing_html", SourceURL: endpoint}, err
				}
				return SearchProviderResponse{
					Engine:      "bing_html",
					SourceURL:   finalURL,
					StatusCode:  statusCode,
					ContentType: contentType,
					Results:     parseBingResults(body, req.CandidateCap),
				}, nil
			},
		})
	}
	return providers
}
