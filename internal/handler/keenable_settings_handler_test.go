package handler

import (
	"context"
	"encoding/json"
	"fmt"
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

type fakeKeenableHandlerStore struct {
	mu       sync.Mutex
	settings map[int64]domain.KeenableUserSettings
	usage    map[string]domain.KeenableDailyUsage
}

func newFakeKeenableHandlerStore() *fakeKeenableHandlerStore {
	return &fakeKeenableHandlerStore{
		settings: map[int64]domain.KeenableUserSettings{},
		usage:    map[string]domain.KeenableDailyUsage{},
	}
}

func (m *fakeKeenableHandlerStore) GetKeenableUserSettings(_ context.Context, userID int64) (domain.KeenableUserSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	settings, ok := m.settings[userID]
	if !ok {
		return domain.KeenableUserSettings{}, domain.ErrNotFound
	}
	return settings, nil
}

func (m *fakeKeenableHandlerStore) SaveKeenableUserSettings(_ context.Context, settings domain.KeenableUserSettings) (domain.KeenableUserSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings[settings.UserID] = settings
	return settings, nil
}

func (m *fakeKeenableHandlerStore) ConsumeKeenableDailyCall(_ context.Context, userID int64, usageDate time.Time, kind domain.KeenableCallKind, dailyCallLimit int, enrichmentDailyLimit int) (domain.KeenableDailyUsage, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := userIDDateKey(userID, usageDate)
	row := m.usage[key]
	if row.UserID == 0 {
		row = domain.KeenableDailyUsage{UserID: userID, UsageDate: usageDate}
	}
	if row.TotalCalls >= dailyCallLimit {
		return row, false, nil
	}
	row.TotalCalls++
	m.usage[key] = row
	return row, true, nil
}

func (m *fakeKeenableHandlerStore) AddKeenableDailyCredits(_ context.Context, userID int64, usageDate time.Time, creditsSpent float64) error {
	return nil
}

func (m *fakeKeenableHandlerStore) RecordKeenableSuccess(_ context.Context, userID int64, creditsRemaining *float64, now time.Time) error {
	return nil
}

func (m *fakeKeenableHandlerStore) RecordKeenableFailure(_ context.Context, userID int64, consecutiveFailures int, backoffUntil time.Time, lastError string, now time.Time) error {
	return nil
}

func (m *fakeKeenableHandlerStore) RecordKeenableInsufficientCredits(_ context.Context, userID int64, now time.Time) error {
	return nil
}

func userIDDateKey(userID int64, date time.Time) string {
	return fmt.Sprintf("%d:%s", userID, date.UTC().Format("2006-01-02"))
}

func TestKeenableSettingsRoutesIsolateUsersAndHidePlaintextKey(t *testing.T) {
	store := newFakeKeenableHandlerStore()
	cfg := config.Config{LLM: config.LLMConfig{ConfigSecret: "test-keenable-handler-secret"}}
	svc := service.NewKeenableService(store, cfg)
	makeRouter := func(userID int64) http.Handler {
		return newTestRouter(t, RouterOptions{
			KeenableSettingsService: svc,
			AuthService: fakeAuthEndpointService{auth: service.CurrentAuth{
				Authenticated: true,
				User:          domain.User{ID: userID, Role: domain.UserRoleUser, Status: domain.UserStatusActive},
			}},
		})
	}
	user1Router := makeRouter(1)
	user2Router := makeRouter(2)
	cookie := &http.Cookie{Name: "messagefeed_session", Value: "session"}

	putRequest := httptest.NewRequest(http.MethodPut, "/api/v1/keenable/settings", strings.NewReader(`{
		"enabled": true,
		"api_key": "abcdefghij",
		"daily_call_limit": 20,
		"rps_limit": 4,
		"discovery_keywords": ["ai", "go"]
	}`))
	putRequest.Header.Set("Content-Type", "application/json")
	putRequest.AddCookie(cookie)
	putRecorder := httptest.NewRecorder()
	user1Router.ServeHTTP(putRecorder, putRequest)
	if putRecorder.Code != http.StatusOK || putRecorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("PUT /keenable/settings status=%d cache=%q body=%s", putRecorder.Code, putRecorder.Header().Get("Cache-Control"), putRecorder.Body.String())
	}
	if strings.Contains(putRecorder.Body.String(), "abcdefghij") {
		t.Fatalf("PUT response leaked plaintext key: %s", putRecorder.Body.String())
	}
	var putResponse struct {
		Data service.KeenableSettingsStatus `json:"data"`
	}
	if err := json.Unmarshal(putRecorder.Body.Bytes(), &putResponse); err != nil {
		t.Fatalf("decode PUT response: %v", err)
	}
	if putResponse.Data.APIKeyHint != "abcd****ghij" || !putResponse.Data.Configured || !putResponse.Data.Enabled || putResponse.Data.DailyCallLimit != 20 || putResponse.Data.RPSLimit != 4 {
		t.Fatalf("unexpected PUT response: %#v", putResponse.Data)
	}

	getRequest := httptest.NewRequest(http.MethodGet, "/api/v1/keenable/settings", nil)
	getRequest.AddCookie(cookie)
	getRecorder := httptest.NewRecorder()
	user2Router.ServeHTTP(getRecorder, getRequest)
	if getRecorder.Code != http.StatusOK {
		t.Fatalf("GET user 2 status=%d body=%s", getRecorder.Code, getRecorder.Body.String())
	}
	var user2Response struct {
		Data service.KeenableSettingsStatus `json:"data"`
	}
	if err := json.Unmarshal(getRecorder.Body.Bytes(), &user2Response); err != nil {
		t.Fatalf("decode user 2 GET response: %v", err)
	}
	if user2Response.Data.Configured || user2Response.Data.Enabled || user2Response.Data.APIKeyHint != "" || user2Response.Data.DailyCallLimit != 100 {
		t.Fatalf("user 2 must see defaults, got %#v", user2Response.Data)
	}
	if store.settings[1].APIKeyCiphertext == "abcdefghij" || strings.TrimSpace(store.settings[1].APIKeyCiphertext) == "" {
		t.Fatalf("expected encrypted key in store, got %q", store.settings[1].APIKeyCiphertext)
	}

	badRequest := httptest.NewRequest(http.MethodPut, "/api/v1/keenable/settings", strings.NewReader(`{"rps_limit": 6}`))
	badRequest.Header.Set("Content-Type", "application/json")
	badRequest.AddCookie(cookie)
	badRecorder := httptest.NewRecorder()
	user2Router.ServeHTTP(badRecorder, badRequest)
	if badRecorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid PUT status=%d body=%s", badRecorder.Code, badRecorder.Body.String())
	}
}
