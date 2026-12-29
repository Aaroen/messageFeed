package service

import (
	"context"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/keenable"
)

type memKeenablePoolStore struct {
	mu       sync.Mutex
	settings map[int64]domain.KeenableUserSettings
	usage    map[int64]domain.KeenableDailyUsage
	circuits map[string]domain.KeenableCircuitState
}

func newMemKeenablePoolStore() *memKeenablePoolStore {
	return &memKeenablePoolStore{
		settings: map[int64]domain.KeenableUserSettings{},
		usage:    map[int64]domain.KeenableDailyUsage{},
		circuits: map[string]domain.KeenableCircuitState{},
	}
}

func circuitKey(userID int64, pool domain.KeenablePool) string {
	return string(rune('0'+userID)) + ":" + string(pool)
}

func (s *memKeenablePoolStore) GetKeenableUserSettings(_ context.Context, userID int64) (domain.KeenableUserSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.settings[userID]
	if !ok {
		return domain.KeenableUserSettings{}, domain.ErrNotFound
	}
	return st, nil
}

func (s *memKeenablePoolStore) SaveKeenableUserSettings(_ context.Context, settings domain.KeenableUserSettings) (domain.KeenableUserSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[settings.UserID] = settings
	return settings, nil
}

func (s *memKeenablePoolStore) GetKeenableDailyUsage(_ context.Context, userID int64, _ time.Time) (domain.KeenableDailyUsage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.usage[userID]
	if !ok {
		return domain.KeenableDailyUsage{}, domain.ErrNotFound
	}
	return u, nil
}

func (s *memKeenablePoolStore) ConsumeKeenableDailyCall(_ context.Context, userID int64, usageDate time.Time, kind domain.KeenableCallKind, dailyCallLimit int, enrichmentDailyLimit int) (domain.KeenableDailyUsage, bool, error) {
	return s.ConsumeKeenableDailyCallForPool(context.Background(), userID, usageDate, kind, domain.KeenablePoolInteractive, dailyCallLimit, enrichmentDailyLimit, 0.60)
}

func (s *memKeenablePoolStore) ConsumeKeenableDailyCallForPool(_ context.Context, userID int64, _ time.Time, kind domain.KeenableCallKind, pool domain.KeenablePool, dailyCallLimit int, enrichmentDailyLimit int, backgroundMaxRatio float64) (domain.KeenableDailyUsage, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage[userID]
	u.UserID = userID
	if u.TotalCalls >= dailyCallLimit {
		return u, false, nil
	}
	if kind == domain.KeenableCallKindEnrichment && u.EnrichmentCalls >= enrichmentDailyLimit {
		return u, false, nil
	}
	if pool == domain.KeenablePoolBackground {
		bgCap := int(math.Floor(float64(dailyCallLimit) * backgroundMaxRatio))
		if u.BackgroundCalls >= bgCap {
			return u, false, nil
		}
	}
	u.TotalCalls++
	if pool == domain.KeenablePoolBackground {
		u.BackgroundCalls++
	} else {
		u.InteractiveCalls++
	}
	s.usage[userID] = u
	return u, true, nil
}

func (s *memKeenablePoolStore) RecordKeenableSuccess(_ context.Context, userID int64, _ time.Time, creditsRemaining *float64, _ time.Time, completedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.settings[userID]
	if creditsRemaining != nil {
		v := *creditsRemaining
		st.CreditsRemaining = &v
		t := completedAt
		st.CreditsUpdatedAt = &t
	}
	st.LastError = ""
	s.settings[userID] = st
	return nil
}

func (s *memKeenablePoolStore) RecordKeenableFailure(_ context.Context, userID int64, consecutiveFailures int, backoffUntil time.Time, lastError string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.settings[userID]
	st.ConsecutiveFailures = consecutiveFailures
	t := backoffUntil
	st.BackoffUntil = &t
	st.LastError = lastError
	s.settings[userID] = st
	return nil
}

func (s *memKeenablePoolStore) RecordKeenableInsufficientCredits(_ context.Context, userID int64, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.settings[userID]
	zero := 0.0
	st.CreditsRemaining = &zero
	t := now
	st.CreditsUpdatedAt = &t
	s.settings[userID] = st
	return nil
}

func (s *memKeenablePoolStore) ListKeenableCircuitStates(_ context.Context, userID int64) ([]domain.KeenableCircuitState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.KeenableCircuitState
	for _, pool := range []domain.KeenablePool{domain.KeenablePoolInteractive, domain.KeenablePoolBackground} {
		if st, ok := s.circuits[circuitKey(userID, pool)]; ok {
			out = append(out, st)
		}
	}
	return out, nil
}

func (s *memKeenablePoolStore) AcquireKeenableCircuitGate(_ context.Context, userID int64, pool domain.KeenablePool, now time.Time, probeLease time.Duration) (domain.KeenableCircuitGateResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := circuitKey(userID, pool)
	st, ok := s.circuits[key]
	if !ok {
		st = domain.KeenableCircuitState{UserID: userID, Pool: pool, State: domain.KeenableCircuitClosed}
		s.circuits[key] = st
	}
	if st.LastErrorClass == domain.KeenableErrorClassAuthError {
		return domain.KeenableCircuitGateResult{Allowed: false, State: st}, nil
	}
	switch st.State {
	case domain.KeenableCircuitClosed, "":
		return domain.KeenableCircuitGateResult{Allowed: true, State: st}, nil
	case domain.KeenableCircuitOpen, domain.KeenableCircuitOpenExtended:
		if st.BackoffUntil != nil && now.Before(*st.BackoffUntil) {
			return domain.KeenableCircuitGateResult{Allowed: false, State: st}, nil
		}
		next := domain.KeenableCircuitHalfOpen
		if st.State == domain.KeenableCircuitOpenExtended {
			next = domain.KeenableCircuitHalfOpenExtended
		}
		lease := now.Add(probeLease)
		st.State = next
		st.ProbeLeasedUntil = &lease
		s.circuits[key] = st
		return domain.KeenableCircuitGateResult{Allowed: true, Probe: true, State: st}, nil
	case domain.KeenableCircuitHalfOpen, domain.KeenableCircuitHalfOpenExtended:
		if st.ProbeLeasedUntil != nil && now.Before(*st.ProbeLeasedUntil) {
			return domain.KeenableCircuitGateResult{Allowed: false, State: st}, nil
		}
		lease := now.Add(probeLease)
		st.ProbeLeasedUntil = &lease
		s.circuits[key] = st
		return domain.KeenableCircuitGateResult{Allowed: true, Probe: true, State: st}, nil
	default:
		return domain.KeenableCircuitGateResult{Allowed: true, State: st}, nil
	}
}

func (s *memKeenablePoolStore) RecordKeenableCircuitSuccess(_ context.Context, userID int64, pool domain.KeenablePool, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.circuits[circuitKey(userID, pool)] = domain.KeenableCircuitState{UserID: userID, Pool: pool, State: domain.KeenableCircuitClosed, UpdatedAt: now}
	for _, p := range []domain.KeenablePool{domain.KeenablePoolInteractive, domain.KeenablePoolBackground} {
		k := circuitKey(userID, p)
		if st, ok := s.circuits[k]; ok && (st.LastErrorClass == domain.KeenableErrorClassInsufficientCredits || st.LastErrorClass == domain.KeenableErrorClassAuthError) {
			s.circuits[k] = domain.KeenableCircuitState{UserID: userID, Pool: p, State: domain.KeenableCircuitClosed, UpdatedAt: now}
		}
	}
	return nil
}

func (s *memKeenablePoolStore) RecordKeenableCircuitFailure(_ context.Context, userID int64, pool domain.KeenablePool, input domain.KeenableCircuitFailureInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := input.Now
	switch input.ErrorClass {
	case domain.KeenableErrorClassAuthError:
		for _, p := range []domain.KeenablePool{domain.KeenablePoolInteractive, domain.KeenablePoolBackground} {
			s.circuits[circuitKey(userID, p)] = domain.KeenableCircuitState{
				UserID: userID, Pool: p, State: domain.KeenableCircuitOpenExtended,
				LastErrorClass: domain.KeenableErrorClassAuthError, LastError: input.LastError, UpdatedAt: now,
			}
		}
	case domain.KeenableErrorClassInsufficientCredits:
		until := now.Add(time.Hour)
		for _, p := range []domain.KeenablePool{domain.KeenablePoolInteractive, domain.KeenablePoolBackground} {
			s.circuits[circuitKey(userID, p)] = domain.KeenableCircuitState{
				UserID: userID, Pool: p, State: domain.KeenableCircuitOpen, BackoffUntil: &until,
				LastErrorClass: domain.KeenableErrorClassInsufficientCredits, LastError: input.LastError, UpdatedAt: now,
			}
		}
	case domain.KeenableErrorClassRateLimit:
		key := circuitKey(userID, pool)
		st := s.circuits[key]
		st.UserID = userID
		st.Pool = pool
		st.ConsecutiveFailures++
		delay := input.RetryAfter
		if delay <= 0 {
			delay = time.Minute
		}
		if st.State == domain.KeenableCircuitHalfOpen || st.State == domain.KeenableCircuitHalfOpenExtended {
			st.State = domain.KeenableCircuitOpenExtended
			if delay < 15*time.Minute {
				delay = 15 * time.Minute
			}
		} else {
			st.State = domain.KeenableCircuitOpen
		}
		until := now.Add(delay)
		st.BackoffUntil = &until
		st.ProbeLeasedUntil = nil
		st.LastErrorClass = domain.KeenableErrorClassRateLimit
		st.LastError = input.LastError
		st.UpdatedAt = now
		s.circuits[key] = st
	default:
		key := circuitKey(userID, pool)
		st := s.circuits[key]
		st.UserID = userID
		st.Pool = pool
		if st.State == domain.KeenableCircuitHalfOpen || st.State == domain.KeenableCircuitHalfOpenExtended {
			st.State = domain.KeenableCircuitOpenExtended
			until := now.Add(15 * time.Minute)
			st.BackoffUntil = &until
			st.ProbeLeasedUntil = nil
			st.ConsecutiveFailures++
		} else {
			if st.WindowStartedAt == nil || now.Sub(*st.WindowStartedAt) > 5*time.Minute {
				ws := now
				st.WindowStartedAt = &ws
				st.ConsecutiveFailures = 1
			} else {
				st.ConsecutiveFailures++
			}
			if st.ConsecutiveFailures >= 3 {
				st.State = domain.KeenableCircuitOpen
				until := now.Add(4 * time.Minute)
				st.BackoffUntil = &until
			}
		}
		st.LastErrorClass = domain.KeenableErrorClassServerError
		st.LastError = input.LastError
		st.UpdatedAt = now
		s.circuits[key] = st
	}
	return nil
}

func (s *memKeenablePoolStore) ResetKeenableCircuitStates(_ context.Context, userID int64, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range []domain.KeenablePool{domain.KeenablePoolInteractive, domain.KeenablePoolBackground} {
		s.circuits[circuitKey(userID, p)] = domain.KeenableCircuitState{UserID: userID, Pool: p, State: domain.KeenableCircuitClosed, UpdatedAt: now}
	}
	return nil
}

func TestKeenablePoolIsolationBulkheadAndSingleProbe(t *testing.T) {
	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	store := newMemKeenablePoolStore()
	cfg := config.Config{LLM: config.LLMConfig{ConfigSecret: "test-secret-123456"}}
	svc := NewKeenableService(store, cfg, WithKeenableNow(func() time.Time { return now }), WithKeenableSearchCache(NewInMemorySearchCache(32)))

	key := "kn-secret-test-key"
	enabled := true
	limit := 10
	rps := 5
	if _, err := svc.UpdateSettings(context.Background(), 1, UpdateKeenableSettingsInput{
		Enabled:        &enabled,
		APIKey:         &key,
		DailyCallLimit: &limit,
		RPSLimit:       &rps,
	}); err != nil {
		t.Fatalf("UpdateSettings error: %v", err)
	}

	// 1. Background consumes up to 60% (6 of 10), then background is blocked while interactive (40% reserved) remains allowed!
	for i := 0; i < 6; i++ {
		if _, allowed, err := store.ConsumeKeenableDailyCallForPool(context.Background(), 1, now, domain.KeenableCallKindAgent, domain.KeenablePoolBackground, 10, 10, 0.60); err != nil || !allowed {
			t.Fatalf("bg call %d expected allowed, got allowed=%v err=%v", i, allowed, err)
		}
	}
	if _, allowed, _ := store.ConsumeKeenableDailyCallForPool(context.Background(), 1, now, domain.KeenableCallKindAgent, domain.KeenablePoolBackground, 10, 10, 0.60); allowed {
		t.Fatalf("expected 7th background call to be rejected by 60%% bulkhead")
	}
	if _, allowed, _ := store.ConsumeKeenableDailyCallForPool(context.Background(), 1, now, domain.KeenableCallKindAgent, domain.KeenablePoolInteractive, 10, 10, 0.60); !allowed {
		t.Fatalf("expected interactive call to pass inside reserved 40%% pool")
	}

	// 2. Background circuit trips open after 3 server errors; interactive stays closed!
	for i := 0; i < 3; i++ {
		_ = store.RecordKeenableCircuitFailure(context.Background(), 1, domain.KeenablePoolBackground, domain.KeenableCircuitFailureInput{
			ErrorClass: domain.KeenableErrorClassServerError, LastError: "502", Now: now,
		})
	}
	bgGate, _ := store.AcquireKeenableCircuitGate(context.Background(), 1, domain.KeenablePoolBackground, now, 30*time.Second)
	intGate, _ := store.AcquireKeenableCircuitGate(context.Background(), 1, domain.KeenablePoolInteractive, now, 30*time.Second)
	if bgGate.Allowed || !intGate.Allowed {
		t.Fatalf("expected background open and interactive closed, got bg=%v int=%v", bgGate.Allowed, intGate.Allowed)
	}

	// 3. After backoff expires, single-probe lease allows ONLY 1 of 20 concurrent goroutines!
	afterBackoff := now.Add(5 * time.Minute)
	var allowedCount atomic.Int32
	var wg sync.WaitGroup
	wg.Add(20)
	for i := 0; i < 20; i++ {
		go func() {
			defer wg.Done()
			g, _ := store.AcquireKeenableCircuitGate(context.Background(), 1, domain.KeenablePoolBackground, afterBackoff, 30*time.Second)
			if g.Allowed {
				allowedCount.Add(1)
			}
		}()
	}
	wg.Wait()
	if allowedCount.Load() != 1 {
		t.Fatalf("expected exactly 1 single-probe allowed, got %d", allowedCount.Load())
	}

	// 4. Probe failure -> open_extended (15m) -> half_open_extended -> success -> closed!
	_ = store.RecordKeenableCircuitFailure(context.Background(), 1, domain.KeenablePoolBackground, domain.KeenableCircuitFailureInput{
		ErrorClass: domain.KeenableErrorClassServerError, LastError: "still 502", Now: afterBackoff,
	})
	states, _ := store.ListKeenableCircuitStates(context.Background(), 1)
	var bgState domain.KeenableCircuitState
	for _, st := range states {
		if st.Pool == domain.KeenablePoolBackground {
			bgState = st
		}
	}
	if bgState.State != domain.KeenableCircuitOpenExtended {
		t.Fatalf("expected open_extended after half_open failure, got %s", bgState.State)
	}
	afterExtended := afterBackoff.Add(16 * time.Minute)
	probe2, _ := store.AcquireKeenableCircuitGate(context.Background(), 1, domain.KeenablePoolBackground, afterExtended, 30*time.Second)
	if !probe2.Allowed || probe2.State.State != domain.KeenableCircuitHalfOpenExtended {
		t.Fatalf("expected half_open_extended probe, got %+v", probe2)
	}
	_ = store.RecordKeenableCircuitSuccess(context.Background(), 1, domain.KeenablePoolBackground, afterExtended)
	recovered, _ := store.AcquireKeenableCircuitGate(context.Background(), 1, domain.KeenablePoolBackground, afterExtended, 30*time.Second)
	if !recovered.Allowed || recovered.State.State != domain.KeenableCircuitClosed {
		t.Fatalf("expected closed after probe success, got %+v", recovered)
	}

	// 5. Auth error blocks both pools persistently until API key update resets circuits.
	_ = store.RecordKeenableCircuitFailure(context.Background(), 1, domain.KeenablePoolBackground, domain.KeenableCircuitFailureInput{
		ErrorClass: domain.KeenableErrorClassAuthError, LastError: "401 unauthorized", Now: afterExtended,
	})
	gInt, _ := store.AcquireKeenableCircuitGate(context.Background(), 1, domain.KeenablePoolInteractive, afterExtended.Add(24*time.Hour), 30*time.Second)
	if gInt.Allowed {
		t.Fatalf("expected auth_error to block interactive pool persistently")
	}
	newKey := "kn-rotated-key-999"
	if _, err := svc.UpdateSettings(context.Background(), 1, UpdateKeenableSettingsInput{APIKey: &newKey}); err != nil {
		t.Fatalf("UpdateSettings rotate key error: %v", err)
	}
	gAfterReset, _ := store.AcquireKeenableCircuitGate(context.Background(), 1, domain.KeenablePoolInteractive, afterExtended.Add(24*time.Hour), 30*time.Second)
	if !gAfterReset.Allowed || gAfterReset.State.State != domain.KeenableCircuitClosed {
		t.Fatalf("expected key rotation to reset auth_error circuit, got %+v", gAfterReset)
	}
}

func TestKeenablePoolRoutingForInternalToolsAndStatus(t *testing.T) {
	if got := keenablePoolForInternalTool(ExecuteInternalToolInput{Provider: "event_research"}); got != domain.KeenablePoolBackground {
		t.Fatalf("expected event_research -> background, got %s", got)
	}
	if got := keenablePoolForInternalTool(ExecuteInternalToolInput{Provider: "proactive"}); got != domain.KeenablePoolBackground {
		t.Fatalf("expected proactive -> background, got %s", got)
	}
	if got := keenablePoolForInternalTool(ExecuteInternalToolInput{Provider: "slack"}); got != domain.KeenablePoolInteractive {
		t.Fatalf("expected slack -> interactive, got %s", got)
	}

	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	fake := &fakeAgentKeenableToolService{
		settingsFn: func(_ context.Context, _ int64) (KeenableSettingsStatus, error) {
			return KeenableSettingsStatus{
				Configured:     true,
				HasAPIKey:      true,
				Enabled:        true,
				DailyCallLimit: 100,
				TodayUsage:     KeenableDailyUsageStatus{TotalCalls: 60, BackgroundCalls: 60},
				Circuits: map[string]KeenableCircuitStatus{
					"background":  {Pool: "background", State: "closed"},
					"interactive": {Pool: "interactive", State: "closed"},
				},
			}, nil
		},
	}
	bgStatus := resolveUserSearchBackendStatusForPool(context.Background(), 1, "auto", domain.KeenablePoolBackground, fake, AgentSearchBackendConfiguration{}, func() time.Time { return now })
	intStatus := resolveUserSearchBackendStatusForPool(context.Background(), 1, "auto", domain.KeenablePoolInteractive, fake, AgentSearchBackendConfiguration{}, func() time.Time { return now })
	if !bgStatus.KeenableRestricted || intStatus.KeenableRestricted {
		t.Fatalf("expected bg restricted at 60/60 while interactive remains unrestricted: bg=%+v int=%+v", bgStatus, intStatus)
	}
}

func TestKeenableSearchCacheHitSkipsQuotaAndDropsCredits(t *testing.T) {
	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	store := newMemKeenablePoolStore()
	cfg := config.Config{LLM: config.LLMConfig{ConfigSecret: "cache-test-secret-123"}}
	cache := NewInMemorySearchCache(16)
	svc := NewKeenableService(store, cfg, WithKeenableNow(func() time.Time { return now }), WithKeenableSearchCache(cache))
	key := "kn-cache-test-key"
	enabled := true
	limit := 10
	if _, err := svc.UpdateSettings(context.Background(), 1, UpdateKeenableSettingsInput{Enabled: &enabled, APIKey: &key, DailyCallLimit: &limit}); err != nil {
		t.Fatalf("UpdateSettings failed: %v", err)
	}
	// Pre-warm cache for user 1 as if previous search returned results.
	cacheKey := buildUserSearchCacheKey(1, "keenable", "golang 1.26", "realtime", "")
	cache.Set(cacheKey, SearchCacheEntry{
		Results:    []agentWebSearchResult{{Title: "Go 1.26", URL: "https://go.dev/doc/go1.26", Snippet: "Release notes"}},
		Engine:     "keenable",
		CachedAt:   now,
		FreshUntil: now.Add(5 * time.Minute),
		StaleUntil: now.Add(30 * time.Minute),
	})
	resp, err := svc.SearchForUser(context.Background(), 1, domain.KeenableCallSourceAgent, keenable.SearchRequest{Query: "golang 1.26", Mode: "realtime", MaxResults: 5})
	if err != nil {
		t.Fatalf("SearchForUser cache hit failed: %v", err)
	}
	if len(resp.Results) != 1 || resp.Usage.CreditsRemaining != nil {
		t.Fatalf("expected 1 cached result without CreditsRemaining, got %+v", resp)
	}
	if u := store.usage[1]; u.TotalCalls != 0 {
		t.Fatalf("expected cache hit to consume 0 quota, got %d", u.TotalCalls)
	}
}

func TestKeenableWorkersYieldDuringActiveInteractiveTurn(t *testing.T) {
	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	disc := NewKeenableDiscoveryService(KeenableDiscoveryServiceOptions{
		Store:                    &fakeKeenableDiscoveryStore{users: []domain.KeenableUserSettings{{UserID: 1, Enabled: true, DiscoveryEnabled: true, DiscoveryKeywords: []string{"ai", "llm", "chip", "gpu"}}}},
		Sources:                  newFakeSourceRepository(),
		Items:                    &fakeKeenableDiscoveryItemRepository{},
		Searcher:                 &fakeKeenableDiscoverySearcher{},
		Now:                      func() time.Time { return now },
		HasActiveInteractiveTurn: func() bool { return true },
	})
	dRes, err := disc.RunOnce(context.Background(), RunKeenableDiscoveryOnceInput{Now: now})
	if err != nil || dRes.UsersChecked != 0 || dRes.Searches != 0 {
		t.Fatalf("expected discovery to yield on active interactive turn, got res=%+v err=%v", dRes, err)
	}

	enrich := NewKeenableEnrichmentService(
		&fakeKeenableEnrichmentStore{users: []domain.KeenableUserSettings{{UserID: 1, Enabled: true, EnrichmentEnabled: true}}},
		&fakeKeenableEnrichmentFetcher{},
		WithKeenableEnrichmentNow(func() time.Time { return now }),
		WithKeenableEnrichmentActiveTurnChecker(func() bool { return true }),
	)
	eRes, err := enrich.RunOnce(context.Background(), RunKeenableEnrichmentOnceInput{Now: now})
	if err != nil || eRes.UsersChecked != 0 || eRes.ItemsScanned != 0 {
		t.Fatalf("expected enrichment to yield on active interactive turn, got res=%+v err=%v", eRes, err)
	}
}

func TestKeenableBackoffErrorIncludesRetryAfterSeconds(t *testing.T) {
	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	until := now.Add(420 * time.Second)
	appErr := keenableAppError(domain.ErrorKindRateLimited, "keenable_backoff_active", "Keenable 调用处于退避期", "keenable.execute", true, nil)
	wrapped := wrapKeenableBackoffError(appErr, &until, now)
	res := keenableToolErrorResult(PiToolKeenableSearch, keenableSearchCapabilityKey, wrapped)
	if !strings.Contains(res.Content, "420 秒") || !strings.Contains(res.Content, until.UTC().Format(time.RFC3339)) {
		t.Fatalf("expected remaining seconds and RFC3339 time, got %q", res.Content)
	}
	if res.StructuredContent["retry_after_seconds"] != 420 || res.StructuredContent["backoff_until"] != until.UTC().Format(time.RFC3339) {
		t.Fatalf("unexpected structured backoff fields: %+v", res.StructuredContent)
	}
}
