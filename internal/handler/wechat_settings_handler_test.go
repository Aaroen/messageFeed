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

	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/service"

	wechatchannel "messagefeed/internal/channel/wechat"
)

type fakeWeChatHandlerStore struct {
	mu       sync.Mutex
	settings *domain.WeChatSettings
	contacts map[string]domain.WeChatContact
	seen     map[string]time.Time
	ledger   map[string]domain.WeChatSendLedgerEntry
	quotes   map[string]domain.WeChatQuoteEntry
}

func newFakeWeChatHandlerStore(initial *domain.WeChatSettings) *fakeWeChatHandlerStore {
	return &fakeWeChatHandlerStore{
		settings: initial,
		contacts: map[string]domain.WeChatContact{},
		seen:     map[string]time.Time{},
		ledger:   map[string]domain.WeChatSendLedgerEntry{},
		quotes:   map[string]domain.WeChatQuoteEntry{},
	}
}

func (m *fakeWeChatHandlerStore) WeChatSettings(_ context.Context) (domain.WeChatSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.settings == nil {
		return domain.WeChatSettings{}, domain.ErrNotFound
	}
	return *m.settings, nil
}
func (m *fakeWeChatHandlerStore) SaveWeChatSettings(_ context.Context, s domain.WeChatSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := s
	m.settings = &cp
	return nil
}
func (m *fakeWeChatHandlerStore) UpdateWeChatPollState(_ context.Context, cursor, status string, expiresAt, pollAt *time.Time, pollErr string, now time.Time) error {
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
func (m *fakeWeChatHandlerStore) ListWeChatContacts(_ context.Context) ([]domain.WeChatContact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.WeChatContact, 0, len(m.contacts))
	for _, c := range m.contacts {
		out = append(out, c)
	}
	return out, nil
}
func (m *fakeWeChatHandlerStore) GetWeChatContact(_ context.Context, id string) (domain.WeChatContact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.contacts[id]
	if !ok {
		return domain.WeChatContact{}, domain.ErrNotFound
	}
	return c, nil
}
func (m *fakeWeChatHandlerStore) GetOwnerWeChatContact(_ context.Context, uid int64) (domain.WeChatContact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.contacts {
		if c.Role == domain.WeChatContactRoleOwner && (uid <= 0 || c.UserID == uid) {
			return c, nil
		}
	}
	return domain.WeChatContact{}, domain.ErrNotFound
}
func (m *fakeWeChatHandlerStore) GetWeChatContactByUserID(_ context.Context, uid int64) (domain.WeChatContact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var found *domain.WeChatContact
	for _, c := range m.contacts {
		if c.UserID != uid || (c.Role != domain.WeChatContactRoleOwner && c.Role != domain.WeChatContactRoleAllowed) {
			continue
		}
		cp := c
		if found == nil {
			found = &cp
			continue
		}
		if cp.Role == domain.WeChatContactRoleOwner && found.Role != domain.WeChatContactRoleOwner {
			found = &cp
			continue
		}
		if cp.Role == found.Role && cp.LastSeenAt.After(found.LastSeenAt) {
			found = &cp
		}
	}
	if found == nil {
		return domain.WeChatContact{}, domain.ErrNotFound
	}
	return *found, nil
}
func (m *fakeWeChatHandlerStore) UpsertWeChatContact(_ context.Context, c domain.WeChatContact) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.contacts[c.ExternalUserID] = c
	return nil
}
func (m *fakeWeChatHandlerStore) NoteUnknownWeChatSender(_ context.Context, id string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.contacts[id] = domain.WeChatContact{ExternalUserID: id, Role: domain.WeChatContactRolePending, FirstSeenAt: now, LastSeenAt: now, SeenCount: 1}
	return nil
}
func (m *fakeWeChatHandlerStore) DeleteWeChatContact(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.contacts, id)
	return nil
}
func (m *fakeWeChatHandlerStore) MarkWeChatMessageSeen(_ context.Context, id string, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.seen[id]; ok {
		return false, nil
	}
	m.seen[id] = now
	return true, nil
}
func (m *fakeWeChatHandlerStore) PruneWeChatSeenMessages(_ context.Context, _ int) error { return nil }
func (m *fakeWeChatHandlerStore) ReserveWeChatSendLedger(_ context.Context, entry domain.WeChatSendLedgerEntry) (domain.WeChatSendLedgerEntry, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.ledger[entry.IdempotencyKey]; ok {
		return existing, false, nil
	}
	m.ledger[entry.IdempotencyKey] = entry
	return entry, true, nil
}
func (m *fakeWeChatHandlerStore) UpdateWeChatSendLedger(_ context.Context, key, status, messageID string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.ledger[key]
	e.Status = status
	e.MessageID = messageID
	e.UpdatedAt = now
	m.ledger[key] = e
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
func (m *fakeWeChatHandlerStore) FindWeChatQuote(_ context.Context, msgID, _ string) (domain.WeChatQuoteEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.quotes[msgID]; ok {
		return e, nil
	}
	return domain.WeChatQuoteEntry{}, domain.ErrNotFound
}
func (m *fakeWeChatHandlerStore) PruneWeChatQuotes(_ context.Context, _ time.Time) error {
	return nil
}

func TestWeChatSettingsHandlerOwnerOnlyAndLifecycle(t *testing.T) {
	store := newFakeWeChatHandlerStore(&domain.WeChatSettings{
		ID:                 1,
		Enabled:            true,
		BotTokenCiphertext: "v1.ciphertext",
		BotID:              "bot-123456",
		Status:             domain.WeChatStatusActive,
		OwnerUserID:        1,
	})
	svc := service.NewWeChatSettingsService(store, config.Config{
		WeChat: config.WeChatConfig{ConfigSecret: "test-wechat-secret"},
	})

	t.Run("non-owner gets 403", func(t *testing.T) {
		router := newTestRouter(t, RouterOptions{
			WeChatSettingsService: svc,
			AuthService: fakeAuthEndpointService{auth: service.CurrentAuth{
				Authenticated: true,
				User:          domain.User{ID: 2, Role: domain.UserRoleUser, Status: domain.UserStatusActive},
			}},
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/config/wechat", nil)
		req.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "user-session"})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET status = %d, want 403", rec.Code)
		}

		toggleReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/config/wechat/toggle", strings.NewReader(`{"enabled":false}`))
		toggleReq.Header.Set("Content-Type", "application/json")
		toggleReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "user-session"})
		toggleRec := httptest.NewRecorder()
		router.ServeHTTP(toggleRec, toggleReq)
		if toggleRec.Code != http.StatusForbidden {
			t.Fatalf("POST /toggle status = %d, want 403", toggleRec.Code)
		}
	})

	t.Run("owner status no-store and toggle validation", func(t *testing.T) {
		router := newTestRouter(t, RouterOptions{
			WeChatSettingsService: svc,
			AuthService: fakeAuthEndpointService{auth: service.CurrentAuth{
				Authenticated: true,
				User:          domain.User{ID: 1, Role: domain.UserRoleOwner, Status: domain.UserStatusActive},
			}},
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/config/wechat", nil)
		req.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "owner-session"})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status = %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", got)
		}
		body := rec.Body.String()
		if strings.Contains(body, "bot_token") || strings.Contains(body, "v1.ciphertext") {
			t.Fatalf("response must never expose raw token or ciphertext: %s", body)
		}

		noCTReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/config/wechat/toggle", strings.NewReader(`{"enabled":false}`))
		noCTReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "owner-session"})
		noCTRec := httptest.NewRecorder()
		router.ServeHTTP(noCTRec, noCTReq)
		if noCTRec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("missing Content-Type status = %d, want 415", noCTRec.Code)
		}

		badJSONReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/config/wechat/toggle", strings.NewReader(`{bad`))
		badJSONReq.Header.Set("Content-Type", "application/json")
		badJSONReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "owner-session"})
		badJSONRec := httptest.NewRecorder()
		router.ServeHTTP(badJSONRec, badJSONReq)
		if badJSONRec.Code != http.StatusBadRequest {
			t.Fatalf("invalid JSON status = %d, want 400", badJSONRec.Code)
		}

		okReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/config/wechat/toggle", strings.NewReader(`{"enabled":false}`))
		okReq.Header.Set("Content-Type", "application/json")
		okReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "owner-session"})
		okRec := httptest.NewRecorder()
		router.ServeHTTP(okRec, okReq)
		if okRec.Code != http.StatusOK {
			t.Fatalf("valid POST /toggle status = %d, want 200: %s", okRec.Code, okRec.Body.String())
		}
		var resp struct {
			Code int                          `json:"code"`
			Data service.WeChatSettingsStatus `json:"data"`
		}
		if err := json.Unmarshal(okRec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp.Data.Enabled || resp.Data.Status != domain.WeChatStatusDisabled {
			t.Fatalf("expected disabled status after toggle, got %+v", resp.Data)
		}
	})
}

func TestWeChatUserSelfServiceRoutesForMember(t *testing.T) {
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

	store := newFakeWeChatHandlerStore(nil)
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
	if _, err := svc.StartLogin(context.Background(), 1); err != nil {
		t.Fatalf("StartLogin setup error: %v", err)
	}
	if res, err := svc.PollLoginStatus(context.Background(), 1, ""); err != nil || res.State != "confirmed" {
		t.Fatalf("PollLoginStatus setup = %+v err=%v", res, err)
	}
	router := newTestRouter(t, RouterOptions{
		WeChatSettingsService: svc,
		AuthService: fakeAuthEndpointService{auth: service.CurrentAuth{
			Authenticated: true,
			User:          domain.User{ID: 2, Role: domain.UserRoleUser, Status: domain.UserStatusActive},
		}},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/wechat/me", nil)
	req.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "member-session"})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET /wechat/me status=%d cache=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	var meResp struct {
		Data service.WeChatUserStatus `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &meResp); err != nil || meResp.Data.Bound || meResp.Data.ExternalUserID != "" {
		t.Fatalf("wechat/me payload = %+v err=%v", meResp.Data, err)
	}

	bindReq := httptest.NewRequest(http.MethodPost, "/api/v1/wechat/bind/start", nil)
	bindReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "member-session"})
	bindRec := httptest.NewRecorder()
	router.ServeHTTP(bindRec, bindReq)
	if bindRec.Code != http.StatusOK {
		t.Fatalf("POST /wechat/bind/start status=%d body=%s", bindRec.Code, bindRec.Body.String())
	}
	var bindResp struct {
		Data service.WeChatUserStatus `json:"data"`
	}
	if err := json.Unmarshal(bindRec.Body.Bytes(), &bindResp); err != nil || !strings.HasPrefix(bindResp.Data.BindCode, "MF-") {
		t.Fatalf("wechat/bind/start payload = %+v err=%v", bindResp.Data, err)
	}
	if err := store.UpsertWeChatContact(context.Background(), domain.WeChatContact{
		ExternalUserID: "member2@im.wechat", UserID: 2, Role: domain.WeChatContactRoleAllowed,
		FirstSeenAt: now, LastSeenAt: now, SeenCount: 1,
	}); err != nil {
		t.Fatalf("seed member contact error: %v", err)
	}

	testReq := httptest.NewRequest(http.MethodPost, "/api/v1/wechat/test-push", strings.NewReader(`{"message":"member test"}`))
	testReq.Header.Set("Content-Type", "application/json")
	testReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "member-session"})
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
	unbindReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "member-session"})
	unbindRec := httptest.NewRecorder()
	router.ServeHTTP(unbindRec, unbindReq)
	if unbindRec.Code != http.StatusOK {
		t.Fatalf("POST /wechat/unbind status=%d body=%s", unbindRec.Code, unbindRec.Body.String())
	}
	var unbindResp struct {
		Data service.WeChatUserStatus `json:"data"`
	}
	if err := json.Unmarshal(unbindRec.Body.Bytes(), &unbindResp); err != nil || unbindResp.Data.Bound {
		t.Fatalf("wechat/unbind payload = %+v err=%v", unbindResp.Data, err)
	}

	adminReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/config/wechat", nil)
	adminReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "member-session"})
	adminRec := httptest.NewRecorder()
	router.ServeHTTP(adminRec, adminReq)
	if adminRec.Code != http.StatusForbidden {
		t.Fatalf("member GET admin wechat status=%d want 403", adminRec.Code)
	}
}
