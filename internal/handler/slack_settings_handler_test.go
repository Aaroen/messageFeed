package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/service"
)

type fakeSlackSettingsHandlerStore struct {
	mu      sync.Mutex
	users   map[int64]domain.SlackUserSettings
	ownerID int64
}

func newFakeSlackSettingsHandlerStore(ownerID int64) *fakeSlackSettingsHandlerStore {
	return &fakeSlackSettingsHandlerStore{users: map[int64]domain.SlackUserSettings{}, ownerID: ownerID}
}

func (f *fakeSlackSettingsHandlerStore) SlackSettings(context.Context) (domain.SlackSettings, error) {
	return domain.SlackSettings{}, domain.ErrNotFound
}

func (f *fakeSlackSettingsHandlerStore) SaveSlackSettings(context.Context, domain.SlackSettings) error {
	return nil
}

func (f *fakeSlackSettingsHandlerStore) GetSlackUserSettings(_ context.Context, userID int64) (domain.SlackUserSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.users[userID]
	if !ok {
		return domain.SlackUserSettings{}, domain.ErrNotFound
	}
	return row, nil
}

func (f *fakeSlackSettingsHandlerStore) ListActiveSlackUserSettings(context.Context) ([]domain.SlackUserSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.SlackUserSettings, 0, len(f.users))
	for _, row := range f.users {
		if row.Enabled && strings.TrimSpace(row.BotTokenCiphertext) != "" && strings.TrimSpace(row.AppTokenCiphertext) != "" {
			out = append(out, row)
		}
	}
	return out, nil
}

func (f *fakeSlackSettingsHandlerStore) SaveSlackUserSettings(_ context.Context, settings domain.SlackUserSettings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[settings.UserID] = settings
	return nil
}

func (f *fakeSlackSettingsHandlerStore) DeleteSlackUserSettings(_ context.Context, userID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.users, userID)
	return nil
}

func (f *fakeSlackSettingsHandlerStore) SlackOwnerUserID(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ownerID < 1 {
		return 0, domain.ErrNotFound
	}
	return f.ownerID, nil
}

func newSlackHandlerAPIServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth.test":
			_, _ = w.Write([]byte("{\"ok\":true,\"team_id\":\"T1\",\"user_id\":\"UBOT\"}"))
		case "/apps.connections.open":
			_, _ = w.Write([]byte("{\"ok\":true,\"url\":\"wss://wss-primary.slack.com/link/?ticket=1\"}"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func slackSettingsRequest(t *testing.T, router http.Handler, method, path, body string) (*httptest.ResponseRecorder, service.SlackSettingsStatus) {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "test-session"})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var parsed struct {
		Data service.SlackSettingsStatus `json:"data"`
	}
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
			t.Fatalf("%s %s decode body: %v body=%s", method, path, err, rec.Body.String())
		}
	}
	return rec, parsed.Data
}

func TestSlackSettingsRoutesPerUserAndAdminOwnerOnly(t *testing.T) {
	server := newSlackHandlerAPIServer(t)
	store := newFakeSlackSettingsHandlerStore(1)
	svc := service.NewSlackSettingsService(store, config.Config{Slack: config.SlackConfig{
		BotToken:         "xoxb-env-owner-token",
		AppToken:         "xapp-env-owner-token",
		ConfigSecret:     "test-slack-secret",
		DefaultChannelID: "CENV",
		APIBaseURL:       server.URL,
	}})
	memberRouter := newTestRouter(t, RouterOptions{
		SlackSettingsService: svc,
		AuthService: fakeAuthEndpointService{auth: service.CurrentAuth{
			Authenticated: true,
			User:          domain.User{ID: 2, Role: domain.UserRoleUser, Status: domain.UserStatusActive},
		}},
	})

	rec, status := slackSettingsRequest(t, memberRouter, http.MethodGet, "/api/v1/settings/slack", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("member GET settings status=%d cache=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	if status.Configured || status.Source != "" {
		t.Fatalf("member initial status = %+v", status)
	}

	rec, status = slackSettingsRequest(t, memberRouter, http.MethodPut, "/api/v1/settings/slack",
		"{\"bot_token\":\"xoxb-member-two-token\",\"app_token\":\"xapp-member-two-token\",\"default_channel_id\":\"C2\"}")
	if rec.Code != http.StatusOK || !status.Configured || !status.Enabled || status.Source != "user" || status.DefaultChannelID != "C2" {
		t.Fatalf("member PUT settings status=%d status=%+v body=%s", rec.Code, status, rec.Body.String())
	}
	if status.BotTokenMasked == "" || strings.Contains(status.BotTokenMasked, "xoxb-member-two-token") {
		t.Fatalf("member bot token mask = %q", status.BotTokenMasked)
	}

	rec, status = slackSettingsRequest(t, memberRouter, http.MethodGet, "/api/v1/settings/slack", "")
	if rec.Code != http.StatusOK || !status.Configured || status.DefaultChannelID != "C2" {
		t.Fatalf("member GET settings after save status=%d status=%+v", rec.Code, status)
	}

	rec, status = slackSettingsRequest(t, memberRouter, http.MethodPost, "/api/v1/settings/slack/test", "")
	if rec.Code != http.StatusOK || !status.Configured || status.TeamID != "T1" {
		t.Fatalf("member POST test status=%d status=%+v body=%s", rec.Code, status, rec.Body.String())
	}

	rec, _ = slackSettingsRequest(t, memberRouter, http.MethodGet, "/api/v1/admin/config/slack", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member GET admin slack status=%d want 403", rec.Code)
	}
	rec, _ = slackSettingsRequest(t, memberRouter, http.MethodPost, "/api/v1/admin/config/slack",
		"{\"bot_token\":\"xoxb-member-two-token\",\"app_token\":\"xapp-member-two-token\"}")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member POST admin slack status=%d want 403", rec.Code)
	}

	rec, status = slackSettingsRequest(t, memberRouter, http.MethodDelete, "/api/v1/settings/slack", "")
	if rec.Code != http.StatusOK || status.Configured || status.Enabled {
		t.Fatalf("member DELETE settings status=%d status=%+v body=%s", rec.Code, status, rec.Body.String())
	}

	ownerRouter := newTestRouter(t, RouterOptions{
		SlackSettingsService: svc,
		AuthService: fakeAuthEndpointService{auth: service.CurrentAuth{
			Authenticated: true,
			User:          domain.User{ID: 1, Role: domain.UserRoleOwner, Status: domain.UserStatusActive},
		}},
	})

	rec, status = slackSettingsRequest(t, ownerRouter, http.MethodGet, "/api/v1/admin/config/slack", "")
	if rec.Code != http.StatusOK || !status.Configured || status.Source != "environment" || status.DefaultChannelID != "CENV" {
		t.Fatalf("owner GET admin slack status=%d status=%+v body=%s", rec.Code, status, rec.Body.String())
	}
	rec, status = slackSettingsRequest(t, ownerRouter, http.MethodGet, "/api/v1/settings/slack", "")
	if rec.Code != http.StatusOK || !status.Configured || status.Source != "environment" {
		t.Fatalf("owner GET settings status=%d status=%+v", rec.Code, status)
	}

	rec, status = slackSettingsRequest(t, ownerRouter, http.MethodPost, "/api/v1/admin/config/slack",
		"{\"bot_token\":\"xoxb-test-token\",\"app_token\":\"xapp-owner-db-token\",\"default_channel_id\":\"C1\"}")
	if rec.Code != http.StatusOK || !status.Configured || status.Source != "user" || status.DefaultChannelID != "C1" {
		t.Fatalf("owner POST admin slack status=%d status=%+v body=%s", rec.Code, status, rec.Body.String())
	}
	rec, status = slackSettingsRequest(t, ownerRouter, http.MethodGet, "/api/v1/admin/config/slack", "")
	if rec.Code != http.StatusOK || status.Source != "user" || status.DefaultChannelID != "C1" {
		t.Fatalf("owner GET admin slack after save status=%d status=%+v", rec.Code, status)
	}
	rec, status = slackSettingsRequest(t, ownerRouter, http.MethodPost, "/api/v1/settings/slack/test", "")
	if rec.Code != http.StatusOK || !status.Configured || status.TeamID != "T1" {
		t.Fatalf("owner POST test status=%d status=%+v body=%s", rec.Code, status, rec.Body.String())
	}
	rec, status = slackSettingsRequest(t, ownerRouter, http.MethodDelete, "/api/v1/settings/slack", "")
	if rec.Code != http.StatusOK || !status.Configured || status.Source != "environment" {
		t.Fatalf("owner DELETE settings status=%d status=%+v body=%s", rec.Code, status, rec.Body.String())
	}
	if _, err := store.GetSlackUserSettings(context.Background(), 1); err == nil {
		t.Fatal("owner settings still present after delete")
	}
}
