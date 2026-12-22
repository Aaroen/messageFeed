package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/keenable"
)

type fakeAgentKeenableToolService struct {
	mu          sync.Mutex
	searchCalls []fakeKeenableSearchCall
	fetchCalls  []fakeKeenableFetchCall
	settingsFn  func(ctx context.Context, userID int64) (KeenableSettingsStatus, error)
	searchFn    func(ctx context.Context, userID int64, source domain.KeenableCallSource, request keenable.SearchRequest) (keenable.SearchResponse, error)
	fetchFn     func(ctx context.Context, userID int64, source domain.KeenableCallSource, request keenable.FetchRequest) (keenable.FetchResponse, error)
}

func (f *fakeAgentKeenableToolService) GetSettings(ctx context.Context, userID int64) (KeenableSettingsStatus, error) {
	f.mu.Lock()
	fn := f.settingsFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, userID)
	}
	return KeenableSettingsStatus{}, nil
}

type fakeKeenableSearchCall struct {
	UserID  int64
	Source  domain.KeenableCallSource
	Request keenable.SearchRequest
}

type fakeKeenableFetchCall struct {
	UserID  int64
	Source  domain.KeenableCallSource
	Request keenable.FetchRequest
}

func (f *fakeAgentKeenableToolService) SearchForUser(ctx context.Context, userID int64, source domain.KeenableCallSource, request keenable.SearchRequest) (keenable.SearchResponse, error) {
	f.mu.Lock()
	f.searchCalls = append(f.searchCalls, fakeKeenableSearchCall{UserID: userID, Source: source, Request: request})
	fn := f.searchFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, userID, source, request)
	}
	return keenable.SearchResponse{}, nil
}

func (f *fakeAgentKeenableToolService) FetchForUser(ctx context.Context, userID int64, source domain.KeenableCallSource, request keenable.FetchRequest) (keenable.FetchResponse, error) {
	f.mu.Lock()
	f.fetchCalls = append(f.fetchCalls, fakeKeenableFetchCall{UserID: userID, Source: source, Request: request})
	fn := f.fetchFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, userID, source, request)
	}
	return keenable.FetchResponse{}, nil
}

func (f *fakeAgentKeenableToolService) searchSnapshot() []fakeKeenableSearchCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeKeenableSearchCall(nil), f.searchCalls...)
}

func (f *fakeAgentKeenableToolService) fetchSnapshot() []fakeKeenableFetchCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeKeenableFetchCall(nil), f.fetchCalls...)
}

func TestKeenableSearchToolReturnsOriginalURLsAndIsolatesUsers(t *testing.T) {
	fakeService := &fakeAgentKeenableToolService{
		searchFn: func(_ context.Context, userID int64, _ domain.KeenableCallSource, _ keenable.SearchRequest) (keenable.SearchResponse, error) {
			url := "https://93.184.216.34/user-1"
			if userID == 2 {
				url = "https://93.184.216.34/user-2"
			}
			return keenable.SearchResponse{
				Results: []keenable.SearchResult{{
					Title:       "Result for user",
					URL:         url,
					Snippet:     "snippet text",
					PublishedAt: "2026-12-22T10:00:00Z",
					AcquiredAt:  "2026-12-22T10:01:00Z",
				}},
				Usage: keenable.Usage{CreditsRemaining: floatPtr(12.5)},
			}, nil
		},
	}
	conversation := NewAgentConversationService(nil, WithAgentConversationKeenableService(fakeService))
	arguments := json.RawMessage(`{"query":"golang news","mode":"realtime","max_results":3,"published_after":"24h","snippet_max_length":500}`)
	result, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolKeenableSearch, Arguments: arguments,
	})
	if err != nil {
		t.Fatalf("ExecuteInternalTool error: %v", err)
	}
	if !result.OK || result.Tool != PiToolKeenableSearch || result.Capability != "keenable.search" {
		t.Fatalf("unexpected result: %#v", result)
	}
	if !strings.Contains(result.Content, "https://93.184.216.34/user-1") {
		t.Fatalf("content missing original url: %s", result.Content)
	}
	results, ok := result.StructuredContent["results"].([]map[string]any)
	if !ok || len(results) != 1 || results[0]["url"] != "https://93.184.216.34/user-1" {
		t.Fatalf("structured results missing original url: %#v", result.StructuredContent)
	}
	if results[0]["title"] != "Result for user" || results[0]["published_at"] != "2026-12-22T10:00:00Z" || results[0]["snippet"] != "snippet text" {
		t.Fatalf("unexpected structured result: %#v", results[0])
	}
	if result.StructuredContent["credits_remaining"] != 12.5 {
		t.Fatalf("unexpected credits_remaining: %#v", result.StructuredContent["credits_remaining"])
	}
	calls := fakeService.searchSnapshot()
	if len(calls) != 1 || calls[0].UserID != 1 || calls[0].Source != domain.KeenableCallSourceAgent {
		t.Fatalf("unexpected search call: %#v", calls)
	}
	if calls[0].Request.Query != "golang news" || calls[0].Request.Mode != "realtime" || calls[0].Request.MaxResults != 3 ||
		calls[0].Request.PublishedAfter != "24h" || calls[0].Request.SnippetMaxLength != 500 {
		t.Fatalf("unexpected search request: %#v", calls[0].Request)
	}

	otherResult, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 2, Tool: PiToolKeenableSearch, Arguments: json.RawMessage(`{"query":"other"}`),
	})
	if err != nil {
		t.Fatalf("other user ExecuteInternalTool error: %v", err)
	}
	if !otherResult.OK || !strings.Contains(otherResult.Content, "https://93.184.216.34/user-2") || strings.Contains(otherResult.Content, "https://93.184.216.34/user-1") {
		t.Fatalf("user isolation failed: %s", otherResult.Content)
	}
	calls = fakeService.searchSnapshot()
	if len(calls) != 2 || calls[1].UserID != 2 {
		t.Fatalf("unexpected user isolation calls: %#v", calls)
	}
}

func TestKeenableFetchToolReturnsOriginalURLsAndStructuredFields(t *testing.T) {
	fakeService := &fakeAgentKeenableToolService{
		fetchFn: func(_ context.Context, _ int64, _ domain.KeenableCallSource, _ keenable.FetchRequest) (keenable.FetchResponse, error) {
			return keenable.FetchResponse{
				Results: []keenable.FetchResult{{
					URL:        "https://93.184.216.34/article?p=1",
					Title:      "Article",
					Content:    "# Title\n\nClean markdown body",
					Status:     "ok",
					Truncated:  true,
					TotalChars: 9000,
					Usage:      keenable.Usage{CreditsRemaining: floatPtr(7.5)},
				}},
			}, nil
		},
	}
	conversation := NewAgentConversationService(nil, WithAgentConversationKeenableService(fakeService))
	result, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    9,
		Tool:      PiToolKeenableFetch,
		Arguments: json.RawMessage(`{"urls":["https://93.184.216.34/article?p=1"],"max_chars":8000,"prompt":"summarize"}`),
	})
	if err != nil {
		t.Fatalf("ExecuteInternalTool error: %v", err)
	}
	if !result.OK || result.Tool != PiToolKeenableFetch || result.Capability != "keenable.fetch" {
		t.Fatalf("unexpected result: %#v", result)
	}
	if !strings.Contains(result.Content, "https://93.184.216.34/article?p=1") || !strings.Contains(result.Content, "Clean markdown body") {
		t.Fatalf("content missing url or body: %s", result.Content)
	}
	results, ok := result.StructuredContent["results"].([]map[string]any)
	if !ok || len(results) != 1 {
		t.Fatalf("unexpected structured results: %#v", result.StructuredContent)
	}
	row := results[0]
	if row["url"] != "https://93.184.216.34/article?p=1" || row["title"] != "Article" || row["content"] != "# Title\n\nClean markdown body" ||
		row["truncated"] != true || row["credits_remaining"] != 7.5 {
		t.Fatalf("unexpected fetch structured result: %#v", row)
	}
	if result.StructuredContent["credits_remaining"] != 7.5 {
		t.Fatalf("unexpected top-level credits_remaining: %#v", result.StructuredContent["credits_remaining"])
	}
	calls := fakeService.fetchSnapshot()
	if len(calls) != 1 || calls[0].UserID != 9 || calls[0].Source != domain.KeenableCallSourceAgent {
		t.Fatalf("unexpected fetch call: %#v", calls)
	}
	if len(calls[0].Request.URLs) != 1 || calls[0].Request.URLs[0] != "https://93.184.216.34/article?p=1" ||
		calls[0].Request.Content == nil || calls[0].Request.Content.MaxChars != 8000 || calls[0].Request.Prompt != "summarize" {
		t.Fatalf("unexpected fetch request: %#v", calls[0].Request)
	}
}

func TestKeenableToolsUnconfiguredAndDisabledPaths(t *testing.T) {
	conversation := NewAgentConversationService(nil)
	result, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolKeenableSearch, Arguments: json.RawMessage(`{"query":"hello"}`),
	})
	if err != nil {
		t.Fatalf("unconfigured ExecuteInternalTool error: %v", err)
	}
	if result.OK || result.Error == "" {
		t.Fatalf("expected unconfigured failure, got %#v", result)
	}
	for _, want := range []string{"设置", "web_search", "web_extract"} {
		if !strings.Contains(result.Content, want) {
			t.Fatalf("unconfigured message missing %q: %s", want, result.Content)
		}
	}

	disabledService := &fakeAgentKeenableToolService{
		searchFn: func(context.Context, int64, domain.KeenableCallSource, keenable.SearchRequest) (keenable.SearchResponse, error) {
			return keenable.SearchResponse{}, domain.NewAppError(domain.ErrorKindForbidden, "keenable_disabled", "Keenable 尚未启用", "keenable.execute", false, nil)
		},
		fetchFn: func(context.Context, int64, domain.KeenableCallSource, keenable.FetchRequest) (keenable.FetchResponse, error) {
			return keenable.FetchResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "keenable_secret_required", "服务端未配置加密密钥", "keenable.execute", false, nil)
		},
	}
	conversation = NewAgentConversationService(nil, WithAgentConversationKeenableService(disabledService))
	result, err = conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolKeenableSearch, Arguments: json.RawMessage(`{"query":"hello"}`),
	})
	if err != nil || result.OK || !strings.Contains(result.Content, "设置") || !strings.Contains(result.Content, "web_search") {
		t.Fatalf("disabled result = %#v err=%v", result, err)
	}
	fetchResult, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolKeenableFetch, Arguments: json.RawMessage(`{"urls":["https://93.184.216.34/a"]}`),
	})
	if err != nil || fetchResult.OK || !strings.Contains(fetchResult.Content, "加密密钥") {
		t.Fatalf("secret-required result = %#v err=%v", fetchResult, err)
	}
}

func TestKeenableToolsFriendlyErrorsForCreditsQuotaAndBackoff(t *testing.T) {
	const secretKey = "sk-secret-tool-key"
	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "402 insufficient credits",
			err: &keenable.APIError{
				Kind:       keenable.ErrorKindInsufficientCredits,
				StatusCode: http.StatusPaymentRequired,
				Message:    "insufficient credits for " + secretKey,
			},
			want: "余额",
		},
		{
			name: "daily limit",
			err:  domain.NewAppError(domain.ErrorKindRateLimited, "keenable_daily_limit_exceeded", "Keenable 当日调用额度已用完", "keenable.execute", false, nil),
			want: "每日",
		},
		{
			name: "backoff",
			err:  domain.NewAppError(domain.ErrorKindRateLimited, "keenable_backoff_active", "Keenable 调用处于退避期", "keenable.execute", true, nil),
			want: "退避",
		},
		{
			name: "unauthorized",
			err: &keenable.APIError{
				Kind:       keenable.ErrorKindUnauthorized,
				StatusCode: http.StatusUnauthorized,
				Message:    "bad key " + secretKey,
			},
			want: "鉴权",
		},
		{
			name: "rate limited",
			err: &keenable.APIError{
				Kind:       keenable.ErrorKindRateLimited,
				StatusCode: http.StatusTooManyRequests,
				Message:    "too many requests",
			},
			want: "频繁",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fakeService := &fakeAgentKeenableToolService{
				searchFn: func(context.Context, int64, domain.KeenableCallSource, keenable.SearchRequest) (keenable.SearchResponse, error) {
					return keenable.SearchResponse{}, tc.err
				},
			}
			conversation := NewAgentConversationService(nil, WithAgentConversationKeenableService(fakeService))
			result, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
				UserID: 1, Tool: PiToolKeenableSearch, Arguments: json.RawMessage(`{"query":"hello"}`),
			})
			if err != nil {
				t.Fatalf("ExecuteInternalTool error: %v", err)
			}
			if result.OK || result.Error == "" {
				t.Fatalf("expected friendly failure, got %#v", result)
			}
			if !strings.Contains(result.Content, tc.want) || !strings.Contains(result.Content, "设置") && !strings.Contains(result.Content, "web_search") {
				t.Fatalf("content = %q, want %q and setup/fallback hint", result.Content, tc.want)
			}
			if !strings.Contains(result.Content, "web_search") || !strings.Contains(result.Content, "web_extract") {
				t.Fatalf("content missing fallback tools: %s", result.Content)
			}
			if strings.Contains(result.Content, secretKey) || strings.Contains(result.Error, secretKey) {
				t.Fatalf("API key leaked in tool result: %#v", result)
			}
		})
	}
}

func TestKeenableToolsSSRFAnd402RealService(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	const apiKey = "sk-real-tool-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":"insufficient_credits","message":"key ` + apiKey + ` has no credits"}`))
	}))
	defer server.Close()
	store := newFakeKeenableStore()
	store.settings[1] = keenableSealedSettings(t, 1, apiKey)
	keenableService := NewKeenableService(store, testKeenableConfig("test-keenable-secret"),
		WithKeenableBaseURL(server.URL),
		WithKeenableHTTPClient(server.Client()),
		WithKeenableNow(func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }),
	)
	conversation := NewAgentConversationService(nil, WithAgentConversationKeenableService(keenableService))

	ssrfResult, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolKeenableFetch, Arguments: json.RawMessage(`{"urls":["http://127.0.0.1/secret"]}`),
	})
	if err != nil {
		t.Fatalf("SSRF ExecuteInternalTool error: %v", err)
	}
	if ssrfResult.OK || !strings.Contains(ssrfResult.Content, "URL") || !strings.Contains(ssrfResult.Content, "web_search") {
		t.Fatalf("expected SSRF rejection, got %#v", ssrfResult)
	}
	mu.Lock()
	if calls != 0 {
		mu.Unlock()
		t.Fatalf("SSRF URL must not reach Keenable server, calls=%d", calls)
	}
	mu.Unlock()

	creditsResult, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1, Tool: PiToolKeenableSearch, Arguments: json.RawMessage(`{"query":"hello"}`),
	})
	if err != nil {
		t.Fatalf("402 ExecuteInternalTool error: %v", err)
	}
	if creditsResult.OK || !strings.Contains(creditsResult.Content, "余额") {
		t.Fatalf("expected insufficient credits message, got %#v", creditsResult)
	}
	if strings.Contains(creditsResult.Content, apiKey) || strings.Contains(creditsResult.Error, apiKey) {
		t.Fatalf("API key leaked in tool result: %#v", creditsResult)
	}
	mu.Lock()
	if calls != 1 {
		mu.Unlock()
		t.Fatalf("expected one upstream call for 402, got %d", calls)
	}
	mu.Unlock()
}

func TestKeenableToolsValidateArgumentsAndRegistration(t *testing.T) {
	fakeService := &fakeAgentKeenableToolService{}
	conversation := NewAgentConversationService(nil, WithAgentConversationKeenableService(fakeService))
	invalidCases := []struct {
		tool string
		args string
	}{
		{tool: PiToolKeenableSearch, args: `{}`},
		{tool: PiToolKeenableSearch, args: `{"query":"q","max_results":51}`},
		{tool: PiToolKeenableSearch, args: `{"query":"q","snippet_max_length":100}`},
		{tool: PiToolKeenableFetch, args: `{}`},
		{tool: PiToolKeenableFetch, args: `{"urls":[]}`},
	}
	for _, tc := range invalidCases {
		result, err := conversation.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID: 1, Tool: tc.tool, Arguments: json.RawMessage(tc.args),
		})
		if err != nil {
			t.Fatalf("invalid args %s %s error: %v", tc.tool, tc.args, err)
		}
		if result.OK {
			t.Fatalf("invalid args %s %s should fail: %#v", tc.tool, tc.args, result)
		}
	}
	if len(fakeService.searchSnapshot()) != 0 || len(fakeService.fetchSnapshot()) != 0 {
		t.Fatalf("invalid args must not call service")
	}
	for tool, capability := range map[string]string{
		PiToolKeenableSearch: "keenable.search",
		PiToolKeenableFetch:  "keenable.fetch",
	} {
		mapping, ok := resolvePhase1PiToolCapability(tool)
		if !ok || mapping.CapabilityKey != capability {
			t.Fatalf("mapping for %s = %#v ok=%v", tool, mapping, ok)
		}
		if timeout := resolveInternalToolTimeout(tool); timeout != 45*time.Second {
			t.Fatalf("timeout for %s = %s, want 45s", tool, timeout)
		}
	}
	unconfigured := piInteractiveToolsForWebSearchMode("", false, false)
	if containsString(unconfigured, PiToolKeenableSearch) || containsString(unconfigured, PiToolKeenableFetch) {
		t.Fatalf("unconfigured interactive tools must not include keenable tools: %#v", unconfigured)
	}
	if !containsString(unconfigured, PiToolWebSearch) || !containsString(unconfigured, PiToolWebExtract) {
		t.Fatalf("unconfigured interactive tools must keep web fallback tools: %#v", unconfigured)
	}
	registeredStatus := userSearchBackendStatus{KeenableRegistered: true, WebSearchMode: "auto"}
	interactive := piInteractiveToolsForSearchStatus("", false, false, registeredStatus)
	if !containsString(interactive, PiToolKeenableSearch) || !containsString(interactive, PiToolKeenableFetch) {
		t.Fatalf("configured interactive tools missing keenable tools: %#v", interactive)
	}
	if stringIndex(interactive, PiToolKeenableSearch) > stringIndex(interactive, PiToolWebSearch) ||
		stringIndex(interactive, PiToolKeenableFetch) > stringIndex(interactive, PiToolWebExtract) {
		t.Fatalf("configured keenable tools must precede web tools: %#v", interactive)
	}
	off := piInteractiveToolsForSearchStatus("off", false, false, registeredStatus)
	for _, tool := range []string{PiToolKeenableSearch, PiToolKeenableFetch, PiToolWebSearch, PiToolWebExtract} {
		if containsString(off, tool) {
			t.Fatalf("web_search_mode=off must not expose %s: %#v", tool, off)
		}
	}
	for _, untrusted := range []bool{false, true} {
		proactive := proactivePiEnabledTools(untrusted)
		if containsString(proactive, PiToolKeenableSearch) || containsString(proactive, PiToolKeenableFetch) {
			t.Fatalf("unconfigured proactive tools untrusted=%v must not include keenable tools: %#v", untrusted, proactive)
		}
		if !containsString(proactive, PiToolWebSearch) || !containsString(proactive, PiToolWebExtract) {
			t.Fatalf("unconfigured proactive tools untrusted=%v must keep web tools: %#v", untrusted, proactive)
		}
		proactiveEnabled := proactivePiEnabledToolsForStatus(untrusted, registeredStatus)
		if !containsString(proactiveEnabled, PiToolKeenableSearch) || !containsString(proactiveEnabled, PiToolKeenableFetch) {
			t.Fatalf("configured proactive tools untrusted=%v missing keenable tools: %#v", untrusted, proactiveEnabled)
		}
		if stringIndex(proactiveEnabled, PiToolKeenableSearch) > stringIndex(proactiveEnabled, PiToolWebSearch) {
			t.Fatalf("configured proactive keenable tools must precede web tools: %#v", proactiveEnabled)
		}
	}
}

func floatPtr(value float64) *float64 {
	return &value
}

func stringIndex(values []string, target string) int {
	for index, value := range values {
		if value == target {
			return index
		}
	}
	return -1
}
