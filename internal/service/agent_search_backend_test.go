package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"messagefeed/internal/domain"
)

func TestResolveUserSearchBackendStatusPerUserIsolation(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	credits := 12.5
	fakeService := &fakeAgentKeenableToolService{
		settingsFn: func(_ context.Context, userID int64) (KeenableSettingsStatus, error) {
			if userID != 1 {
				return KeenableSettingsStatus{}, nil
			}
			return KeenableSettingsStatus{
				CanSave:          true,
				Configured:       true,
				HasAPIKey:        true,
				Enabled:          true,
				DailyCallLimit:   100,
				CreditsRemaining: &credits,
				TodayUsage:       KeenableDailyUsageStatus{TotalCalls: 2},
			}, nil
		},
	}
	svc := NewAgentConversationService(
		nil,
		WithAgentConversationKeenableService(fakeService),
		WithAgentConversationSearXNG("https://searx.example"),
		WithAgentConversationJinaReader(true),
		WithAgentConversationNow(func() time.Time { return now }),
	)

	enabled := svc.resolveUserSearchBackendStatus(context.Background(), 1, "auto")
	if !enabled.KeenableRegistered || !enabled.KeenablePreferred() || enabled.KeenableRestricted {
		t.Fatalf("unexpected enabled status: %+v", enabled)
	}
	for _, want := range []string{
		"当前联网模式：auto（自动联网）",
		"当前默认搜索后端：Keenable（已启用，今日已用 2/100，剩余额度 12.50）",
		"当前默认正文提取后端：Keenable（keenable_fetch）",
		"回退后端：web_search（SearXNG → DuckDuckGo / Google News RSS 回退）；web_extract（直接抓取 + Jina Reader）",
		"优先于 web_search / web_extract",
	} {
		if !strings.Contains(enabled.Context, want) {
			t.Fatalf("enabled context missing %q:\n%s", want, enabled.Context)
		}
	}
	enabledTools := piInteractiveToolsForSearchStatus("auto", false, false, enabled)
	if stringIndex(enabledTools, PiToolKeenableSearch) < 0 || stringIndex(enabledTools, PiToolKeenableFetch) < 0 {
		t.Fatalf("enabled tools missing keenable: %#v", enabledTools)
	}
	if stringIndex(enabledTools, PiToolKeenableSearch) > stringIndex(enabledTools, PiToolWebSearch) ||
		stringIndex(enabledTools, PiToolKeenableFetch) > stringIndex(enabledTools, PiToolWebExtract) {
		t.Fatalf("enabled keenable tools must precede web fallback tools: %#v", enabledTools)
	}

	unconfigured := svc.resolveUserSearchBackendStatus(context.Background(), 2, "auto")
	if unconfigured.KeenableRegistered || unconfigured.KeenablePreferred() {
		t.Fatalf("user 2 must remain unconfigured: %+v", unconfigured)
	}
	for _, want := range []string{
		"当前默认搜索后端：web_search（SearXNG → DuckDuckGo / Google News RSS 回退）",
		"未配置 API Key",
		"未注册 keenable_search / keenable_fetch",
	} {
		if !strings.Contains(unconfigured.Context, want) {
			t.Fatalf("unconfigured context missing %q:\n%s", want, unconfigured.Context)
		}
	}
	unconfiguredTools := piInteractiveToolsForSearchStatus("auto", false, false, unconfigured)
	for _, tool := range []string{PiToolKeenableSearch, PiToolKeenableFetch} {
		if containsString(unconfiguredTools, tool) {
			t.Fatalf("unconfigured user must not receive %s: %#v", tool, unconfiguredTools)
		}
	}
	if !containsString(unconfiguredTools, PiToolWebSearch) || !containsString(unconfiguredTools, PiToolWebExtract) {
		t.Fatalf("unconfigured user must keep web tools: %#v", unconfiguredTools)
	}

	off := svc.resolveUserSearchBackendStatus(context.Background(), 1, "off")
	if !strings.Contains(off.Context, "当前联网模式：off") {
		t.Fatalf("off context missing offline status:\n%s", off.Context)
	}
	offTools := piInteractiveToolsForSearchStatus("off", false, false, off)
	for _, tool := range []string{PiToolKeenableSearch, PiToolKeenableFetch, PiToolWebSearch, PiToolWebExtract} {
		if containsString(offTools, tool) {
			t.Fatalf("off mode must not expose %s: %#v", tool, offTools)
		}
	}
}

func TestResolveUserSearchBackendStatusRestrictedFallback(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	base := KeenableSettingsStatus{
		CanSave:          true,
		Configured:       true,
		HasAPIKey:        true,
		Enabled:          true,
		DailyCallLimit:   100,
		CreditsRemaining: floatPtr(10),
		TodayUsage:       KeenableDailyUsageStatus{TotalCalls: 2},
	}
	cases := []struct {
		name       string
		mutate     func(*KeenableSettingsStatus)
		wantReason string
	}{
		{
			name: "daily quota full",
			mutate: func(settings *KeenableSettingsStatus) {
				settings.TodayUsage.TotalCalls = 100
			},
			wantReason: "今日调用配额已满（100/100）",
		},
		{
			name: "credits exhausted",
			mutate: func(settings *KeenableSettingsStatus) {
				settings.CreditsRemaining = floatPtr(0)
			},
			wantReason: "余额或额度已用完",
		},
		{
			name: "backoff active",
			mutate: func(settings *KeenableSettingsStatus) {
				settings.BackoffUntil = searchBackendTimePtr(now.Add(30 * time.Minute))
			},
			wantReason: "退避中至 2026-12-23T12:30:00Z",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := base
			tc.mutate(&settings)
			fakeService := &fakeAgentKeenableToolService{
				settingsFn: func(context.Context, int64) (KeenableSettingsStatus, error) {
					return settings, nil
				},
			}
			svc := NewAgentConversationService(
				nil,
				WithAgentConversationKeenableService(fakeService),
				WithAgentConversationNow(func() time.Time { return now }),
			)
			status := svc.resolveUserSearchBackendStatus(context.Background(), 1, "auto")
			if !status.KeenableRegistered || !status.KeenableRestricted || status.KeenablePreferred() {
				t.Fatalf("unexpected restricted status: %+v", status)
			}
			if !strings.Contains(status.KeenableRestrictionReason, tc.wantReason) {
				t.Fatalf("restriction reason = %q, want %q", status.KeenableRestrictionReason, tc.wantReason)
			}
			for _, want := range []string{
				"当前默认搜索后端：web_search（DuckDuckGo / Google News RSS）",
				"已配置但当前受限",
				"自动回退 web_search（DuckDuckGo / Google News RSS）",
			} {
				if !strings.Contains(status.Context, want) {
					t.Fatalf("restricted context missing %q:\n%s", want, status.Context)
				}
			}
			tools := piInteractiveToolsForSearchStatus("auto", false, false, status)
			if !containsString(tools, PiToolKeenableSearch) || !containsString(tools, PiToolKeenableFetch) {
				t.Fatalf("restricted user must keep keenable tools for fallback hints: %#v", tools)
			}
			if !containsString(tools, PiToolWebSearch) || !containsString(tools, PiToolWebExtract) {
				t.Fatalf("restricted user must retain web fallback tools: %#v", tools)
			}
		})
	}
}

func TestPiTurnRequestCarriesSearchBackendStatusPerUser(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	credits := 12.5
	fakeService := &fakeAgentKeenableToolService{
		settingsFn: func(_ context.Context, userID int64) (KeenableSettingsStatus, error) {
			if userID != 1 {
				return KeenableSettingsStatus{}, nil
			}
			return KeenableSettingsStatus{
				CanSave:          true,
				Configured:       true,
				HasAPIKey:        true,
				Enabled:          true,
				DailyCallLimit:   100,
				CreditsRemaining: &credits,
				TodayUsage:       KeenableDailyUsageStatus{TotalCalls: 2},
			}, nil
		},
	}

	capture := func(t *testing.T, userID int64, webSearchMode string) AgentPiTurnRequest {
		t.Helper()
		requests := make(chan AgentPiTurnRequest, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req AgentPiTurnRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode pi request error: %v", err)
				return
			}
			select {
			case requests <- req:
			default:
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = fmt.Fprintln(w, `{"type":"done","reply":"ok","model_key":"magpie/group/deepseek-flash"}`)
		}))
		defer server.Close()

		store := newAgentLLMConfigMemoryStore()
		cfg := proactiveLLMConfig(t, "secret", fmt.Sprintf("sk-key-%d", userID), "https://llm.example.com/v1")
		cfg.ID = userID
		cfg.UserID = userID
		store.configs[userID] = cfg
		runtime := NewAgentLLMRuntime(store, WithAgentLLMRuntimeSecret("secret"), WithAgentLLMRuntimeAllowPrivateBaseURL(true))
		repo := newFakeAgentConversationRepository()
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: server.URL, Timeout: 5 * time.Second}), runtime),
			WithAgentConversationKeenableService(fakeService),
			WithAgentConversationNow(func() time.Time { return now }),
			WithAgentConversationInlineProcessing(true),
		)
		auth := CurrentAuth{
			Authenticated: true,
			User: domain.User{
				ID:          userID,
				Username:    fmt.Sprintf("user%d", userID),
				DisplayName: fmt.Sprintf("User %d", userID),
				Status:      domain.UserStatusActive,
			},
		}
		if _, err := svc.ReceiveWebAgentTask(context.Background(), auth, ReceiveWebAgentTaskInput{
			Message:       "查一下最新资料",
			Channel:       "web",
			WebSearchMode: webSearchMode,
		}); err != nil {
			t.Fatalf("ReceiveWebAgentTask error: %v", err)
		}
		select {
		case req := <-requests:
			return req
		default:
			t.Fatal("pi engine request was not captured")
			return AgentPiTurnRequest{}
		}
	}

	user1 := capture(t, 1, "auto")
	if !strings.Contains(user1.SearchBackendContext, "当前默认搜索后端：Keenable") || !strings.Contains(user1.SearchBackendContext, "今日已用 2/100") {
		t.Fatalf("user 1 search backend context = %q", user1.SearchBackendContext)
	}
	if strings.Contains(user1.SearchBackendContext, "sk-key-1") {
		t.Fatalf("search backend context leaked API key: %q", user1.SearchBackendContext)
	}
	if stringIndex(user1.EnabledTools, PiToolKeenableSearch) < 0 || stringIndex(user1.EnabledTools, PiToolWebSearch) < 0 ||
		stringIndex(user1.EnabledTools, PiToolKeenableSearch) > stringIndex(user1.EnabledTools, PiToolWebSearch) ||
		stringIndex(user1.EnabledTools, PiToolKeenableFetch) > stringIndex(user1.EnabledTools, PiToolWebExtract) {
		t.Fatalf("user 1 enabled tools order = %#v", user1.EnabledTools)
	}

	user2 := capture(t, 2, "auto")
	if !strings.Contains(user2.SearchBackendContext, "当前默认搜索后端：web_search（DuckDuckGo / Google News RSS）") ||
		!strings.Contains(user2.SearchBackendContext, "未配置 API Key") {
		t.Fatalf("user 2 search backend context = %q", user2.SearchBackendContext)
	}
	for _, tool := range []string{PiToolKeenableSearch, PiToolKeenableFetch} {
		if containsString(user2.EnabledTools, tool) {
			t.Fatalf("user 2 enabled tools must not include %s: %#v", tool, user2.EnabledTools)
		}
	}
	if !containsString(user2.EnabledTools, PiToolWebSearch) || !containsString(user2.EnabledTools, PiToolWebExtract) {
		t.Fatalf("user 2 enabled tools missing web tools: %#v", user2.EnabledTools)
	}

	user1On := capture(t, 1, "on")
	if !strings.Contains(user1On.SearchBackendContext, "当前联网模式：on（强制联网搜索）") {
		t.Fatalf("user 1 on mode context = %q", user1On.SearchBackendContext)
	}
}

func TestEventWatchPiEnabledToolsOrderPerStatus(t *testing.T) {
	unconfiguredTools := eventWatchPiEnabledTools(userSearchBackendStatus{WebSearchMode: "auto"})
	for _, tool := range []string{PiToolKeenableSearch, PiToolKeenableFetch} {
		if containsString(unconfiguredTools, tool) {
			t.Fatalf("unconfigured event watch tools must not include %s: %#v", tool, unconfiguredTools)
		}
	}
	if !containsString(unconfiguredTools, PiToolWebSearch) || !containsString(unconfiguredTools, PiToolWebExtract) {
		t.Fatalf("unconfigured event watch tools missing web tools: %#v", unconfiguredTools)
	}

	enabledTools := eventWatchPiEnabledTools(userSearchBackendStatus{WebSearchMode: "auto", KeenableRegistered: true})
	if !containsString(enabledTools, PiToolKeenableSearch) || !containsString(enabledTools, PiToolKeenableFetch) {
		t.Fatalf("configured event watch tools missing keenable tools: %#v", enabledTools)
	}
	if stringIndex(enabledTools, PiToolKeenableSearch) > stringIndex(enabledTools, PiToolWebSearch) ||
		stringIndex(enabledTools, PiToolKeenableFetch) > stringIndex(enabledTools, PiToolWebExtract) {
		t.Fatalf("configured event watch keenable tools must precede web tools: %#v", enabledTools)
	}
}

func searchBackendTimePtr(value time.Time) *time.Time {
	return &value
}
