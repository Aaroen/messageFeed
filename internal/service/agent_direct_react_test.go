package service

import (
	"context"
	"messagefeed/internal/domain"
	"messagefeed/internal/keenable"
	"messagefeed/internal/llm"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type directReActSpyLLM struct {
	mu        sync.Mutex
	requests  []llm.ChatRequest
	responses []llm.ChatResponse
	idx       int
}

func (s *directReActSpyLLM) Chat(_ context.Context, request llm.ChatRequest) (llm.ChatResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, request)
	if len(s.responses) == 0 {
		return llm.ChatResponse{Provider: "openai_compatible", Model: "gpt-4o-mini", Content: "ok"}, nil
	}
	idx := s.idx
	if idx >= len(s.responses) {
		idx = len(s.responses) - 1
	}
	s.idx++
	return s.responses[idx], nil
}

func directReActTestAuth() CurrentAuth {
	return CurrentAuth{
		Authenticated: true,
		User: domain.User{
			ID:          1,
			Username:    "aroen",
			DisplayName: "Aroen",
			Status:      domain.UserStatusActive,
		},
	}
}

func directReActToolNames(req llm.ChatRequest) map[string]bool {
	out := make(map[string]bool, len(req.Tools))
	for _, tool := range req.Tools {
		out[tool.Name] = true
	}
	return out
}

func TestDirectReActCasualReplySingleLLMCall(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	repo := newFakeAgentConversationRepository()
	llmSpy := &directReActSpyLLM{
		responses: []llm.ChatResponse{
			{Provider: "openai_compatible", Model: "gpt-4o-mini", Content: "你好！有什么我可以帮你的？"},
		},
	}
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationLLM(llmSpy),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
		WithAgentConversationDirectReAct(true),
	)

	res, err := svc.ReceiveWebAgentTask(context.Background(), directReActTestAuth(), ReceiveWebAgentTaskInput{
		Message: "你好",
		Channel: "web",
	})
	if err != nil {
		t.Fatalf("ReceiveWebAgentTask() error = %v", err)
	}
	if res.Turn.Status != string(domain.AgentTurnStatusSucceeded) {
		t.Fatalf("turn status = %q, want succeeded", res.Turn.Status)
	}
	if res.Turn.OutputText != "你好！有什么我可以帮你的？" {
		t.Fatalf("turn output = %q", res.Turn.OutputText)
	}
	if len(repo.plans) != 0 {
		t.Fatalf("expected 0 plans in directReAct mode, got %d", len(repo.plans))
	}

	llmSpy.mu.Lock()
	defer llmSpy.mu.Unlock()
	if len(llmSpy.requests) != 1 {
		t.Fatalf("llm calls = %d, want 1 (no planner/followup/short-utterance memory calls)", len(llmSpy.requests))
	}
	tools := directReActToolNames(llmSpy.requests[0])
	if !tools["web__search"] || !tools["feed__query_recent_items"] {
		t.Fatalf("expected web__search and feed__query_recent_items in tools, got %#v", tools)
	}
	if llmSpy.requests[0].ToolChoice == "required" {
		t.Fatalf("auto mode should not force tool_choice=required")
	}
}

func TestDirectReActWebSearchModeOffAndOn(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 5, 0, 0, time.UTC)

	t.Run("off removes web tools", func(t *testing.T) {
		repo := newFakeAgentConversationRepository()
		llmSpy := &directReActSpyLLM{
			responses: []llm.ChatResponse{
				{Provider: "openai_compatible", Model: "gpt-4o-mini", Content: "仅根据站内信息回答。"},
			},
		}
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationLLM(llmSpy),
			WithAgentConversationNow(func() time.Time { return now }),
			WithAgentConversationInlineProcessing(true),
			WithAgentConversationDirectReAct(true),
		)

		res, err := svc.ReceiveWebAgentTask(context.Background(), directReActTestAuth(), ReceiveWebAgentTaskInput{
			Message:       "请查站内消息",
			Channel:       "web",
			WebSearchMode: "off",
		})
		if err != nil {
			t.Fatalf("ReceiveWebAgentTask() error = %v", err)
		}
		if res.Turn.Status != string(domain.AgentTurnStatusSucceeded) {
			t.Fatalf("turn status = %q", res.Turn.Status)
		}
		llmSpy.mu.Lock()
		reqs := append([]llm.ChatRequest(nil), llmSpy.requests...)
		llmSpy.mu.Unlock()
		if len(reqs) != 1 {
			t.Fatalf("llm calls = %d, want 1", len(reqs))
		}
		tools := directReActToolNames(reqs[0])
		if tools["web__search"] || tools["web__extract_page"] {
			t.Fatalf("off mode should omit web tools, got %#v", tools)
		}
		if !tools["feed__query_recent_items"] {
			t.Fatalf("off mode should still allow internal feed tools")
		}
	})

	t.Run("on requires tool call before answering", func(t *testing.T) {
		searxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"title":"Go 1.26 Release","url":"https://go.dev/doc/go1.26","content":"Release notes"}]}`))
		}))
		defer searxSrv.Close()

		repo := newFakeAgentConversationRepository()
		llmSpy := &directReActSpyLLM{
			responses: []llm.ChatResponse{
				{
					Provider: "openai_compatible",
					Model:    "gpt-4o-mini",
					ToolCalls: []llm.ToolCall{
						{ID: "call-web", Name: "web__search", Arguments: `{"query":"golang 1.26"}`},
					},
				},
				{Provider: "openai_compatible", Model: "gpt-4o-mini", Content: "联网检索后已确认结果。"},
			},
		}
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationLLM(llmSpy),
			WithAgentConversationSearXNG(searxSrv.URL),
			WithAgentConversationNow(func() time.Time { return now }),
			WithAgentConversationInlineProcessing(true),
			WithAgentConversationDirectReAct(true),
		)

		res, err := svc.ReceiveWebAgentTask(context.Background(), directReActTestAuth(), ReceiveWebAgentTaskInput{
			Message:       "帮我查下",
			Channel:       "web",
			WebSearchMode: "on",
		})
		if err != nil {
			t.Fatalf("ReceiveWebAgentTask() error = %v", err)
		}
		if res.Turn.Status != string(domain.AgentTurnStatusSucceeded) {
			t.Fatalf("turn status = %q", res.Turn.Status)
		}
		if llmSpy.requests[0].ToolChoice != "required" {
			t.Fatalf("on mode tool_choice = %q, want required", llmSpy.requests[0].ToolChoice)
		}
		tools := directReActToolNames(llmSpy.requests[0])
		if !tools["web__search"] {
			t.Fatalf("on mode should include web__search")
		}
	})
}

func directReActToolNameOrder(req llm.ChatRequest) []string {
	names := make([]string, 0, len(req.Tools))
	for _, tool := range req.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestDirectReActKeenablePriorityAndExecutorPerUser(t *testing.T) {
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
		searchFn: func(_ context.Context, _ int64, _ domain.KeenableCallSource, _ keenable.SearchRequest) (keenable.SearchResponse, error) {
			return keenable.SearchResponse{
				Results: []keenable.SearchResult{{
					Title:   "Go release",
					URL:     "https://93.184.216.34/go",
					Snippet: "release notes",
				}},
				Usage: keenable.Usage{CreditsRemaining: &credits},
			}, nil
		},
	}

	repo := newFakeAgentConversationRepository()
	llmSpy := &directReActSpyLLM{
		responses: []llm.ChatResponse{
			{
				Provider: "openai_compatible",
				Model:    "gpt-4o-mini",
				ToolCalls: []llm.ToolCall{
					{ID: "call-keenable", Name: "keenable__search", Arguments: `{"query":"golang"}`},
				},
			},
			{Provider: "openai_compatible", Model: "gpt-4o-mini", Content: "已通过 Keenable 查询并找到 Go release。"},
		},
	}
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationLLM(llmSpy),
		WithAgentConversationKeenableService(fakeService),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
		WithAgentConversationDirectReAct(true),
	)
	res, err := svc.ReceiveWebAgentTask(context.Background(), directReActTestAuth(), ReceiveWebAgentTaskInput{
		Message: "帮我查下",
		Channel: "web",
	})
	if err != nil {
		t.Fatalf("ReceiveWebAgentTask error: %v", err)
	}
	if res.Turn.Status != string(domain.AgentTurnStatusSucceeded) {
		t.Fatalf("turn status = %q, error=%q", res.Turn.Status, res.Turn.ErrorMessage)
	}
	if len(fakeService.searchSnapshot()) != 1 || fakeService.searchSnapshot()[0].UserID != 1 || fakeService.searchSnapshot()[0].Source != domain.KeenableCallSourceAgent {
		t.Fatalf("unexpected keenable search calls: %#v", fakeService.searchSnapshot())
	}
	llmSpy.mu.Lock()
	requests := append([]llm.ChatRequest(nil), llmSpy.requests...)
	llmSpy.mu.Unlock()
	if len(requests) < 2 {
		t.Fatalf("expected tool call and final response requests, got %d", len(requests))
	}
	tools := directReActToolNameOrder(requests[0])
	if stringIndex(tools, "keenable__search") < 0 || stringIndex(tools, "keenable__fetch") < 0 {
		t.Fatalf("configured user missing keenable tools: %#v", tools)
	}
	if stringIndex(tools, "keenable__search") > stringIndex(tools, "web__search") ||
		stringIndex(tools, "keenable__fetch") > stringIndex(tools, "web__extract_page") {
		t.Fatalf("configured keenable tools must precede web fallback tools: %#v", tools)
	}
	if len(requests[0].Messages) == 0 || !strings.Contains(requests[0].Messages[0].Content, "当前默认搜索后端：Keenable") {
		t.Fatalf("system prompt missing keenable status context: %#v", requests[0].Messages)
	}

	unconfiguredRepo := newFakeAgentConversationRepository()
	unconfiguredSpy := &directReActSpyLLM{
		responses: []llm.ChatResponse{
			{Provider: "openai_compatible", Model: "gpt-4o-mini", Content: "直接回答。"},
		},
	}
	svc2 := NewAgentConversationService(
		unconfiguredRepo,
		WithAgentConversationLLM(unconfiguredSpy),
		WithAgentConversationKeenableService(&fakeAgentKeenableToolService{}),
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationInlineProcessing(true),
		WithAgentConversationDirectReAct(true),
	)
	auth2 := directReActTestAuth()
	auth2.User.ID = 2
	auth2.User.Username = "user2"
	if _, err := svc2.ReceiveWebAgentTask(context.Background(), auth2, ReceiveWebAgentTaskInput{
		Message: "你好",
		Channel: "web",
	}); err != nil {
		t.Fatalf("user 2 ReceiveWebAgentTask error: %v", err)
	}
	unconfiguredSpy.mu.Lock()
	unconfiguredReqs := append([]llm.ChatRequest(nil), unconfiguredSpy.requests...)
	unconfiguredSpy.mu.Unlock()
	if len(unconfiguredReqs) == 0 {
		t.Fatal("expected user 2 LLM request")
	}
	unconfiguredTools := directReActToolNameOrder(unconfiguredReqs[0])
	for _, tool := range []string{"keenable__search", "keenable__fetch"} {
		if stringIndex(unconfiguredTools, tool) >= 0 {
			t.Fatalf("unconfigured user must not receive %s: %#v", tool, unconfiguredTools)
		}
	}
	if stringIndex(unconfiguredTools, "web__search") < 0 || stringIndex(unconfiguredTools, "web__extract_page") < 0 {
		t.Fatalf("unconfigured user must retain web tools: %#v", unconfiguredTools)
	}
	if len(unconfiguredReqs[0].Messages) == 0 || !strings.Contains(unconfiguredReqs[0].Messages[0].Content, "当前默认搜索后端：web_search（DuckDuckGo / Google News RSS）") {
		t.Fatalf("user 2 system prompt missing web search status context: %#v", unconfiguredReqs[0].Messages)
	}
}

func TestShouldClassifyMemoryCandidate(t *testing.T) {
	if shouldClassifyMemoryCandidate("") {
		t.Fatal("empty string should be skipped")
	}
	if shouldClassifyMemoryCandidate("你好") {
		t.Fatal("short greeting should be skipped")
	}
	if shouldClassifyMemoryCandidate("/workflow summarize recent") {
		t.Fatal("slash command should be skipped")
	}
	if !shouldClassifyMemoryCandidate("以后请默认用中文简要总结所有技术文章") {
		t.Fatal("long preference utterance should be classified")
	}
}
