package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	wechatchannel "messagefeed/internal/channel/wechat"
	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

type memoryWeChatStore struct {
	mu           sync.Mutex
	userSettings map[int64]domain.WeChatUserSettings
	seen         map[string]time.Time
	ledger       map[string]domain.WeChatSendLedgerEntry
	quotes       map[string]domain.WeChatQuoteEntry
}

func newMemoryWeChatStore() *memoryWeChatStore {
	return &memoryWeChatStore{
		userSettings: map[int64]domain.WeChatUserSettings{},
		seen:         map[string]time.Time{},
		ledger:       map[string]domain.WeChatSendLedgerEntry{},
		quotes:       map[string]domain.WeChatQuoteEntry{},
	}
}

func (m *memoryWeChatStore) GetWeChatUserSettings(_ context.Context, userID int64) (domain.WeChatUserSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.userSettings[userID]
	if !ok {
		return domain.WeChatUserSettings{}, domain.ErrNotFound
	}
	return row, nil
}

func (m *memoryWeChatStore) ListActiveWeChatUserSettings(_ context.Context) ([]domain.WeChatUserSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.WeChatUserSettings, 0)
	for _, row := range m.userSettings {
		if row.Enabled && strings.TrimSpace(row.BotTokenCiphertext) != "" {
			out = append(out, row)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UserID < out[j].UserID })
	return out, nil
}

func (m *memoryWeChatStore) SaveWeChatUserSettings(_ context.Context, settings domain.WeChatUserSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if settings.CreatedAt.IsZero() {
		if existing, ok := m.userSettings[settings.UserID]; ok && !existing.CreatedAt.IsZero() {
			settings.CreatedAt = existing.CreatedAt
		}
	}
	if settings.UpdatedAt.IsZero() {
		settings.UpdatedAt = time.Now().UTC()
	}
	m.userSettings[settings.UserID] = settings
	return nil
}

func (m *memoryWeChatStore) UpdateWeChatUserPollState(_ context.Context, userID int64, cursor string, status string, expiresAt *time.Time, pollAt *time.Time, pollErr string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.userSettings[userID]
	if !ok {
		return domain.ErrNotFound
	}
	row.PollCursor = cursor
	row.Status = status
	row.TokenExpiresAt = expiresAt
	if pollAt != nil {
		row.LastPollAt = pollAt
	}
	row.LastPollError = pollErr
	row.UpdatedAt = now
	m.userSettings[userID] = row
	return nil
}

func (m *memoryWeChatStore) UpdateWeChatUserContextToken(_ context.Context, userID int64, externalUserID string, ciphertext string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.userSettings[userID]
	if !ok {
		return domain.ErrNotFound
	}
	row.ExternalUserID = strings.TrimSpace(externalUserID)
	row.ContextTokenCiphertext = strings.TrimSpace(ciphertext)
	row.UpdatedAt = now
	m.userSettings[userID] = row
	return nil
}

func (m *memoryWeChatStore) ClearWeChatUserSettings(_ context.Context, userID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.userSettings, userID)
	return nil
}

func (m *memoryWeChatStore) MarkWeChatMessageSeen(_ context.Context, messageID string, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.seen[messageID]; exists {
		return false, nil
	}
	m.seen[messageID] = now
	return true, nil
}

func (m *memoryWeChatStore) UnmarkWeChatMessageSeen(_ context.Context, messageID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.seen, messageID)
	return nil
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
	entry := m.ledger[key]
	entry.Status = status
	entry.MessageID = messageID
	entry.UpdatedAt = now
	m.ledger[key] = entry
	return nil
}

func (m *memoryWeChatStore) PruneWeChatSendLedger(_ context.Context, _ time.Time) error { return nil }

func (m *memoryWeChatStore) UpsertWeChatQuote(_ context.Context, entry domain.WeChatQuoteEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.quotes[entry.MessageID] = entry
	return nil
}

func (m *memoryWeChatStore) FindWeChatQuote(_ context.Context, messageID, svrID string) (domain.WeChatQuoteEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry, ok := m.quotes[messageID]; ok {
		return entry, nil
	}
	if svrID != "" {
		for _, entry := range m.quotes {
			if entry.SvrID == svrID {
				return entry, nil
			}
		}
	}
	return domain.WeChatQuoteEntry{}, domain.ErrNotFound
}

func (m *memoryWeChatStore) PruneWeChatQuotes(_ context.Context, _ time.Time) error { return nil }

type fakeBinderBindCall struct {
	UserID         int64
	ExternalUserID string
}

type fakeBinderDisableCall struct {
	UserID         int64
	ExternalUserID string
}

type fakeWeChatAccountBinder struct {
	mu          sync.Mutex
	inactive    map[int64]bool
	binds       []fakeBinderBindCall
	disables    []fakeBinderDisableCall
	bindErr     error
	bindEntered chan struct{}
	bindRelease chan struct{}
}

func newFakeWeChatAccountBinder() *fakeWeChatAccountBinder {
	return &fakeWeChatAccountBinder{inactive: map[int64]bool{}}
}

func (f *fakeWeChatAccountBinder) BindWeChatILinkAccount(_ context.Context, userID int64, externalUserID string) (AuthBindingResponse, error) {
	f.mu.Lock()
	entered := f.bindEntered
	release := f.bindRelease
	f.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if release != nil {
		<-release
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.binds = append(f.binds, fakeBinderBindCall{UserID: userID, ExternalUserID: externalUserID})
	if f.bindErr != nil {
		return AuthBindingResponse{}, f.bindErr
	}
	return AuthBindingResponse{}, nil
}

func (f *fakeWeChatAccountBinder) DisableWeChatILinkBinding(_ context.Context, userID int64, externalUserID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disables = append(f.disables, fakeBinderDisableCall{UserID: userID, ExternalUserID: externalUserID})
	return nil
}

func (f *fakeWeChatAccountBinder) IsUserActive(_ context.Context, userID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.inactive[userID], nil
}

func (f *fakeWeChatAccountBinder) setActive(userID int64, active bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if active {
		delete(f.inactive, userID)
		return
	}
	f.inactive[userID] = true
}

func (f *fakeWeChatAccountBinder) snapshot() ([]fakeBinderBindCall, []fakeBinderDisableCall) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeBinderBindCall(nil), f.binds...), append([]fakeBinderDisableCall(nil), f.disables...)
}

type capturedWeChatSend struct {
	Token        string
	ToUserID     string
	ContextToken string
	Text         string
}

type captureWeChatServer struct {
	srv     *httptest.Server
	mu      sync.Mutex
	sends   []capturedWeChatSend
	qrSeq   int
	qrState map[string]map[string]any
}

func newCaptureWeChatServer(t *testing.T) *captureWeChatServer {
	t.Helper()
	c := &captureWeChatServer{qrState: map[string]map[string]any{}}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			c.mu.Lock()
			c.qrSeq++
			code := "qr-" + string(rune('0'+c.qrSeq))
			c.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "qrcode": code, "qrcode_img_content": "https://liteapp.weixin.qq.com/q/" + code})
		case "/ilink/bot/get_qrcode_status":
			code := strings.TrimSpace(r.URL.Query().Get("qrcode"))
			c.mu.Lock()
			state, ok := c.qrState[code]
			c.mu.Unlock()
			if !ok {
				state = map[string]any{"ret": 0, "status": "wait"}
			}
			_ = json.NewEncoder(w).Encode(state)
		case "/ilink/bot/sendmessage":
			var body struct {
				Msg struct {
					ToUserID     string `json:"to_user_id"`
					ContextToken string `json:"context_token"`
					ItemList     []struct {
						TextItem struct {
							Text string `json:"text"`
						} `json:"text_item"`
					} `json:"item_list"`
				} `json:"msg"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			text := ""
			if len(body.Msg.ItemList) > 0 {
				text = body.Msg.ItemList[0].TextItem.Text
			}
			c.mu.Lock()
			c.sends = append(c.sends, capturedWeChatSend{
				Token:        strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "),
				ToUserID:     body.Msg.ToUserID,
				ContextToken: body.Msg.ContextToken,
				Text:         text,
			})
			count := len(c.sends)
			c.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message_id": "m-" + string(rune('a'+count))})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *captureWeChatServer) setQRState(code string, state map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.qrState[code] = state
}

func (c *captureWeChatServer) snapshot() []capturedWeChatSend {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]capturedWeChatSend(nil), c.sends...)
}

func newTestWeChatService(t *testing.T, store *memoryWeChatStore, baseURL string, binder *fakeWeChatAccountBinder, now time.Time) *WeChatSettingsService {
	t.Helper()
	cfg := config.Defaults()
	cfg.WeChat.ConfigSecret = "test-wechat-secret"
	cfg.WeChat.BaseURL = baseURL
	opts := []WeChatSettingsOption{
		WithWeChatClient(wechatchannel.NewClient(wechatchannel.ClientOptions{BaseURL: baseURL, AllowLoopback: true})),
		WithWeChatNow(func() time.Time { return now }),
	}
	if binder != nil {
		opts = append(opts, WithWeChatAccountBinder(binder))
	}
	return NewWeChatSettingsService(store, cfg, opts...)
}

func seedUserWeChatSettings(t *testing.T, svc *WeChatSettingsService, store *memoryWeChatStore, userID int64, token, baseURL, externalID, contextToken, status string) {
	t.Helper()
	tokenCipher, err := svc.codec.Seal(token)
	if err != nil {
		t.Fatalf("seal token: %v", err)
	}
	ctxCipher := ""
	if contextToken != "" {
		ctxCipher, err = svc.codec.Seal(contextToken)
		if err != nil {
			t.Fatalf("seal context token: %v", err)
		}
	}
	if err := store.SaveWeChatUserSettings(context.Background(), domain.WeChatUserSettings{
		UserID: userID, Enabled: true, BotTokenCiphertext: tokenCipher, BaseURL: baseURL,
		BotID: "bot-" + token, Status: status, ExternalUserID: externalID,
		ContextTokenCiphertext: ctxCipher,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

func TestWeChatPerUserLoginSessionsAndBindWindow(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
	ctx := context.Background()

	// user2 已有绑定微信号，重新扫码后应保留并重新绑定。
	_ = store.SaveWeChatUserSettings(ctx, domain.WeChatUserSettings{
		UserID: 2, Enabled: true, BotTokenCiphertext: "old-cipher", BaseURL: server.srv.URL,
		BotID: "bot-old", Status: domain.WeChatStatusActive, ExternalUserID: "ext2@im.wechat",
		ContextTokenCiphertext: "old-ctx",
	})

	res1, err := svc.StartLogin(ctx, 1)
	if err != nil || res1.State != "wait" || res1.QRImageURI == "" {
		t.Fatalf("StartLogin(1) = %+v err=%v", res1, err)
	}
	res2, err := svc.StartLogin(ctx, 2)
	if err != nil || res2.State != "wait" || res2.QRImageURI == "" {
		t.Fatalf("StartLogin(2) = %+v err=%v", res2, err)
	}

	server.setQRState("qr-1", map[string]any{"ret": 0, "status": "confirmed", "bot_token": "tok-1", "ilink_bot_id": "bot-1"})
	server.setQRState("qr-2", map[string]any{"ret": 0, "status": "wait"})

	poll1 := waitForWeChatLoginState(t, svc, 1, "confirmed")
	if poll1.StatusDetail == nil {
		t.Fatalf("PollLoginStatus(1) missing status detail: %+v", poll1)
	}
	poll2, err := svc.PollLoginStatus(ctx, 2, "")
	if err != nil || poll2.State != "wait" {
		t.Fatalf("PollLoginStatus(2) should stay independent wait: %+v err=%v", poll2, err)
	}

	settings1, err := store.GetWeChatUserSettings(ctx, 1)
	if err != nil || settings1.BotID != "bot-1" || settings1.Status != domain.WeChatStatusWaitingBind {
		t.Fatalf("user1 settings = %+v err=%v", settings1, err)
	}
	if _, err := store.GetWeChatUserSettings(ctx, 2); err == nil {
		_ = err
	}
	if poll1.StatusDetail.BindWindowOpen != true {
		t.Fatalf("user1 bind window should be open: %+v", poll1.StatusDetail)
	}

	server.setQRState("qr-2", map[string]any{"ret": 0, "status": "confirmed", "bot_token": "tok-2", "ilink_bot_id": "bot-2"})
	poll2 = waitForWeChatLoginState(t, svc, 2, "confirmed")
	settings2, err := store.GetWeChatUserSettings(ctx, 2)
	if err != nil || settings2.BotID != "bot-2" || settings2.ExternalUserID != "ext2@im.wechat" || settings2.Status != domain.WeChatStatusActive {
		t.Fatalf("user2 settings = %+v err=%v", settings2, err)
	}
	token1, _ := svc.codec.Open(settings1.BotTokenCiphertext)
	token2, _ := svc.codec.Open(settings2.BotTokenCiphertext)
	if token1 != "tok-1" || token2 != "tok-2" {
		t.Fatalf("per-user tokens mixed: user1=%q user2=%q", token1, token2)
	}
	binds, _ := binder.snapshot()
	if len(binds) != 1 || binds[0].UserID != 2 || binds[0].ExternalUserID != "ext2@im.wechat" {
		t.Fatalf("expected binder bind for existing user2 external id, got %+v", binds)
	}

	// user1 在绑定窗口内发送首条消息，自动绑定到 user1。
	dispatched := []WeChatInboundDispatch{}
	err = svc.handlePollBatch(ctx, 1, wechatchannel.PollBatch{
		Events: []wechatchannel.InboundEvent{{
			MessageID: "m-bind-1", ExternalUserID: "ext1@im.wechat", ContextToken: "ctx-1", Text: "hello",
		}},
	}, func(_ context.Context, d WeChatInboundDispatch) error {
		dispatched = append(dispatched, d)
		return nil
	})
	if err != nil {
		t.Fatalf("handlePollBatch bind error: %v", err)
	}
	if len(dispatched) != 0 {
		t.Fatalf("bind window welcome event must not reach agent: %+v", dispatched)
	}
	settings1, err = store.GetWeChatUserSettings(ctx, 1)
	if err != nil || settings1.ExternalUserID != "ext1@im.wechat" || settings1.Status != domain.WeChatStatusActive {
		t.Fatalf("user1 settings after bind = %+v err=%v", settings1, err)
	}
	ctxCipher, err := svc.codec.Open(settings1.ContextTokenCiphertext)
	if err != nil || ctxCipher != "ctx-1" {
		t.Fatalf("user1 context token = %q err=%v", ctxCipher, err)
	}
	binds, _ = binder.snapshot()
	if len(binds) != 2 || binds[1].UserID != 1 || binds[1].ExternalUserID != "ext1@im.wechat" {
		t.Fatalf("expected bind call for user1, got %+v", binds)
	}
	sends := server.snapshot()
	if len(sends) < 2 {
		t.Fatalf("expected welcome sends, got %+v", sends)
	}
	for _, send := range sends {
		if send.ToUserID != "ext1@im.wechat" || send.Token != "tok-1" || send.ContextToken != "ctx-1" {
			t.Fatalf("welcome send used wrong user settings: %+v", send)
		}
	}
}

func TestWeChatPerUserInboundOutboundIsolation(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server1 := newCaptureWeChatServer(t)
	server2 := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	cfg := config.Defaults()
	cfg.WeChat.ConfigSecret = "test-wechat-secret"
	cfg.WeChat.BaseURL = server1.srv.URL
	svc := NewWeChatSettingsService(store, cfg,
		WithWeChatClient(wechatchannel.NewClient(wechatchannel.ClientOptions{BaseURL: server1.srv.URL, AllowLoopback: true})),
		WithWeChatNow(func() time.Time { return now }),
		WithWeChatAccountBinder(binder),
	)
	ctx := context.Background()
	seedUserWeChatSettings(t, svc, store, 1, "tok-user-1", server1.srv.URL, "ext1@im.wechat", "ctx-init-1", domain.WeChatStatusActive)
	seedUserWeChatSettings(t, svc, store, 2, "tok-user-2", server2.srv.URL, "ext2@im.wechat", "ctx-init-2", domain.WeChatStatusActive)

	var dispatched []WeChatInboundDispatch
	handler := func(_ context.Context, d WeChatInboundDispatch) error {
		dispatched = append(dispatched, d)
		return nil
	}

	// 用户1 的 poller 收到属于用户2 的微信号消息必须丢弃。
	err := svc.handlePollBatch(ctx, 1, wechatchannel.PollBatch{
		Events: []wechatchannel.InboundEvent{{MessageID: "cross-1", ExternalUserID: "ext2@im.wechat", ContextToken: "ctx-evil", Text: "cross"}},
	}, handler)
	if err != nil {
		t.Fatalf("handlePollBatch cross error: %v", err)
	}
	if len(dispatched) != 0 {
		t.Fatalf("cross-user inbound leaked to agent: %+v", dispatched)
	}
	settings1, _ := store.GetWeChatUserSettings(ctx, 1)
	ctx1, _ := svc.codec.Open(settings1.ContextTokenCiphertext)
	if ctx1 != "ctx-init-1" {
		t.Fatalf("cross-user message must not update context token: %q", ctx1)
	}

	// 各自匹配的消息分别进入各自 Agent，并更新各自 context token。
	for _, tc := range []struct {
		userID int64
		event  wechatchannel.InboundEvent
	}{
		{1, wechatchannel.InboundEvent{MessageID: "m-1", ExternalUserID: "ext1@im.wechat", ContextToken: "ctx-new-1", Text: "hello 1"}},
		{2, wechatchannel.InboundEvent{MessageID: "m-2", ExternalUserID: "ext2@im.wechat", ContextToken: "ctx-new-2", Text: "hello 2"}},
	} {
		if err := svc.handlePollBatch(ctx, tc.userID, wechatchannel.PollBatch{Events: []wechatchannel.InboundEvent{tc.event}}, handler); err != nil {
			t.Fatalf("handlePollBatch user %d error: %v", tc.userID, err)
		}
	}
	if len(dispatched) != 2 || dispatched[0].UserID != 1 || dispatched[1].UserID != 2 {
		t.Fatalf("dispatched user isolation broken: %+v", dispatched)
	}
	settings1, _ = store.GetWeChatUserSettings(ctx, 1)
	settings2, _ := store.GetWeChatUserSettings(ctx, 2)
	ctx1, _ = svc.codec.Open(settings1.ContextTokenCiphertext)
	ctx2, _ := svc.codec.Open(settings2.ContextTokenCiphertext)
	if ctx1 != "ctx-new-1" || ctx2 != "ctx-new-2" {
		t.Fatalf("context tokens not isolated: user1=%q user2=%q", ctx1, ctx2)
	}

	if _, count, err := svc.SendProactive(ctx, 1, "", "p-1", "push user 1"); err != nil || count != 1 {
		t.Fatalf("SendProactive user1 count=%d err=%v", count, err)
	}
	if _, count, err := svc.SendProactive(ctx, 2, "", "p-2", "push user 2"); err != nil || count != 1 {
		t.Fatalf("SendProactive user2 count=%d err=%v", count, err)
	}
	sends1 := server1.snapshot()
	sends2 := server2.snapshot()
	if len(sends1) != 1 || sends1[0].Token != "tok-user-1" || sends1[0].ToUserID != "ext1@im.wechat" || sends1[0].ContextToken != "ctx-new-1" {
		t.Fatalf("user1 send isolation broken: %+v", sends1)
	}
	if len(sends2) != 1 || sends2[0].Token != "tok-user-2" || sends2[0].ToUserID != "ext2@im.wechat" || sends2[0].ContextToken != "ctx-new-2" {
		t.Fatalf("user2 send isolation broken: %+v", sends2)
	}

	// 用户1 显式指定用户2 的微信号必须被拒绝。
	if _, _, err := svc.SendProactive(ctx, 1, "ext2@im.wechat", "p-cross", "cross"); err == nil {
		t.Fatal("expected cross-user target rejection")
	}
	if len(server2.snapshot()) != 1 {
		t.Fatal("cross-user proactive send leaked to user2")
	}

	// 未配置用户绝不回落给其他用户。
	if _, _, err := svc.SendProactive(ctx, 3, "", "p-3", "unbound"); err == nil || !errors.Is(err, ErrWeChatNotBound) || !errors.Is(err, ErrWeChatUnavailable) {
		t.Fatalf("expected unbound error, got %v", err)
	}
	if len(server1.snapshot()) != 1 || len(server2.snapshot()) != 1 {
		t.Fatal("unbound user send leaked to another user")
	}

	// 停用账号：入站跳过，主动发送拒绝。
	binder.setActive(2, false)
	before := len(dispatched)
	if err := svc.handlePollBatch(ctx, 2, wechatchannel.PollBatch{
		Events: []wechatchannel.InboundEvent{{MessageID: "m-inactive", ExternalUserID: "ext2@im.wechat", Text: "blocked"}},
	}, handler); err != nil {
		t.Fatalf("inactive handlePollBatch error: %v", err)
	}
	if len(dispatched) != before {
		t.Fatal("inactive user inbound must not reach agent")
	}
	if _, _, err := svc.SendProactive(ctx, 2, "", "p-inactive", "blocked"); !errors.Is(err, ErrWeChatUserInactive) {
		t.Fatalf("expected inactive user error, got %v", err)
	}
	if len(server2.snapshot()) != 1 {
		t.Fatal("inactive user send must not hit network")
	}
}

func waitForSignal(t *testing.T, ch <-chan string, want string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	var got []string
	for {
		select {
		case token := <-ch:
			got = append(got, token)
			if token == want {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %q, got %v", want, got)
		}
	}
}

func newBlockingPollServer(t *testing.T) (*httptest.Server, chan string, chan string) {
	t.Helper()
	tokenCh := make(chan string, 8)
	cancelCh := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ilink/bot/getupdates" {
			http.NotFound(w, r)
			return
		}
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case tokenCh <- token:
		default:
		}
		<-r.Context().Done()
		select {
		case cancelCh <- token:
		default:
		}
	}))
	t.Cleanup(srv.Close)
	return srv, tokenCh, cancelCh
}

func TestWeChatDynamicMultiUserPollers(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	srv1, tokens1, canceled1 := newBlockingPollServer(t)
	srv2, tokens2, canceled2 := newBlockingPollServer(t)
	cfg := config.Defaults()
	cfg.WeChat.ConfigSecret = "test-wechat-secret"
	cfg.WeChat.BaseURL = srv1.URL
	svc := NewWeChatSettingsService(store, cfg,
		WithWeChatClient(wechatchannel.NewClient(wechatchannel.ClientOptions{BaseURL: srv1.URL, AllowLoopback: true})),
		WithWeChatNow(func() time.Time { return now }),
		WithWeChatAccountBinder(binder),
	)
	ctx := context.Background()
	seedUserWeChatSettings(t, svc, store, 1, "tok-1", srv1.URL, "ext1@im.wechat", "", domain.WeChatStatusActive)
	seedUserWeChatSettings(t, svc, store, 2, "tok-2", srv2.URL, "ext2@im.wechat", "", domain.WeChatStatusActive)

	runCtx, cancelRun := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.RunPoll(runCtx, nil, nil)
	}()

	waitForSignal(t, tokens1, "tok-1")
	waitForSignal(t, tokens2, "tok-2")

	// 停用 user1 渠道：立即取消其 poller。
	row1, _ := store.GetWeChatUserSettings(ctx, 1)
	row1.Enabled = false
	row1.Status = domain.WeChatStatusDisabled
	_ = store.SaveWeChatUserSettings(ctx, row1)
	svc.notifyReload()
	waitForSignal(t, canceled1, "tok-1")

	// user2 更换 token：取消旧 poller 并以新 token 拉起新 poller。
	row2, _ := store.GetWeChatUserSettings(ctx, 2)
	newCipher, _ := svc.codec.Seal("tok-2b")
	row2.BotTokenCiphertext = newCipher
	_ = store.SaveWeChatUserSettings(ctx, row2)
	svc.notifyReload()
	waitForSignal(t, canceled2, "tok-2")
	waitForSignal(t, tokens2, "tok-2b")

	// 账号停用：取消 user2 的 poller。
	binder.setActive(2, false)
	svc.notifyReload()
	waitForSignal(t, canceled2, "tok-2b")

	cancelRun()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("RunPoll did not stop after context cancellation")
	}
}

func TestWeChatClearAndUnbindUser(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
	ctx := context.Background()
	seedUserWeChatSettings(t, svc, store, 4, "tok-4", server.srv.URL, "ext4@im.wechat", "ctx-4", domain.WeChatStatusActive)

	status, err := svc.UnbindUser(ctx, 4)
	if err != nil || status.ExternalUserID != "" || status.Status != domain.WeChatStatusWaitingBind {
		t.Fatalf("UnbindUser = %+v err=%v", status, err)
	}
	settings, err := store.GetWeChatUserSettings(ctx, 4)
	if err != nil || settings.ExternalUserID != "" || settings.ContextTokenCiphertext != "" || settings.Status != domain.WeChatStatusWaitingBind {
		t.Fatalf("settings after unbind = %+v err=%v", settings, err)
	}
	_, disables := binder.snapshot()
	if len(disables) != 1 || disables[0].UserID != 4 || disables[0].ExternalUserID != "ext4@im.wechat" {
		t.Fatalf("disable binding calls = %+v", disables)
	}

	status, err = svc.ClearLogin(ctx, 4)
	if err != nil || status.Configured || status.Status != domain.WeChatStatusUnconfigured {
		t.Fatalf("ClearLogin = %+v err=%v", status, err)
	}
	if _, err := store.GetWeChatUserSettings(ctx, 4); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected cleared user settings, got %v", err)
	}

	// 普通用户也可通过 SendTestPush 走自己的通道，未绑定时不发送。
	seedUserWeChatSettings(t, svc, store, 5, "tok-5", server.srv.URL, "ext5@im.wechat", "ctx-5", domain.WeChatStatusActive)
	if err := svc.SendTestPush(ctx, 5, "self test"); err != nil {
		t.Fatalf("SendTestPush error: %v", err)
	}
	sends := server.snapshot()
	if len(sends) != 1 || sends[0].Token != "tok-5" || sends[0].ToUserID != "ext5@im.wechat" || sends[0].Text != "self test" {
		t.Fatalf("test push send = %+v", sends)
	}
	_ = notifier.ChannelSendResult{}
}

type wechatTimeoutPollRoundTripper struct {
	base http.RoundTripper
}

func (t wechatTimeoutPollRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.HasSuffix(req.URL.Path, "/ilink/bot/get_qrcode_status") {
		return nil, context.DeadlineExceeded
	}
	if t.base != nil {
		return t.base.RoundTrip(req)
	}
	return http.DefaultTransport.RoundTrip(req)
}

func TestWeChatPollLoginStatusTimeoutKeepsWaiting(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	cfg := config.Defaults()
	cfg.WeChat.ConfigSecret = "test-wechat-secret"
	cfg.WeChat.BaseURL = server.srv.URL
	client := wechatchannel.NewClient(wechatchannel.ClientOptions{
		BaseURL:       server.srv.URL,
		AllowLoopback: true,
		PollClient:    &http.Client{Transport: wechatTimeoutPollRoundTripper{base: http.DefaultTransport}},
	})
	svc := NewWeChatSettingsService(store, cfg,
		WithWeChatClient(client),
		WithWeChatNow(func() time.Time { return now }),
	)
	ctx := context.Background()
	login, err := svc.StartLogin(ctx, 9)
	if err != nil || login.State != "wait" {
		t.Fatalf("StartLogin error=%v res=%+v", err, login)
	}
	t.Cleanup(func() { _, _ = svc.ClearLogin(context.Background(), 9) })
	poll, err := svc.PollLoginStatus(ctx, 9, "")
	if err != nil {
		t.Fatalf("PollLoginStatus timeout must not return error: %v", err)
	}
	if poll.State != "wait" || poll.Error != "" || poll.QRImageURI != login.QRImageURI || poll.ExpiresAt == "" {
		t.Fatalf("unexpected timeout poll response: %+v", poll)
	}
}

func TestWeChatPollLoginStatusEmptyStatusKeepsWait(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	svc := newTestWeChatService(t, store, server.srv.URL, newFakeWeChatAccountBinder(), now)
	ctx := context.Background()
	login, err := svc.StartLogin(ctx, 9)
	if err != nil || login.State != "wait" {
		t.Fatalf("StartLogin error=%v res=%+v", err, login)
	}
	t.Cleanup(func() { _, _ = svc.ClearLogin(context.Background(), 9) })
	svc.loginMu.Lock()
	qrCode := svc.loginSessions[9].QRCode
	svc.loginMu.Unlock()
	server.setQRState(qrCode, map[string]any{"ret": 0})
	poll, err := svc.PollLoginStatus(ctx, 9, "")
	if err != nil || poll.State != "wait" {
		t.Fatalf("PollLoginStatus empty status = %+v err=%v", poll, err)
	}
	svc.loginMu.Lock()
	sessionStatus := svc.loginSessions[9].Status
	svc.loginMu.Unlock()
	if sessionStatus != "wait" {
		t.Fatalf("session status overwritten to %q", sessionStatus)
	}
}

func TestWeChatBindWindowFallbackAfterRestart(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
	ctx := context.Background()
	tokenCipher, err := svc.codec.Seal("tok-restart")
	if err != nil {
		t.Fatalf("seal token: %v", err)
	}
	loginAt := now.Add(-2 * time.Minute)
	if err := store.SaveWeChatUserSettings(ctx, domain.WeChatUserSettings{
		UserID: 7, Enabled: true, BotTokenCiphertext: tokenCipher, BaseURL: server.srv.URL,
		BotID: "bot-7", Status: domain.WeChatStatusWaitingBind, LoginAt: &loginAt,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	// 模拟服务重启后内存 bindWindows 丢失，数据库中的 waiting_bind 仍应打开绑定窗口。
	restarted := newTestWeChatService(t, store, server.srv.URL, binder, now)
	status, err := restarted.UserStatus(ctx, 7)
	if err != nil {
		t.Fatalf("UserStatus error: %v", err)
	}
	wantExpiresAt := loginAt.Add(wechatBindWindowTTL).UTC().Format(time.RFC3339)
	if !status.BindWindowOpen || status.BindWindowExpiresAt != wantExpiresAt {
		t.Fatalf("restart bind window = open %v expires %q, want %q", status.BindWindowOpen, status.BindWindowExpiresAt, wantExpiresAt)
	}
	dispatched := []WeChatInboundDispatch{}
	if err := restarted.handlePollBatch(ctx, 7, wechatchannel.PollBatch{
		Events: []wechatchannel.InboundEvent{{
			MessageID: "m-restart-bind", ExternalUserID: "ext7@im.wechat", ContextToken: "ctx-7", Text: "hello",
		}},
	}, func(_ context.Context, d WeChatInboundDispatch) error {
		dispatched = append(dispatched, d)
		return nil
	}); err != nil {
		t.Fatalf("handlePollBatch error: %v", err)
	}
	if len(dispatched) != 0 {
		t.Fatalf("bind window event must not reach agent: %+v", dispatched)
	}
	settings, err := store.GetWeChatUserSettings(ctx, 7)
	if err != nil || settings.ExternalUserID != "ext7@im.wechat" || settings.Status != domain.WeChatStatusActive {
		t.Fatalf("settings after restart bind = %+v err=%v", settings, err)
	}
	binds, _ := binder.snapshot()
	if len(binds) != 1 || binds[0].UserID != 7 || binds[0].ExternalUserID != "ext7@im.wechat" {
		t.Fatalf("binder calls = %+v", binds)
	}
	status, err = restarted.UserStatus(ctx, 7)
	if err != nil || status.BindWindowOpen {
		t.Fatalf("bind window should close after bind: %+v err=%v", status, err)
	}
}

func TestWeChatUnbindUserClearsLoginAtAndClosesBindWindow(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
	ctx := context.Background()
	tokenCipher, err := svc.codec.Seal("tok-login-at")
	if err != nil {
		t.Fatalf("seal token: %v", err)
	}
	loginAt := now
	if err := store.SaveWeChatUserSettings(ctx, domain.WeChatUserSettings{
		UserID: 4, Enabled: true, BotTokenCiphertext: tokenCipher, BaseURL: server.srv.URL,
		BotID: "bot-4", Status: domain.WeChatStatusWaitingBind, ExternalUserID: "ext4@im.wechat",
		ContextTokenCiphertext: "ctx-4", LoginAt: &loginAt, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	status, err := svc.UnbindUser(ctx, 4)
	if err != nil || status.BindWindowOpen || status.Status != domain.WeChatStatusWaitingBind {
		t.Fatalf("UnbindUser status = %+v err=%v", status, err)
	}
	settings, err := store.GetWeChatUserSettings(ctx, 4)
	if err != nil || settings.LoginAt != nil || settings.ExternalUserID != "" || settings.ContextTokenCiphertext != "" {
		t.Fatalf("settings after unbind = %+v err=%v", settings, err)
	}
	restarted := newTestWeChatService(t, store, server.srv.URL, binder, now)
	restartedStatus, err := restarted.UserStatus(ctx, 4)
	if err != nil || restartedStatus.BindWindowOpen {
		t.Fatalf("bind window must stay closed after restart: %+v err=%v", restartedStatus, err)
	}
}

func TestWeChatBindIdempotencyKeysRemainUniqueAfterUnbind(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
	ctx := context.Background()
	tokenCipher, err := svc.codec.Seal("tok-rebind")
	if err != nil {
		t.Fatalf("seal token: %v", err)
	}
	loginAt := now
	if err := store.SaveWeChatUserSettings(ctx, domain.WeChatUserSettings{
		UserID: 1, Enabled: true, BotTokenCiphertext: tokenCipher, BaseURL: server.srv.URL,
		BotID: "bot-1", Status: domain.WeChatStatusWaitingBind, LoginAt: &loginAt, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	handle := func(messageID string) {
		t.Helper()
		if err := svc.handlePollBatch(ctx, 1, wechatchannel.PollBatch{
			Events: []wechatchannel.InboundEvent{{
				MessageID: messageID, ExternalUserID: "ext-rebind@im.wechat", ContextToken: "ctx-rebind", Text: "bind",
			}},
		}, nil); err != nil {
			t.Fatalf("handlePollBatch(%s) error: %v", messageID, err)
		}
	}
	handle("bind-event-1")
	if sends := server.snapshot(); len(sends) != 2 {
		t.Fatalf("first bind sends = %d, want 2", len(sends))
	}
	if _, err := svc.UnbindUser(ctx, 1); err != nil {
		t.Fatalf("UnbindUser error: %v", err)
	}
	if _, err := svc.OpenBindWindow(ctx, 1); err != nil {
		t.Fatalf("OpenBindWindow error: %v", err)
	}
	handle("bind-event-2")
	if sends := server.snapshot(); len(sends) != 4 {
		t.Fatalf("rebind sends = %d, want 4", len(sends))
	}
	store.mu.Lock()
	welcomeKeys := make([]string, 0, 4)
	for key := range store.ledger {
		if strings.Contains(key, "bind-welcome-1:") || strings.Contains(key, "bind-welcome-2:") {
			welcomeKeys = append(welcomeKeys, key)
		}
	}
	store.mu.Unlock()
	if len(welcomeKeys) != 4 {
		t.Fatalf("welcome ledger keys = %v, want 4 distinct entries", welcomeKeys)
	}
	joined := strings.Join(welcomeKeys, "\n")
	if !strings.Contains(joined, "bind-event-1") || !strings.Contains(joined, "bind-event-2") {
		t.Fatalf("welcome ledger keys missing bind event nonce: %v", welcomeKeys)
	}
}

func TestWeChatWatchLoginSessionStepReleasesLoginMuDuringCompleteLogin(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
	ctx := context.Background()
	seedUserWeChatSettings(t, svc, store, 6, "tok-old", server.srv.URL, "ext6@im.wechat", "ctx-old", domain.WeChatStatusActive)

	binder.mu.Lock()
	binder.bindEntered = make(chan struct{}, 1)
	binder.bindRelease = make(chan struct{})
	binder.mu.Unlock()
	var releaseOnce sync.Once
	releaseBind := func() {
		releaseOnce.Do(func() { close(binder.bindRelease) })
	}
	defer releaseBind()

	server.setQRState("qr-1", map[string]any{"ret": 0, "status": "confirmed", "bot_token": "tok-new", "ilink_bot_id": "bot-new"})
	if _, err := svc.StartLogin(ctx, 6); err != nil {
		t.Fatalf("StartLogin error: %v", err)
	}
	select {
	case <-binder.bindEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("completeLogin did not reach binder call")
	}

	lockAcquired := make(chan struct{})
	go func() {
		svc.loginMu.Lock()
		close(lockAcquired)
		svc.loginMu.Unlock()
	}()
	select {
	case <-lockAcquired:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("loginMu must be released while completeLogin performs DB and binder work")
	}
	releaseBind()
	waitForWeChatLoginState(t, svc, 6, "confirmed")
}

func TestWeChatHandlePollBatchHandlerFailureRollsBackSeenAndCursor(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
	ctx := context.Background()
	seedUserWeChatSettings(t, svc, store, 8, "tok-8", server.srv.URL, "ext8@im.wechat", "ctx-8", domain.WeChatStatusActive)

	var logBuf bytes.Buffer
	originalLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	defer slog.SetDefault(originalLogger)

	calls := 0
	handler := func(_ context.Context, _ WeChatInboundDispatch) error {
		calls++
		if calls == 1 {
			return errors.New("transient handler failure")
		}
		return nil
	}
	batch := wechatchannel.PollBatch{
		NewCursor: "cursor-1",
		Events: []wechatchannel.InboundEvent{{
			MessageID: "m-retry", ExternalUserID: "ext8@im.wechat", Text: "hello",
		}},
	}
	if err := svc.handlePollBatch(ctx, 8, batch, handler); err != nil {
		t.Fatalf("first handlePollBatch error: %v", err)
	}
	settings, err := store.GetWeChatUserSettings(ctx, 8)
	if err != nil || settings.PollCursor != "" {
		t.Fatalf("cursor advanced despite handler failure: %+v err=%v", settings, err)
	}
	store.mu.Lock()
	_, stillSeen := store.seen[wechatUserScopedID(8, "m-retry")]
	store.mu.Unlock()
	if stillSeen {
		t.Fatal("failed handler message must be removed from seen table for retry")
	}
	if !strings.Contains(logBuf.String(), "wechat inbound handler failed") || !strings.Contains(logBuf.String(), "transient handler failure") {
		t.Fatalf("handler failure was not logged: %s", logBuf.String())
	}

	if err := svc.handlePollBatch(ctx, 8, batch, handler); err != nil {
		t.Fatalf("retry handlePollBatch error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("handler calls = %d, want 2", calls)
	}
	settings, err = store.GetWeChatUserSettings(ctx, 8)
	if err != nil || settings.PollCursor != "cursor-1" {
		t.Fatalf("cursor after successful retry = %+v err=%v", settings, err)
	}
	store.mu.Lock()
	_, seen := store.seen[wechatUserScopedID(8, "m-retry")]
	store.mu.Unlock()
	if !seen {
		t.Fatal("successful handler message must be marked seen")
	}
}

func waitForWeChatLoginState(t *testing.T, svc *WeChatSettingsService, userID int64, want string) WeChatLoginSessionResponse {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var last WeChatLoginSessionResponse
	for time.Now().Before(deadline) {
		resp, err := svc.PollLoginStatus(context.Background(), userID, "")
		if err != nil {
			t.Fatalf("PollLoginStatus(%d) error: %v", userID, err)
		}
		last = resp
		if resp.State == want {
			return resp
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("PollLoginStatus(%d) state = %q, want %q (last=%+v)", userID, last.State, want, last)
	return WeChatLoginSessionResponse{}
}

func TestWeChatLoginWatcherConfirmsWithoutFrontendPolling(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
	ctx := context.Background()

	login, err := svc.StartLogin(ctx, 9)
	if err != nil || login.State != "wait" {
		t.Fatalf("StartLogin error=%v res=%+v", err, login)
	}
	t.Cleanup(func() { _, _ = svc.ClearLogin(context.Background(), 9) })
	svc.loginMu.Lock()
	qrCode := svc.loginSessions[9].QRCode
	svc.loginMu.Unlock()
	server.setQRState(qrCode, map[string]any{"ret": 0, "status": "confirmed", "bot_token": "tok-watch", "ilink_bot_id": "bot-watch"})

	deadline := time.Now().Add(2 * time.Second)
	var settings domain.WeChatUserSettings
	for {
		settings, err = store.GetWeChatUserSettings(ctx, 9)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("watcher did not persist wechat settings without PollLoginStatus: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if settings.BotID != "bot-watch" || settings.Status != domain.WeChatStatusWaitingBind || settings.ExternalUserID != "" {
		t.Fatalf("settings after watcher confirm = %+v", settings)
	}
	token, err := svc.codec.Open(settings.BotTokenCiphertext)
	if err != nil || token != "tok-watch" {
		t.Fatalf("stored bot token mismatch err=%v", err)
	}
	select {
	case <-svc.reloadCh:
	case <-time.After(time.Second):
		t.Fatal("watcher did not notify reload")
	}
	select {
	case <-svc.syncCh:
	case <-time.After(time.Second):
		t.Fatal("watcher did not notify poller sync")
	}
	resp, err := svc.PollLoginStatus(ctx, 9, "")
	if err != nil || resp.State != "confirmed" || resp.StatusDetail == nil || !resp.StatusDetail.BindWindowOpen {
		t.Fatalf("PollLoginStatus after watcher confirm = %+v err=%v", resp, err)
	}
}

func TestWeChatLoginWatcherCanceledByReplaceAndClear(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
	ctx := context.Background()

	if _, err := svc.StartLogin(ctx, 5); err != nil {
		t.Fatalf("first StartLogin error: %v", err)
	}
	svc.loginMu.Lock()
	oldSession := svc.loginSessions[5]
	svc.loginMu.Unlock()

	if _, err := svc.StartLogin(ctx, 5); err != nil {
		t.Fatalf("second StartLogin error: %v", err)
	}
	select {
	case <-oldSession.done:
	case <-time.After(time.Second):
		t.Fatal("old login watcher was not canceled after replacing session")
	}
	svc.loginMu.Lock()
	current := svc.loginSessions[5]
	svc.loginMu.Unlock()
	if current == nil || current == oldSession {
		t.Fatalf("expected replaced login session, current=%p old=%p", current, oldSession)
	}

	if _, err := svc.ClearLogin(ctx, 5); err != nil {
		t.Fatalf("ClearLogin error: %v", err)
	}
	select {
	case <-current.done:
	case <-time.After(time.Second):
		t.Fatal("login watcher was not canceled by ClearLogin")
	}
	svc.loginMu.Lock()
	_, exists := svc.loginSessions[5]
	svc.loginMu.Unlock()
	if exists {
		t.Fatal("login session still present after ClearLogin")
	}
}

func TestWeChatPollLoginStatusTimeoutAfterExpiry(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	server := newCaptureWeChatServer(t)
	store := newMemoryWeChatStore()
	binder := newFakeWeChatAccountBinder()
	svc := newTestWeChatService(t, store, server.srv.URL, binder, now)
	ctx := context.Background()
	if _, err := svc.StartLogin(ctx, 5); err != nil {
		t.Fatalf("StartLogin error: %v", err)
	}
	svc.loginMu.Lock()
	session := svc.loginSessions[5]
	session.ExpiresAt = now.Add(-time.Second)
	svc.loginMu.Unlock()
	resp, err := svc.PollLoginStatus(ctx, 5, "")
	if err != nil || resp.State != "timeout" || resp.Error == "" {
		t.Fatalf("PollLoginStatus expired = %+v err=%v", resp, err)
	}
	select {
	case <-session.done:
	case <-time.After(time.Second):
		t.Fatal("expired login watcher did not stop")
	}
}
