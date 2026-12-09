package service

import (
	"context"
	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
	"net/http"
	"net/http/httptest"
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
