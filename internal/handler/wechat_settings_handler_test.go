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
