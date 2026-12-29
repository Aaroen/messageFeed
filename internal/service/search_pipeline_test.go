package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseDuckDuckGoResultsRejectsStrayAnchorsWithoutResultClass(t *testing.T) {
	challengeLike := []byte(`<html><body>
		<nav><a href="https://duckduckgo.com/about">About</a><a href="https://help.duckduckgo.com/">Help</a></nav>
		<div><a href="https://example.com/verify">Verify you are human</a></div>
	</body></html>`)
	if got := parseDuckDuckGoResults(challengeLike, 8); len(got) != 0 {
		t.Fatalf("expected 0 results when .result__a is absent, got %#v", got)
	}
}

func TestWebSearchOverParsesCleansAndFallsBackAfterTemporalFilter(t *testing.T) {
	now := time.Date(2026, 12, 29, 6, 0, 0, 0, time.UTC)
	var calledURLs []string
	var mu sync.Mutex

	// DDG returns: 2 blacklisted dict/csdn links, 1 shallow unrelated homepage, 1 stale 2025 link, 0 fresh valid -> MUST fall back to Google News RSS!
	ddgBody := []byte(`<html><body>
		<div class="result"><a class="result__a" href="https://www.bing.com/dict/search?q=openai">OpenAI 词典</a><div class="result__snippet">释义</div></div>
		<div class="result"><a class="result__a" href="https://blog.csdn.net/foo/article/details/1">OpenAI 复读站</a><div class="result__snippet">转载</div></div>
		<div class="result"><a class="result__a" href="https://random-portal.example.com/">欢迎光临首页</a><div class="result__snippet">无关导航</div></div>
		<div class="result"><a class="result__a" href="https://news.example.com/20251229/old.html">OpenAI 发布会回顾 2025-12-29</a><div class="result__snippet">去年的新闻</div></div>
	</body></html>`)

	pubDate := now.UTC().Format(time.RFC1123Z)
	rssBody := []byte(fmt.Sprintf(`<rss version="2.0"><channel>
		<item><title>OpenAI 发布最新研究报告</title><link>https://reuters.example.com/openai-report-1</link><description>OpenAI 今日发布重要模型评测结果。</description><pubDate>%s</pubDate></item>
		<item><title>OpenAI 合作扩展企业部署</title><link>https://bloomberg.example.com/openai-enterprise-2</link><description>OpenAI 宣布新的企业 API 进展。</description><pubDate>%s</pubDate></item>
	</channel></rss>`, pubDate, pubDate))

	exec := agentP0CapabilityExecutor{
		now:                         func() time.Time { return now },
		webSearchBingHTMLEnabled:    false,
		webSearchBingNewsRSSEnabled: true,
		searchCache:                 NewInMemorySearchCache(32),
		webFetcher: func(_ context.Context, rawURL string) ([]byte, string, int, string, error) {
			mu.Lock()
			calledURLs = append(calledURLs, rawURL)
			mu.Unlock()
			if strings.Contains(rawURL, "duckduckgo.com") {
				return ddgBody, rawURL, http.StatusOK, "text/html", nil
			}
			if strings.Contains(rawURL, "news.google.com/rss/search") {
				return rssBody, rawURL, http.StatusOK, "application/rss+xml", nil
			}
			return nil, rawURL, http.StatusNotFound, "text/plain", fmt.Errorf("unexpected url: %s", rawURL)
		},
	}

	content, obs, count, err := exec.runWebSearch(context.Background(), "web.search", "OpenAI 最新研究报告", 5, "查一下今天 OpenAI 最新研究报告")
	if err != nil {
		t.Fatalf("runWebSearch error: %v", err)
	}
	if obs.Status != "succeeded" || count != 2 {
		t.Fatalf("expected 2 valid results from Google News RSS fallback, got obs=%+v count=%d content=%s", obs, count, content)
	}
	if len(calledURLs) != 2 {
		t.Fatalf("expected DDG -> Google News RSS (no Bing HTML), got %v", calledURLs)
	}
	if !strings.Contains(calledURLs[0], "kl=cn-zh") || !strings.Contains(calledURLs[0], "df=d") {
		t.Fatalf("expected dynamic zh locale & day recency on DDG URL, got %s", calledURLs[0])
	}
	if !strings.Contains(calledURLs[1], "hl=zh-CN") || !strings.Contains(calledURLs[1], "when%3A1d") {
		t.Fatalf("expected dynamic zh-CN locale & when:1d on Google News RSS URL, got %s", calledURLs[1])
	}
	if strings.Contains(content, "bing.com/dict") || strings.Contains(content, "blog.csdn.net") {
		t.Fatalf("blacklisted sites leaked into output: %s", content)
	}
}

func TestWebSearchLimitOneDoesNotFalseSoftBlock(t *testing.T) {
	now := time.Date(2026, 12, 29, 6, 0, 0, 0, time.UTC)
	calls := 0
	ddgBody := []byte(`<html><body>
		<div class="result"><a class="result__a" href="https://docs.golang.org/doc/go1.26">Go 1.26 Release Notes</a><div class="result__snippet">Official Go 1.26 release notes.</div></div>
	</body></html>`)

	exec := agentP0CapabilityExecutor{
		now:                         func() time.Time { return now },
		webSearchBingHTMLEnabled:    false,
		webSearchBingNewsRSSEnabled: false,
		searchCache:                 NewInMemorySearchCache(16),
		webFetcher: func(_ context.Context, rawURL string) ([]byte, string, int, string, error) {
			calls++
			return ddgBody, rawURL, http.StatusOK, "text/html", nil
		},
	}

	_, obs, count, err := exec.runWebSearch(context.Background(), "web.search", "Go 1.26 release notes", 1, "Go 1.26 release notes")
	if err != nil {
		t.Fatalf("runWebSearch error: %v", err)
	}
	if obs.Status != "succeeded" || count != 1 || calls != 1 {
		t.Fatalf("expected 1 call & 1 result with limit=1, got status=%s count=%d calls=%d", obs.Status, count, calls)
	}
	if !strings.Contains(obs.Summary, "1") {
		t.Fatalf("unexpected summary: %s", obs.Summary)
	}
}

func TestWebSearchDefaultChainSkipsBingHTMLUnlessEnabled(t *testing.T) {
	now := time.Date(2026, 12, 29, 6, 0, 0, 0, time.UTC)
	var called []string
	empty := []byte(`<html><body></body></html>`)
	emptyRSS := []byte(`<rss version="2.0"><channel></channel></rss>`)

	makeExec := func(bingHTML bool) agentP0CapabilityExecutor {
		return agentP0CapabilityExecutor{
			now:                         func() time.Time { return now },
			webSearchBingHTMLEnabled:    bingHTML,
			webSearchBingNewsRSSEnabled: false,
			searchCache:                 NewInMemorySearchCache(16),
			webFetcher: func(_ context.Context, rawURL string) ([]byte, string, int, string, error) {
				called = append(called, rawURL)
				if strings.Contains(rawURL, "news.google.com") {
					return emptyRSS, rawURL, http.StatusOK, "application/rss+xml", nil
				}
				return empty, rawURL, http.StatusOK, "text/html", nil
			},
		}
	}

	called = nil
	makeExec(false).runWebSearch(context.Background(), "web.search", "rust 1.90", 5, "rust 1.90")
	for _, u := range called {
		if strings.Contains(u, "bing.com/search") {
			t.Fatalf("default chain must not call bing.com/search: %v", called)
		}
	}

	called = nil
	makeExec(true).runWebSearch(context.Background(), "web.search", "rust 1.90", 5, "rust 1.90")
	foundBing := false
	for _, u := range called {
		if strings.Contains(u, "bing.com/search") {
			foundBing = true
		}
	}
	if !foundBing {
		t.Fatalf("expected bing.com/search when explicitly enabled, got %v", called)
	}
}

func TestInMemorySearchCacheLRUIsolationSingleflightAndStaleFallback(t *testing.T) {
	now := time.Date(2026, 12, 29, 6, 0, 0, 0, time.UTC)
	cache := NewInMemorySearchCache(2)

	pubKey := buildPublicSearchCacheKey("duckduckgo_html", "OpenAI GPT", "en", "")
	u1Key := buildUserSearchCacheKey(1, "keenable", "OpenAI GPT", "realtime", "")
	u2Key := buildUserSearchCacheKey(2, "keenable", "OpenAI GPT", "realtime", "")
	if pubKey == u1Key || u1Key == u2Key {
		t.Fatalf("cache keys must isolate public vs per-user scopes")
	}

	cache.Set(pubKey, SearchCacheEntry{Results: []agentWebSearchResult{{Title: "A", URL: "https://a.example"}}, CachedAt: now, FreshUntil: now.Add(time.Minute), StaleUntil: now.Add(5 * time.Minute)})
	cache.Set(u1Key, SearchCacheEntry{Results: []agentWebSearchResult{{Title: "B", URL: "https://b.example"}}, CachedAt: now, FreshUntil: now.Add(time.Minute), StaleUntil: now.Add(5 * time.Minute)})
	// Touch pubKey so u1Key becomes LRU and gets evicted when u2Key is inserted.
	if _, fresh, _ := cache.Get(pubKey, now); !fresh {
		t.Fatalf("expected pubKey fresh hit")
	}
	cache.Set(u2Key, SearchCacheEntry{Results: []agentWebSearchResult{{Title: "C", URL: "https://c.example"}}, CachedAt: now, FreshUntil: now.Add(time.Minute), StaleUntil: now.Add(5 * time.Minute)})
	if _, fresh, stale := cache.Get(u1Key, now); fresh || stale {
		t.Fatalf("expected u1Key to be evicted by LRU cap")
	}

	// Singleflight detaches from first caller cancellation.
	var flights atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	ctx1, cancel1 := context.WithCancel(context.Background())
	errCh := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := cache.DoSingleflight(ctx1, "sf:test", func(flightCtx context.Context) (SearchCacheEntry, error) {
			flights.Add(1)
			close(started)
			select {
			case <-release:
				return SearchCacheEntry{Results: []agentWebSearchResult{{Title: "OK", URL: "https://ok.example"}}}, nil
			case <-flightCtx.Done():
				return SearchCacheEntry{}, flightCtx.Err()
			}
		})
		errCh <- err
	}()
	<-started
	go func() {
		defer wg.Done()
		entry, err := cache.DoSingleflight(context.Background(), "sf:test", func(_ context.Context) (SearchCacheEntry, error) {
			flights.Add(1)
			return SearchCacheEntry{}, nil
		})
		if err == nil && len(entry.Results) != 1 {
			err = fmt.Errorf("expected shared result")
		}
		errCh <- err
	}()
	cancel1()
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()
	if flights.Load() != 1 {
		t.Fatalf("expected 1 underlying flight, got %d", flights.Load())
	}

	// Verify formatWebSearchResultWithCacheMeta outputs cached_at and stale notice.
	formatted := formatWebSearchResultWithCacheMeta("openai", "duckduckgo_html", 200, "text/html", now, []agentWebSearchResult{{Title: "Cached", URL: "https://cached.example"}}, emptyTemporalCounts(), true, true, now.Add(-10*time.Minute))
	if !strings.Contains(formatted, "缓存时间：") || !strings.Contains(formatted, "陈旧兜底提示") {
		t.Fatalf("expected cache meta in formatted output, got:\n%s", formatted)
	}
}

func TestSearchOrchestratorParallelModeMergesAndDeduplicates(t *testing.T) {
	now := time.Date(2026, 12, 29, 6, 0, 0, 0, time.UTC)
	p1 := builtinSearchProviderAdapter{
		caps: SearchProviderCapabilities{Name: "p1", IsPublic: true},
		fn: func(_ context.Context, _ SearchProviderRequest) (SearchProviderResponse, error) {
			return SearchProviderResponse{
				Engine:    "p1",
				SourceURL: "https://p1.example",
				Results: []agentWebSearchResult{
					{Title: "DeepSeek V4 发布", URL: "https://news.example.com/deepseek?utm_source=x", Snippet: "DeepSeek 发布新版本"},
					{Title: "DeepSeek Benchmark", URL: "https://bench.example.com/ds", Snippet: "DeepSeek 评测"},
				},
			}, nil
		},
	}
	p2 := builtinSearchProviderAdapter{
		caps: SearchProviderCapabilities{Name: "p2", IsPublic: true},
		fn: func(_ context.Context, _ SearchProviderRequest) (SearchProviderResponse, error) {
			return SearchProviderResponse{
				Engine:    "p2",
				SourceURL: "https://p2.example",
				Results: []agentWebSearchResult{
					{Title: "DeepSeek V4 发布（重复）", URL: "https://news.example.com/deepseek", Snippet: "重复条目应被去重"},
					{Title: "DeepSeek API 价格", URL: "https://api.example.com/pricing", Snippet: "DeepSeek 定价"},
				},
			}, nil
		},
	}

	orch := NewSearchOrchestrator(WithSearchOrchestratorMode(SearchProviderModeParallel))
	res := orch.Execute(context.Background(), SearchProviderRequest{
		Query: "DeepSeek V4",
		Limit: 8,
		Now:   now,
	}, []SearchProvider{p1, p2})
	if res.Engine != "parallel" || len(res.Results) != 3 {
		t.Fatalf("expected 3 deduplicated parallel results, got engine=%s len=%d results=%#v", res.Engine, len(res.Results), res.Results)
	}
}

func TestMultiScriptLocaleAndHourRecencyNeverUsesDDGdfH(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		query    string
		wantLang string
		wantKL   string
		wantGN   string
	}{
		{"今日のAIニュース速報", "ja", "kl=jp-jp", "hl=ja&"},
		{"오늘 AI 속보", "ko", "kl=kr-kr", "hl=ko&"},
		{"台灣半導體開發動態", "zh-TW", "kl=tw-tzh", "hl=zh-TW&"},
		{"摩尔线程最新消息", "zh-CN", "kl=cn-zh", "hl=zh-CN&"},
		{"OpenAI breaking news past hour", "en", "kl=us-en", "hl=en-US&"},
	} {
		gotLang := detectSearchLanguage(tc.query)
		if gotLang != tc.wantLang {
			t.Fatalf("detectSearchLanguage(%q) = %q, want %q", tc.query, gotLang, tc.wantLang)
		}
		rec := detectSearchRecency(tc.query, tc.query, now)
		ddgURL := buildDuckDuckGoSearchURL(tc.query, gotLang, rec)
		if !strings.Contains(ddgURL, tc.wantKL) {
			t.Fatalf("ddgURL %q missing %q", ddgURL, tc.wantKL)
		}
		if strings.Contains(ddgURL, "df=h") {
			t.Fatalf("ddgURL must never emit df=h: %q", ddgURL)
		}
		if rec == recencyHour && !strings.Contains(ddgURL, "df=d") {
			t.Fatalf("expected recencyHour to map DDG df=d: %q", ddgURL)
		}
		gnURL := buildGoogleNewsRSSURL(tc.query, gotLang, rec)
		unescaped := strings.ReplaceAll(gnURL, "%3A", ":")
		if !strings.Contains(unescaped, tc.wantGN) {
			t.Fatalf("gnURL %q missing %q", unescaped, tc.wantGN)
		}
		if rec == recencyHour && !strings.Contains(gnURL, "when%3A6h") {
			t.Fatalf("expected recencyHour Google News when:6h: %q", gnURL)
		}
	}

	exec := agentP0CapabilityExecutor{webSearchBingNewsRSSEnabled: true}
	providers := exec.builtinWebSearchProvidersForRecency(recencyHour)
	if len(providers) < 2 || providers[0].Capabilities().Name != "google_news_rss" {
		t.Fatalf("expected google_news_rss first for recencyHour, got %+v", providers)
	}
}

func TestInferPublishedAtFromSearchItemAndDomainTiering(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	if got := inferPublishedAtFromSearchItem("https://example.com/2026/12/29/post", "", now); got != "2026-12-29" {
		t.Fatalf("slash date = %q", got)
	}
	if got := inferPublishedAtFromSearchItem("https://example.com/news/20261228-report.html", "", now); got != "2026-12-28" {
		t.Fatalf("compact date = %q", got)
	}
	if got := inferPublishedAtFromSearchItem("https://example.com/id/20261299/item", "", now); got != "" {
		t.Fatalf("invalid calendar id must return empty, got %q", got)
	}
	if got := inferPublishedAtFromSearchItem("https://example.com/p", "2 hours ago · summary", now); got != "2026-12-29T08:00:00Z" {
		t.Fatalf("relative eng = %q", got)
	}
	if got := inferPublishedAtFromSearchItem("https://example.com/p", "1天前 发布", now); got != "2026-12-28" {
		t.Fatalf("relative zh = %q", got)
	}
	if got := inferPublishedAtFromSearchItem("https://example.com/p", "Dec 27, 2026 - article", now); got != "2026-12-27" {
		t.Fatalf("eng date = %q", got)
	}

	raw := []agentWebSearchResult{
		{Title: "DeepSeek 新闻", URL: "https://aizhijian.com/deepseek-1", Snippet: "spam"},
		{Title: "DeepSeek 新闻", URL: "https://www.sflood.cn/deepseek-2", Snippet: "spam"},
		{Title: "DeepSeek 新闻", URL: "https://ninezenith.com/deepseek-3", Snippet: "spam"},
		{Title: "DeepSeek 新闻", URL: "https://ttkit.cn/deepseek-4", Snippet: "spam"},
		{Title: "DeepSeek 百科", URL: "https://baike.baidu.com/item/DeepSeek", Snippet: "DeepSeek 新闻"},
		{Title: "DeepSeek 微信转载", URL: "https://mp.weixin.qq.com/s/abc", Snippet: "DeepSeek 新闻"},
		{Title: "DeepSeek 普通报道", URL: "https://blog.example.org/2026/12/29/ds", Snippet: "DeepSeek 新闻"},
		{Title: "DeepSeek 财联社报道", URL: "https://www.cls.cn/detail/123", Snippet: "DeepSeek 新闻"},
	}
	cleanedNews := cleanSearchResultsWithOptions("DeepSeek 最新新闻", recencyDay, now, raw)
	if len(cleanedNews) != 4 {
		t.Fatalf("expected 4 spam sites dropped and 4 kept, got %d: %#v", len(cleanedNews), cleanedNews)
	}
	if !strings.Contains(cleanedNews[0].URL, "cls.cn") || !strings.Contains(cleanedNews[1].URL, "blog.example.org") || !strings.Contains(cleanedNews[2].URL, "mp.weixin.qq.com") || !strings.Contains(cleanedNews[3].URL, "baike.baidu.com") {
		t.Fatalf("unexpected news ranking order: %#v", cleanedNews)
	}

	cleanedEvergreen := cleanSearchResultsWithOptions("DeepSeek", recencyNone, now, []agentWebSearchResult{
		{Title: "DeepSeek", URL: "https://baike.baidu.com/item/DeepSeek", Snippet: "模型介绍"},
		{Title: "DeepSeek Blog", URL: "https://blog.example.org/ds", Snippet: "介绍"},
	})
	if len(cleanedEvergreen) != 2 || !strings.Contains(cleanedEvergreen[0].URL, "baike.baidu.com") {
		t.Fatalf("expected baike preserved on evergreen query, got %#v", cleanedEvergreen)
	}
}

func TestGoogleNewsTwoLevelLazyResolution(t *testing.T) {
	// Level 1: batchexecute decode + cache hit
	origHook := googleNewsBatchPayloadHook
	defer func() { googleNewsBatchPayloadHook = origHook }()
	googleNewsBatchPayloadHook = func(_ context.Context, _ *http.Request) (*http.Response, error) {
		payload := ")]}'\n\n" + `[["wrb.fr","Fbv4je","[\"garturlres\",\"https://www.cls.cn/detail/999999\",1]",null,null,null,"generic"]]`
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       ioNopCloserString(payload),
			Header:     make(http.Header),
		}, nil
	}
	gnURL1 := "https://news.google.com/rss/articles/CBMiTestTokenOne"
	fetchCalls := 0
	resolved, mode, err := resolveGoogleNewsArticleURL(context.Background(), gnURL1, func(_ context.Context, _ string) ([]byte, string, int, string, error) {
		fetchCalls++
		return []byte(`<div data-n-a-sg="SIG1" data-n-a-ts="1798520000"></div>`), gnURL1, 200, "text/html", nil
	}, nil)
	if err != nil || mode != "batchexecute" || resolved != "https://www.cls.cn/detail/999999" {
		t.Fatalf("level 1 failed: resolved=%q mode=%q err=%v", resolved, mode, err)
	}
	resolvedCached, modeCached, err := resolveGoogleNewsArticleURL(context.Background(), gnURL1, nil, nil)
	if err != nil || modeCached != "cache" || resolvedCached != resolved || fetchCalls != 1 {
		t.Fatalf("cache hit failed: resolved=%q mode=%q fetchCalls=%d err=%v", resolvedCached, modeCached, fetchCalls, err)
	}

	// Level 2: 503 triggers site:<sourceHost> <cleanTitle> lookup
	gnURL2 := "https://news.google.com/rss/articles/CBMiTestTokenTwo"
	rss := []byte(`<rss><channel><item><title>摩尔线程发布 S6000 - 财联社</title><link>` + gnURL2 + `</link><source url="https://www.cls.cn">财联社</source></item></channel></rss>`)
	parsed := parseRSSSearchResults(rss, 5)
	if len(parsed) != 1 || parsed[0].SourceURL != "https://www.cls.cn" {
		t.Fatalf("expected SourceURL preserved, got %#v", parsed)
	}
	var capturedQuery string
	resolved2, mode2, err := resolveGoogleNewsArticleURL(context.Background(), gnURL2, func(_ context.Context, _ string) ([]byte, string, int, string, error) {
		return []byte("automated queries"), gnURL2, 503, "text/html", fmt.Errorf("unexpected HTTP status 503")
	}, func(_ context.Context, query string) ([]agentWebSearchResult, error) {
		capturedQuery = query
		return []agentWebSearchResult{
			{Title: "无关站", URL: "https://other.example/x"},
			{Title: "摩尔线程发布 S6000", URL: "https://www.cls.cn/detail/888888"},
		}, nil
	})
	if err != nil || mode2 != "source_site_search" || resolved2 != "https://www.cls.cn/detail/888888" {
		t.Fatalf("level 2 failed: resolved=%q mode=%q err=%v", resolved2, mode2, err)
	}
	if !strings.Contains(capturedQuery, "site:cls.cn") || !strings.Contains(capturedQuery, "摩尔线程发布 S6000") {
		t.Fatalf("unexpected fallback search query: %q", capturedQuery)
	}
}

func ioNopCloserString(s string) io.ReadCloser {
	return io.NopCloser(strings.NewReader(s))
}

func TestPureKanjiJapaneseLocaleAndNonNewsFiltering(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	if got := detectSearchLanguage("半導体 輸出管理 本日 速報"); got != "ja" {
		t.Fatalf("expected pure-kanji Japanese query -> ja, got %q", got)
	}
	if ddg := buildDuckDuckGoSearchURL("半導体 輸出管理 本日 速報", "ja", recencyHour); !strings.Contains(ddg, "kl=jp-jp") {
		t.Fatalf("expected kl=jp-jp, got %q", ddg)
	}
	if got := detectSearchLanguage("台積電 法說會"); got != "zh-TW" {
		t.Fatalf("expected Traditional Chinese query -> zh-TW, got %q", got)
	}

	cleaned := cleanSearchResultsWithOptions("半導体 輸出管理 速報", recencyHour, now, []agentWebSearchResult{
		{Title: "半導体ファンド 基準価額", URL: "https://finance.yahoo.co.jp/fund/detail/12345"},
		{Title: "東京エレクトロン の株価・株式情報", URL: "https://finance.yahoo.co.jp/quote/8035.T"},
		{Title: "台積電存股攻略", URL: "https://vocus.cc/article/abc"},
		{Title: "永豐金證券教學", URL: "https://news.google.com/rss/articles/CBMi1", SourceURL: "https://www.sinotrade.com.tw"},
		{Title: "半導体輸出管理の新規則", URL: "https://finance.yahoo.co.jp/news/detail/999"},
	})
	if len(cleaned) != 1 || !strings.Contains(cleaned[0].URL, "/news/detail/999") {
		t.Fatalf("expected only real news item retained, got %#v", cleaned)
	}

	// Google News < 3 valid news items triggers fallback to DuckDuckGo
	gn := builtinSearchProviderAdapter{
		caps: SearchProviderCapabilities{Name: "google_news_rss", IsPublic: true},
		fn: func(_ context.Context, _ SearchProviderRequest) (SearchProviderResponse, error) {
			return SearchProviderResponse{
				Engine:     "google_news_rss",
				StatusCode: 200,
				Results: []agentWebSearchResult{
					{Title: "Real news 1", URL: "https://nhk.or.jp/news/1"},
					{Title: "Real news 2", URL: "https://nikkei.com/news/2"},
					{Title: "Quote page", URL: "https://finance.yahoo.co.jp/quote/8035.T"},
				},
			}, nil
		},
	}
	ddg := builtinSearchProviderAdapter{
		caps: SearchProviderCapabilities{Name: "duckduckgo_html", IsPublic: true},
		fn: func(_ context.Context, _ SearchProviderRequest) (SearchProviderResponse, error) {
			return SearchProviderResponse{
				Engine:     "duckduckgo_html",
				StatusCode: 200,
				Results: []agentWebSearchResult{
					{Title: "DDG 1", URL: "https://reuters.com/1"},
					{Title: "DDG 2", URL: "https://apnews.com/2"},
					{Title: "DDG 3", URL: "https://nikkei.com/3"},
				},
			}, nil
		},
	}
	orch := NewSearchOrchestrator()
	res := orch.Execute(context.Background(), SearchProviderRequest{Query: "半導体 速報", Recency: recencyHour, Limit: 5, Now: now}, []SearchProvider{gn, ddg})
	if res.Engine != "duckduckgo_html" || len(res.Results) != 3 {
		t.Fatalf("expected Google News (<3 valid) to fall back to duckduckgo_html, got engine=%s len=%d", res.Engine, len(res.Results))
	}
}
