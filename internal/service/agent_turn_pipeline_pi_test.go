package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"messagefeed/internal/domain"
)

func TestProcessTurnPiModeNeverFallsBackToDirectReAct(t *testing.T) {
	t.Run("sidecar unavailable fails with feedback instead of running DirectReAct", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "pi sidecar starting", http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		repo := newFakeAgentConversationRepository()
		llmFake := &fakeAgentConversationLLM{}
		store := newAgentLLMConfigMemoryStore()
		store.configs[1] = proactiveLLMConfig(t, "secret", "sk-key", "https://llm.example.com/v1")
		runtime := NewAgentLLMRuntime(store, WithAgentLLMRuntimeSecret("secret"), WithAgentLLMRuntimeAllowPrivateBaseURL(true))
		sender := &fakeWeChatILinkSender{}

		svc := NewAgentConversationService(
			repo,
			WithAgentConversationLLM(llmFake),
			WithAgentConversationDirectReAct(true),
			WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: srv.URL, Timeout: 2 * time.Second}), runtime),
			WithAgentConversationWeChatILinkSender(sender),
		)

		now := time.Now().UTC()
		account := domain.ExternalAccount{ID: 1, UserID: 1, Provider: domain.AgentProviderWeChatILink, ExternalUserID: "u@im.wechat"}
		inbound := domain.AgentInboundMessage{ID: 1, UserID: 1, ExternalAccountID: 1, Provider: domain.AgentProviderWeChatILink, TextContent: "早报咋没了", CreatedAt: now}
		session := domain.AgentSession{ID: 1, UserID: 1, ExternalAccountID: 1, Provider: domain.AgentProviderWeChatILink, ChannelSessionKey: "primary:user:1", Status: domain.AgentSessionStatusActive}
		turn := domain.AgentTurn{ID: 10, UserID: 1, SessionID: 1, InboundMessageID: 1, Status: domain.AgentTurnStatusRunning, InputText: "早报咋没了", CreatedAt: now}
		input := ReceiveChannelMessageInput{Provider: domain.AgentProviderWeChatILink, ExternalUserID: "u@im.wechat", MsgType: "text", TextContent: "早报咋没了"}
		repo.account = account
		repo.inbound = inbound
		repo.session = session
		repo.turns = []domain.AgentTurn{turn}

		res, err := svc.processTurn(context.Background(), account, inbound, session, turn, input)
		if err != nil {
			t.Fatalf("expected failTurnWithFeedback to return nil error, got %v", err)
		}
		if res.Turn.Status != domain.AgentTurnStatusFailed {
			t.Fatalf("expected failed turn status, got %q", res.Turn.Status)
		}
		if llmFake.calls != 0 {
			t.Fatalf("pi mode must not invoke legacy DirectReAct LLM, got %d calls", llmFake.calls)
		}
	})

	t.Run("nil piClient fails instead of running DirectReAct", func(t *testing.T) {
		repo := newFakeAgentConversationRepository()
		llmFake := &fakeAgentConversationLLM{}
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationLLM(llmFake),
			WithAgentConversationDirectReAct(true),
			WithAgentConversationPiEngine("pi", nil, nil),
		)

		now := time.Now().UTC()
		account := domain.ExternalAccount{ID: 1, UserID: 1, Provider: domain.AgentProviderWeb, ExternalUserID: "web:1"}
		inbound := domain.AgentInboundMessage{ID: 2, UserID: 1, ExternalAccountID: 1, Provider: domain.AgentProviderWeb, TextContent: "hi", CreatedAt: now}
		session := domain.AgentSession{ID: 2, UserID: 1, ExternalAccountID: 1, Provider: domain.AgentProviderWeb, ChannelSessionKey: "primary:user:1", Status: domain.AgentSessionStatusActive}
		turn := domain.AgentTurn{ID: 11, UserID: 1, SessionID: 2, InboundMessageID: 2, Status: domain.AgentTurnStatusRunning, InputText: "hi", CreatedAt: now}
		input := ReceiveChannelMessageInput{Provider: domain.AgentProviderWeb, ExternalUserID: "web:1", MsgType: "text", TextContent: "hi"}
		repo.account = account
		repo.inbound = inbound
		repo.session = session
		repo.turns = []domain.AgentTurn{turn}

		res, err := svc.processTurn(context.Background(), account, inbound, session, turn, input)
		if err != nil {
			t.Fatalf("expected failTurnWithFeedback to return nil error, got %v", err)
		}
		if res.Turn.Status != domain.AgentTurnStatusFailed {
			t.Fatalf("expected failed turn status, got %q", res.Turn.Status)
		}
		if res.Turn.ErrorCode != "agent_pi_unavailable" {
			t.Fatalf("expected agent_pi_unavailable, got %q", res.Turn.ErrorCode)
		}
		if llmFake.calls != 0 {
			t.Fatalf("pi mode must not invoke legacy DirectReAct LLM, got %d calls", llmFake.calls)
		}
	})
}
