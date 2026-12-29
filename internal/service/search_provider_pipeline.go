package service

import (
	"context"
	"net/url"
	"regexp"
	"sort"
	"strconv"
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
	recencyHour  searchRecencyHint = "hour"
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
		bestPartial   *SearchOrchestrationResult
	)

	for i, provider := range providers {
		caps := provider.Capabilities()
		engine := strings.TrimSpace(caps.Name)
		cacheKey := o.providerCacheKey(caps, req)
		if o.cache != nil && cacheKey != "" {
			entry, fresh, stale := o.cache.Get(cacheKey, req.Now)
			if fresh {
				metrics.SearchCacheHitsTotal.WithLabelValues(engine, "fresh").Inc()
				cleaned := cleanSearchResultsWithOptions(req.Query, req.Recency, req.Now, entry.Results)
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
			cleaned := cleanSearchResultsWithOptions(req.Query, req.Recency, req.Now, resp.Results)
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

		cleaned := cleanSearchResultsWithOptions(req.Query, req.Recency, req.Now, entry.Results)
		valid, temporalCounts := filterAgentWebSearchResultsByTemporalEvidence(req.Query, req.UserMessage, req.Now, cleaned)
		lastTemporal = temporalCounts
		validCount := len(valid)
		metrics.SearchValidResultsCount.WithLabelValues(engine).Observe(float64(validCount))

		engineMinValid := minValid
		if engine == "google_news_rss" && nextEngine == "duckduckgo_html" {
			if target := min(3, req.Limit); target > engineMinValid {
				engineMinValid = target
			}
		}
		lowYield := rawCount > 0 && (float64(validCount)/float64(rawCount) < 0.30) && validCount < req.Limit
		if validCount < engineMinValid || lowYield {
			if validCount > 0 && (bestPartial == nil || validCount > len(bestPartial.Results)) {
				partial := append([]agentWebSearchResult(nil), valid...)
				if len(partial) > req.Limit {
					partial = partial[:req.Limit]
				}
				bestPartial = &SearchOrchestrationResult{
					Engine:         engine,
					SourceURL:      entry.SourceURL,
					StatusCode:     entry.StatusCode,
					ContentType:    entry.ContentType,
					Results:        partial,
					TemporalCounts: temporalCounts,
					RawCount:       rawCount,
				}
			}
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

	if bestPartial != nil {
		return *bestPartial
	}

	if staleFallback != nil {
		cleaned := cleanSearchResultsWithOptions(req.Query, req.Recency, req.Now, staleFallback.Results)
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
			resp.Results = cleanSearchResultsWithOptions(req.Query, req.Recency, req.Now, resp.Results)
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

const traditionalChineseMarkers = "臺體國學開發經濟會業網訊機電時過與這為發對點說還從進關問題實報聞廣東門長書馬鳥魚風雲華漢語際區產價數術"

// japaneseShinjitaiMarkers 收录仅用于日文新字体（不含简体/繁体常用字形）的特征汉字，避免纯汉字日语查询误判为繁体中文。
const japaneseShinjitaiMarkers = "経対単図円駅県庁渋沢桜働読薬変観験雑続転広実労売発戦鉄銭歯竜黒歩毎亜仮価抜払"

var japaneseKeywordMarkers = []string{
	"半導体", "輸出管理", "輸出規制", "本日", "速報", "為替", "日経", "株価", "決算",
	"値上がり", "値下がり", "経済産業省", "経産省", "日銀", "円安", "円高", "東証",
	"直近", "今週", "今月", "昨日", "一昨日", "明日", "銘柄", "上場", "株式",
}

// detectSearchLanguage 按 Unicode 脚本及日语特有词汇/新字体识别语种，
// 避免含假名或纯汉字的日语查询误路由到 cn-zh / tw-tzh。
func detectSearchLanguage(query string) string {
	hasHan := false
	hasTrad := false
	for _, r := range query {
		if unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			return "ja"
		}
		if unicode.Is(unicode.Hangul, r) {
			return "ko"
		}
		if unicode.Is(unicode.Han, r) {
			hasHan = true
			if strings.ContainsRune(traditionalChineseMarkers, r) {
				hasTrad = true
			}
		}
	}
	if hasHan {
		for _, kw := range japaneseKeywordMarkers {
			if strings.Contains(query, kw) {
				return "ja"
			}
		}
		for _, r := range query {
			if strings.ContainsRune(japaneseShinjitaiMarkers, r) {
				return "ja"
			}
		}
		if hasTrad {
			return "zh-TW"
		}
		return "zh-CN"
	}
	return "en"
}

func detectSearchRecency(query string, userMessage string, now time.Time) searchRecencyHint {
	combined := strings.ToLower(strings.TrimSpace(query + " " + userMessage))
	if combined == "" {
		return recencyNone
	}
	for _, kw := range []string{
		"最近几小时", "近几小时", "过去1小时", "过去一小时", "近1小时", "近一小时",
		"刚刚", "刚发布", "突发", "快讯", "速報", "速报", "直近", "속보",
		"breaking", "past hour", "last hour", "just announced", "just happened",
	} {
		if strings.Contains(combined, kw) {
			return recencyHour
		}
	}
	for _, kw := range []string{"今天", "今日", "本日", "当日", "当天", "오늘", "today"} {
		if strings.Contains(combined, kw) {
			return recencyDay
		}
	}
	for _, kw := range []string{"最新", "近期", "本周", "这周", "今週", "最近", "이번 주", "최신", "latest", "recent", "this week", "past week"} {
		if strings.Contains(combined, kw) {
			return recencyWeek
		}
	}
	for _, kw := range []string{"本月", "近一月", "这月", "今月", "이번 달", "this month", "past month"} {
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

func normalizeSearchLocale(lang string) string {
	switch strings.TrimSpace(lang) {
	case "ja":
		return "ja"
	case "ko":
		return "ko"
	case "zh-TW":
		return "zh-TW"
	case "zh", "zh-CN":
		return "zh-CN"
	default:
		return "en"
	}
}

func buildDuckDuckGoSearchURL(query string, lang string, recency searchRecencyHint) string {
	values := url.Values{"q": []string{query}}
	switch normalizeSearchLocale(lang) {
	case "ja":
		values.Set("kl", "jp-jp")
	case "ko":
		values.Set("kl", "kr-kr")
	case "zh-TW":
		values.Set("kl", "tw-tzh")
	case "zh-CN":
		values.Set("kl", "cn-zh")
	default:
		values.Set("kl", "us-en")
	}
	// DuckDuckGo 的 df 参数仅支持 d/w/m/y，小时级请求最高映射为 df=d（绝不传无效的 df=h）。
	switch recency {
	case recencyHour, recencyDay:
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
		case recencyHour:
			q += " when:6h"
		case recencyDay:
			q += " when:1d"
		case recencyWeek:
			q += " when:7d"
		case recencyMonth:
			q += " when:30d"
		}
	}
	values := url.Values{"q": []string{q}}
	switch normalizeSearchLocale(lang) {
	case "ja":
		values.Set("hl", "ja")
		values.Set("gl", "JP")
		values.Set("ceid", "JP:ja")
	case "ko":
		values.Set("hl", "ko")
		values.Set("gl", "KR")
		values.Set("ceid", "KR:ko")
	case "zh-TW":
		values.Set("hl", "zh-TW")
		values.Set("gl", "TW")
		values.Set("ceid", "TW:zh-Hant")
	case "zh-CN":
		values.Set("hl", "zh-CN")
		values.Set("gl", "CN")
		values.Set("ceid", "CN:zh-Hans")
	default:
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
	switch normalizeSearchLocale(lang) {
	case "ja":
		values.Set("setlang", "ja-JP")
		values.Set("mkt", "ja-JP")
	case "ko":
		values.Set("setlang", "ko-KR")
		values.Set("mkt", "ko-KR")
	case "zh-TW":
		values.Set("setlang", "zh-Hant")
		values.Set("mkt", "zh-TW")
	case "zh-CN":
		values.Set("setlang", "zh-Hans")
		values.Set("mkt", "zh-CN")
	default:
		values.Set("setlang", "en-US")
		values.Set("mkt", "en-US")
	}
	return "https://www.bing.com/news/search?" + values.Encode()
}

func buildBingWebHTMLURL(query string, lang string) string {
	values := url.Values{"q": []string{query}}
	switch normalizeSearchLocale(lang) {
	case "ja":
		values.Set("setlang", "ja-JP")
		values.Set("mkt", "ja-JP")
	case "ko":
		values.Set("setlang", "ko-KR")
		values.Set("mkt", "ko-KR")
	case "zh-TW":
		values.Set("setlang", "zh-Hant")
		values.Set("mkt", "zh-TW")
	case "zh-CN":
		values.Set("setlang", "zh-Hans")
		values.Set("mkt", "zh-CN")
	default:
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
	"aizhijian.com":       {},
	"aizhijian.cn":        {},
	"sflood.com":          {},
	"sflood.cn":           {},
	"ninezenith.com":      {},
	"ttkit.cn":            {},
	"ttkit.com":           {},
}

var defaultSearchBlockedLabels = map[string]struct{}{
	"aizhijian":  {},
	"sflood":     {},
	"ninezenith": {},
	"ttkit":      {},
}

var defaultSearchEncyclopediaHosts = map[string]struct{}{
	"baike.baidu.com": {},
	"baike.so.com":    {},
	"baike.sogou.com": {},
}

var defaultSearchAuthoritativeHosts = map[string]struct{}{
	"news.cn":              {},
	"xinhuanet.com":        {},
	"people.com.cn":        {},
	"gov.cn":               {},
	"cls.cn":               {},
	"ithome.com":           {},
	"secrss.com":           {},
	"bleepingcomputer.com": {},
	"reuters.com":          {},
	"apnews.com":           {},
	"bloomberg.com":        {},
	"ft.com":               {},
	"wsj.com":              {},
	"techcrunch.com":       {},
	"theverge.com":         {},
	"arstechnica.com":      {},
	"thehackernews.com":    {},
	"caixin.com":           {},
	"yicai.com":            {},
	"thepaper.cn":          {},
	"36kr.com":             {},
	"jiemian.com":          {},
	"nhk.or.jp":            {},
	"nikkei.com":           {},
	"yna.co.kr":            {},
	"github.com":           {},
	"arxiv.org":            {},
	"openai.com":           {},
	"anthropic.com":        {},
	"deepmind.google":      {},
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
	for _, label := range strings.Split(host, ".") {
		if _, blocked := defaultSearchBlockedLabels[label]; blocked {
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

var (
	searchURLSlashDatePattern   = regexp.MustCompile(`/(20\d{2})/(0[1-9]|1[0-2])/(0[1-9]|[12]\d|3[01])(?:/|$|[._-])`)
	searchURLHyphenDatePattern  = regexp.MustCompile(`(?:^|[^\d])(20\d{2})-(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01])(?:[^\d]|$)`)
	searchURLCompactDatePattern = regexp.MustCompile(`(?:^|[/_-])(20\d{2})(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])(?:[/_.-]|$)`)
	searchSnippetCJKDatePattern = regexp.MustCompile(`(20\d{2})年(\d{1,2})月(\d{1,2})日`)
	searchSnippetEngDatePattern = regexp.MustCompile(`(?i)\b(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Sept|Oct|Nov|Dec)[a-z]*\.?\s+(\d{1,2}),?\s+(20\d{2})\b`)
	searchSnippetDMYDatePattern = regexp.MustCompile(`(?i)\b(\d{1,2})\s+(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Sept|Oct|Nov|Dec)[a-z]*\.?\s+(20\d{2})\b`)
	searchSnippetRelEngPattern  = regexp.MustCompile(`(?i)\b(\d+)\s+(minute|min|hour|hr|day|week|month)s?\s+ago\b`)
	searchSnippetRelCJKPattern  = regexp.MustCompile(`(\d+)\s*(分钟|小时|時間|天|日|周|週間|个月)前`)
	searchSnippetRelKoPattern   = regexp.MustCompile(`(\d+)\s*(분|시간|일|주)\s*전`)
)

func validCalendarDateString(year, month, day int, now time.Time) string {
	maxYear := now.Year() + 1
	if now.IsZero() {
		maxYear = time.Now().UTC().Year() + 1
	}
	if year < 2000 || year > maxYear || month < 1 || month > 12 || day < 1 || day > 31 {
		return ""
	}
	dt := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if dt.Year() != year || int(dt.Month()) != month || dt.Day() != day {
		return ""
	}
	return dt.Format("2006-01-02")
}

func monthFromEngPrefix(raw string) int {
	switch strings.ToLower(strings.TrimSpace(raw))[:min(3, len(strings.TrimSpace(raw)))] {
	case "jan":
		return 1
	case "feb":
		return 2
	case "mar":
		return 3
	case "apr":
		return 4
	case "may":
		return 5
	case "jun":
		return 6
	case "jul":
		return 7
	case "aug":
		return 8
	case "sep":
		return 9
	case "oct":
		return 10
	case "nov":
		return 11
	case "dec":
		return 12
	default:
		return 0
	}
}

// inferPublishedAtFromSearchItem 在搜索列表阶段零额外网络开销抽取发布时间（仅采纳合法日历日期）。
func inferPublishedAtFromSearchItem(rawURL string, snippet string, now time.Time) string {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if trimmedURL := strings.TrimSpace(rawURL); trimmedURL != "" {
		for _, pat := range []*regexp.Regexp{searchURLSlashDatePattern, searchURLHyphenDatePattern, searchURLCompactDatePattern} {
			if m := pat.FindStringSubmatch(trimmedURL); len(m) == 4 {
				y, _ := strconv.Atoi(m[1])
				mo, _ := strconv.Atoi(m[2])
				d, _ := strconv.Atoi(m[3])
				if dateStr := validCalendarDateString(y, mo, d, now); dateStr != "" {
					return dateStr
				}
			}
		}
	}
	if trimmed := strings.TrimSpace(snippet); trimmed != "" {
		if m := searchSnippetRelEngPattern.FindStringSubmatch(trimmed); len(m) == 3 {
			n, _ := strconv.Atoi(m[1])
			if n >= 0 && n <= 365 {
				unit := strings.ToLower(m[2])
				switch {
				case strings.HasPrefix(unit, "min"):
					return now.Add(-time.Duration(n) * time.Minute).Format(time.RFC3339)
				case strings.HasPrefix(unit, "hour"), strings.HasPrefix(unit, "hr"):
					return now.Add(-time.Duration(n) * time.Hour).Format(time.RFC3339)
				case strings.HasPrefix(unit, "day"):
					return now.AddDate(0, 0, -n).Format("2006-01-02")
				case strings.HasPrefix(unit, "week"):
					return now.AddDate(0, 0, -7*n).Format("2006-01-02")
				case strings.HasPrefix(unit, "month"):
					return now.AddDate(0, -n, 0).Format("2006-01-02")
				}
			}
		}
		if m := searchSnippetRelCJKPattern.FindStringSubmatch(trimmed); len(m) == 3 {
			n, _ := strconv.Atoi(m[1])
			if n >= 0 && n <= 365 {
				switch m[2] {
				case "分钟":
					return now.Add(-time.Duration(n) * time.Minute).Format(time.RFC3339)
				case "小时", "時間":
					return now.Add(-time.Duration(n) * time.Hour).Format(time.RFC3339)
				case "天", "日":
					return now.AddDate(0, 0, -n).Format("2006-01-02")
				case "周", "週間":
					return now.AddDate(0, 0, -7*n).Format("2006-01-02")
				case "个月":
					return now.AddDate(0, -n, 0).Format("2006-01-02")
				}
			}
		}
		if m := searchSnippetRelKoPattern.FindStringSubmatch(trimmed); len(m) == 3 {
			n, _ := strconv.Atoi(m[1])
			if n >= 0 && n <= 365 {
				switch m[2] {
				case "분":
					return now.Add(-time.Duration(n) * time.Minute).Format(time.RFC3339)
				case "시간":
					return now.Add(-time.Duration(n) * time.Hour).Format(time.RFC3339)
				case "일":
					return now.AddDate(0, 0, -n).Format("2006-01-02")
				case "주":
					return now.AddDate(0, 0, -7*n).Format("2006-01-02")
				}
			}
		}
		if m := searchSnippetCJKDatePattern.FindStringSubmatch(trimmed); len(m) == 4 {
			y, _ := strconv.Atoi(m[1])
			mo, _ := strconv.Atoi(m[2])
			d, _ := strconv.Atoi(m[3])
			if dateStr := validCalendarDateString(y, mo, d, now); dateStr != "" {
				return dateStr
			}
		}
		if m := searchURLHyphenDatePattern.FindStringSubmatch(trimmed); len(m) == 4 {
			y, _ := strconv.Atoi(m[1])
			mo, _ := strconv.Atoi(m[2])
			d, _ := strconv.Atoi(m[3])
			if dateStr := validCalendarDateString(y, mo, d, now); dateStr != "" {
				return dateStr
			}
		}
		if m := searchSnippetEngDatePattern.FindStringSubmatch(trimmed); len(m) == 4 {
			mo := monthFromEngPrefix(m[1])
			d, _ := strconv.Atoi(m[2])
			y, _ := strconv.Atoi(m[3])
			if dateStr := validCalendarDateString(y, mo, d, now); dateStr != "" {
				return dateStr
			}
		}
		if m := searchSnippetDMYDatePattern.FindStringSubmatch(trimmed); len(m) == 4 {
			d, _ := strconv.Atoi(m[1])
			mo := monthFromEngPrefix(m[2])
			y, _ := strconv.Atoi(m[3])
			if dateStr := validCalendarDateString(y, mo, d, now); dateStr != "" {
				return dateStr
			}
		}
	}
	return ""
}

func hostMatchesSet(host string, set map[string]struct{}) bool {
	h := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(host)), "www.")
	if h == "" {
		return false
	}
	if _, ok := set[h]; ok {
		return true
	}
	for suffix := range set {
		if strings.HasSuffix(h, "."+suffix) {
			return true
		}
	}
	return false
}

func isNewsLikeSearchQuery(query string, recency searchRecencyHint) bool {
	if recency != recencyNone {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(query))
	for _, kw := range []string{"新闻", "快讯", "发布", "宣布", "突发", "最新", "消息", "报道", "速報", "速报", "속보", "news", "breaking", "release", "announced"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func scoreSearchResultHost(item agentWebSearchResult, parsed *url.URL, newsQuery bool) int {
	score := 0
	host := strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")
	if hostMatchesSet(host, defaultSearchAuthoritativeHosts) || (item.SourceURL != "" && hostMatchesSet(hostNameForURL(item.SourceURL), defaultSearchAuthoritativeHosts)) {
		score += 12
	}
	if host == "mp.weixin.qq.com" {
		score -= 15
	}
	if newsQuery && hostMatchesSet(host, defaultSearchEncyclopediaHosts) {
		score -= 50
	}
	return score
}

// cleanSearchResults 执行确定性去重、域名黑名单过滤及域名分级排序。
func cleanSearchResults(query string, results []agentWebSearchResult) []agentWebSearchResult {
	return cleanSearchResultsWithOptions(query, recencyNone, time.Now().UTC(), results)
}

func cleanSearchResultsWithOptions(query string, recency searchRecencyHint, now time.Time, results []agentWebSearchResult) []agentWebSearchResult {
	if len(results) == 0 {
		return nil
	}
	queryTokens := normalizeEventTokens(query)
	multiToken := len(queryTokens) >= 2
	newsQuery := isNewsLikeSearchQuery(query, recency)

	type scoredItem struct {
		item  agentWebSearchResult
		score int
	}
	seen := make(map[string]struct{}, len(results))
	kept := make([]scoredItem, 0, len(results))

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
		if newsQuery && isNonNewsMarketingOrQuoteItem(item, parsed) {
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

		if strings.TrimSpace(item.PublishedAt) == "" {
			item.PublishedAt = inferPublishedAtFromSearchItem(item.URL, item.Snippet, now)
		}
		score := scoreSearchResultHost(item, parsed, newsQuery)
		if multiToken {
			contentTokens := normalizeEventTokens(item.Title + " " + item.Snippet)
			overlap := countTokenOverlap(queryTokens, contentTokens)
			_, shallow := defaultSearchShallowPaths[strings.ToLower(parsed.Path)]
			if shallow && overlap == 0 {
				continue
			}
			if overlap == 0 {
				score -= 30
			}
		}
		kept = append(kept, scoredItem{item: item, score: score})
	}
	sort.SliceStable(kept, func(i, j int) bool {
		return kept[i].score > kept[j].score
	})
	out := make([]agentWebSearchResult, len(kept))
	for i, entry := range kept {
		out[i] = entry.item
	}
	return out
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

func (e agentP0CapabilityExecutor) builtinWebSearchProvidersForRecency(recency searchRecencyHint) []SearchProvider {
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
	// 小时级突发时效优先路由到支持 when:6h 的 Google News RSS，失败或低质再回退 DuckDuckGo。
	if recency == recencyHour && len(providers) >= 2 && providers[0].Capabilities().Name == "duckduckgo_html" && providers[1].Capabilities().Name == "google_news_rss" {
		providers[0], providers[1] = providers[1], providers[0]
	}
	return providers
}

var defaultNonNewsMarketingHosts = map[string]struct{}{
	"vocus.cc":         {},
	"cmoney.tw":        {},
	"sinotrade.com.tw": {},
	"stockfeel.com.tw": {},
	"statementdog.com": {},
	"rich01.com":       {},
	"mr-market.tw":     {},
}

func isNonNewsMarketingOrQuoteItem(item agentWebSearchResult, parsed *url.URL) bool {
	host := strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")
	lowerPath := strings.ToLower(parsed.Path)
	if host == "finance.yahoo.co.jp" || strings.HasSuffix(host, ".finance.yahoo.co.jp") {
		for _, p := range []string{"/quote", "/fund", "/funds", "/cm/", "/stocks/"} {
			if strings.HasPrefix(lowerPath, p) {
				return true
			}
		}
	}
	for _, marker := range []string{"の株価・株式情報", "基準価額", "ファンド詳細", "投資信託"} {
		if strings.Contains(item.Title, marker) {
			return true
		}
	}
	if hostMatchesSet(host, defaultNonNewsMarketingHosts) {
		return true
	}
	if item.SourceURL != "" && hostMatchesSet(hostNameForURL(item.SourceURL), defaultNonNewsMarketingHosts) {
		return true
	}
	if (host == "moneydj.com" || strings.HasSuffix(host, ".moneydj.com")) &&
		(strings.Contains(lowerPath, "/wiki/") || strings.Contains(lowerPath, "/fund")) {
		return true
	}
	return false
}
