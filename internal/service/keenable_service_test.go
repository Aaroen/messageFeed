package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/keenable"
)

type fakeKeenableStore struct {
	mu           sync.Mutex
	settings     map[int64]domain.KeenableUserSettings
	usage        map[string]domain.KeenableDailyUsage
	saveCalls    int
	consumeCalls int
}

func newFakeKeenableStore() *fakeKeenableStore {
	return &fakeKeenableStore{
		settings: map[int64]domain.KeenableUserSettings{},
		usage:    map[string]domain.KeenableDailyUsage{},
	}
}

func cloneKeenableSettings(settings domain.KeenableUserSettings) domain.KeenableUserSettings {
	settings.DiscoveryKeywords = append([]string(nil), settings.DiscoveryKeywords...)
	if settings.LastDiscoveryAt != nil {
		value := *settings.LastDiscoveryAt
		settings.LastDiscoveryAt = &value
	}
	if settings.CreditsRemaining != nil {
		value := *settings.CreditsRemaining
		settings.CreditsRemaining = &value
	}
	if settings.CreditsUpdatedAt != nil {
		value := *settings.CreditsUpdatedAt
		settings.CreditsUpdatedAt = &value
	}
	if settings.BackoffUntil != nil {
		value := *settings.BackoffUntil
		settings.BackoffUntil = &value
	}
	return settings
}

func (m *fakeKeenableStore) GetKeenableUserSettings(_ context.Context, userID int64) (domain.KeenableUserSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	settings, ok := m.settings[userID]
	if !ok {
		return domain.KeenableUserSettings{}, domain.ErrNotFound
	}
	return cloneKeenableSettings(settings), nil
}

func (m *fakeKeenableStore) SaveKeenableUserSettings(_ context.Context, settings domain.KeenableUserSettings) (domain.KeenableUserSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saveCalls++
	m.settings[settings.UserID] = cloneKeenableSettings(settings)
	return cloneKeenableSettings(settings), nil
}

func (m *fakeKeenableStore) ConsumeKeenableDailyCall(
	_ context.Context,
	userID int64,
	usageDate time.Time,
	kind domain.KeenableCallKind,
	dailyCallLimit int,
	enrichmentDailyLimit int,
) (domain.KeenableDailyUsage, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.consumeCalls++
	key := fakeKeenableUsageKey(userID, usageDate)
	row := m.usage[key]
	if row.UserID == 0 {
		row = domain.KeenableDailyUsage{UserID: userID, UsageDate: usageDate}
	}
	if row.TotalCalls >= dailyCallLimit {
		m.usage[key] = row
		return row, false, nil
	}
	if kind == domain.KeenableCallKindEnrichment && row.EnrichmentCalls >= enrichmentDailyLimit {
		m.usage[key] = row
		return row, false, nil
	}
	row.TotalCalls++
	switch kind {
	case domain.KeenableCallKindSearch:
		row.SearchCalls++
	case domain.KeenableCallKindFetch:
		row.FetchCalls++
	case domain.KeenableCallKindEnrichment:
		row.EnrichmentCalls++
	case domain.KeenableCallKindDiscovery:
		row.DiscoveryCalls++
	case domain.KeenableCallKindAgent:
		row.AgentCalls++
	}
	m.usage[key] = row
	return row, true, nil
}

func (m *fakeKeenableStore) RecordKeenableSuccess(_ context.Context, userID int64, usageDate time.Time, creditsRemaining *float64, startedAt time.Time, completedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	settings, ok := m.settings[userID]
	if !ok {
		return domain.ErrNotFound
	}
	if completedAt.IsZero() {
		completedAt = time.Now().UTC()
	}
	if startedAt.IsZero() {
		startedAt = completedAt
	}
	settings.ConsecutiveFailures = 0
	settings.BackoffUntil = nil
	settings.LastError = ""
	settings.UpdatedAt = completedAt
	spent := 0.0
	if creditsRemaining != nil {
		staleConcurrent := settings.CreditsRemaining != nil &&
			settings.CreditsUpdatedAt != nil &&
			startedAt.Before(*settings.CreditsUpdatedAt) &&
			*creditsRemaining > *settings.CreditsRemaining
		if !staleConcurrent {
			if settings.CreditsRemaining != nil && *creditsRemaining < *settings.CreditsRemaining {
				spent = *settings.CreditsRemaining - *creditsRemaining
			}
			value := *creditsRemaining
			ts := completedAt
			settings.CreditsRemaining = &value
			settings.CreditsUpdatedAt = &ts
		}
	}
	m.settings[userID] = settings
	if spent > 0 {
		key := fakeKeenableUsageKey(userID, usageDate)
		row := m.usage[key]
		row.UserID = userID
		row.UsageDate = usageDate
		row.CreditsSpent += spent
		m.usage[key] = row
	}
	return nil
}

func (m *fakeKeenableStore) RecordKeenableFailure(_ context.Context, userID int64, consecutiveFailures int, backoffUntil time.Time, lastError string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	settings, ok := m.settings[userID]
	if !ok {
		return domain.ErrNotFound
	}
	settings.ConsecutiveFailures = consecutiveFailures
	value := backoffUntil
	settings.BackoffUntil = &value
	settings.LastError = lastError
	settings.UpdatedAt = now
	m.settings[userID] = settings
	return nil
}

func (m *fakeKeenableStore) RecordKeenableInsufficientCredits(_ context.Context, userID int64, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	settings, ok := m.settings[userID]
	if !ok {
		return domain.ErrNotFound
	}
	zero := 0.0
	settings.CreditsRemaining = &zero
	settings.CreditsUpdatedAt = &now
	settings.LastError = "insufficient credits"
	settings.UpdatedAt = now
	m.settings[userID] = settings
	return nil
}

func fakeKeenableUsageKey(userID int64, usageDate time.Time) string {
	return fmt.Sprintf("%d:%s", userID, usageDate.UTC().Format("2006-01-02"))
}

func testKeenableConfig(secret string) config.Config {
	return config.Config{LLM: config.LLMConfig{ConfigSecret: secret}}
}

func keenableBoolPtr(value bool) *bool       { return &value }
func keenableIntPtr(value int) *int          { return &value }
func keenableStringPtr(value string) *string { return &value }

func keenableSealedSettings(t *testing.T, userID int64, key string) domain.KeenableUserSettings {
	t.Helper()
	codec := newAgentLLMConfigCodecWithNamespace("test-keenable-secret", "keenable")
	ciphertext, err := codec.Seal(key)
	if err != nil {
		t.Fatalf("seal key: %v", err)
	}
	return domain.KeenableUserSettings{
		UserID:                   userID,
		Enabled:                  true,
		APIKeyCiphertext:         ciphertext,
		APIKeyHint:               maskKeenableAPIKey(key),
		DailyCallLimit:           100,
		RPSLimit:                 2,
		EnrichmentDailyLimit:     30,
		DiscoveryKeywords:        []string{},
		DiscoveryIntervalMinutes: 120,
		DiscoveryMaxResults:      5,
	}
}

func assertKeenableErrorCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %s, got nil", code)
	}
	var appErr *domain.AppError
	if !errors.As(err, &appErr) || appErr.Code != code {
		t.Fatalf("expected error code %s, got %v", code, err)
	}
}

func TestKeenableServiceEncryptsKeyAndReturnsOnlyHint(t *testing.T) {
	store := newFakeKeenableStore()
	svc := NewKeenableService(store, testKeenableConfig("test-keenable-secret"))
	plaintext := "sk-test-1234567890"
	status, err := svc.UpdateSettings(context.Background(), 7, UpdateKeenableSettingsInput{
		Enabled:           keenableBoolPtr(true),
		APIKey:            keenableStringPtr("  " + plaintext + "  "),
		DailyCallLimit:    keenableIntPtr(50),
		RPSLimit:          keenableIntPtr(3),
		DiscoveryKeywords: &[]string{" golang ", "GoLang", "", "AI"},
	})
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if status.APIKeyHint != "sk-t****7890" {
		t.Fatalf("unexpected hint: %q", status.APIKeyHint)
	}
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(encoded), plaintext) {
		t.Fatalf("status leaked plaintext key: %s", encoded)
	}
	if status.DailyCallLimit != 50 || status.RPSLimit != 3 || len(status.DiscoveryKeywords) != 2 {
		t.Fatalf("unexpected updated status: %#v", status)
	}
	raw := store.settings[7]
	if raw.APIKeyCiphertext == plaintext || !strings.HasPrefix(raw.APIKeyCiphertext, "v1.") {
		t.Fatalf("expected encrypted ciphertext, got %q", raw.APIKeyCiphertext)
	}
	codec := newAgentLLMConfigCodecWithNamespace("test-keenable-secret", "keenable")
	opened, err := codec.Open(raw.APIKeyCiphertext)
	if err != nil || opened != plaintext {
		t.Fatalf("decrypt saved key: opened=%q err=%v", opened, err)
	}
	loaded, err := svc.GetSettings(context.Background(), 7)
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if loaded.APIKeyHint != "sk-t****7890" || !loaded.Configured || !loaded.Enabled || !loaded.CanSave {
		t.Fatalf("unexpected loaded status: %#v", loaded)
	}
	if _, err := svc.UpdateSettings(context.Background(), 7, UpdateKeenableSettingsInput{APIKey: keenableStringPtr("short")}); err != nil {
		t.Fatalf("UpdateSettings short key: %v", err)
	}
	shortStatus, err := svc.GetSettings(context.Background(), 7)
	if err != nil {
		t.Fatalf("GetSettings short key: %v", err)
	}
	if shortStatus.APIKeyHint != "****" {
		t.Fatalf("expected short key hint ****, got %q", shortStatus.APIKeyHint)
	}
}

func TestKeenableServiceMissingSecretAndMissingKeyDisableCalls(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer server.Close()
	store := newFakeKeenableStore()
	noSecret := NewKeenableService(store, config.Config{}, WithKeenableBaseURL(server.URL), WithKeenableHTTPClient(server.Client()))
	status, err := noSecret.GetSettings(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetSettings without secret: %v", err)
	}
	if status.CanSave || status.Configured || status.Enabled {
		t.Fatalf("expected disabled defaults without secret: %#v", status)
	}
	if _, err := noSecret.UpdateSettings(context.Background(), 1, UpdateKeenableSettingsInput{APIKey: keenableStringPtr("key-123456")}); err == nil {
		t.Fatalf("expected update to fail without secret")
	}
	assertKeenableErrorCode(t, func() error {
		_, err := noSecret.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"})
		return err
	}(), "keenable_secret_required")

	withSecret := NewKeenableService(store, testKeenableConfig("test-keenable-secret"), WithKeenableBaseURL(server.URL), WithKeenableHTTPClient(server.Client()))
	if _, err := withSecret.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"}); err == nil {
		t.Fatalf("expected missing settings to disable calls")
	}
	settings := keenableSealedSettings(t, 1, "key-123456")
	settings.APIKeyCiphertext = ""
	store.settings[1] = settings
	assertKeenableErrorCode(t, func() error {
		_, err := withSecret.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"})
		return err
	}(), "keenable_disabled")
	if calls != 0 {
		t.Fatalf("disabled calls must not hit server, got %d", calls)
	}
}

func TestKeenableServiceMultiUserIsolation(t *testing.T) {
	var mu sync.Mutex
	var seenKeys []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenKeys = append(seenKeys, r.Header.Get("X-API-Key"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"results":[],"usage":{"credits_remaining":10}}`))
	}))
	defer server.Close()
	store := newFakeKeenableStore()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	svc := NewKeenableService(store, testKeenableConfig("test-keenable-secret"),
		WithKeenableBaseURL(server.URL), WithKeenableHTTPClient(server.Client()), WithKeenableNow(func() time.Time { return now }))
	for userID, key := range map[int64]string{1: "user-one-key", 2: "user-two-key"} {
		if _, err := svc.UpdateSettings(context.Background(), userID, UpdateKeenableSettingsInput{
			Enabled: keenableBoolPtr(true), APIKey: keenableStringPtr(key), DailyCallLimit: keenableIntPtr(10),
		}); err != nil {
			t.Fatalf("UpdateSettings user %d: %v", userID, err)
		}
	}
	if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "one"}); err != nil {
		t.Fatalf("Search user 1: %v", err)
	}
	if _, err := svc.Search(context.Background(), 2, keenable.SearchRequest{Query: "two"}); err != nil {
		t.Fatalf("Search user 2: %v", err)
	}
	if len(seenKeys) != 2 || seenKeys[0] != "user-one-key" || seenKeys[1] != "user-two-key" {
		t.Fatalf("unexpected per-user keys: %#v", seenKeys)
	}
	if store.usage[fakeKeenableUsageKey(1, now)].SearchCalls != 1 || store.usage[fakeKeenableUsageKey(2, now)].SearchCalls != 1 {
		t.Fatalf("expected isolated usage rows: %#v", store.usage)
	}
	if _, err := svc.UpdateSettings(context.Background(), 1, UpdateKeenableSettingsInput{Enabled: keenableBoolPtr(false)}); err != nil {
		t.Fatalf("UpdateSettings user 1 disable: %v", err)
	}
	user2Status, err := svc.GetSettings(context.Background(), 2)
	if err != nil {
		t.Fatalf("GetSettings user 2: %v", err)
	}
	if !user2Status.Enabled || user2Status.APIKeyHint != maskKeenableAPIKey("user-two-key") {
		t.Fatalf("user 2 settings changed with user 1 update: %#v", user2Status)
	}
	assertKeenableErrorCode(t, func() error {
		_, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "disabled"})
		return err
	}(), "keenable_disabled")
}

func TestKeenableServiceRateLimitPerUserAndCap(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[],"usage":{"credits_remaining":10}}`))
	}))
	defer server.Close()
	store := newFakeKeenableStore()
	start := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	now := start
	svc := NewKeenableService(store, testKeenableConfig("test-keenable-secret"),
		WithKeenableBaseURL(server.URL), WithKeenableHTTPClient(server.Client()), WithKeenableNow(func() time.Time { return now }))
	user1 := keenableSealedSettings(t, 1, "user-one-key")
	user1.RPSLimit = 2
	user2 := keenableSealedSettings(t, 2, "user-two-key")
	user2.RPSLimit = 2
	store.settings[1] = user1
	store.settings[2] = user2
	for i := 0; i < 2; i++ {
		if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"}); err != nil {
			t.Fatalf("Search user 1 call %d: %v", i, err)
		}
	}
	assertKeenableErrorCode(t, func() error {
		_, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"})
		return err
	}(), "keenable_rate_limited")
	if _, err := svc.Search(context.Background(), 2, keenable.SearchRequest{Query: "q"}); err != nil {
		t.Fatalf("user 2 must have independent rate limit: %v", err)
	}
	now = start.Add(500 * time.Millisecond)
	if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"}); err != nil {
		t.Fatalf("expected token refill: %v", err)
	}

	cappedUser := keenableSealedSettings(t, 3, "user-three-key")
	cappedUser.RPSLimit = 50
	store.settings[3] = cappedUser
	now = start.Add(2 * time.Second)
	for i := 0; i < 5; i++ {
		if _, err := svc.Search(context.Background(), 3, keenable.SearchRequest{Query: "q"}); err != nil {
			t.Fatalf("capped call %d: %v", i, err)
		}
	}
	assertKeenableErrorCode(t, func() error {
		_, err := svc.Search(context.Background(), 3, keenable.SearchRequest{Query: "q"})
		return err
	}(), "keenable_rate_limited")
}

func TestKeenableServiceDailyLimitIsolationAndEnrichmentLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[],"usage":{"credits_remaining":10}}`))
	}))
	defer server.Close()
	store := newFakeKeenableStore()
	start := time.Date(2026, 12, 22, 23, 59, 0, 0, time.UTC)
	now := start
	svc := NewKeenableService(store, testKeenableConfig("test-keenable-secret"),
		WithKeenableBaseURL(server.URL), WithKeenableHTTPClient(server.Client()), WithKeenableNow(func() time.Time { return now }))
	user1 := keenableSealedSettings(t, 1, "user-one-key")
	user1.DailyCallLimit = 2
	user1.RPSLimit = 5
	user2 := keenableSealedSettings(t, 2, "user-two-key")
	user2.DailyCallLimit = 3
	user2.RPSLimit = 5
	store.settings[1] = user1
	store.settings[2] = user2
	for i := 0; i < 2; i++ {
		if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"}); err != nil {
			t.Fatalf("user 1 call %d: %v", i, err)
		}
	}
	assertKeenableErrorCode(t, func() error {
		_, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"})
		return err
	}(), "keenable_daily_limit_exceeded")
	for i := 0; i < 3; i++ {
		if _, err := svc.Search(context.Background(), 2, keenable.SearchRequest{Query: "q"}); err != nil {
			t.Fatalf("user 2 call %d: %v", i, err)
		}
	}
	assertKeenableErrorCode(t, func() error {
		_, err := svc.Search(context.Background(), 2, keenable.SearchRequest{Query: "q"})
		return err
	}(), "keenable_daily_limit_exceeded")
	if store.usage[fakeKeenableUsageKey(1, start)].TotalCalls != 2 || store.usage[fakeKeenableUsageKey(2, start)].TotalCalls != 3 {
		t.Fatalf("unexpected daily usage rows: %#v", store.usage)
	}
	now = start.Add(2 * time.Minute)
	if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "next-day"}); err != nil {
		t.Fatalf("expected next UTC day to reset daily limit: %v", err)
	}

	enrichmentUser := keenableSealedSettings(t, 3, "user-three-key")
	enrichmentUser.DailyCallLimit = 10
	enrichmentUser.RPSLimit = 5
	enrichmentUser.EnrichmentDailyLimit = 1
	store.settings[3] = enrichmentUser
	call := func() error {
		return svc.execute(context.Background(), 3, domain.KeenableCallKindEnrichment, func(client *keenable.Client, settings domain.KeenableUserSettings) (*float64, error) {
			return nil, nil
		})
	}
	if err := call(); err != nil {
		t.Fatalf("first enrichment call: %v", err)
	}
	assertKeenableErrorCode(t, call(), "keenable_daily_limit_exceeded")
}

func TestKeenableServiceInsufficientCreditsStopsOnlyAffectedUser(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		if r.Header.Get("X-API-Key") == "user-one-key" {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":"insufficient_credits"}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[],"usage":{"credits_remaining":10}}`))
	}))
	defer server.Close()
	store := newFakeKeenableStore()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	svc := NewKeenableService(store, testKeenableConfig("test-keenable-secret"),
		WithKeenableBaseURL(server.URL), WithKeenableHTTPClient(server.Client()), WithKeenableNow(func() time.Time { return now }))
	store.settings[1] = keenableSealedSettings(t, 1, "user-one-key")
	store.settings[2] = keenableSealedSettings(t, 2, "user-two-key")
	if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"}); !keenable.IsInsufficientCredits(err) {
		t.Fatalf("expected insufficient credits error, got %v", err)
	}
	if store.settings[1].CreditsRemaining == nil || *store.settings[1].CreditsRemaining != 0 {
		t.Fatalf("expected credits remaining 0, got %#v", store.settings[1].CreditsRemaining)
	}
	assertKeenableErrorCode(t, func() error {
		_, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"})
		return err
	}(), "keenable_insufficient_credits")
	if _, err := svc.Search(context.Background(), 2, keenable.SearchRequest{Query: "q"}); err != nil {
		t.Fatalf("user 2 must continue after user 1 ran out of credits: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 upstream calls (user 1 once, user 2 once), got %d", calls)
	}
}

func TestKeenableServiceBackoffAndResetOnNewKey(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	apiKey := "user-one-key"
	mode := "429"
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		currentMode := mode
		currentKey := apiKey
		mu.Unlock()
		if r.Header.Get("X-API-Key") != currentKey {
			t.Errorf("unexpected api key %q", r.Header.Get("X-API-Key"))
		}
		switch currentMode {
		case "429":
			w.Header().Set("Retry-After", "10")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate_limited","message":"key ` + currentKey + `"}`))
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"upstream failed ` + currentKey + `"}`))
		default:
			_, _ = w.Write([]byte(`{"results":[],"usage":{"credits_remaining":8}}`))
		}
	}))
	defer server.Close()
	store := newFakeKeenableStore()
	svc := NewKeenableService(store, testKeenableConfig("test-keenable-secret"),
		WithKeenableBaseURL(server.URL), WithKeenableHTTPClient(server.Client()), WithKeenableNow(func() time.Time { return now }))
	store.settings[1] = keenableSealedSettings(t, 1, apiKey)

	if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"}); !keenable.IsRateLimited(err) {
		t.Fatalf("expected rate limited error, got %v", err)
	}
	settings := store.settings[1]
	if settings.ConsecutiveFailures != 1 || settings.BackoffUntil == nil || !settings.BackoffUntil.Equal(now.Add(10*time.Second)) {
		t.Fatalf("unexpected 429 backoff state: %#v", settings)
	}
	if settings.LastError == "" || strings.Contains(settings.LastError, apiKey) {
		t.Fatalf("unexpected sanitized last error: %q", settings.LastError)
	}
	now = now.Add(5 * time.Second)
	assertKeenableErrorCode(t, func() error {
		_, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"})
		return err
	}(), "keenable_backoff_active")
	if calls != 1 {
		t.Fatalf("backoff call must not hit server, got %d calls", calls)
	}
	now = now.Add(6 * time.Second)
	mu.Lock()
	mode = "500"
	mu.Unlock()
	if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"}); !keenable.IsServerError(err) {
		t.Fatalf("expected server error, got %v", err)
	}
	settings = store.settings[1]
	if settings.ConsecutiveFailures != 2 || settings.BackoffUntil == nil {
		t.Fatalf("unexpected 500 backoff state: %#v", settings)
	}
	expectedBackoff := now.Add(60 * time.Second)
	if !settings.BackoffUntil.Equal(expectedBackoff) {
		t.Fatalf("expected exponential backoff %s, got %s", expectedBackoff, settings.BackoffUntil)
	}
	if strings.Contains(settings.LastError, apiKey) {
		t.Fatalf("api key leaked in last error: %q", settings.LastError)
	}

	mu.Lock()
	mode = "ok"
	apiKey = "user-one-new-key"
	mu.Unlock()
	updated, err := svc.UpdateSettings(context.Background(), 1, UpdateKeenableSettingsInput{APIKey: keenableStringPtr(apiKey)})
	if err != nil {
		t.Fatalf("UpdateSettings new key: %v", err)
	}
	if updated.ConsecutiveFailures != 0 || updated.BackoffUntil != nil || updated.LastError != "" || updated.CreditsRemaining != nil || updated.CreditsUpdatedAt != nil {
		t.Fatalf("new key must reset runtime error state: %#v", updated)
	}
	if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"}); err != nil {
		t.Fatalf("Search after new key: %v", err)
	}
	if store.settings[1].ConsecutiveFailures != 0 || store.settings[1].BackoffUntil != nil || store.settings[1].LastError != "" {
		t.Fatalf("successful call must clear error state: %#v", store.settings[1])
	}
}

func TestKeenableServiceAuthAndNetworkFailuresRecordBackoff(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"bad key user-one-key"}`))
	}))
	defer server.Close()
	store := newFakeKeenableStore()
	svc := NewKeenableService(store, testKeenableConfig("test-keenable-secret"),
		WithKeenableBaseURL(server.URL), WithKeenableHTTPClient(server.Client()), WithKeenableNow(func() time.Time { return now }))
	store.settings[1] = keenableSealedSettings(t, 1, "user-one-key")
	if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"}); !keenable.IsUnauthorized(err) {
		t.Fatalf("expected unauthorized error, got %v", err)
	}
	settings := store.settings[1]
	if settings.BackoffUntil == nil || !strings.Contains(strings.ToLower(settings.LastError), "auth") || strings.Contains(settings.LastError, "user-one-key") {
		t.Fatalf("unexpected auth failure state: %#v", settings)
	}

	closedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closedServer.URL
	closedServer.Close()
	store2 := newFakeKeenableStore()
	svc2 := NewKeenableService(store2, testKeenableConfig("test-keenable-secret"),
		WithKeenableBaseURL(closedURL), WithKeenableHTTPClient(&http.Client{Timeout: time.Second}), WithKeenableNow(func() time.Time { return now }))
	store2.settings[2] = keenableSealedSettings(t, 2, "user-two-key")
	if _, err := svc2.Search(context.Background(), 2, keenable.SearchRequest{Query: "q"}); !keenable.IsNetworkError(err) {
		t.Fatalf("expected network error, got %v", err)
	}
	networkSettings := store2.settings[2]
	if networkSettings.ConsecutiveFailures != 1 || networkSettings.BackoffUntil == nil || networkSettings.LastError == "" {
		t.Fatalf("unexpected network failure state: %#v", networkSettings)
	}
}

func TestKeenableServiceFetchRecordsEffectiveCredits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"results": [
				{"url":"https://93.184.216.34/a","content":"a","status":"ok","usage":{"credits":8}},
				{"url":"https://93.184.216.34/b","content":"b","status":"ok","usage":{"credits_remaining":7.5}}
			]
		}`))
	}))
	defer server.Close()
	store := newFakeKeenableStore()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	svc := NewKeenableService(store, testKeenableConfig("test-keenable-secret"),
		WithKeenableBaseURL(server.URL), WithKeenableHTTPClient(server.Client()), WithKeenableNow(func() time.Time { return now }))
	settings := keenableSealedSettings(t, 1, "user-one-key")
	credits := 10.0
	settings.CreditsRemaining = &credits
	store.settings[1] = settings
	response, err := svc.Fetch(context.Background(), 1, keenable.FetchRequest{URLs: []string{"https://93.184.216.34/a", "https://93.184.216.34/b"}})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(response.Results) != 2 || response.EffectiveCreditsRemaining() == nil || *response.EffectiveCreditsRemaining() != 7.5 {
		t.Fatalf("unexpected fetch response: %#v", response)
	}
	if store.settings[1].CreditsRemaining == nil || *store.settings[1].CreditsRemaining != 7.5 || store.settings[1].CreditsUpdatedAt == nil {
		t.Fatalf("expected credits remaining updated: %#v", store.settings[1])
	}
	usage := store.usage[fakeKeenableUsageKey(1, now)]
	if usage.FetchCalls != 1 || usage.TotalCalls != 1 || usage.CreditsSpent != 2.5 {
		t.Fatalf("unexpected fetch usage: %#v", usage)
	}
}

func TestKeenableServiceUpdateSettingsValidationAndClear(t *testing.T) {
	store := newFakeKeenableStore()
	svc := NewKeenableService(store, testKeenableConfig("test-keenable-secret"))
	invalidInputs := []UpdateKeenableSettingsInput{
		{RPSLimit: keenableIntPtr(0)},
		{RPSLimit: keenableIntPtr(6)},
		{DailyCallLimit: keenableIntPtr(0)},
		{EnrichmentDailyLimit: keenableIntPtr(-1)},
		{DiscoveryMaxResults: keenableIntPtr(51)},
		{DiscoveryIntervalMinutes: keenableIntPtr(0)},
	}
	for index, input := range invalidInputs {
		if _, err := svc.UpdateSettings(context.Background(), 1, input); err == nil {
			t.Fatalf("invalid input %d must fail", index)
		}
	}
	status, err := svc.UpdateSettings(context.Background(), 1, UpdateKeenableSettingsInput{
		Enabled:           keenableBoolPtr(true),
		APIKey:            keenableStringPtr("key-12345678"),
		DiscoveryKeywords: &[]string{" alpha ", "alpha", "beta"},
	})
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if len(status.DiscoveryKeywords) != 2 || status.DiscoveryKeywords[0] != "alpha" || status.DiscoveryKeywords[1] != "beta" {
		t.Fatalf("unexpected normalized keywords: %#v", status.DiscoveryKeywords)
	}
	store.settings[1] = func() domain.KeenableUserSettings {
		settings := store.settings[1]
		settings.ConsecutiveFailures = 3
		settings.LastError = "previous error"
		zero := 0.0
		settings.CreditsRemaining = &zero
		return settings
	}()
	cleared, err := svc.UpdateSettings(context.Background(), 1, UpdateKeenableSettingsInput{ClearAPIKey: true})
	if err != nil {
		t.Fatalf("clear key: %v", err)
	}
	if cleared.Enabled || cleared.Configured || cleared.APIKeyHint != "" || cleared.ConsecutiveFailures != 0 || cleared.LastError != "" || cleared.CreditsRemaining != nil {
		t.Fatalf("clear key must reset state and disable: %#v", cleared)
	}
}

func TestKeenableServiceUpdateSettingsAutoEnablesOnFirstKey(t *testing.T) {
	store := newFakeKeenableStore()
	svc := NewKeenableService(store, testKeenableConfig("test-keenable-secret"))

	status, err := svc.UpdateSettings(context.Background(), 1, UpdateKeenableSettingsInput{
		APIKey: keenableStringPtr("first-key-123456"),
	})
	if err != nil {
		t.Fatalf("first key save error: %v", err)
	}
	if !status.Configured || !status.Enabled {
		t.Fatalf("first key save must configure and enable Keenable: %#v", status)
	}

	disabled, err := svc.UpdateSettings(context.Background(), 2, UpdateKeenableSettingsInput{
		APIKey:  keenableStringPtr("second-key-123456"),
		Enabled: keenableBoolPtr(false),
	})
	if err != nil {
		t.Fatalf("explicit disabled key save error: %v", err)
	}
	if !disabled.Configured || disabled.Enabled {
		t.Fatalf("explicit enabled=false must be respected: %#v", disabled)
	}

	replaced, err := svc.UpdateSettings(context.Background(), 2, UpdateKeenableSettingsInput{
		APIKey: keenableStringPtr("second-key-replaced"),
	})
	if err != nil {
		t.Fatalf("replaced key save error: %v", err)
	}
	if !replaced.Configured || !replaced.Enabled {
		t.Fatalf("replacing key without enabled must enable when previously disabled: %#v", replaced)
	}

	cleared, err := svc.UpdateSettings(context.Background(), 1, UpdateKeenableSettingsInput{ClearAPIKey: true})
	if err != nil {
		t.Fatalf("clear key error: %v", err)
	}
	if cleared.Configured || cleared.Enabled {
		t.Fatalf("clear key must remain disabled: %#v", cleared)
	}
}

func TestKeenableServiceInsufficientCreditsRecoversOnReenableAndAfterCooldown(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	toppedUp := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ok := toppedUp
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":"insufficient_credits"}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[],"usage":{"credits_remaining":50}}`))
	}))
	defer server.Close()

	store := newFakeKeenableStore()
	svc := NewKeenableService(store, testKeenableConfig("test-keenable-secret"),
		WithKeenableBaseURL(server.URL), WithKeenableHTTPClient(server.Client()),
		WithKeenableNow(func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}))
	store.settings[1] = keenableSealedSettings(t, 1, "user-one-key")
	store.settings[2] = keenableSealedSettings(t, 2, "user-two-key")

	// 用户 1 与用户 2 均触发 402
	if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"}); !keenable.IsInsufficientCredits(err) {
		t.Fatalf("user 1 expected 402, got %v", err)
	}
	if _, err := svc.Search(context.Background(), 2, keenable.SearchRequest{Query: "q"}); !keenable.IsInsufficientCredits(err) {
		t.Fatalf("user 2 expected 402, got %v", err)
	}

	// 冷却期内仍拦截
	mu.Lock()
	now = now.Add(30 * time.Minute)
	toppedUp = true
	mu.Unlock()
	assertKeenableErrorCode(t, func() error {
		_, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"})
		return err
	}(), "keenable_insufficient_credits")

	// 用户 1 在设置中重新保存启用（不更换 API Key）→ 立即恢复
	updated, err := svc.UpdateSettings(context.Background(), 1, UpdateKeenableSettingsInput{Enabled: keenableBoolPtr(true)})
	if err != nil {
		t.Fatalf("UpdateSettings re-enable: %v", err)
	}
	if updated.CreditsRemaining != nil || updated.LastError != "" {
		t.Fatalf("re-enable must clear 402 lock: %#v", updated)
	}
	if _, err := svc.Search(context.Background(), 1, keenable.SearchRequest{Query: "q"}); err != nil {
		t.Fatalf("user 1 should recover immediately after re-enable: %v", err)
	}
	if store.settings[1].CreditsRemaining == nil || *store.settings[1].CreditsRemaining != 50 {
		t.Fatalf("user 1 credits should refresh to 50: %#v", store.settings[1].CreditsRemaining)
	}

	// 用户 2 未改设置，满 1 小时冷却后自动放行探活并恢复
	mu.Lock()
	now = now.Add(31 * time.Minute)
	mu.Unlock()
	if _, err := svc.Search(context.Background(), 2, keenable.SearchRequest{Query: "q"}); err != nil {
		t.Fatalf("user 2 should recover automatically after 1h cooldown: %v", err)
	}
	if store.settings[2].CreditsRemaining == nil || *store.settings[2].CreditsRemaining != 50 {
		t.Fatalf("user 2 credits should refresh to 50: %#v", store.settings[2].CreditsRemaining)
	}
}

func TestKeenableServiceConcurrentCreditsSpentNotDoubleCounted(t *testing.T) {
	store := newFakeKeenableStore()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	usageDate := keenableUsageDate(now)
	settings := keenableSealedSettings(t, 1, "user-one-key")
	initialCredits := 10.0
	settings.CreditsRemaining = &initialCredits
	settings.CreditsUpdatedAt = &now
	store.settings[1] = settings

	// 模拟两路并发请求：请求 A (t0+10ms) 返回余额 9.0，请求 B (t0+20ms) 先完成返回余额 8.0，A 后完成。
	startA := now.Add(10 * time.Millisecond)
	startB := now.Add(20 * time.Millisecond)
	doneB := now.Add(100 * time.Millisecond)
	doneA := now.Add(150 * time.Millisecond)
	remB := 8.0
	remA := 9.0

	if err := store.RecordKeenableSuccess(context.Background(), 1, usageDate, &remB, startB, doneB); err != nil {
		t.Fatalf("record B: %v", err)
	}
	if err := store.RecordKeenableSuccess(context.Background(), 1, usageDate, &remA, startA, doneA); err != nil {
		t.Fatalf("record A: %v", err)
	}
	if store.settings[1].CreditsRemaining == nil || *store.settings[1].CreditsRemaining != 8.0 {
		t.Fatalf("stale concurrent response overwrote credits_remaining: %#v", store.settings[1].CreditsRemaining)
	}
	if got := store.usage[fakeKeenableUsageKey(1, usageDate)].CreditsSpent; got != 2.0 {
		t.Fatalf("concurrent out-of-order credits_spent = %v, want 2.0", got)
	}

	// 后续顺序请求 C (t0+200ms) 返回 7.0：只应增量扣除 1.0，总计 3.0。
	startC := now.Add(200 * time.Millisecond)
	doneC := now.Add(250 * time.Millisecond)
	remC := 7.0
	if err := store.RecordKeenableSuccess(context.Background(), 1, usageDate, &remC, startC, doneC); err != nil {
		t.Fatalf("record C: %v", err)
	}
	if got := store.usage[fakeKeenableUsageKey(1, usageDate)].CreditsSpent; got != 3.0 {
		t.Fatalf("total credits_spent after C = %v, want 3.0", got)
	}
}
