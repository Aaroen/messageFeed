package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
)

type fakeGuestModelStore struct {
	*agentLLMConfigMemoryStore
	guestConfig domain.AgentLLMProviderConfig
	models      []domain.AgentLLMModel
	turns       []domain.AgentGuestTurn
}

func (f *fakeGuestModelStore) ListAgentLLMModels(_ context.Context, _ int64, _ int64) ([]domain.AgentLLMModel, error) {
	return f.models, nil
}
func (f *fakeGuestModelStore) SetAgentLLMModels(_ context.Context, _ int64, _ int64, models []domain.AgentLLMModel) error {
	f.models = models
	return nil
}
func (f *fakeGuestModelStore) ListGuestAgentModels(_ context.Context) ([]domain.AgentLLMModel, error) {
	return f.models, nil
}
func (f *fakeGuestModelStore) GetGuestAgentModelConfig(_ context.Context, _ int64, _ string) (domain.AgentLLMProviderConfig, error) {
	return f.guestConfig, nil
}
func (f *fakeGuestModelStore) ReserveGuestAgentRequest(_ context.Context, _ string, turn domain.AgentGuestTurn) (domain.AgentGuestTurn, error) {
	turn.ID = int64(len(f.turns) + 1)
	if turn.ConversationID == 0 {
		turn.ConversationID = turn.ID
	}
	f.turns = append(f.turns, turn)
	return turn, nil
}
func (f *fakeGuestModelStore) CompleteGuestAgentRequest(_ context.Context, _ string, turn domain.AgentGuestTurn) error {
	for i := range f.turns {
		if f.turns[i].ID == turn.ID {
			f.turns[i] = turn
		}
	}
	return nil
}
func (f *fakeGuestModelStore) ListGuestAgentHistory(_ context.Context, _ string) ([]domain.AgentGuestTurn, error) {
	return f.turns, nil
}

type fakeGuestRecProvider struct {
	items []domain.Item
}

func (f fakeGuestRecProvider) ListRecommendations(_ context.Context, _ ListRecommendationsInput) (ListItemsResult, error) {
	return ListItemsResult{Items: f.items, Total: int64(len(f.items))}, nil
}

func TestGuestChatUsesPublicFeedAndWebSearchTools(t *testing.T) {
	now := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	pubTime := now.Add(-2 * time.Hour)

	searxServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"title":   "Live Global AI Release",
					"url":     "https://news.example.com/ai-release",
					"content": "Major AI release announced today.",
					"engine":  "duckduckgo",
				},
			},
		})
	}))
	defer searxServer.Close()

	var llmRound atomic.Int32
	var observedUA []string
	var sawToolListInRound1 bool
	var sawToolResultsInRound2 bool

	llmServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observedUA = append(observedUA, r.Header.Get("User-Agent"))
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		round := llmRound.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if round == 1 {
			if rawTools, ok := body["tools"].([]any); ok {
				var names []string
				for _, item := range rawTools {
					if m, ok := item.(map[string]any); ok {
						if fn, ok := m["function"].(map[string]any); ok {
							if n, ok := fn["name"].(string); ok {
								names = append(names, n)
							}
						}
					}
				}
				joined := strings.Join(names, ",")
				sawToolListInRound1 = strings.Contains(joined, "public_feed_recent") &&
					strings.Contains(joined, "web_search") &&
					strings.Contains(joined, "web_extract") &&
					!strings.Contains(joined, "source_manage") &&
					!strings.Contains(joined, "memory_recall")
			}
			chunk1 := `{"id":"c1","choices":[{"index":0,"delta":{"content":"先帮您查一下…","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"public_feed_recent","arguments":"{\"limit\":5}"}},{"index":1,"id":"call_2","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"AI release today\"}"}}]}}]}`
			chunk2 := `{"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`
			_, _ = fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: [DONE]\n\n", chunk1, chunk2)
			return
		}
		rawMsgs, _ := json.Marshal(body["messages"])
		textMsgs := string(rawMsgs)
		sawToolResultsInRound2 = strings.Contains(textMsgs, "Go 1.26 Preview") &&
			strings.Contains(textMsgs, "https://news.example.com/ai-release")
		chunk1 := `{"id":"c2","choices":[{"index":0,"delta":{"content":"站内与联网最新动态整理完毕：\n1. Go 1.26 Preview\n2. Live Global AI Release (https://news.example.com/ai-release)"}}]}`
		chunk2 := `{"id":"c2","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: [DONE]\n\n", chunk1, chunk2)
	}))
	defer llmServer.Close()

	codec := newAgentLLMConfigCodec("guest-tools-secret")
	cipher, err := codec.Seal("test-api-key")
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeGuestModelStore{
		agentLLMConfigMemoryStore: newAgentLLMConfigMemoryStore(),
		guestConfig: domain.AgentLLMProviderConfig{
			ID:               1,
			UserID:           1,
			Provider:         "magpie",
			BaseURL:          llmServer.URL,
			APIKeyCiphertext: cipher,
			Model:            "group/deepseek-flash",
			ProtocolMode:     "chat_completions",
			Enabled:          true,
		},
		models: []domain.AgentLLMModel{{ConfigID: 1, Model: "group/deepseek-flash", Enabled: true}},
	}

	svc := NewAgentLLMConfigService(
		store,
		WithAgentLLMConfigSecret("guest-tools-secret"),
		WithAgentLLMConfigAllowPrivateBaseURL(true),
		WithAgentLLMConfigNow(func() time.Time { return now }),
		WithAgentLLMConfigRecommendations(fakeGuestRecProvider{
			items: []domain.Item{
				{
					ID:          101,
					SourceName:  "Go Blog",
					Title:       "Go 1.26 Preview",
					URL:         "https://go.dev/blog/1.26",
					Summary:     "New runtime improvements.",
					PublishedAt: &pubTime,
				},
			},
		}),
		WithAgentLLMConfigWebTools(GuestWebToolsConfig{SearXNGURL: searxServer.URL}),
	)

	var events []llm.StreamEvent
	res, err := svc.GuestChat(context.Background(), "203.0.113.10", AgentGuestChatInput{
		ConfigID: 1,
		Model:    "group/deepseek-flash",
		Messages: []AgentGuestMessage{{Role: "user", Content: "看看最近新闻并联网查一下 AI"}},
	}, func(ev llm.StreamEvent) error {
		events = append(events, ev)
		return nil
	})
	if err != nil {
		t.Fatalf("GuestChat() error = %v", err)
	}
	if !sawToolListInRound1 {
		t.Fatal("round 1 did not expose exact read-only guest tool list")
	}
	if !sawToolResultsInRound2 {
		t.Fatal("round 2 did not receive both public_feed_recent and web_search outputs")
	}
	if !strings.Contains(res.Content, "Live Global AI Release") {
		t.Fatalf("unexpected reply content = %q", res.Content)
	}
	if len(observedUA) != 2 || observedUA[0] != llm.GuestUserAgent || observedUA[1] != llm.GuestUserAgent {
		t.Fatalf("observed User-Agent headers = %v, want [%s %s]", observedUA, llm.GuestUserAgent, llm.GuestUserAgent)
	}

	var statuses []string
	var sawReplaceText bool
	for _, ev := range events {
		if ev.Kind == "status" {
			statuses = append(statuses, ev.Delta)
		}
		if ev.Kind == "text" && ev.Replace {
			sawReplaceText = true
		}
	}
	if len(statuses) != 2 || statuses[0] != "正在查询站内公共资讯…" || statuses[1] != "正在联网搜索…" {
		t.Fatalf("status events = %v", statuses)
	}
	if !sawReplaceText {
		t.Fatal("expected Replace=true on first text delta after tool-calling round emitted chatter")
	}
}

func TestGuestChatToolsBudgetSSRFAndFallback(t *testing.T) {
	now := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	svc := NewAgentLLMConfigService(
		newAgentLLMConfigMemoryStore(),
		WithAgentLLMConfigNow(func() time.Time { return now }),
		withAgentLLMConfigGuestWebExecutor(&agentP0CapabilityExecutor{
			now: func() time.Time { return now },
			webFetcher: func(_ context.Context, rawURL string) ([]byte, string, int, string, error) {
				return []byte("<html><title>Public</title><body><p>" + strings.Repeat("Article text ", 30) + "</p></body></html>"), rawURL, 200, "text/html", nil
			},
		}),
	)

	budget := newGuestToolBudget()
	if got := svc.executeGuestToolCall(context.Background(), "test", budget, llm.ToolCall{Name: "source_manage", Arguments: "{}"}); !strings.Contains(got, "未对游客模式开放") {
		t.Fatalf("forbidden tool response = %q", got)
	}
	if got := svc.executeGuestToolCall(context.Background(), "test", budget, llm.ToolCall{Name: guestToolWebExtract, Arguments: `{"url":"http://127.0.0.1:60001/secret"}`}); !strings.Contains(got, "无效或不安全") {
		t.Fatalf("SSRF guard failed = %q", got)
	}
	// Reset budget check: 2 web_search calls succeed, 3rd hits cap
	b2 := newGuestToolBudget()
	if ok, _ := b2.tryConsume(guestToolWebSearch); !ok {
		t.Fatal("1st web_search should succeed")
	}
	if ok, _ := b2.tryConsume(guestToolWebSearch); !ok {
		t.Fatal("2nd web_search should succeed")
	}
	if ok, reason := b2.tryConsume(guestToolWebSearch); ok || !strings.Contains(reason, "上限") {
		t.Fatalf("3rd web_search should hit cap, got ok=%v reason=%q", ok, reason)
	}

	// Test fallback when model errors on round 0 with tools enabled
	var sawToolsRequest atomic.Bool
	var sawNoToolsFallback atomic.Bool
	fallbackServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, hasTools := body["tools"]; hasTools {
			sawToolsRequest.Store(true)
			http.Error(w, `{"error":{"message":"tools not supported"}}`, http.StatusBadRequest)
			return
		}
		sawNoToolsFallback.Store(true)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"fb\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"降级直答成功\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer fallbackServer.Close()

	codec := newAgentLLMConfigCodec("guest-fallback-secret")
	cipher, err := codec.Seal("test-key")
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeGuestModelStore{
		agentLLMConfigMemoryStore: newAgentLLMConfigMemoryStore(),
		guestConfig: domain.AgentLLMProviderConfig{
			ID:               1,
			UserID:           1,
			Provider:         "magpie",
			BaseURL:          fallbackServer.URL,
			APIKeyCiphertext: cipher,
			Model:            "workbuddy/hy4flash-free",
			ProtocolMode:     "chat_completions",
			Enabled:          true,
		},
		models: []domain.AgentLLMModel{{ConfigID: 1, Model: "workbuddy/hy4flash-free", Enabled: true}},
	}
	fbSvc := NewAgentLLMConfigService(
		store,
		WithAgentLLMConfigSecret("guest-fallback-secret"),
		WithAgentLLMConfigAllowPrivateBaseURL(true),
		WithAgentLLMConfigNow(func() time.Time { return now }),
		WithAgentLLMConfigRecommendations(fakeGuestRecProvider{}),
	)
	res, err := fbSvc.GuestChat(context.Background(), "203.0.113.11", AgentGuestChatInput{
		ConfigID: 1,
		Model:    "workbuddy/hy4flash-free",
		Messages: []AgentGuestMessage{{Role: "user", Content: "你好"}},
	}, func(llm.StreamEvent) error { return nil })
	if err != nil || res.Content != "降级直答成功" || !sawToolsRequest.Load() || !sawNoToolsFallback.Load() {
		t.Fatalf("fallback failed: err=%v content=%q sawTools=%v sawFallback=%v", err, res.Content, sawToolsRequest.Load(), sawNoToolsFallback.Load())
	}
}
