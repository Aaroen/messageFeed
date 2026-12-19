package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	wechatchannel "messagefeed/internal/channel/wechat"
	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/service"
)

type fakeWeChatHandlerStore struct {
	mu           sync.Mutex
	userSettings map[int64]domain.WeChatUserSettings
	contacts     map[string]domain.WeChatContact
	seen         map[string]time.Time
	ledger       map[string]domain.WeChatSendLedgerEntry
	quotes       map[string]domain.WeChatQuoteEntry
}

func newFakeWeChatHandlerStore() *fakeWeChatHandlerStore {
	return &fakeWeChatHandlerStore{
		userSettings: map[int64]domain.WeChatUserSettings{},
		contacts:     map[string]domain.WeChatContact{},
		seen:         map[string]time.Time{},
		ledger:       map[string]domain.WeChatSendLedgerEntry{},
		quotes:       map[string]domain.WeChatQuoteEntry{},
	}
}

func (m *fakeWeChatHandlerStore) GetWeChatUserSettings(_ context.Context, userID int64) (domain.WeChatUserSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.userSettings[userID]
	if !ok {
		return domain.WeChatUserSettings{}, domain.ErrNotFound
	}
	return row, nil
}

func (m *fakeWeChatHandlerStore) ListActiveWeChatUserSettings(_ context.Context) ([]domain.WeChatUserSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.WeChatUserSettings, 0)
	for _, row := range m.userSettings {
		if row.Enabled && strings.TrimSpace(row.BotTokenCiphertext) != "" {
			out = append(out, row)
		}
	}
	return out, nil
}

func (m *fakeWeChatHandlerStore) SaveWeChatUserSettings(_ context.Context, settings domain.WeChatUserSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.userSettings[settings.UserID] = settings
	return nil
}

func (m *fakeWeChatHandlerStore) UpdateWeChatUserPollState(_ context.Context, userID int64, cursor string, status string, expiresAt *time.Time, pollAt *time.Time, pollErr string, now time.Time) error {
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

func (m *fakeWeChatHandlerStore) UpdateWeChatUserContextToken(_ context.Context, userID int64, externalUserID string, ciphertext string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.userSettings[userID]
	if !ok {
		return domain.ErrNotFound
	}
	row.ExternalUserID = externalUserID
	row.ContextTokenCiphertext = ciphertext
	row.UpdatedAt = now
	m.userSettings[userID] = row
	return nil
}

func (m *fakeWeChatHandlerStore) ClearWeChatUserSettings(_ context.Context, userID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.userSettings, userID)
	return nil
}

func (m *fakeWeChatHandlerStore) GetWeChatContact(_ context.Context, externalUserID string) (domain.WeChatContact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	contact, ok := m.contacts[externalUserID]
	if !ok {
		return domain.WeChatContact{}, domain.ErrNotFound
	}
	return contact, nil
}

func (m *fakeWeChatHandlerStore) UpsertWeChatContact(_ context.Context, contact domain.WeChatContact) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.contacts[contact.ExternalUserID] = contact
	return nil
}

func (m *fakeWeChatHandlerStore) DeleteWeChatContact(_ context.Context, externalUserID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.contacts, externalUserID)
	return nil
}

func (m *fakeWeChatHandlerStore) MarkWeChatMessageSeen(_ context.Context, messageID string, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.seen[messageID]; ok {
		return false, nil
	}
	m.seen[messageID] = now
	return true, nil
}

func (m *fakeWeChatHandlerStore) PruneWeChatSeenMessages(_ context.Context, _ int) error { return nil }

func (m *fakeWeChatHandlerStore) ReserveWeChatSendLedger(_ context.Context, entry domain.WeChatSendLedgerEntry) (domain.WeChatSendLedgerEntry, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.ledger[entry.IdempotencyKey]; ok {
		return existing, false, nil
	}
	entry.Status = domain.WeChatSendStatusIntent
	m.ledger[entry.IdempotencyKey] = entry
	return entry, true, nil
}

func (m *fakeWeChatHandlerStore) UpdateWeChatSendLedger(_ context.Context, key, status, messageID string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.ledger[key]
	entry.Status = status
	entry.MessageID = messageID
	entry.UpdatedAt = now
	m.ledger[key] = entry
	return nil
}

func (m *fakeWeChatHandlerStore) PruneWeChatSendLedger(_ context.Context, _ time.Time) error {
	return nil
}

func (m *fakeWeChatHandlerStore) UpsertWeChatQuote(_ context.Context, entry domain.WeChatQuoteEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.quotes[entry.MessageID] = entry
	return nil
}

func (m *fakeWeChatHandlerStore) FindWeChatQuote(_ context.Context, messageID, _ string) (domain.WeChatQuoteEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry, ok := m.quotes[messageID]; ok {
		return entry, nil
	}
	return domain.WeChatQuoteEntry{}, domain.ErrNotFound
}

func (m *fakeWeChatHandlerStore) PruneWeChatQuotes(_ context.Context, _ time.Time) error { return nil }

func TestWeChatUserRoutesForMemberAndOwnerAdminCompatibility(t *testing.T) {
	var mu sync.Mutex
	var sentTo []string
	wechatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "qrcode": "qr-1", "qrcode_img_content": "https://liteapp.weixin.qq.com/q/test"})
		case "/ilink/bot/get_qrcode_status":
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "status": "confirmed", "bot_token": "tok-1", "ilink_bot_id": "bot-1"})
		case "/ilink/bot/sendmessage":
			var body struct {
				Msg struct {
					ToUserID string `json:"to_user_id"`
				} `json:"msg"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sentTo = append(sentTo, body.Msg.ToUserID)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message_id": "m-1"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer wechatSrv.Close()

	store := newFakeWeChatHandlerStore()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	cfg := config.Defaults()
	cfg.WeChat.ConfigSecret = "test-wechat-secret"
	cfg.WeChat.BaseURL = wechatSrv.URL
	svc := service.NewWeChatSettingsService(
		store,
		cfg,
		service.WithWeChatClient(wechatchannel.NewClient(wechatchannel.ClientOptions{BaseURL: wechatSrv.URL, AllowLoopback: true})),
		service.WithWeChatNow(func() time.Time { return now }),
	)

	router := newTestRouter(t, RouterOptions{
		WeChatSettingsService: svc,
		AuthService: fakeAuthEndpointService{auth: service.CurrentAuth{
			Authenticated: true,
			User:          domain.User{ID: 2, Role: domain.UserRoleUser, Status: domain.UserStatusActive},
		}},
	})
	cookie := &http.Cookie{Name: "messagefeed_session", Value: "member-session"}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/wechat/me", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET /wechat/me status=%d cache=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	var meResp struct {
		Data service.WeChatUserStatus `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &meResp); err != nil || meResp.Data.Configured || meResp.Data.Status != domain.WeChatStatusUnconfigured {
		t.Fatalf("wechat/me payload = %+v err=%v", meResp.Data, err)
	}

	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/wechat/login/start", nil)
	loginReq.AddCookie(cookie)
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("POST /wechat/login/start status=%d body=%s", loginRec.Code, loginRec.Body.String())
	}
	var loginResp struct {
		Data service.WeChatLoginSessionResponse `json:"data"`
	}
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginResp); err != nil || loginResp.Data.State != "wait" || loginResp.Data.QRImageURI == "" {
		t.Fatalf("wechat/login/start payload = %+v err=%v", loginResp.Data, err)
	}

	statusReq := httptest.NewRequest(http.MethodGet, "/api/v1/wechat/login/status", nil)
	statusReq.AddCookie(cookie)
	statusRec := httptest.NewRecorder()
	router.ServeHTTP(statusRec, statusReq)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("GET /wechat/login/status status=%d body=%s", statusRec.Code, statusRec.Body.String())
	}
	var statusResp struct {
		Data service.WeChatLoginSessionResponse `json:"data"`
	}
	if err := json.Unmarshal(statusRec.Body.Bytes(), &statusResp); err != nil || statusResp.Data.State != "confirmed" {
		t.Fatalf("wechat/login/status payload = %+v err=%v", statusResp.Data, err)
	}

	bindReq := httptest.NewRequest(http.MethodPost, "/api/v1/wechat/bind/open", nil)
	bindReq.AddCookie(cookie)
	bindRec := httptest.NewRecorder()
	router.ServeHTTP(bindRec, bindReq)
	if bindRec.Code != http.StatusOK {
		t.Fatalf("POST /wechat/bind/open status=%d body=%s", bindRec.Code, bindRec.Body.String())
	}

	toggleReq := httptest.NewRequest(http.MethodPost, "/api/v1/wechat/toggle", strings.NewReader(`{"enabled":false}`))
	toggleReq.Header.Set("Content-Type", "application/json")
	toggleReq.AddCookie(cookie)
	toggleRec := httptest.NewRecorder()
	router.ServeHTTP(toggleRec, toggleReq)
	if toggleRec.Code != http.StatusOK {
		t.Fatalf("POST /wechat/toggle status=%d body=%s", toggleRec.Code, toggleRec.Body.String())
	}
	var toggleResp struct {
		Data service.WeChatUserStatus `json:"data"`
	}
	if err := json.Unmarshal(toggleRec.Body.Bytes(), &toggleResp); err != nil || toggleResp.Data.Enabled || toggleResp.Data.Status != domain.WeChatStatusDisabled {
		t.Fatalf("toggle payload = %+v err=%v", toggleResp.Data, err)
	}
	enableReq := httptest.NewRequest(http.MethodPost, "/api/v1/wechat/toggle", strings.NewReader(`{"enabled":true}`))
	enableReq.Header.Set("Content-Type", "application/json")
	enableReq.AddCookie(cookie)
	enableRec := httptest.NewRecorder()
	router.ServeHTTP(enableRec, enableReq)
	if enableRec.Code != http.StatusOK {
		t.Fatalf("POST /wechat/toggle enable status=%d body=%s", enableRec.Code, enableRec.Body.String())
	}

	// 模拟该用户已完成微信号绑定后测试推送。
	row, err := store.GetWeChatUserSettings(context.Background(), 2)
	if err != nil {
		t.Fatalf("get user settings: %v", err)
	}
	row.ExternalUserID = "member2@im.wechat"
	row.Status = domain.WeChatStatusActive
	_ = store.SaveWeChatUserSettings(context.Background(), row)

	testReq := httptest.NewRequest(http.MethodPost, "/api/v1/wechat/test-push", strings.NewReader(`{"message":"member test"}`))
	testReq.Header.Set("Content-Type", "application/json")
	testReq.AddCookie(cookie)
	testRec := httptest.NewRecorder()
	router.ServeHTTP(testRec, testReq)
	if testRec.Code != http.StatusOK {
		t.Fatalf("POST /wechat/test-push status=%d body=%s", testRec.Code, testRec.Body.String())
	}
	mu.Lock()
	targets := append([]string(nil), sentTo...)
	mu.Unlock()
	if len(targets) != 1 || targets[0] != "member2@im.wechat" {
		t.Fatalf("test push targets = %+v", targets)
	}

	unbindReq := httptest.NewRequest(http.MethodPost, "/api/v1/wechat/unbind", nil)
	unbindReq.AddCookie(cookie)
	unbindRec := httptest.NewRecorder()
	router.ServeHTTP(unbindRec, unbindReq)
	if unbindRec.Code != http.StatusOK {
		t.Fatalf("POST /wechat/unbind status=%d body=%s", unbindRec.Code, unbindRec.Body.String())
	}
	var unbindResp struct {
		Data service.WeChatUserStatus `json:"data"`
	}
	if err := json.Unmarshal(unbindRec.Body.Bytes(), &unbindResp); err != nil || unbindResp.Data.ExternalUserID != "" {
		t.Fatalf("wechat/unbind payload = %+v err=%v", unbindResp.Data, err)
	}

	clearReq := httptest.NewRequest(http.MethodPost, "/api/v1/wechat/clear", nil)
	clearReq.AddCookie(cookie)
	clearRec := httptest.NewRecorder()
	router.ServeHTTP(clearRec, clearReq)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("POST /wechat/clear status=%d body=%s", clearRec.Code, clearRec.Body.String())
	}

	adminReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/config/wechat", nil)
	adminReq.AddCookie(cookie)
	adminRec := httptest.NewRecorder()
	router.ServeHTTP(adminRec, adminReq)
	if adminRec.Code != http.StatusForbidden {
		t.Fatalf("member GET admin wechat status=%d want 403", adminRec.Code)
	}

	ownerRouter := newTestRouter(t, RouterOptions{
		WeChatSettingsService: svc,
		AuthService: fakeAuthEndpointService{auth: service.CurrentAuth{
			Authenticated: true,
			User:          domain.User{ID: 1, Role: domain.UserRoleOwner, Status: domain.UserStatusActive},
		}},
	})
	ownerReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/config/wechat", nil)
	ownerReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "owner-session"})
	ownerRec := httptest.NewRecorder()
	ownerRouter.ServeHTTP(ownerRec, ownerReq)
	if ownerRec.Code != http.StatusOK || ownerRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("owner GET admin wechat status=%d cache=%q", ownerRec.Code, ownerRec.Header().Get("Cache-Control"))
	}
	if strings.Contains(ownerRec.Body.String(), "bot_token_ciphertext") || strings.Contains(ownerRec.Body.String(), "tok-1") {
		t.Fatalf("admin status leaked secret fields: %s", ownerRec.Body.String())
	}
}
