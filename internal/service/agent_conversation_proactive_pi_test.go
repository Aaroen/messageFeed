package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
)

// pi 模式下的主动回合必须暴露真实错误，绝不静默回退到无工具 Chat。
func TestProactivePrimaryTurnPiModeNeverFallsBackToChat(t *testing.T) {
	t.Run("缺少 pi 客户端时直接报错", func(t *testing.T) {
		repo := newFakeAgentConversationRepository()
		chat := &fakeAgentConversationLLM{}
		svc := NewAgentConversationService(repo, WithAgentConversationLLM(chat), WithAgentConversationPiEngine("pi", nil, nil))

		_, err := svc.RunProactivePrimaryTurn(context.Background(), proactiveTurnInput())
		if err == nil {
			t.Fatal("缺少 pi 客户端时必须失败")
		}
		if appErrorCode(err) != "agent_pi_unavailable" {
			t.Fatalf("错误码 = %q", appErrorCode(err))
		}
		if chat.calls != 0 {
			t.Fatalf("pi 模式下不得调用 Chat，实际调用 %d 次", chat.calls)
		}
	})

	t.Run("缺少 llm 运行时直接报错", func(t *testing.T) {
		repo := newFakeAgentConversationRepository()
		chat := &fakeAgentConversationLLM{}
		svc := NewAgentConversationService(repo, WithAgentConversationLLM(chat),
			WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: "http://127.0.0.1:1"}), nil))

		_, err := svc.RunProactivePrimaryTurn(context.Background(), proactiveTurnInput())
		if err == nil || appErrorCode(err) != "agent_llm_runtime_unavailable" {
			t.Fatalf("错误 = %v", err)
		}
		if chat.calls != 0 {
			t.Fatalf("pi 模式下不得调用 Chat，实际调用 %d 次", chat.calls)
		}
	})

	t.Run("模型配置解析失败时直接暴露 cfgErr", func(t *testing.T) {
		repo := newFakeAgentConversationRepository()
		chat := &fakeAgentConversationLLM{}
		runtime := NewAgentLLMRuntime(nil, WithAgentLLMRuntimeSecret("secret"))
		svc := NewAgentConversationService(repo, WithAgentConversationLLM(chat),
			WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: "http://127.0.0.1:1"}), runtime))

		_, err := svc.RunProactivePrimaryTurn(context.Background(), proactiveTurnInput())
		if err == nil {
			t.Fatal("模型配置解析失败时必须失败")
		}
		if appErrorCode(err) != "llm_unavailable" {
			t.Fatalf("错误码 = %q，期望 llm_unavailable", appErrorCode(err))
		}
		if chat.calls != 0 {
			t.Fatalf("pi 模式下不得调用 Chat，实际调用 %d 次", chat.calls)
		}
	})

	t.Run("侧车不可用时直接暴露 errPiEngineFallback", func(t *testing.T) {
		repo := newFakeAgentConversationRepository()
		chat := &fakeAgentConversationLLM{}
		store := newAgentLLMConfigMemoryStore()
		store.configs[1] = proactiveLLMConfig(t, "secret", "sk-key", "https://llm.example.com/v1")
		runtime := NewAgentLLMRuntime(store, WithAgentLLMRuntimeSecret("secret"), WithAgentLLMRuntimeAllowPrivateBaseURL(true))
		svc := NewAgentConversationService(repo, WithAgentConversationLLM(chat),
			WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: "http://127.0.0.1:1", Timeout: time.Second}), runtime))

		_, err := svc.RunProactivePrimaryTurn(context.Background(), proactiveTurnInput())
		if !errors.Is(err, errPiEngineFallback) {
			t.Fatalf("错误 = %v，期望 errPiEngineFallback", err)
		}
		if chat.calls != 0 {
			t.Fatalf("pi 模式下不得调用 Chat，实际调用 %d 次", chat.calls)
		}
	})

	t.Run("侧车返回错误帧时直接暴露真实错误", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = fmt.Fprintln(w, `{"type":"error","error":"upstream quota exhausted"}`)
		}))
		defer server.Close()

		repo := newFakeAgentConversationRepository()
		chat := &fakeAgentConversationLLM{}
		store := newAgentLLMConfigMemoryStore()
		store.configs[1] = proactiveLLMConfig(t, "secret", "sk-key", "https://llm.example.com/v1")
		runtime := NewAgentLLMRuntime(store, WithAgentLLMRuntimeSecret("secret"), WithAgentLLMRuntimeAllowPrivateBaseURL(true))
		svc := NewAgentConversationService(repo, WithAgentConversationLLM(chat),
			WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: server.URL, Timeout: 5 * time.Second}), runtime))

		_, err := svc.RunProactivePrimaryTurn(context.Background(), proactiveTurnInput())
		if err == nil || !containsText(err.Error(), "upstream quota exhausted") {
			t.Fatalf("错误 = %v", err)
		}
		if chat.calls != 0 {
			t.Fatalf("pi 模式下不得调用 Chat，实际调用 %d 次", chat.calls)
		}
	})

	t.Run("侧车成功但回复为空时不回退 Chat", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			// thinking_delta 使流已被标记为有效，done 不带回复即为成功但空回复。
			_, _ = fmt.Fprintln(w, `{"type":"thinking_delta","delta":"正在检查是否有要推送的变化"}`)
			_, _ = fmt.Fprintln(w, `{"type":"done","reply":"","model_key":"magpie/group/deepseek-flash"}`)
		}))
		defer server.Close()

		repo := newFakeAgentConversationRepository()
		chat := &fakeAgentConversationLLM{}
		store := newAgentLLMConfigMemoryStore()
		store.configs[1] = proactiveLLMConfig(t, "secret", "sk-key", "https://llm.example.com/v1")
		runtime := NewAgentLLMRuntime(store, WithAgentLLMRuntimeSecret("secret"), WithAgentLLMRuntimeAllowPrivateBaseURL(true))
		svc := NewAgentConversationService(repo, WithAgentConversationLLM(chat),
			WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: server.URL, Timeout: 5 * time.Second}), runtime))

		result, err := svc.RunProactivePrimaryTurn(context.Background(), proactiveTurnInput())
		if err != nil {
			t.Fatalf("RunProactivePrimaryTurn() error = %v", err)
		}
		if !result.SkippedNoPush || result.SkipReason != "empty reply" {
			t.Fatalf("结果 = %#v", result)
		}
		if chat.calls != 0 {
			t.Fatalf("pi 模式下不得调用 Chat，实际调用 %d 次", chat.calls)
		}
	})
}

// 非 pi 引擎继续使用无工具 Chat。
func TestProactivePrimaryTurnLegacyEngineUsesChat(t *testing.T) {
	repo := newFakeAgentConversationRepository()
	chat := &fakeAgentConversationLLM{response: llm.ChatResponse{Content: "legacy reply", Provider: "magpie", Model: "group/deepseek-flash"}}
	svc := NewAgentConversationService(repo, WithAgentConversationLLM(chat), WithAgentConversationPiEngine("legacy", nil, nil))

	result, err := svc.RunProactivePrimaryTurn(context.Background(), proactiveTurnInput())
	if err != nil {
		t.Fatalf("RunProactivePrimaryTurn() error = %v", err)
	}
	if result.Reply != "legacy reply" || result.ModelKey != "magpie/group/deepseek-flash" {
		t.Fatalf("结果 = %#v", result)
	}
	if chat.calls == 0 {
		t.Fatal("非 pi 引擎必须走 Chat")
	}
}

// pi 模式下侧车成功返回时不得触碰 Chat。
func TestProactivePrimaryTurnPiModeSucceedsWithoutChat(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = fmt.Fprintln(w, `{"type":"text_delta","delta":"今日要闻"}`)
		_, _ = fmt.Fprintln(w, `{"type":"done","reply":"今日要闻","model_key":"magpie/group/deepseek-flash","usage_summary":{"total_input_tokens":12,"total_output_tokens":5,"total_tokens":17,"total_cost":0.5}}`)
	}))
	defer server.Close()

	repo := newFakeAgentConversationRepository()
	chat := &fakeAgentConversationLLM{}
	store := newAgentLLMConfigMemoryStore()
	store.configs[1] = proactiveLLMConfig(t, "secret", "sk-key", "https://llm.example.com/v1")
	ledger := &fakeLLMUsageLedger{}
	runtime := NewAgentLLMRuntime(store, WithAgentLLMRuntimeSecret("secret"), WithAgentLLMRuntimeAllowPrivateBaseURL(true), WithAgentLLMRuntimeUsageLedger(ledger))
	svc := NewAgentConversationService(repo, WithAgentConversationLLM(chat),
		WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: server.URL, Timeout: 5 * time.Second}), runtime))

	result, err := svc.RunProactivePrimaryTurn(context.Background(), proactiveTurnInput())
	if err != nil {
		t.Fatalf("RunProactivePrimaryTurn() error = %v", err)
	}
	if result.Reply != "今日要闻" || result.ModelKey != "magpie/group/deepseek-flash" {
		t.Fatalf("结果 = %#v", result)
	}
	if atomic.LoadInt32(&calls) == 0 {
		t.Fatal("必须调用 pi 侧车")
	}
	if chat.calls != 0 {
		t.Fatalf("pi 模式下不得调用 Chat，实际调用 %d 次", chat.calls)
	}
	if len(repo.transcripts) == 0 || repo.transcripts[len(repo.transcripts)-1].UserID != 1 {
		t.Fatalf("主动汇报 transcript 必须写入正确的 UserID=1，实际 %+v", repo.transcripts)
	}
	var proactiveEntry *domain.LLMUsageLedgerEntry
	for i := range ledger.entries {
		if ledger.entries[i].Source == "proactive" {
			proactiveEntry = &ledger.entries[i]
			break
		}
	}
	if proactiveEntry == nil {
		t.Fatalf("proactive usage entry missing: %+v", ledger.entries)
	}
	if proactiveEntry.UserID != 1 || proactiveEntry.ConfigUserID != 1 || proactiveEntry.SessionID != result.SessionID ||
		proactiveEntry.ModelProvider != "magpie" || proactiveEntry.Model != "group/deepseek-flash" ||
		proactiveEntry.InputTokens != 12 || proactiveEntry.OutputTokens != 5 || proactiveEntry.TotalTokens != 17 || proactiveEntry.CostTotal != 0.5 {
		t.Fatalf("proactive usage entry = %+v", *proactiveEntry)
	}
}

func TestProactivePrimaryTurnUntrustedExternalRestrictsTools(t *testing.T) {
	requests := make(chan AgentPiTurnRequest, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req AgentPiTurnRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode pi request error = %v", err)
			return
		}
		requests <- req
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = fmt.Fprintln(w, `{"type":"done","reply":"ok","model_key":"magpie/group/deepseek-flash"}`)
	}))
	defer server.Close()

	repo := newFakeAgentConversationRepository()
	chat := &fakeAgentConversationLLM{}
	store := newAgentLLMConfigMemoryStore()
	store.configs[1] = proactiveLLMConfig(t, "secret", "sk-key", "https://llm.example.com/v1")
	runtime := NewAgentLLMRuntime(store, WithAgentLLMRuntimeSecret("secret"), WithAgentLLMRuntimeAllowPrivateBaseURL(true))
	svc := NewAgentConversationService(repo, WithAgentConversationLLM(chat),
		WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: server.URL, Timeout: 5 * time.Second}), runtime))

	untrusted := proactiveTurnInput()
	untrusted.UntrustedExternal = true
	if _, err := svc.RunProactivePrimaryTurn(context.Background(), untrusted); err != nil {
		t.Fatalf("untrusted RunProactivePrimaryTurn() error = %v", err)
	}
	untrustedReq := <-requests
	for _, forbidden := range []string{PiToolProactiveRules, PiToolMarketAlertManage, PiToolItemFavorite, PiToolNoteExport} {
		for _, tool := range untrustedReq.EnabledTools {
			if tool == forbidden {
				t.Fatalf("untrusted turn must not enable %s: %#v", forbidden, untrustedReq.EnabledTools)
			}
		}
	}
	for _, required := range []string{PiToolFeedRecent, PiToolMarketQuote, PiToolWebSearch, PiToolNotificationSend} {
		found := false
		for _, tool := range untrustedReq.EnabledTools {
			if tool == required {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("untrusted turn missing %s: %#v", required, untrustedReq.EnabledTools)
		}
	}

	normal := proactiveTurnInput()
	if _, err := svc.RunProactivePrimaryTurn(context.Background(), normal); err != nil {
		t.Fatalf("normal RunProactivePrimaryTurn() error = %v", err)
	}
	normalReq := <-requests
	for _, required := range []string{PiToolProactiveRules, PiToolMarketAlertManage, PiToolItemFavorite, PiToolNoteExport} {
		found := false
		for _, tool := range normalReq.EnabledTools {
			if tool == required {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("normal turn missing %s: %#v", required, normalReq.EnabledTools)
		}
	}
}

func proactiveTurnInput() ProactivePrimaryTurnInput {
	return ProactivePrimaryTurnInput{
		UserID:      1,
		RuleID:      4,
		RuleName:    "每日早报",
		TriggerKind: "schedule",
		Prompt:      "生成今日早报",
	}
}

func proactiveLLMConfig(t *testing.T, secret, apiKey, baseURL string) domain.AgentLLMProviderConfig {
	t.Helper()
	return domain.AgentLLMProviderConfig{
		ID:               1,
		UserID:           1,
		Name:             "magpie",
		Provider:         "magpie",
		BaseURL:          baseURL,
		Model:            "group/deepseek-flash",
		APIKeyCiphertext: mustSealAgentLLMKey(t, secret, apiKey),
		Enabled:          true,
		IsDefault:        true,
		TimeoutSeconds:   10,
		MaxRetries:       1,
		CreatedAt:        fixedAgentLLMConfigNow(),
		UpdatedAt:        fixedAgentLLMConfigNow(),
	}
}

func containsText(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && indexOf(haystack, needle) >= 0)
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
