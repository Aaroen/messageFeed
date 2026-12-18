package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wechatchannel "messagefeed/internal/channel/wechat"
	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

type memoryWeChatStore struct {
	mu       sync.Mutex
	settings *domain.WeChatSettings
	contacts map[string]domain.WeChatContact
	seen     map[string]time.Time
	ledger   map[string]domain.WeChatSendLedgerEntry
	quotes   map[string]domain.WeChatQuoteEntry
}

func newMemoryWeChatStore() *memoryWeChatStore {
	return &memoryWeChatStore{
		contacts: map[string]domain.WeChatContact{},
		seen:     map[string]time.Time{},
		ledger:   map[string]domain.WeChatSendLedgerEntry{},
		quotes:   map[string]domain.WeChatQuoteEntry{},
	}
}

func (m *memoryWeChatStore) WeChatSettings(_ context.Context) (domain.WeChatSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.settings == nil {
		return domain.WeChatSettings{}, domain.ErrNotFound
	}
	return *m.settings, nil
}
func (m *memoryWeChatStore) SaveWeChatSettings(_ context.Context, s domain.WeChatSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := s
	m.settings = &cp
	return nil
}
func (m *memoryWeChatStore) UpdateWeChatPollState(_ context.Context, cursor string, status string, expiresAt *time.Time, pollAt *time.Time, pollErr string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.settings == nil {
		return domain.ErrNotFound
	}
	m.settings.PollCursor = cursor
	m.settings.Status = status
	m.settings.TokenExpiresAt = expiresAt
	if pollAt != nil {
		m.settings.LastPollAt = pollAt
	}
	m.settings.LastPollError = pollErr
	m.settings.UpdatedAt = now
	return nil
}
func (m *memoryWeChatStore) ListWeChatContacts(_ context.Context) ([]domain.WeChatContact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.WeChatContact, 0, len(m.contacts))
	for _, c := range m.contacts {
		out = append(out, c)
	}
	return out, nil
}
func (m *memoryWeChatStore) GetWeChatContact(_ context.Context, id string) (domain.WeChatContact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.contacts[id]
	if !ok {
		return domain.WeChatContact{}, domain.ErrNotFound
	}
	return c, nil
}
func (m *memoryWeChatStore) GetOwnerWeChatContact(_ context.Context, uid int64) (domain.WeChatContact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.contacts {
		if c.Role == domain.WeChatContactRoleOwner && (uid <= 0 || c.UserID == uid) {
			return c, nil
		}
	}
	return domain.WeChatContact{}, domain.ErrNotFound
}
func (m *memoryWeChatStore) UpsertWeChatContact(_ context.Context, c domain.WeChatContact) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.contacts[c.ExternalUserID] = c
	return nil
}
func (m *memoryWeChatStore) NoteUnknownWeChatSender(_ context.Context, id string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.contacts[id]
	if !ok {
		m.contacts[id] = domain.WeChatContact{ExternalUserID: id, Role: domain.WeChatContactRolePending, FirstSeenAt: now, LastSeenAt: now, SeenCount: 1}
		return nil
	}
	c.SeenCount++
	c.LastSeenAt = now
	m.contacts[id] = c
	return nil
}
func (m *memoryWeChatStore) DeleteWeChatContact(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.contacts, id)
	return nil
}
func (m *memoryWeChatStore) MarkWeChatMessageSeen(_ context.Context, id string, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.seen[id]; exists {
		return false, nil
	}
	m.seen[id] = now
	return true, nil
}
func (m *memoryWeChatStore) PruneWeChatSeenMessages(_ context.Context, _ int) error { return nil }
func (m *memoryWeChatStore) ReserveWeChatSendLedger(_ context.Context, entry domain.WeChatSendLedgerEntry) (domain.WeChatSendLedgerEntry, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.ledger[entry.IdempotencyKey]; ok {
		return existing, false, nil
	}
	entry.Status = domain.WeChatSendStatusIntent
	m.ledger[entry.IdempotencyKey] = entry
	return entry, true, nil
}
func (m *memoryWeChatStore) UpdateWeChatSendLedger(_ context.Context, key, status, messageID string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.ledger[key]
	e.Status = status
	e.MessageID = messageID
	e.UpdatedAt = now
	m.ledger[key] = e
	return nil
}
func (m *memoryWeChatStore) PruneWeChatSendLedger(_ context.Context, _ time.Time) error { return nil }
func (m *memoryWeChatStore) UpsertWeChatQuote(_ context.Context, entry domain.WeChatQuoteEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.quotes[entry.MessageID] = entry
	return nil
}
func (m *memoryWeChatStore) FindWeChatQuote(_ context.Context, msgID, svrID string) (domain.WeChatQuoteEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.quotes[msgID]; ok {
		return e, nil
	}
	for _, e := range m.quotes {
		if svrID != "" && e.SvrID == svrID {
			return e, nil
		}
	}
	return domain.WeChatQuoteEntry{}, domain.ErrNotFound
}
func (m *memoryWeChatStore) PruneWeChatQuotes(_ context.Context, _ time.Time) error { return nil }

type fakeWeChatSlackAlerter struct {
	mu   sync.Mutex
	msgs []string
}

func (f *fakeWeChatSlackAlerter) PostMessage(_ context.Context, msg notifier.SlackMessage) (notifier.SlackSendResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, msg.Text)
	return notifier.SlackSendResult{TS: "1"}, nil
}

func TestWeChatSettingsServiceFailClosedAndLifecycle(t *testing.T) {
	store := newMemoryWeChatStore()
	noSecretSvc := NewWeChatSettingsService(store, config.Config{})
	if _, err := noSecretSvc.StartLogin(context.Background(), 1); err == nil {
		t.Fatal("expected StartLogin to fail closed when WECHAT_CONFIG_SECRET is empty")
	}

	var sentTexts []string
	var sentCtxTokens []string
	var statusPollCount atomic.Int32
	var forcePrepareFail atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "qrcode": "qr-1", "qrcode_img_content": "https://liteapp.weixin.qq.com/q/test"})
		case "/ilink/bot/get_qrcode_status":
			if statusPollCount.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "status": "expired"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "status": "confirmed", "bot_token": "tok-1", "ilink_bot_id": "bot-abc"})
		case "/ilink/bot/sendmessage":
			var body struct {
				Msg struct {
					ContextToken string `json:"context_token"`
					ItemList     []struct {
						TextItem struct {
							Text string `json:"text"`
						} `json:"text_item"`
					} `json:"item_list"`
				} `json:"msg"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if forcePrepareFail.Load() && body.Msg.ContextToken != "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "ret": -2, "errmsg": "prepare failed"})
				return
			}
			sentCtxTokens = append(sentCtxTokens, body.Msg.ContextToken)
			if len(body.Msg.ItemList) > 0 {
				sentTexts = append(sentTexts, body.Msg.ItemList[0].TextItem.Text)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message_id": "m-" + string(rune('a'+len(sentTexts)))})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC) // 12:00 Taipei (alert window)
	slackAlerter := &fakeWeChatSlackAlerter{}
	cfg := config.Defaults()
	cfg.WeChat.ConfigSecret = "test-wechat-secret"
	cfg.WeChat.BaseURL = srv.URL

	svc := NewWeChatSettingsService(
		store,
		cfg,
		WithWeChatClient(wechatchannel.NewClient(wechatchannel.ClientOptions{BaseURL: srv.URL, AllowLoopback: true})),
		WithWeChatSlackAlerter(slackAlerter, "C123"),
		WithWeChatNow(func() time.Time { return now }),
	)

	loginRes, err := svc.StartLogin(context.Background(), 1)
	if err != nil || loginRes.State != "wait" {
		t.Fatalf("StartLogin = %+v, err=%v", loginRes, err)
	}
	// Poll 1: expired -> auto-refresh
	poll1, err := svc.PollLoginStatus(context.Background(), 1, "")
	if err != nil || poll1.State != "wait" {
		t.Fatalf("PollLoginStatus(1) = %+v, err=%v", poll1, err)
	}
	// Poll 2: confirmed -> waiting_bind + 10m window
	poll2, err := svc.PollLoginStatus(context.Background(), 1, "")
	if err != nil || poll2.State != "confirmed" || !poll2.StatusDetail.BindWindowOpen {
		t.Fatalf("PollLoginStatus(2) = %+v, err=%v", poll2, err)
	}

	var dispatched []WeChatInboundDispatch
	err = svc.handlePollBatch(context.Background(), wechatchannel.PollBatch{
		NewCursor: "cur-1",
		Events: []wechatchannel.InboundEvent{
			{MessageID: "bind-msg", ExternalUserID: "owner@im.wechat", ContextToken: "ctx-owner", Text: "hi"},
			{MessageID: "stranger-msg", ExternalUserID: "stranger@im.wechat", ContextToken: "ctx-s", Text: "hack"},
			{MessageID: "owner-msg-1", ExternalUserID: "owner@im.wechat", ContextToken: "ctx-owner-2", Text: "hello agent"},
			{MessageID: "owner-msg-1", ExternalUserID: "owner@im.wechat", ContextToken: "ctx-owner-2", Text: "duplicate"},
		},
	}, func(_ context.Context, d WeChatInboundDispatch) error {
		dispatched = append(dispatched, d)
		return nil
	})
	if err != nil {
		t.Fatalf("handlePollBatch error = %v", err)
	}
	if len(dispatched) != 1 || dispatched[0].Event.MessageID != "owner-msg-1" {
		t.Fatalf("dispatched = %+v, want single owner-msg-1", dispatched)
	}
	stranger, sErr := store.GetWeChatContact(context.Background(), "stranger@im.wechat")
	if sErr != nil || stranger.Role != domain.WeChatContactRolePending || stranger.SeenCount != 1 {
		t.Fatalf("stranger contact = %+v, err=%v", stranger, sErr)
	}
	if len(sentTexts) != 2 {
		t.Fatalf("expected 2 welcome bubbles, got %d (%v)", len(sentTexts), sentTexts)
	}

	// Test idempotent proactive send + tokenless fallback on ret=-2
	forcePrepareFail.Store(true)
	_, sentCount, err := svc.SendProactive(context.Background(), 1, "", "daily-key-1", "每日简报内容")
	if err != nil || sentCount != 1 {
		t.Fatalf("SendProactive tokenless fallback failed: count=%d err=%v", sentCount, err)
	}
	if sentCtxTokens[len(sentCtxTokens)-1] != "" {
		t.Fatalf("expected tokenless retry to omit context_token, got %q", sentCtxTokens[len(sentCtxTokens)-1])
	}
	// Repeat with same ledger key must NOT hit network again
	prevSends := len(sentTexts)
	_, sentCount2, err := svc.SendProactive(context.Background(), 1, "", "daily-key-1", "每日简报内容")
	if err != nil || sentCount2 != 1 || len(sentTexts) != prevSends {
		t.Fatalf("expected ledger dedupe to skip duplicate send; sentTexts before=%d after=%d", prevSends, len(sentTexts))
	}

	// Non-@ placeholder target ("primary:user:1") must automatically route to bound owner
	_, placeholderCount, err := svc.SendProactive(context.Background(), 1, "primary:user:1", "daily-key-placeholder", "占位符目标归一化测试")
	if err != nil || placeholderCount != 1 {
		t.Fatalf("SendProactive with non-@ placeholder target failed: count=%d err=%v", placeholderCount, err)
	}

	// Test expiry alert during daytime window
	svc.handleTokenExpired(context.Background())
	if len(slackAlerter.msgs) != 1 || !strings.Contains(slackAlerter.msgs[0], "已过期") {
		t.Fatalf("expected expiry alert via slack, got %v", slackAlerter.msgs)
	}
	// Recovery alert
	svc.handlePollHealthy(context.Background())
	if len(slackAlerter.msgs) != 2 || !strings.Contains(slackAlerter.msgs[1], "恢复") {
		t.Fatalf("expected recovery alert via slack, got %v", slackAlerter.msgs)
	}
}

func TestWeChatSendTypingRetriesOnStaleTicket(t *testing.T) {
	store := newMemoryWeChatStore()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	var getConfigCalls atomic.Int32
	var sendTypingTickets []string
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/getconfig":
			n := getConfigCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "typing_ticket": "fresh-ticket-" + string(rune('0'+n))})
		case "/ilink/bot/sendtyping":
			var body struct {
				TypingTicket string `json:"typing_ticket"`
				Status       int    `json:"status"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sendTypingTickets = append(sendTypingTickets, body.TypingTicket)
			mu.Unlock()
			if body.TypingTicket == "stale-cached-ticket" {
				_ = json.NewEncoder(w).Encode(map[string]any{"ret": -1, "code": 0})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "code": 0})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := config.Defaults()
	cfg.WeChat.ConfigSecret = "test-wechat-secret"
	cfg.WeChat.BaseURL = srv.URL

	svc := NewWeChatSettingsService(
		store,
		cfg,
		WithWeChatClient(wechatchannel.NewClient(wechatchannel.ClientOptions{BaseURL: srv.URL, AllowLoopback: true})),
		WithWeChatNow(func() time.Time { return now }),
	)
	botCipher, _ := svc.codec.Seal("bot-tok")
	ctxCipher, _ := svc.codec.Seal("ctx-tok")
	_ = store.SaveWeChatSettings(context.Background(), domain.WeChatSettings{
		ID:                  1,
		Enabled:             true,
		BotTokenCiphertext:  botCipher,
		BaseURL:             srv.URL,
		Status:              domain.WeChatStatusActive,
		OwnerUserID:         1,
		OwnerExternalUserID: "owner@im.wechat",
	})
	_ = store.UpsertWeChatContact(context.Background(), domain.WeChatContact{
		ExternalUserID:         "owner@im.wechat",
		UserID:                 1,
		Role:                   domain.WeChatContactRoleOwner,
		ContextTokenCiphertext: ctxCipher,
	})
	svc.mu.Lock()
	svc.typingCache["owner@im.wechat"] = wechatTypingCacheEntry{
		Ticket:    "stale-cached-ticket",
		FetchedAt: now.Add(-time.Minute),
	}
	svc.mu.Unlock()

	svc.SendTyping(context.Background(), "owner@im.wechat", true)

	mu.Lock()
	gotTickets := append([]string(nil), sendTypingTickets...)
	mu.Unlock()
	if getConfigCalls.Load() != 1 {
		t.Fatalf("expected 1 getconfig refresh after stale ticket failure, got %d", getConfigCalls.Load())
	}
	if len(gotTickets) != 2 || gotTickets[0] != "stale-cached-ticket" || gotTickets[1] != "fresh-ticket-1" {
		t.Fatalf("expected stale ticket then fresh ticket retry, got %+v", gotTickets)
	}
}
