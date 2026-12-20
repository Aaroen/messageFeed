package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	wechatchannel "messagefeed/internal/channel/wechat"
	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
)

func TestWeChatPendingCompositeKeyIsolatesUsers(t *testing.T) {
	const extID = "shared@im.wechat"
	svc := &AgentConversationService{
		wechatPending: map[string]*wechatPendingConversation{
			wechatPendingKey(1, extID): {UserID: 1, ExtID: extID, Generation: 1, ActiveTurnID: 11, Flushed: true},
			wechatPendingKey(2, extID): {UserID: 2, ExtID: extID, Generation: 1, ActiveTurnID: 22, Flushed: true},
		},
		wechatSuperseded: map[int64]bool{},
	}
	if !svc.hasActiveWeChatPending(1, extID) || !svc.hasActiveWeChatPending(2, extID) {
		t.Fatalf("expected both users pending independent entries")
	}
	if svc.isWeChatTurnStaleOrSuperseded(1, extID, 11) || !svc.isWeChatTurnStaleOrSuperseded(1, extID, 99) {
		t.Fatalf("user1 pending lookup crossed tenant boundary")
	}
	if !svc.claimWeChatTurnDelivery(1, extID, 11) {
		t.Fatalf("expected user1 claim to succeed")
	}
	if svc.hasActiveWeChatPending(1, extID) {
		t.Fatalf("user1 pending should be cleared after claim")
	}
	if !svc.hasActiveWeChatPending(2, extID) {
		t.Fatalf("user2 pending must remain after user1 claim")
	}
	if !svc.claimWeChatTurnDelivery(2, extID, 22) {
		t.Fatalf("expected user2 claim to succeed")
	}
	if svc.hasActiveWeChatPending(2, extID) {
		t.Fatalf("user2 pending should be cleared after claim")
	}
}

func TestWeChatBindConflictIsNotSwallowed(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	ctx := context.Background()

	t.Run("completeLogin returns conflict error", func(t *testing.T) {
		server := newCaptureWeChatServer(t)
		store := newMemoryWeChatStore()
		binder := newFakeWeChatAccountBinder()
		svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
		seedUserWeChatSettings(t, svc, store, 1, "tok-old", server.srv.URL, "ext1@im.wechat", "ctx-1", domain.WeChatStatusActive)
		binder.bindErr = domain.ErrConflict
		err := svc.completeLogin(ctx, 1, wechatchannel.QRStatusPayload{BotToken: "tok-new", BaseURL: server.srv.URL, BotID: "bot-new"})
		if err == nil {
			t.Fatalf("expected completeLogin bind conflict error")
		}
	})

	t.Run("ApproveContact returns conflict error without mutating contact", func(t *testing.T) {
		server := newCaptureWeChatServer(t)
		store := newMemoryWeChatStore()
		binder := newFakeWeChatAccountBinder()
		svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
		if err := store.UpsertWeChatContact(ctx, domain.WeChatContact{ExternalUserID: "ext9@im.wechat", Role: domain.WeChatContactRolePending}); err != nil {
			t.Fatalf("seed contact: %v", err)
		}
		binder.bindErr = domain.ErrConflict
		if _, err := svc.ApproveContact(ctx, "ext9@im.wechat", 1); err == nil {
			t.Fatalf("expected ApproveContact bind conflict error")
		}
		contact, err := store.GetWeChatContact(ctx, "ext9@im.wechat")
		if err != nil || contact.Role != domain.WeChatContactRolePending {
			t.Fatalf("contact must remain pending on conflict: %+v err=%v", contact, err)
		}
	})

	t.Run("bind window conflict replies failure without welcome message", func(t *testing.T) {
		server := newCaptureWeChatServer(t)
		store := newMemoryWeChatStore()
		binder := newFakeWeChatAccountBinder()
		svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
		seedUserWeChatSettings(t, svc, store, 1, "tok-1", server.srv.URL, "", "", domain.WeChatStatusWaitingBind)
		settings, err := store.GetWeChatUserSettings(ctx, 1)
		if err != nil {
			t.Fatalf("load settings: %v", err)
		}
		loginAt := now
		settings.LoginAt = &loginAt
		if err := store.SaveWeChatUserSettings(ctx, settings); err != nil {
			t.Fatalf("save settings: %v", err)
		}
		binder.bindErr = domain.ErrConflict
		dispatched := 0
		if err := svc.handlePollBatch(ctx, 1, wechatchannel.PollBatch{Events: []wechatchannel.InboundEvent{{
			MessageID: "m-conflict", ExternalUserID: "ext-conflict@im.wechat", Text: "hello",
		}}}, func(context.Context, WeChatInboundDispatch) error {
			dispatched++
			return nil
		}); err != nil {
			t.Fatalf("handlePollBatch error: %v", err)
		}
		if dispatched != 0 {
			t.Fatalf("conflict bind must not dispatch agent turn, got %d", dispatched)
		}
		sends := server.snapshot()
		if len(sends) == 0 {
			t.Fatalf("expected failure reply to WeChat")
		}
		foundFailure := false
		for _, send := range sends {
			if strings.Contains(send.Text, "已成功绑定") {
				t.Fatalf("bind conflict must not send welcome message: %+v", send)
			}
			if strings.Contains(send.Text, "绑定失败") {
				foundFailure = true
			}
		}
		if !foundFailure {
			t.Fatalf("expected bind failure reply, sends=%+v", sends)
		}
	})
}

func TestAgentMaintenancePaginatesAllPrimarySessions(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	compactCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sessions/compact" {
			http.NotFound(w, r)
			return
		}
		compactCalls++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(AgentPiCompactResult{Status: "compacted", FileBytesBefore: 1000, FileBytesAfter: 500})
	}))
	defer srv.Close()

	sessions := make([]domain.AgentSession, 0, 25)
	for i := 1; i <= 25; i++ {
		sessions = append(sessions, domain.AgentSession{ID: int64(i), UserID: int64(i), ChannelSessionKey: "primary:user:" + strconv.Itoa(i)})
	}
	repo := &fakeMaintenanceRepo{
		fakeAgentConversationRepository: newFakeAgentConversationRepository(),
		primarySessions:                 sessions,
	}
	store := newAgentLLMConfigMemoryStore()
	for i := int64(1); i <= 25; i++ {
		cfg := proactiveLLMConfig(t, "secret", "sk-key", "https://llm.example.com/v1")
		cfg.ID = i
		cfg.UserID = i
		store.configs[i] = cfg
	}
	runtime := NewAgentLLMRuntime(store, WithAgentLLMRuntimeSecret("secret"), WithAgentLLMRuntimeAllowPrivateBaseURL(true))
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationLLM(&fakeAgentConversationLLM{response: llm.ChatResponse{Content: `{"revoke_ids":[],"reason":"none"}`}}),
		WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: srv.URL, Timeout: 5 * time.Second}), runtime),
	)
	svc.now = func() time.Time { return now }

	res, err := svc.RunAgentMaintenanceOnce(context.Background(), AgentMaintenanceInput{Limit: 7})
	if err != nil {
		t.Fatalf("RunAgentMaintenanceOnce error: %v", err)
	}
	if res.CheckedSessions != 25 || compactCalls != 25 {
		t.Fatalf("expected all 25 sessions checked, res=%+v compactCalls=%d", res, compactCalls)
	}
}
