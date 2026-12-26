package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/keenable"
)

type fakeKeenableDiscoveryStore struct {
	mu      sync.Mutex
	users   []domain.KeenableUserSettings
	updates []fakeKeenableDiscoveryUpdate
}

type fakeKeenableDiscoveryUpdate struct {
	UserID int64
	At     time.Time
}

func (s *fakeKeenableDiscoveryStore) ListKeenableDiscoveryUsers(_ context.Context, _ time.Time, limit int) ([]domain.KeenableUserSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	users := append([]domain.KeenableUserSettings(nil), s.users...)
	if limit > 0 && len(users) > limit {
		users = users[:limit]
	}
	return users, nil
}

func (s *fakeKeenableDiscoveryStore) UpdateKeenableLastDiscoveryAt(_ context.Context, userID int64, discoveredAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates = append(s.updates, fakeKeenableDiscoveryUpdate{UserID: userID, At: discoveredAt})
	for index := range s.users {
		if s.users[index].UserID != userID {
			continue
		}
		value := discoveredAt
		s.users[index].LastDiscoveryAt = &value
		return nil
	}
	return domain.ErrNotFound
}

func (s *fakeKeenableDiscoveryStore) updateCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.updates)
}

type fakeKeenableDiscoveryItemRepository struct {
	mu          sync.Mutex
	nextID      int64
	items       []domain.Item
	upsertCalls int
}

func (r *fakeKeenableDiscoveryItemRepository) UpsertMany(_ context.Context, items []domain.Item) (domain.ItemUpsertResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.nextID == 0 {
		r.nextID = 100
	}
	r.upsertCalls++
	result := domain.ItemUpsertResult{TotalCount: len(items)}
	for _, item := range items {
		found := false
		for index := range r.items {
			if r.items[index].SourceID == item.SourceID && r.items[index].NormalizedURL == item.NormalizedURL {
				item.ID = r.items[index].ID
				r.items[index] = item
				result.UpdatedCount++
				result.UpdatedItems = append(result.UpdatedItems, item)
				found = true
				break
			}
		}
		if found {
			continue
		}
		item.ID = r.nextID
		r.nextID++
		r.items = append(r.items, item)
		result.CreatedCount++
		result.CreatedItems = append(result.CreatedItems, item)
	}
	return result, nil
}

func (r *fakeKeenableDiscoveryItemRepository) snapshot() []domain.Item {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.Item(nil), r.items...)
}

type fakeKeenableDiscoverySearchCall struct {
	UserID  int64
	Source  domain.KeenableCallSource
	Request keenable.SearchRequest
}

type fakeKeenableDiscoverySearcher struct {
	mu      sync.Mutex
	calls   []fakeKeenableDiscoverySearchCall
	handler func(userID int64, request keenable.SearchRequest) (keenable.SearchResponse, error)
}

func (s *fakeKeenableDiscoverySearcher) SearchForUser(_ context.Context, userID int64, source domain.KeenableCallSource, request keenable.SearchRequest) (keenable.SearchResponse, error) {
	s.mu.Lock()
	s.calls = append(s.calls, fakeKeenableDiscoverySearchCall{UserID: userID, Source: source, Request: request})
	handler := s.handler
	s.mu.Unlock()
	if handler != nil {
		return handler(userID, request)
	}
	return keenable.SearchResponse{}, nil
}

func (s *fakeKeenableDiscoverySearcher) snapshotCalls() []fakeKeenableDiscoverySearchCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]fakeKeenableDiscoverySearchCall(nil), s.calls...)
}

func testKeenableDiscoveryUser(userID int64, keywords ...string) domain.KeenableUserSettings {
	return domain.KeenableUserSettings{
		UserID:                   userID,
		Enabled:                  true,
		APIKeyCiphertext:         "ciphertext",
		DiscoveryEnabled:         true,
		DiscoveryKeywords:        keywords,
		DiscoveryIntervalMinutes: 120,
		DiscoveryMaxResults:      7,
		DailyCallLimit:           100,
		RPSLimit:                 2,
	}
}

func TestKeenableDiscoveryServiceSkipsDisabledAndEmptyKeywords(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	disabled := testKeenableDiscoveryUser(1, "ai")
	disabled.Enabled = false
	discoveryOff := testKeenableDiscoveryUser(2, "ai")
	discoveryOff.DiscoveryEnabled = false
	noKeywords := testKeenableDiscoveryUser(3)
	noKey := testKeenableDiscoveryUser(4, "ai")
	noKey.APIKeyCiphertext = ""
	store := &fakeKeenableDiscoveryStore{users: []domain.KeenableUserSettings{disabled, discoveryOff, noKeywords, noKey}}
	sourceRepo := newFakeSourceRepository()
	itemRepo := &fakeKeenableDiscoveryItemRepository{}
	events := &fakeItemEventStore{}
	searcher := &fakeKeenableDiscoverySearcher{}
	svc := NewKeenableDiscoveryService(KeenableDiscoveryServiceOptions{
		Store: store, Sources: sourceRepo, Items: itemRepo, Events: events, Searcher: searcher,
		Now: func() time.Time { return now },
	})
	result, err := svc.RunOnce(context.Background(), RunKeenableDiscoveryOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if len(searcher.snapshotCalls()) != 0 || len(itemRepo.snapshot()) != 0 || len(events.events) != 0 {
		t.Fatalf("disabled or empty users must not trigger work: calls=%d items=%d events=%d",
			len(searcher.snapshotCalls()), len(itemRepo.snapshot()), len(events.events))
	}
	if result.UsersSkipped != 4 || store.updateCount() != 0 {
		t.Fatalf("unexpected result=%#v updates=%d", result, store.updateCount())
	}
	sources, _ := sourceRepo.ListByUser(context.Background(), 1)
	if len(sources) != 0 {
		t.Fatalf("disabled user must not get virtual source: %#v", sources)
	}
}

func TestKeenableDiscoveryServiceSearchesRealtimeStoresItemsAndEvents(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := &fakeKeenableDiscoveryStore{users: []domain.KeenableUserSettings{testKeenableDiscoveryUser(1, "AI", "golang")}}
	sourceRepo := newFakeSourceRepository()
	itemRepo := &fakeKeenableDiscoveryItemRepository{}
	events := &fakeItemEventStore{}
	searcher := &fakeKeenableDiscoverySearcher{
		handler: func(_ int64, request keenable.SearchRequest) (keenable.SearchResponse, error) {
			switch request.Query {
			case "AI":
				return keenable.SearchResponse{Results: []keenable.SearchResult{
					{Title: "AI One", URL: "https://93.184.216.34/ai-1", Snippet: "snippet one", PublishedAt: "2026-12-22T10:00:00Z"},
					{Title: "AI Duplicate", URL: "https://93.184.216.34/ai-1", Snippet: "duplicate"},
				}}, nil
			case "golang":
				return keenable.SearchResponse{Results: []keenable.SearchResult{
					{Title: "AI Again", URL: "https://93.184.216.34/ai-1", Snippet: "again"},
					{Title: "Go Two", URL: "https://93.184.216.34/go-2", Snippet: "snippet two", PublishedAt: "2026-12-22T11:00:00Z"},
				}}, nil
			default:
				return keenable.SearchResponse{}, nil
			}
		},
	}
	svc := NewKeenableDiscoveryService(KeenableDiscoveryServiceOptions{
		Store: store, Sources: sourceRepo, Items: itemRepo, Events: events, Searcher: searcher,
		Now: func() time.Time { return now },
	})
	result, err := svc.RunOnce(context.Background(), RunKeenableDiscoveryOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.Searches != 2 || result.ItemsCreated != 2 || result.ItemsUpdated != 0 || result.UsersStopped != 0 {
		t.Fatalf("unexpected result: %#v", result)
	}
	calls := searcher.snapshotCalls()
	if len(calls) != 2 {
		t.Fatalf("search calls = %d, want 2", len(calls))
	}
	for index, call := range calls {
		if call.UserID != 1 || call.Source != domain.KeenableCallSourceDiscovery {
			t.Fatalf("call %d user/source = %d/%q", index, call.UserID, call.Source)
		}
		if call.Request.Mode != "realtime" || call.Request.MaxResults != 7 || call.Request.PublishedAfter != "24h" {
			t.Fatalf("call %d request = %#v", index, call.Request)
		}
	}
	if calls[0].Request.Query != "AI" || calls[1].Request.Query != "golang" {
		t.Fatalf("unexpected keyword order: %#v", calls)
	}
	sources, err := sourceRepo.ListByUser(context.Background(), 1)
	if err != nil || len(sources) != 1 {
		t.Fatalf("virtual source list: sources=%#v err=%v", sources, err)
	}
	source := sources[0]
	if source.UserID != 1 || source.Name != domain.KeenableDiscoverySourceName || source.Type != domain.SourceTypeInternal ||
		source.URL != domain.KeenableDiscoverySourceURL || source.NormalizedURL != domain.KeenableDiscoverySourceURL ||
		source.Status != domain.SourceStatusActive || source.FetchIntervalSeconds != 0 || source.IsSchedulable() {
		t.Fatalf("unexpected virtual source: %#v", source)
	}
	items := itemRepo.snapshot()
	if len(items) != 2 {
		t.Fatalf("stored items = %d, want 2", len(items))
	}
	byURL := map[string]domain.Item{}
	for _, item := range items {
		byURL[item.NormalizedURL] = item
	}
	aiItem, ok := byURL["https://93.184.216.34/ai-1"]
	if !ok || aiItem.SourceID != source.ID || aiItem.Title != "AI One" || aiItem.ContentSnippet != "snippet one" || aiItem.ContentHash == "" || aiItem.FetchedAt != now {
		t.Fatalf("unexpected ai item: %#v", aiItem)
	}
	if aiItem.PublishedAt == nil || !aiItem.PublishedAt.Equal(time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected ai published_at: %#v", aiItem.PublishedAt)
	}
	goItem, ok := byURL["https://93.184.216.34/go-2"]
	if !ok || goItem.Title != "Go Two" || goItem.ContentSnippet != "snippet two" || goItem.PublishedAt == nil {
		t.Fatalf("unexpected go item: %#v", goItem)
	}
	if itemRepo.upsertCalls != 2 {
		t.Fatalf("upsert calls = %d, want 2", itemRepo.upsertCalls)
	}
	if len(events.events) != 2 {
		t.Fatalf("events = %d, want 2", len(events.events))
	}
	for _, event := range events.events {
		if event.UserID != 1 || event.SourceID != source.ID || event.EventType != domain.ItemEventTypeItemCreated ||
			event.Status != domain.ItemEventStatusPending || event.AvailableAt != now || event.DedupeKey != itemCreatedEventDedupeKey(event.ItemID) {
			t.Fatalf("unexpected item event: %#v", event)
		}
		if event.Payload["source_name"] != source.Name || event.Payload["source_url"] != source.URL {
			t.Fatalf("unexpected item event payload: %#v", event.Payload)
		}
	}
	if store.updateCount() != 1 || len(store.updates) != 1 || !store.updates[0].At.Equal(now) {
		t.Fatalf("unexpected discovery update: %#v", store.updates)
	}

	now = now.Add(2 * time.Hour)
	searcher.handler = func(_ int64, _ keenable.SearchRequest) (keenable.SearchResponse, error) {
		return keenable.SearchResponse{}, nil
	}
	if _, err := svc.RunOnce(context.Background(), RunKeenableDiscoveryOnceInput{}); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}
	secondCalls := searcher.snapshotCalls()
	if len(secondCalls) != 4 {
		t.Fatalf("second run search calls = %d, want 4 total", len(secondCalls))
	}
	wantPublishedAfter := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC).Format(time.RFC3339)
	if secondCalls[2].Request.PublishedAfter != wantPublishedAfter {
		t.Fatalf("second run PublishedAfter = %q, want %q", secondCalls[2].Request.PublishedAfter, wantPublishedAfter)
	}
	sources, _ = sourceRepo.ListByUser(context.Background(), 1)
	if len(sources) != 1 {
		t.Fatalf("virtual source must be reused, got %d sources", len(sources))
	}
}

func TestKeenableDiscoveryServiceMultiUserIsolation(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := &fakeKeenableDiscoveryStore{users: []domain.KeenableUserSettings{
		testKeenableDiscoveryUser(1, "ai"),
		testKeenableDiscoveryUser(2, "ai"),
	}}
	sourceRepo := newFakeSourceRepository()
	itemRepo := &fakeKeenableDiscoveryItemRepository{}
	events := &fakeItemEventStore{}
	searcher := &fakeKeenableDiscoverySearcher{
		handler: func(userID int64, _ keenable.SearchRequest) (keenable.SearchResponse, error) {
			title := "User One"
			if userID == 2 {
				title = "User Two"
			}
			return keenable.SearchResponse{Results: []keenable.SearchResult{{
				Title: title, URL: "https://93.184.216.34/shared", Snippet: "same url different user",
			}}}, nil
		},
	}
	svc := NewKeenableDiscoveryService(KeenableDiscoveryServiceOptions{
		Store: store, Sources: sourceRepo, Items: itemRepo, Events: events, Searcher: searcher,
		Now: func() time.Time { return now },
	})
	result, err := svc.RunOnce(context.Background(), RunKeenableDiscoveryOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.ItemsCreated != 2 || result.UsersStopped != 0 {
		t.Fatalf("unexpected result: %#v", result)
	}
	sources1, _ := sourceRepo.ListByUser(context.Background(), 1)
	sources2, _ := sourceRepo.ListByUser(context.Background(), 2)
	if len(sources1) != 1 || len(sources2) != 1 || sources1[0].ID == sources2[0].ID {
		t.Fatalf("virtual sources not isolated: user1=%#v user2=%#v", sources1, sources2)
	}
	items := itemRepo.snapshot()
	if len(items) != 2 {
		t.Fatalf("expected one item per user, got %d", len(items))
	}
	seenSourceIDs := map[int64]bool{}
	for _, item := range items {
		seenSourceIDs[item.SourceID] = true
	}
	if !seenSourceIDs[sources1[0].ID] || !seenSourceIDs[sources2[0].ID] {
		t.Fatalf("items not isolated by source: %#v", items)
	}
	if len(events.events) != 2 {
		t.Fatalf("events = %d, want 2", len(events.events))
	}
	eventUsers := map[int64]int{}
	for _, event := range events.events {
		eventUsers[event.UserID]++
	}
	if eventUsers[1] != 1 || eventUsers[2] != 1 {
		t.Fatalf("events not isolated by user: %#v", eventUsers)
	}
	if store.updateCount() != 2 {
		t.Fatalf("discovery updates = %d, want 2", store.updateCount())
	}
}

func TestKeenableDiscoveryServiceStopsOnlyAffectedUser(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := &fakeKeenableDiscoveryStore{users: []domain.KeenableUserSettings{
		testKeenableDiscoveryUser(1, "first", "second"),
		testKeenableDiscoveryUser(2, "ok"),
	}}
	sourceRepo := newFakeSourceRepository()
	itemRepo := &fakeKeenableDiscoveryItemRepository{}
	events := &fakeItemEventStore{}
	searcher := &fakeKeenableDiscoverySearcher{
		handler: func(userID int64, request keenable.SearchRequest) (keenable.SearchResponse, error) {
			if userID == 1 {
				return keenable.SearchResponse{}, &keenable.APIError{
					Kind:       keenable.ErrorKindInsufficientCredits,
					StatusCode: 402,
					Message:    "insufficient credits",
				}
			}
			return keenable.SearchResponse{Results: []keenable.SearchResult{{
				Title: "User Two Item", URL: "https://93.184.216.34/user-2", Snippet: "ok",
			}}}, nil
		},
	}
	svc := NewKeenableDiscoveryService(KeenableDiscoveryServiceOptions{
		Store: store, Sources: sourceRepo, Items: itemRepo, Events: events, Searcher: searcher,
		Now: func() time.Time { return now },
	})
	result, err := svc.RunOnce(context.Background(), RunKeenableDiscoveryOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.UsersStopped != 1 || result.ItemsCreated != 1 {
		t.Fatalf("unexpected result: %#v", result)
	}
	calls := searcher.snapshotCalls()
	if len(calls) != 2 || calls[0].UserID != 1 || calls[0].Request.Query != "first" || calls[1].UserID != 2 || calls[1].Request.Query != "ok" {
		t.Fatalf("user 1 should stop after first error and user 2 continue: %#v", calls)
	}
	items := itemRepo.snapshot()
	if len(items) != 1 || items[0].Title != "User Two Item" {
		t.Fatalf("only user 2 item should be stored: %#v", items)
	}
	if len(events.events) != 1 || events.events[0].UserID != 2 {
		t.Fatalf("only user 2 event should exist: %#v", events.events)
	}
	if store.updateCount() != 1 || store.updates[0].UserID != 2 {
		t.Fatalf("only succeeded user 2 should advance last_discovery_at, got %#v", store.updates)
	}
}

func TestKeenableDiscoveryServiceDoesNotAdvanceCursorOnPartialKeywordFailure(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := &fakeKeenableDiscoveryStore{users: []domain.KeenableUserSettings{
		testKeenableDiscoveryUser(1, "ok-keyword", "fail-keyword"),
	}}
	sourceRepo := newFakeSourceRepository()
	itemRepo := &fakeKeenableDiscoveryItemRepository{}
	events := &fakeItemEventStore{}
	searcher := &fakeKeenableDiscoverySearcher{
		handler: func(_ int64, request keenable.SearchRequest) (keenable.SearchResponse, error) {
			if request.Query == "fail-keyword" {
				return keenable.SearchResponse{}, &keenable.APIError{
					Kind:       keenable.ErrorKindRateLimited,
					StatusCode: 429,
					Message:    "rate limited",
				}
			}
			return keenable.SearchResponse{Results: []keenable.SearchResult{{
				Title: "First Keyword Article", URL: "https://93.184.216.34/first", Snippet: "ok",
			}}}, nil
		},
	}
	svc := NewKeenableDiscoveryService(KeenableDiscoveryServiceOptions{
		Store: store, Sources: sourceRepo, Items: itemRepo, Events: events, Searcher: searcher,
		Now: func() time.Time { return now },
	})
	result, err := svc.RunOnce(context.Background(), RunKeenableDiscoveryOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.ItemsCreated != 1 || result.UsersStopped != 1 {
		t.Fatalf("unexpected result: %#v", result)
	}
	if store.updateCount() != 0 {
		t.Fatalf("partial keyword failure must not advance last_discovery_at, updates=%#v", store.updates)
	}
}

func TestKeenableDiscoveryServiceEmptyUsersLightweight(t *testing.T) {
	store := &fakeKeenableDiscoveryStore{}
	sourceRepo := newFakeSourceRepository()
	itemRepo := &fakeKeenableDiscoveryItemRepository{}
	searcher := &fakeKeenableDiscoverySearcher{}
	svc := NewKeenableDiscoveryService(KeenableDiscoveryServiceOptions{
		Store: store, Sources: sourceRepo, Items: itemRepo, Searcher: searcher,
	})
	result, err := svc.RunOnce(context.Background(), RunKeenableDiscoveryOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result != (RunKeenableDiscoveryOnceResult{}) || len(searcher.snapshotCalls()) != 0 {
		t.Fatalf("empty users must be lightweight: result=%#v calls=%d", result, len(searcher.snapshotCalls()))
	}
}

func TestKeenableDiscoveryServiceSkipsWhenTaskLockBusy(t *testing.T) {
	store := &fakeKeenableDiscoveryStore{users: []domain.KeenableUserSettings{testKeenableDiscoveryUser(1, "ai")}}
	sourceRepo := newFakeSourceRepository()
	itemRepo := &fakeKeenableDiscoveryItemRepository{}
	searcher := &fakeKeenableDiscoverySearcher{}
	locker := &fakeKeenableTaskLocker{busy: true}
	svc := NewKeenableDiscoveryService(KeenableDiscoveryServiceOptions{
		Store: store, Sources: sourceRepo, Items: itemRepo, Searcher: searcher, TaskLocker: locker,
	})
	result, err := svc.RunOnce(context.Background(), RunKeenableDiscoveryOnceInput{})
	if err != nil {
		t.Fatalf("RunOnce lock busy: %v", err)
	}
	if result != (RunKeenableDiscoveryOnceResult{}) || len(searcher.snapshotCalls()) != 0 {
		t.Fatalf("lock busy must skip run: result=%#v calls=%d", result, len(searcher.snapshotCalls()))
	}
	if len(locker.calls) != 1 || locker.calls[0] != keenableDiscoveryLockName {
		t.Fatalf("unexpected lock calls: %#v", locker.calls)
	}
}
