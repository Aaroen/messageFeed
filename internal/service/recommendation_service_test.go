package service

import (
	"context"
	"fmt"
	"messagefeed/internal/domain"
	"testing"
	"time"

	"sync"
)

func TestListRecommendationsRefreshReturnsCacheAndUpdatesAsync(t *testing.T) {
	now := time.Date(2026, 6, 20, 9, 0, 0, 0, time.UTC)
	catalogRepository := &fakeRecommendationCatalogRepository{
		entries: []domain.SourceCatalogEntry{
			{
				ID:            1,
				Name:          "Example",
				FeedURL:       "https://example.com/feed.xml",
				NormalizedURL: "https://example.com/feed.xml",
				Type:          domain.SourceTypeRSS,
				Official:      true,
				HealthStatus:  domain.SourceCatalogHealthHealthy,
				LicenseStatus: domain.SourceCatalogLicenseAllowed,
			},
		},
	}
	feedFetcher := &sequencedRecommendationFetcher{}
	service := NewRecommendationService(
		catalogRepository,
		feedFetcher,
		WithNow(func() time.Time {
			return now
		}),
	)
	cacheKey := recommendationCacheKey{
		userID: 1,
		order:  domain.ItemSortOrderAsc,
		day:    recommendationCacheDay(now),
	}
	service.setRecommendationCache(cacheKey, []domain.Item{
		recommendationTestItem(1, "Cached item", 1),
	}, now)

	result, err := service.ListRecommendations(context.Background(), ListRecommendationsInput{
		UserID:  1,
		Limit:   10,
		Order:   string(domain.ItemSortOrderAsc),
		Refresh: true,
	})
	if err != nil {
		t.Fatalf("refresh ListRecommendations returned error: %v", err)
	}
	if got, want := result.Items[0].Title, "Cached item"; got != want {
		t.Fatalf("refresh title = %q, want %q", got, want)
	}

	waitForRecommendationCache(t, service, cacheKey, now, "Fetched item 1")
}

func TestRecommendationRefreshShuffleSeedUsesInstant(t *testing.T) {
	first := time.Date(2026, 6, 20, 9, 0, 0, 1, time.UTC)
	second := time.Date(2026, 6, 20, 9, 0, 0, 2, time.UTC)
	if recommendationShuffleSeed(1, first) != recommendationShuffleSeed(1, second) {
		t.Fatal("daily recommendation seed changed within the same day")
	}
	if recommendationRefreshShuffleSeed(1, 0, first) == recommendationRefreshShuffleSeed(1, 0, second) {
		t.Fatal("refresh recommendation seed did not change across instants")
	}
}

func TestListRecommendationsPaginatesCachedItems(t *testing.T) {
	now := time.Date(2026, 6, 20, 9, 0, 0, 0, time.UTC)
	catalogRepository := &fakeRecommendationCatalogRepository{
		entries: []domain.SourceCatalogEntry{
			recommendationCatalogEntry(1),
			recommendationCatalogEntry(2),
			recommendationCatalogEntry(3),
			recommendationCatalogEntry(4),
			recommendationCatalogEntry(5),
		},
	}
	feedFetcher := &multiItemRecommendationFetcher{itemsPerSource: 3}
	service := NewRecommendationService(
		catalogRepository,
		feedFetcher,
		WithNow(func() time.Time {
			return now
		}),
	)
	cacheKey := recommendationCacheKey{
		userID: 1,
		order:  domain.ItemSortOrderDesc,
		day:    recommendationCacheDay(now),
	}
	service.setRecommendationCache(cacheKey, recommendationTestItems(1, 15), now)

	first, err := service.ListRecommendations(context.Background(), ListRecommendationsInput{
		UserID: 1,
		Limit:  10,
	})
	if err != nil {
		t.Fatalf("ListRecommendations returned error: %v", err)
	}
	if got, want := len(first.Items), 10; got != want {
		t.Fatalf("first page count = %d, want %d", got, want)
	}
	if got, want := first.Total, int64(15); got != want {
		t.Fatalf("first page total = %d, want %d", got, want)
	}

	second, err := service.ListRecommendations(context.Background(), ListRecommendationsInput{
		UserID: 1,
		Limit:  10,
		Offset: 10,
	})
	if err != nil {
		t.Fatalf("second page ListRecommendations returned error: %v", err)
	}
	if got, want := len(second.Items), 5; got != want {
		t.Fatalf("second page count = %d, want %d", got, want)
	}
	if got, want := second.Total, int64(15); got != want {
		t.Fatalf("second page total = %d, want %d", got, want)
	}
	if got, want := feedFetcher.calls, 0; got != want {
		t.Fatalf("fetch calls = %d, want %d", got, want)
	}

	firstIDs := make(map[int64]struct{}, len(first.Items))
	for _, item := range first.Items {
		firstIDs[item.ID] = struct{}{}
	}
	for _, item := range second.Items {
		if _, exists := firstIDs[item.ID]; exists {
			t.Fatalf("second page item %d also appeared on first page", item.ID)
		}
	}
}

func TestListRecommendationsPaginatesSourceItemsBeyondRecommendationCap(t *testing.T) {
	now := time.Date(2026, 6, 20, 9, 0, 0, 0, time.UTC)
	catalogRepository := &fakeRecommendationCatalogRepository{
		entries: []domain.SourceCatalogEntry{
			recommendationCatalogEntry(1),
		},
	}
	feedFetcher := &multiItemRecommendationFetcher{itemsPerSource: 12}
	service := NewRecommendationService(
		catalogRepository,
		feedFetcher,
		WithNow(func() time.Time {
			return now
		}),
	)
	cacheKey := recommendationCacheKey{
		userID:   1,
		sourceID: 1,
		order:    domain.ItemSortOrderDesc,
		day:      recommendationCacheDay(now),
	}
	service.setRecommendationCache(cacheKey, recommendationTestItems(1, 12), now)

	first, err := service.ListRecommendations(context.Background(), ListRecommendationsInput{
		UserID:   1,
		SourceID: 1,
		Limit:    10,
	})
	if err != nil {
		t.Fatalf("ListRecommendations returned error: %v", err)
	}
	if got, want := len(first.Items), 10; got != want {
		t.Fatalf("first page count = %d, want %d", got, want)
	}
	if got, want := first.Total, int64(12); got != want {
		t.Fatalf("first page total = %d, want %d", got, want)
	}

	second, err := service.ListRecommendations(context.Background(), ListRecommendationsInput{
		UserID:   1,
		SourceID: 1,
		Limit:    10,
		Offset:   10,
	})
	if err != nil {
		t.Fatalf("second page ListRecommendations returned error: %v", err)
	}
	if got, want := len(second.Items), 2; got != want {
		t.Fatalf("second page count = %d, want %d", got, want)
	}
	if got, want := second.Total, int64(12); got != want {
		t.Fatalf("second page total = %d, want %d", got, want)
	}
	if got, want := feedFetcher.calls, 0; got != want {
		t.Fatalf("fetch calls = %d, want %d", got, want)
	}
}

func TestListRecommendationsColdCacheReturnsLocalHistory(t *testing.T) {
	now := time.Date(2026, 6, 20, 9, 0, 0, 0, time.UTC)
	catalogRepository := &fakeRecommendationCatalogRepository{
		entries: []domain.SourceCatalogEntry{
			recommendationCatalogEntry(1),
			recommendationCatalogEntry(2),
		},
	}
	feedFetcher := &multiItemRecommendationFetcher{itemsPerSource: 3}
	service := NewRecommendationService(
		catalogRepository,
		feedFetcher,
		WithNow(func() time.Time {
			return now
		}),
	)
	itemRepository := &fakeRecommendationItemRepository{
		items: recommendationHistoryItems(200, 12),
	}
	service.SetLocalHistoryRepositories(nil, itemRepository)

	result, err := service.ListRecommendations(context.Background(), ListRecommendationsInput{
		UserID: 1,
		Limit:  10,
	})
	if err != nil {
		t.Fatalf("ListRecommendations returned error: %v", err)
	}
	if got, want := len(result.Items), 10; got != want {
		t.Fatalf("items length = %d, want %d", got, want)
	}
	if got, want := result.Items[0].Title, "History item 0"; got != want {
		t.Fatalf("first item title = %q, want %q", got, want)
	}
	if got, want := result.Total, int64(12); got != want {
		t.Fatalf("total = %d, want %d", got, want)
	}
}

func TestListRecommendationsSourceUsesSubscribedHistoryWhenAvailable(t *testing.T) {
	now := time.Date(2026, 6, 20, 9, 0, 0, 0, time.UTC)
	catalogRepository := &fakeRecommendationCatalogRepository{
		entries: []domain.SourceCatalogEntry{
			{
				ID:            10,
				Name:          "Catalog source",
				FeedURL:       "https://example.com/feed.xml",
				NormalizedURL: "https://example.com/feed.xml",
				Type:          domain.SourceTypeRSS,
				Official:      true,
				HealthStatus:  domain.SourceCatalogHealthHealthy,
				LicenseStatus: domain.SourceCatalogLicenseAllowed,
			},
		},
	}
	feedFetcher := &multiItemRecommendationFetcher{itemsPerSource: 12}
	service := NewRecommendationService(
		catalogRepository,
		feedFetcher,
		WithNow(func() time.Time {
			return now
		}),
	)
	sourceRepository := &fakeRecommendationSourceRepository{
		sources: []domain.Source{
			{
				ID:            200,
				UserID:        1,
				Name:          "Subscribed source",
				Type:          domain.SourceTypeRSS,
				URL:           "https://example.com/feed.xml",
				NormalizedURL: "https://example.com/feed.xml",
				Status:        domain.SourceStatusActive,
			},
		},
	}
	itemRepository := &fakeRecommendationItemRepository{
		items: recommendationHistoryItems(200, 12),
	}
	service.SetLocalHistoryRepositories(sourceRepository, itemRepository)

	result, err := service.ListRecommendations(context.Background(), ListRecommendationsInput{
		UserID:   1,
		SourceID: 10,
		Limit:    10,
		Offset:   10,
	})
	if err != nil {
		t.Fatalf("ListRecommendations returned error: %v", err)
	}

	if got, want := len(result.Items), 2; got != want {
		t.Fatalf("items length = %d, want %d", got, want)
	}
	if got, want := result.Total, int64(12); got != want {
		t.Fatalf("total = %d, want %d", got, want)
	}
	if got, want := result.Items[0].SourceID, int64(200); got != want {
		t.Fatalf("first item SourceID = %d, want %d", got, want)
	}
	if got, want := itemRepository.options.SourceID, int64(200); got != want {
		t.Fatalf("history SourceID option = %d, want %d", got, want)
	}
	if got, want := itemRepository.options.Offset, 10; got != want {
		t.Fatalf("history Offset option = %d, want %d", got, want)
	}
	if got, want := feedFetcher.calls, 0; got != want {
		t.Fatalf("fetch calls = %d, want %d", got, want)
	}
}

func TestBuildRecommendationItemsMaterializesFetchedItems(t *testing.T) {
	now := time.Date(2026, 6, 20, 9, 0, 0, 0, time.UTC)
	entry := domain.SourceCatalogEntry{
		ID:            10,
		Name:          "Catalog source",
		FeedURL:       "https://example.com/feed.xml",
		NormalizedURL: "https://example.com/feed.xml",
		Type:          domain.SourceTypeRSS,
		Official:      true,
		HealthStatus:  domain.SourceCatalogHealthHealthy,
		LicenseStatus: domain.SourceCatalogLicenseAllowed,
	}
	service := NewRecommendationService(
		&fakeRecommendationCatalogRepository{entries: []domain.SourceCatalogEntry{entry}},
		&sequencedRecommendationFetcher{},
		WithNow(func() time.Time {
			return now
		}),
	)
	sourceRepository := &fakeRecommendationSourceRepository{nextID: 900}
	itemRepository := &fakeRecommendationItemRepository{nextID: 7000}
	service.SetLocalHistoryRepositories(sourceRepository, itemRepository)

	items := service.buildRecommendationItems(
		context.Background(),
		1,
		[]domain.SourceCatalogEntry{entry},
		domain.ItemSortOrderDesc,
		maxRecommendationItemsPerSource,
	)

	if got, want := len(items), 1; got != want {
		t.Fatalf("items length = %d, want %d", got, want)
	}
	if got, want := items[0].ID, int64(7000); got != want {
		t.Fatalf("materialized item ID = %d, want %d", got, want)
	}
	if got, want := items[0].SourceID, entry.ID; got != want {
		t.Fatalf("response SourceID = %d, want catalog ID %d", got, want)
	}
	if got, want := sourceRepository.created[0].Status, domain.SourceStatusInactive; got != want {
		t.Fatalf("created source status = %q, want %q", got, want)
	}
	if got, want := itemRepository.upserted[0].SourceID, int64(900); got != want {
		t.Fatalf("upsert source ID = %d, want materialized source ID %d", got, want)
	}
	if got := itemRepository.upserted[0].ID; got != 0 {
		t.Fatalf("upsert item ID = %d, want 0", got)
	}
}

type fakeRecommendationCatalogRepository struct {
	entries []domain.SourceCatalogEntry
}

func (r *fakeRecommendationCatalogRepository) List(_ context.Context, options domain.SourceCatalogListOptions) (domain.SourceCatalogListResult, error) {
	entries := append([]domain.SourceCatalogEntry(nil), r.entries...)
	if options.Offset > len(entries) {
		entries = nil
	} else {
		entries = entries[options.Offset:]
	}
	if options.Limit > 0 && len(entries) > options.Limit {
		entries = entries[:options.Limit]
	}
	return domain.SourceCatalogListResult{
		Entries: entries,
		Total:   int64(len(r.entries)),
		Limit:   options.Limit,
		Offset:  options.Offset,
	}, nil
}

func (r *fakeRecommendationCatalogRepository) GetByIDs(_ context.Context, ids []int64) ([]domain.SourceCatalogEntry, error) {
	idSet := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		idSet[id] = struct{}{}
	}
	entries := make([]domain.SourceCatalogEntry, 0, len(ids))
	for _, entry := range r.entries {
		if _, ok := idSet[entry.ID]; ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

func (r *fakeRecommendationCatalogRepository) UpdateHealthCheck(_ context.Context, entry domain.SourceCatalogEntry) (domain.SourceCatalogEntry, error) {
	return entry, nil
}

type sequencedRecommendationFetcher struct {
	calls int
}

func (f *sequencedRecommendationFetcher) Fetch(_ context.Context, source domain.Source) (domain.FeedFetchResult, error) {
	f.calls++
	url := fmt.Sprintf("https://example.com/items/%d", f.calls)
	return domain.FeedFetchResult{
		Items: []domain.Item{
			{
				SourceID:      source.ID,
				Title:         fmt.Sprintf("Fetched item %d", f.calls),
				URL:           url,
				NormalizedURL: url,
				RawGUID:       fmt.Sprintf("item-%d", f.calls),
				FetchedAt:     time.Date(2026, 6, 20, 9, f.calls, 0, 0, time.UTC),
			},
		},
	}, nil
}

func recommendationCatalogEntry(id int64) domain.SourceCatalogEntry {
	return domain.SourceCatalogEntry{
		ID:            id,
		Name:          fmt.Sprintf("Example %d", id),
		FeedURL:       fmt.Sprintf("https://example.com/%d/feed.xml", id),
		NormalizedURL: fmt.Sprintf("https://example.com/%d/feed.xml", id),
		Type:          domain.SourceTypeRSS,
		Official:      true,
		HealthStatus:  domain.SourceCatalogHealthHealthy,
		LicenseStatus: domain.SourceCatalogLicenseAllowed,
	}
}

func recommendationTestItems(sourceID int64, count int) []domain.Item {
	items := make([]domain.Item, 0, count)
	for index := 0; index < count; index++ {
		items = append(items, recommendationTestItem(sourceID, fmt.Sprintf("Cached item %d", index), index))
	}
	return items
}

func recommendationTestItem(sourceID int64, title string, index int) domain.Item {
	url := fmt.Sprintf("https://example.com/%d/cached/%d", sourceID, index)
	return domain.Item{
		ID:            int64(index + 1),
		SourceID:      sourceID,
		SourceName:    fmt.Sprintf("Example %d", sourceID),
		Title:         title,
		URL:           url,
		NormalizedURL: url,
		FetchedAt:     time.Date(2026, 6, 20, 9, 0, index, 0, time.UTC),
		CreatedAt:     time.Date(2026, 6, 20, 9, 0, index, 0, time.UTC),
		UpdatedAt:     time.Date(2026, 6, 20, 9, 0, index, 0, time.UTC),
	}
}

func waitForRecommendationCache(t *testing.T, service *RecommendationService, key recommendationCacheKey, now time.Time, title string) {
	t.Helper()
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		items, ok := service.getRecommendationCache(key, now)
		if ok && len(items) > 0 && items[0].Title == title {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	items, ok := service.getRecommendationCache(key, now)
	if !ok || len(items) == 0 {
		t.Fatalf("recommendation cache was not refreshed")
	}
	t.Fatalf("recommendation cache title = %q, want %q", items[0].Title, title)
}

type multiItemRecommendationFetcher struct {
	mu             sync.Mutex
	calls          int
	itemsPerSource int
}

func (f *multiItemRecommendationFetcher) Fetch(_ context.Context, source domain.Source) (domain.FeedFetchResult, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	items := make([]domain.Item, 0, f.itemsPerSource)
	for index := 0; index < f.itemsPerSource; index++ {
		url := fmt.Sprintf("https://example.com/%d/items/%d", source.ID, index)
		items = append(items, domain.Item{
			SourceID:      source.ID,
			Title:         fmt.Sprintf("Source %d item %d", source.ID, index),
			URL:           url,
			NormalizedURL: url,
			RawGUID:       fmt.Sprintf("source-%d-item-%d", source.ID, index),
			FetchedAt:     time.Date(2026, 6, 20, 9, int(source.ID), index, 0, time.UTC),
		})
	}
	return domain.FeedFetchResult{Items: items}, nil
}

type fakeRecommendationSourceRepository struct {
	sources []domain.Source
	created []domain.Source
	nextID  int64
}

func (r *fakeRecommendationSourceRepository) Create(_ context.Context, source domain.Source) (domain.Source, error) {
	if r.nextID == 0 {
		r.nextID = int64(len(r.sources) + len(r.created) + 1)
	}
	source.ID = r.nextID
	r.nextID++
	r.created = append(r.created, source)
	r.sources = append(r.sources, source)
	return source, nil
}

func (r *fakeRecommendationSourceRepository) ListByUser(_ context.Context, userID int64) ([]domain.Source, error) {
	sources := make([]domain.Source, 0, len(r.sources))
	for _, source := range r.sources {
		if source.UserID == userID {
			sources = append(sources, source)
		}
	}
	return sources, nil
}

type fakeRecommendationItemRepository struct {
	items    []domain.Item
	options  domain.ItemListOptions
	upserted []domain.Item
	nextID   int64
}

func (r *fakeRecommendationItemRepository) ListByUser(_ context.Context, options domain.ItemListOptions) (domain.ItemListResult, error) {
	r.options = options
	return r.list(options)
}

func (r *fakeRecommendationItemRepository) ListPublic(_ context.Context, options domain.ItemListOptions) (domain.ItemListResult, error) {
	r.options = options
	return r.list(options)
}

func (r *fakeRecommendationItemRepository) UpsertMany(_ context.Context, items []domain.Item) (domain.ItemUpsertResult, error) {
	result := domain.ItemUpsertResult{TotalCount: len(items)}
	for _, item := range items {
		r.upserted = append(r.upserted, item)
		if r.nextID == 0 {
			r.nextID = int64(len(r.items) + 1)
		}
		item.ID = r.nextID
		r.nextID++
		if item.CreatedAt.IsZero() {
			item.CreatedAt = item.FetchedAt
		}
		if item.UpdatedAt.IsZero() {
			item.UpdatedAt = item.FetchedAt
		}
		result.CreatedCount++
		result.CreatedItems = append(result.CreatedItems, item)
		r.items = append(r.items, item)
	}
	return result, nil
}

func (r *fakeRecommendationItemRepository) list(options domain.ItemListOptions) (domain.ItemListResult, error) {
	items := make([]domain.Item, 0, len(r.items))
	for _, item := range r.items {
		if options.SourceID == 0 || item.SourceID == options.SourceID {
			items = append(items, item)
		}
	}
	total := int64(len(items))
	if options.Offset > len(items) {
		items = nil
	} else {
		items = items[options.Offset:]
	}
	if options.Limit > 0 && len(items) > options.Limit {
		items = items[:options.Limit]
	}
	return domain.ItemListResult{
		Items:  items,
		Total:  total,
		Limit:  options.Limit,
		Offset: options.Offset,
	}, nil
}

func recommendationHistoryItems(sourceID int64, count int) []domain.Item {
	items := make([]domain.Item, 0, count)
	for index := 0; index < count; index++ {
		url := fmt.Sprintf("https://example.com/history/%d", index)
		items = append(items, domain.Item{
			ID:            int64(index + 1),
			SourceID:      sourceID,
			SourceName:    "Subscribed source",
			Title:         fmt.Sprintf("History item %d", index),
			URL:           url,
			NormalizedURL: url,
			FetchedAt:     time.Date(2026, 6, 20, 8, index, 0, 0, time.UTC),
			CreatedAt:     time.Date(2026, 6, 20, 8, index, 0, 0, time.UTC),
			UpdatedAt:     time.Date(2026, 6, 20, 8, index, 0, 0, time.UTC),
		})
	}
	return items
}

func TestSortedRecommendationItemsRanksDatedBeforeUndatedDesc(t *testing.T) {
	pubOld := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	fetchedNew := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	items := sortedRecommendationItems([]recommendationSourceItems{
		{
			sourceIndex: 0,
			items: []domain.Item{
				{ID: 1, Title: "Undated fresh fetch", FetchedAt: fetchedNew, CreatedAt: fetchedNew},
				{ID: 2, Title: "Dated item", PublishedAt: &pubOld, FetchedAt: pubOld, CreatedAt: pubOld},
			},
		},
	}, domain.ItemSortOrderDesc)
	if len(items) != 2 || items[0].ID != 2 || items[1].ID != 1 {
		t.Fatalf("unexpected order: %+v", items)
	}
}

func TestFetchRecommendationItemsReusesFreshSchedulableSubscriptionDBItems(t *testing.T) {
	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	lastFetched := now.Add(-10 * time.Minute)
	pubAt := now.Add(-20 * time.Minute)
	sourceRepo := &fakeRecommendationSourceRepository{
		sources: []domain.Source{
			{
				ID:                   9,
				UserID:               1,
				Name:                 "Active Fresh",
				Type:                 domain.SourceTypeRSS,
				URL:                  "https://example.com/fresh.xml",
				NormalizedURL:        "https://example.com/fresh.xml",
				Status:               domain.SourceStatusActive,
				FetchIntervalSeconds: 3600,
				LastFetchedAt:        &lastFetched,
			},
		},
	}
	itemRepo := &fakeRecommendationItemRepository{
		items: []domain.Item{
			{
				ID:            42,
				SourceID:      9,
				Title:         "From DB",
				URL:           "https://example.com/fresh/1",
				NormalizedURL: "https://example.com/fresh/1",
				PublishedAt:   &pubAt,
				FetchedAt:     lastFetched,
				CreatedAt:     lastFetched,
			},
		},
	}
	fetcher := &multiItemRecommendationFetcher{itemsPerSource: 2}
	svc := NewRecommendationService(nil, fetcher, WithNow(func() time.Time { return now }))
	svc.SetLocalHistoryRepositories(sourceRepo, itemRepo)

	groups := svc.fetchRecommendationItems(context.Background(), 1, []domain.SourceCatalogEntry{
		{ID: 3, Name: "Active Fresh", Type: domain.SourceTypeRSS, FeedURL: "https://example.com/fresh.xml", NormalizedURL: "https://example.com/fresh.xml"},
	}, 10)
	if fetcher.calls != 0 {
		t.Fatalf("expected 0 HTTP fetches when fresh schedulable subscription exists, got %d", fetcher.calls)
	}
	if len(groups) != 1 || len(groups[0].items) != 1 || groups[0].items[0].Title != "From DB" {
		t.Fatalf("unexpected recommendation groups: %+v", groups)
	}
}
