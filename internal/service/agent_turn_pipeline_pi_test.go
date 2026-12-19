package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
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
		if strings.TrimSpace(res.Reply) == "" || strings.Contains(res.Reply, "调用编号") {
			t.Fatalf("expected user-facing Chinese failure text without 调用编号, got %q", res.Reply)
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

type terminalGuardPlanRepo struct {
	*fakeAgentConversationRepository
	planStatus         domain.AgentPlanStatus
	prematureCompleted bool
	commitCalled       bool
}

func (r *terminalGuardPlanRepo) CreateAgentPlan(ctx context.Context, plan domain.AgentPlan, steps []domain.AgentPlanStep) (domain.AgentPlan, error) {
	created, err := r.fakeAgentConversationRepository.CreateAgentPlan(ctx, plan, steps)
	if err == nil {
		r.planStatus = created.Status
	}
	return created, err
}

func (r *terminalGuardPlanRepo) UpdateAgentPlanStatus(ctx context.Context, userID, planID int64, status domain.AgentPlanStatus, at time.Time, errMsg string) (domain.AgentPlan, error) {
	if status == domain.AgentPlanStatusCompleted {
		r.prematureCompleted = true
	}
	r.planStatus = status
	return r.fakeAgentConversationRepository.UpdateAgentPlanStatus(ctx, userID, planID, status, at, errMsg)
}

func (r *terminalGuardPlanRepo) CommitAgentTurnResult(ctx context.Context, completion domain.AgentTurnCompletion) (domain.AgentTurnCompletionResult, error) {
	r.commitCalled = true
	if completion.Plan.ID > 0 && (r.planStatus == domain.AgentPlanStatusCompleted || r.planStatus == domain.AgentPlanStatusFailed || r.planStatus == domain.AgentPlanStatusRejected) {
		return domain.AgentTurnCompletionResult{}, domain.NewAppError(domain.ErrorKindConflict, "agent_plan_already_finished", "agent plan is already terminal", "test.commit", false, nil)
	}
	if completion.Turn.Status == domain.AgentTurnStatusSucceeded && completion.ControllerRunID > 0 {
		foundRunning := false
		for _, run := range r.runs {
			if run.ID == completion.ControllerRunID {
				foundRunning = run.Status == domain.AgentRunStatusRunning
				break
			}
		}
		if !foundRunning {
			return domain.AgentTurnCompletionResult{}, domain.ErrNotFound
		}
	}
	res, err := r.fakeAgentConversationRepository.CommitAgentTurnResult(ctx, completion)
	if err == nil && res.Plan.ID > 0 {
		r.planStatus = res.Plan.Status
	}
	return res, err
}

func TestProcessPiEngineTurnCommitsPlanAtomically(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"type":"turn_started"}` + "\n"))
		_, _ = w.Write([]byte(`{"type":"text_delta","delta":"正常完整回复"}` + "\n"))
		_, _ = w.Write([]byte(`{"type":"done","reply":"正常完整回复","model_key":"openai/mock-m","pi_session_file":"/tmp/s.jsonl"}` + "\n"))
	}))
	defer srv.Close()

	repo := &terminalGuardPlanRepo{fakeAgentConversationRepository: newFakeAgentConversationRepository()}
	store := newAgentLLMConfigMemoryStore()
	store.configs[1] = proactiveLLMConfig(t, "secret", "sk-key", "https://llm.example.com/v1")
	runtime := NewAgentLLMRuntime(store, WithAgentLLMRuntimeSecret("secret"), WithAgentLLMRuntimeAllowPrivateBaseURL(true))
	sender := &fakeWeChatILinkSender{}

	svc := NewAgentConversationService(
		repo,
		WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: srv.URL, Timeout: 5 * time.Second}), runtime),
		WithAgentConversationWeChatILinkSender(sender),
	)
	now := time.Now().UTC()
	account := domain.ExternalAccount{ID: 1, UserID: 1, Provider: domain.AgentProviderWeChatILink, ExternalUserID: "u@im.wechat"}
	inbound := domain.AgentInboundMessage{ID: 1, UserID: 1, ExternalAccountID: 1, Provider: domain.AgentProviderWeChatILink, TextContent: "晚报", CreatedAt: now}
	session := domain.AgentSession{ID: 1, UserID: 1, ExternalAccountID: 1, Provider: domain.AgentProviderWeChatILink, ChannelSessionKey: "primary:user:1", Status: domain.AgentSessionStatusActive}
	turn := domain.AgentTurn{ID: 296, UserID: 1, SessionID: 1, InboundMessageID: 1, Status: domain.AgentTurnStatusRunning, InputText: "晚报", CreatedAt: now}
	input := ReceiveChannelMessageInput{Provider: domain.AgentProviderWeChatILink, ExternalUserID: "u@im.wechat", MsgType: "text", TextContent: "晚报"}
	repo.account = account
	repo.inbound = inbound
	repo.session = session
	repo.turns = []domain.AgentTurn{turn}

	res, err := svc.processTurn(context.Background(), account, inbound, session, turn, input)
	if err != nil {
		t.Fatalf("processTurn returned error: %v", err)
	}
	if !repo.commitCalled {
		t.Fatal("expected CommitAgentTurnResult override to be invoked")
	}
	if repo.prematureCompleted {
		t.Fatal("UpdateAgentPlanStatus(completed) must NOT be called before CommitAgentTurnResult")
	}
	if res.Turn.Status != domain.AgentTurnStatusSucceeded {
		t.Fatalf("expected succeeded turn, got %q (err=%q, reply=%q)", res.Turn.Status, res.Turn.ErrorMessage, res.Reply)
	}
	if res.Plan.Status != domain.AgentPlanStatusCompleted {
		t.Fatalf("expected completed plan, got %q", res.Plan.Status)
	}
	if res.Reply != "正常完整回复" {
		t.Fatalf("expected real reply preserved, got %q", res.Reply)
	}
	foundController := false
	for _, run := range repo.runs {
		if run.Role == domain.AgentRunRoleController {
			foundController = true
			if run.Status != domain.AgentRunStatusSucceeded {
				t.Fatalf("expected controller run succeeded, got %q", run.Status)
			}
		}
	}
	if !foundController {
		t.Fatal("expected controller run to be created and committed")
	}
}
