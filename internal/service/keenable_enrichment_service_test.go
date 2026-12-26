package service

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/keenable"
)

type fakeKeenableEnrichmentStore struct {
	mu      sync.Mutex
	users   []domain.KeenableUserSettings
	items   map[int64][]domain.Item
	updates []fakeKeenableEnrichmentUpdate
}

type fakeKeenableEnrichmentUpdate struct {
	UserID         int64
	ItemID         int64
	ContentSnippet string
	EnrichedAt     time.Time
}

func newFakeKeenableEnrichmentStore() *fakeKeenableEnrichmentStore {
	return &fakeKeenableEnrichmentStore{items: map[int64][]domain.Item{}}
}

func (s *fakeKeenableEnrichmentStore) ListKeenableEnrichmentUsers(_ context.Context, limit int) ([]domain.KeenableUserSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	users := append([]domain.KeenableUserSettings(nil), s.users...)
	if limit > 0 && len(users) > limit {
		users = users[:limit]
	}
	return users, nil
}

func (s *fakeKeenableEnrichmentStore) ListKeenableEnrichmentItems(_ context.Context, userID int64, _ time.Time, limit int) ([]domain.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := append([]domain.Item(nil), s.items[userID]...)
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

func (s *fakeKeenableEnrichmentStore) UpdateKeenableItemEnrichment(_ context.Context, userID int64, itemID int64, contentSnippet string, enrichedAt time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates = append(s.updates, fakeKeenableEnrichmentUpdate{
		UserID:         userID,
		ItemID:         itemID,
		ContentSnippet: contentSnippet,
		EnrichedAt:     enrichedAt,
	})
	items := s.items[userID]
	for index := range items {
		if items[index].ID != itemID {
			continue
		}
		if contentSnippet != "" {
			items[index].ContentSnippet = contentSnippet
		}
		value := enrichedAt
		items[index].KeenableEnrichedAt = &value
		s.items[userID] = items
		return true, nil
	}
	return false, nil
}

func (s *fakeKeenableEnrichmentStore) item(userID, itemID int64) (domain.Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.items[userID] {
		if item.ID == itemID {
			return item, true
		}
	}
	return domain.Item{}, false
}

func (s *fakeKeenableEnrichmentStore) updateCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.updates)
}

type fakeKeenableEnrichmentFetcher struct {
	mu      sync.Mutex
	calls   []keenable.FetchRequest
	sources []domain.KeenableCallSource
	handler func(userID int64, request keenable.FetchRequest) (keenable.FetchResponse, error)
}

func (f *fakeKeenableEnrichmentFetcher) FetchForUser(_ context.Context, userID int64, source domain.KeenableCallSource, request keenable.FetchRequest) (keenable.FetchResponse, error) {
	f.mu.Lock()
	f.calls = append(f.calls, request)
	f.sources = append(f.sources, source)
	handler := f.handler
	f.mu.Unlock()
	if handler != nil {
		return handler(userID, request)
	}
	results := make([]keenable.FetchResult, 0, len(request.URLs))
	for _, rawURL := range request.URLs {
		results = append(results, keenable.FetchResult{
			URL:     rawURL,
			Content: "Content for " + rawURL,
			Status:  "ok",
		})
	}
	return keenable.FetchResponse{Results: results}, nil
}

func (f *fakeKeenableEnrichmentFetcher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeKeenableEnrichmentFetcher) lastCall() keenable.FetchRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return keenable.FetchRequest{}
	}
	return f.calls[len(f.calls)-1]
}

func testKeenableEnrichmentUser(userID int64) domain.KeenableUserSettings {
	return domain.KeenableUserSettings{
		UserID:               userID,
		Enabled:              true,
		APIKeyCiphertext:     "ciphertext",
		EnrichmentEnabled:    true,
		EnrichmentDailyLimit: 30,
		DailyCallLimit:       100,
		RPSLimit:             2,
	}
}

func TestKeenableEnrichmentServiceEnrichesShortSnippet(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := newFakeKeenableEnrichmentStore()
	store.users = []domain.KeenableUserSettings{testKeenableEnrichmentUser(1)}
	store.items[1] = []domain.Item{
		{ID: 10, SourceID: 100, URL: "https://93.184.216.34/a", NormalizedURL: "https://93.184.216.34/a", Title: "A", ContentSnippet: "short", FetchedAt: now},
		{ID: 11, SourceID: 100, URL: "https://93.184.216.34/b", NormalizedURL: "https://93.184.216.34/b", Title: "B", ContentSnippet: "", FetchedAt: now},
	}
	fetcher := &fakeKeenableEnrichmentFetcher{
		handler: func(_ int64, request keenable.FetchRequest) (keenable.FetchResponse, error) {
			return keenable.FetchResponse{Results: []keenable.FetchResult{
				{URL: request.URLs[0], Status: "ok", Content: "  Title\r\n\r\n\r\nBody   \r\n"},
				{URL: request.URLs[1], Status: "success", Content: strings.Repeat("长正文", 3000)},
			}}, nil
		},
	}
	svc := NewKeenableEnrichmentService(store, fetcher, WithKeenableEnrichmentNow(func() time.Time { return now }))
	result, err := svc.RunOnce(context.Background(), RunKeenableEnrichmentOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.ItemsEnriched != 2 || result.ItemsFailed != 0 || result.ItemsSkipped != 0 {
		t.Fatalf("unexpected result: %#v", result)
	}
	if fetcher.callCount() != 1 {
		t.Fatalf("fetch call count = %d, want 1", fetcher.callCount())
	}
	if got := fetcher.sources[0]; got != domain.KeenableCallSourceEnrichment {
		t.Fatalf("fetch source = %q, want %q", got, domain.KeenableCallSourceEnrichment)
	}
	call := fetcher.lastCall()
	if len(call.URLs) != 2 || call.Content == nil || call.Content.MaxChars != 8000 {
		t.Fatalf("unexpected fetch request: %#v", call)
	}
	itemA, _ := store.item(1, 10)
	if itemA.ContentSnippet != "Title\n\nBody" {
		t.Fatalf("normalized snippet = %q", itemA.ContentSnippet)
	}
	if itemA.KeenableEnrichedAt == nil || !itemA.KeenableEnrichedAt.Equal(now) {
		t.Fatalf("expected enriched timestamp, got %#v", itemA.KeenableEnrichedAt)
	}
	itemB, _ := store.item(1, 11)
	if runes := []rune(itemB.ContentSnippet); len(runes) != 8000 {
		t.Fatalf("expected snippet truncated to 8000 runes, got %d", len(runes))
	}
	if itemB.KeenableEnrichedAt == nil {
		t.Fatalf("expected item B enriched timestamp")
	}
}

func TestKeenableEnrichmentServiceSkipsLongSnippetAndIsIdempotent(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := newFakeKeenableEnrichmentStore()
	store.users = []domain.KeenableUserSettings{testKeenableEnrichmentUser(1)}
	longSnippet := strings.Repeat("a", 250)
	enrichedAt := now.Add(-time.Hour)
	store.items[1] = []domain.Item{
		{ID: 20, SourceID: 100, URL: "https://93.184.216.34/long", ContentSnippet: longSnippet, FetchedAt: now},
		{ID: 21, SourceID: 100, URL: "https://93.184.216.34/done", ContentSnippet: "short", FetchedAt: now, KeenableEnrichedAt: &enrichedAt},
	}
	fetcher := &fakeKeenableEnrichmentFetcher{}
	svc := NewKeenableEnrichmentService(store, fetcher, WithKeenableEnrichmentNow(func() time.Time { return now }))
	result, err := svc.RunOnce(context.Background(), RunKeenableEnrichmentOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if fetcher.callCount() != 0 {
		t.Fatalf("long or already-enriched items must not trigger fetch, got %d calls", fetcher.callCount())
	}
	if result.ItemsSkipped != 2 {
		t.Fatalf("ItemsSkipped = %d, want 2", result.ItemsSkipped)
	}
	longItem, _ := store.item(1, 20)
	if longItem.ContentSnippet != longSnippet || longItem.KeenableEnrichedAt == nil {
		t.Fatalf("long item should keep content and be marked enriched: %#v", longItem)
	}
	if store.updateCount() != 1 {
		t.Fatalf("expected only long item marked enriched, updates=%d", store.updateCount())
	}
	doneItem, _ := store.item(1, 21)
	if !doneItem.KeenableEnrichedAt.Equal(enrichedAt) {
		t.Fatalf("already enriched item timestamp changed: %#v", doneItem.KeenableEnrichedAt)
	}
}

func TestKeenableEnrichmentServiceSkipsUnsafeURLs(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := newFakeKeenableEnrichmentStore()
	store.users = []domain.KeenableUserSettings{testKeenableEnrichmentUser(1)}
	store.items[1] = []domain.Item{
		{ID: 30, SourceID: 100, URL: "http://127.0.0.1/a", ContentSnippet: "short", FetchedAt: now},
		{ID: 31, SourceID: 100, URL: "file:///etc/passwd", ContentSnippet: "short", FetchedAt: now},
		{ID: 32, SourceID: 100, URL: "http://169.254.169.254/latest", ContentSnippet: "short", FetchedAt: now},
		{ID: 33, SourceID: 100, URL: "https://93.184.216.34/ok", ContentSnippet: "short", FetchedAt: now},
	}
	fetcher := &fakeKeenableEnrichmentFetcher{}
	svc := NewKeenableEnrichmentService(store, fetcher, WithKeenableEnrichmentNow(func() time.Time { return now }))
	result, err := svc.RunOnce(context.Background(), RunKeenableEnrichmentOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.ItemsSkipped != 3 || result.ItemsEnriched != 1 {
		t.Fatalf("unexpected result: %#v", result)
	}
	if fetcher.callCount() != 1 || len(fetcher.lastCall().URLs) != 1 || fetcher.lastCall().URLs[0] != "https://93.184.216.34/ok" {
		t.Fatalf("unsafe URLs must not be sent: %#v", fetcher.calls)
	}
	for _, itemID := range []int64{30, 31, 32} {
		item, _ := store.item(1, itemID)
		if item.KeenableEnrichedAt == nil {
			t.Fatalf("unsafe item %d must be marked enriched to avoid rescan", itemID)
		}
		if item.ContentSnippet != "short" {
			t.Fatalf("unsafe item %d snippet changed: %q", itemID, item.ContentSnippet)
		}
	}
}

func TestKeenableEnrichmentServiceMarksFetchFailures(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := newFakeKeenableEnrichmentStore()
	store.users = []domain.KeenableUserSettings{testKeenableEnrichmentUser(1)}
	store.items[1] = []domain.Item{
		{ID: 40, SourceID: 100, URL: "https://93.184.216.34/paywall", ContentSnippet: "short", FetchedAt: now},
	}
	fetcher := &fakeKeenableEnrichmentFetcher{
		handler: func(_ int64, request keenable.FetchRequest) (keenable.FetchResponse, error) {
			return keenable.FetchResponse{Results: []keenable.FetchResult{
				{URL: request.URLs[0], Status: "paywall", Error: "subscription required", Content: ""},
			}}, nil
		},
	}
	svc := NewKeenableEnrichmentService(store, fetcher, WithKeenableEnrichmentNow(func() time.Time { return now }))
	result, err := svc.RunOnce(context.Background(), RunKeenableEnrichmentOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.ItemsFailed != 1 || result.ItemsEnriched != 0 {
		t.Fatalf("unexpected result: %#v", result)
	}
	item, _ := store.item(1, 40)
	if item.KeenableEnrichedAt == nil || item.ContentSnippet != "short" {
		t.Fatalf("failed item should be marked enriched with original snippet preserved: %#v", item)
	}
	if fetcher.callCount() != 1 {
		t.Fatalf("fetch call count = %d, want 1", fetcher.callCount())
	}
}

func TestKeenableEnrichmentServiceBatchesAtMostFive(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := newFakeKeenableEnrichmentStore()
	store.users = []domain.KeenableUserSettings{testKeenableEnrichmentUser(1)}
	for index := 0; index < 7; index++ {
		store.items[1] = append(store.items[1], domain.Item{
			ID:             int64(50 + index),
			SourceID:       100,
			URL:            "https://93.184.216.34/" + string(rune('a'+index)),
			ContentSnippet: "short",
			FetchedAt:      now,
		})
	}
	fetcher := &fakeKeenableEnrichmentFetcher{}
	svc := NewKeenableEnrichmentService(store, fetcher, WithKeenableEnrichmentNow(func() time.Time { return now }))
	result, err := svc.RunOnce(context.Background(), RunKeenableEnrichmentOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.ItemsEnriched != 5 || len(fetcher.lastCall().URLs) != 5 {
		t.Fatalf("expected batch of 5, result=%#v urls=%d", result, len(fetcher.lastCall().URLs))
	}
}

func TestKeenableEnrichmentServiceStopsOnlyAffectedUser(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := newFakeKeenableEnrichmentStore()
	backoff := now.Add(time.Hour)
	user1 := testKeenableEnrichmentUser(1)
	user2 := testKeenableEnrichmentUser(2)
	user3 := testKeenableEnrichmentUser(3)
	user3.BackoffUntil = &backoff
	store.users = []domain.KeenableUserSettings{user1, user2, user3}
	for _, userID := range []int64{1, 2, 3} {
		store.items[userID] = []domain.Item{
			{ID: userID*10 + 1, SourceID: 100, URL: "https://93.184.216.34/user-" + string(rune('0'+userID)), ContentSnippet: "short", FetchedAt: now},
		}
	}
	fetcher := &fakeKeenableEnrichmentFetcher{
		handler: func(userID int64, request keenable.FetchRequest) (keenable.FetchResponse, error) {
			if userID == 1 {
				return keenable.FetchResponse{}, &keenable.APIError{
					Kind:       keenable.ErrorKindInsufficientCredits,
					StatusCode: 402,
					Message:    "insufficient credits",
				}
			}
			return keenable.FetchResponse{Results: []keenable.FetchResult{
				{URL: request.URLs[0], Status: "ok", Content: "enriched user 2"},
			}}, nil
		},
	}
	svc := NewKeenableEnrichmentService(store, fetcher, WithKeenableEnrichmentNow(func() time.Time { return now }))
	result, err := svc.RunOnce(context.Background(), RunKeenableEnrichmentOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.UsersStopped != 2 || result.ItemsEnriched != 1 {
		t.Fatalf("unexpected result: %#v", result)
	}
	if fetcher.callCount() != 2 {
		t.Fatalf("expected calls for user 1 and user 2 only, got %d", fetcher.callCount())
	}
	item1, _ := store.item(1, 11)
	if item1.KeenableEnrichedAt != nil {
		t.Fatalf("402 user item must remain pending for retry: %#v", item1.KeenableEnrichedAt)
	}
	item2, _ := store.item(2, 21)
	if item2.KeenableEnrichedAt == nil || item2.ContentSnippet != "enriched user 2" {
		t.Fatalf("user 2 item should be enriched: %#v", item2)
	}
	item3, _ := store.item(3, 31)
	if item3.KeenableEnrichedAt != nil {
		t.Fatalf("backoff user must be skipped without marking item: %#v", item3.KeenableEnrichedAt)
	}
}

func TestKeenableEnrichmentServiceEmptyUsersLightweight(t *testing.T) {
	store := newFakeKeenableEnrichmentStore()
	fetcher := &fakeKeenableEnrichmentFetcher{}
	svc := NewKeenableEnrichmentService(store, fetcher)
	result, err := svc.RunOnce(context.Background(), RunKeenableEnrichmentOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result != (RunKeenableEnrichmentOnceResult{}) || fetcher.callCount() != 0 {
		t.Fatalf("empty users must be lightweight: result=%#v calls=%d", result, fetcher.callCount())
	}
}

type fakeKeenableTaskLocker struct {
	mu    sync.Mutex
	calls []string
	busy  bool
}

func (l *fakeKeenableTaskLocker) WithLock(ctx context.Context, name string, _ time.Duration, run func(context.Context) error) error {
	l.mu.Lock()
	l.calls = append(l.calls, name)
	busy := l.busy
	l.mu.Unlock()
	if busy {
		return domain.NewAppError(domain.ErrorKindUnavailable, "TASK_LOCK_BUSY", "task lock is busy", "repository.task_lock.acquire", true, nil)
	}
	return run(ctx)
}

func TestKeenableEnrichmentServiceSkipsWhenTaskLockBusy(t *testing.T) {
	store := newFakeKeenableEnrichmentStore()
	store.users = []domain.KeenableUserSettings{testKeenableEnrichmentUser(1)}
	store.items[1] = []domain.Item{{ID: 60, SourceID: 100, URL: "https://93.184.216.34/a", ContentSnippet: "short"}}
	fetcher := &fakeKeenableEnrichmentFetcher{}
	locker := &fakeKeenableTaskLocker{busy: true}
	svc := NewKeenableEnrichmentService(store, fetcher, WithKeenableEnrichmentTaskLocker(locker))
	result, err := svc.RunOnce(context.Background(), RunKeenableEnrichmentOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce lock busy: %v", err)
	}
	if result != (RunKeenableEnrichmentOnceResult{}) || fetcher.callCount() != 0 {
		t.Fatalf("lock busy must skip run: result=%#v calls=%d", result, fetcher.callCount())
	}
	if len(locker.calls) != 1 || locker.calls[0] != keenableEnrichmentLockName {
		t.Fatalf("unexpected lock calls: %#v", locker.calls)
	}
}

func TestKeenableEnrichmentServiceDeduplicatesURLsAndRejectsMismatchedResults(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := newFakeKeenableEnrichmentStore()
	store.users = []domain.KeenableUserSettings{testKeenableEnrichmentUser(1), testKeenableEnrichmentUser(2)}
	// 用户 1 两条条目共享同一 URL，批次应去重为 1 个 URL 且两条条目都获得富化正文。
	store.items[1] = []domain.Item{
		{ID: 70, SourceID: 100, URL: "https://93.184.216.34/shared", ContentSnippet: "short", FetchedAt: now},
		{ID: 71, SourceID: 101, URL: "https://93.184.216.34/shared", ContentSnippet: "short", FetchedAt: now},
	}
	// 用户 2 两条不同 URL，但上游只返回第二条的结果：第一条绝不能按位置错写成第二条的正文。
	store.items[2] = []domain.Item{
		{ID: 80, SourceID: 200, URL: "https://93.184.216.34/article-a", ContentSnippet: "orig-a", FetchedAt: now},
		{ID: 81, SourceID: 200, URL: "https://93.184.216.34/article-b", ContentSnippet: "orig-b", FetchedAt: now},
	}
	fetcher := &fakeKeenableEnrichmentFetcher{
		handler: func(userID int64, request keenable.FetchRequest) (keenable.FetchResponse, error) {
			if userID == 1 {
				if len(request.URLs) != 1 {
					t.Errorf("expected deduplicated 1 URL for user 1, got %#v", request.URLs)
				}
				return keenable.FetchResponse{Results: []keenable.FetchResult{
					{URL: "https://93.184.216.34/shared", Status: "ok", Content: "Shared enriched body"},
				}}, nil
			}
			return keenable.FetchResponse{Results: []keenable.FetchResult{
				{URL: "https://93.184.216.34/article-b", Status: "ok", Content: "Body strictly for B"},
			}}, nil
		},
	}
	svc := NewKeenableEnrichmentService(store, fetcher, WithKeenableEnrichmentNow(func() time.Time { return now }))
	result, err := svc.RunOnce(context.Background(), RunKeenableEnrichmentOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.ItemsEnriched != 3 || result.ItemsFailed != 1 {
		t.Fatalf("unexpected result: %#v", result)
	}
	for _, id := range []int64{70, 71} {
		item, _ := store.item(1, id)
		if item.ContentSnippet != "Shared enriched body" {
			t.Fatalf("user 1 item %d snippet = %q", id, item.ContentSnippet)
		}
	}
	itemA, _ := store.item(2, 80)
	if itemA.ContentSnippet != "orig-a" || itemA.KeenableEnrichedAt == nil {
		t.Fatalf("unmatched item A must keep original snippet and not be overwritten with B: %#v", itemA)
	}
	itemB, _ := store.item(2, 81)
	if itemB.ContentSnippet != "Body strictly for B" {
		t.Fatalf("item B snippet = %q", itemB.ContentSnippet)
	}
}
