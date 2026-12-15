package service

import (
	"context"
	"errors"
	"messagefeed/internal/domain"
	"testing"
	"time"
)

func TestSourceSyncServiceExecuteFetchJobCreatesItemEvents(t *testing.T) {
	sourceRepository := newFakeSourceRepository()
	source, err := sourceRepository.Create(context.Background(), domain.Source{
		UserID:        1,
		Name:          "Example",
		Type:          domain.SourceTypeRSS,
		URL:           "https://example.com/feed.xml",
		NormalizedURL: "https://example.com/feed.xml",
		Status:        domain.SourceStatusActive,
	})
	if err != nil {
		t.Fatalf("Create source returned error: %v", err)
	}

	itemRepository := &fakeSourceSyncItemRepository{}
	fetchJobStore := &fakeSourceFetchJobStore{}
	itemEventStore := &fakeItemEventStore{}
	service := NewSourceSyncService(
		sourceRepository,
		itemRepository,
		&fakeFeedFetcher{},
		fetchJobStore,
		itemEventStore,
		WithSourceSyncNow(func() time.Time {
			return time.Date(2026, 6, 23, 14, 0, 0, 0, time.UTC)
		}),
	)

	result, err := service.ExecuteFetchJob(context.Background(), ExecuteSourceFetchJobInput{
		Job: domain.SourceFetchJob{
			ID:           7,
			UserID:       1,
			SourceID:     source.ID,
			Status:       domain.SourceFetchJobStatusRunning,
			Trigger:      domain.SourceFetchTriggerScheduled,
			AttemptCount: 1,
			MaxAttempts:  1,
		},
	})
	if err != nil {
		t.Fatalf("ExecuteFetchJob returned error: %v", err)
	}

	if result.Job.Status != domain.SourceFetchJobStatusSucceeded {
		t.Fatalf("Job.Status = %q, want %q", result.Job.Status, domain.SourceFetchJobStatusSucceeded)
	}
	if result.Attempt.Status != domain.SourceFetchAttemptStatusSucceeded {
		t.Fatalf("Attempt.Status = %q, want %q", result.Attempt.Status, domain.SourceFetchAttemptStatusSucceeded)
	}
	if result.EventCount != 1 {
		t.Fatalf("EventCount = %d, want 1", result.EventCount)
	}
	if got, want := len(itemEventStore.events), 1; got != want {
		t.Fatalf("events length = %d, want %d", got, want)
	}
	if itemEventStore.events[0].DedupeKey != "item.created:100" {
		t.Fatalf("DedupeKey = %q, want item.created:100", itemEventStore.events[0].DedupeKey)
	}
	if itemEventStore.events[0].Status != domain.ItemEventStatusPending {
		t.Fatalf("Event status = %q, want %q", itemEventStore.events[0].Status, domain.ItemEventStatusPending)
	}
	if result.Source.LastFetchStatus != domain.SourceLastFetchStatusSuccess {
		t.Fatalf("LastFetchStatus = %q, want success", result.Source.LastFetchStatus)
	}
	if got, want := len(fetchJobStore.attempts), 1; got != want {
		t.Fatalf("attempts length = %d, want %d", got, want)
	}
}

func TestSourceSyncServiceExecuteFetchJobNotModifiedSkipsUpsert(t *testing.T) {
	now := time.Date(2026, 6, 23, 14, 30, 0, 0, time.UTC)
	sourceRepository := newFakeSourceRepository()
	source, err := sourceRepository.Create(context.Background(), domain.Source{
		UserID:               1,
		Name:                 "Example",
		Type:                 domain.SourceTypeRSS,
		URL:                  "https://example.com/feed.xml",
		NormalizedURL:        "https://example.com/feed.xml",
		Status:               domain.SourceStatusActive,
		FetchIntervalSeconds: 300,
		ETag:                 `"etag-1"`,
		LastModified:         "Mon, 22 Jun 2026 08:00:00 GMT",
	})
	if err != nil {
		t.Fatalf("Create source returned error: %v", err)
	}

	itemRepository := &fakeSourceSyncItemRepository{}
	fetchJobStore := &fakeSourceFetchJobStore{}
	itemEventStore := &fakeItemEventStore{}
	service := NewSourceSyncService(
		sourceRepository,
		itemRepository,
		&fakeFeedFetcher{
			notModified:  true,
			etag:         `"etag-2"`,
			lastModified: "Tue, 23 Jun 2026 14:00:00 GMT",
		},
		fetchJobStore,
		itemEventStore,
		WithSourceSyncNow(func() time.Time { return now }),
	)

	result, err := service.ExecuteFetchJob(context.Background(), ExecuteSourceFetchJobInput{
		Job: domain.SourceFetchJob{
			ID:           12,
			UserID:       1,
			SourceID:     source.ID,
			Status:       domain.SourceFetchJobStatusRunning,
			Trigger:      domain.SourceFetchTriggerScheduled,
			AttemptCount: 1,
			MaxAttempts:  1,
		},
	})
	if err != nil {
		t.Fatalf("ExecuteFetchJob returned error: %v", err)
	}
	if result.ItemCount != 0 || result.CreatedCount != 0 || result.UpdatedCount != 0 {
		t.Fatalf("counts = item:%d created:%d updated:%d, want zero", result.ItemCount, result.CreatedCount, result.UpdatedCount)
	}
	if len(itemRepository.items) != 0 {
		t.Fatalf("upserted items length = %d, want 0", len(itemRepository.items))
	}
	if len(itemEventStore.events) != 0 {
		t.Fatalf("events length = %d, want 0", len(itemEventStore.events))
	}
	if result.Job.Status != domain.SourceFetchJobStatusSucceeded {
		t.Fatalf("Job.Status = %q, want succeeded", result.Job.Status)
	}
	if result.Attempt.Status != domain.SourceFetchAttemptStatusSucceeded {
		t.Fatalf("Attempt.Status = %q, want succeeded", result.Attempt.Status)
	}
	if result.Source.LastFetchStatus != domain.SourceLastFetchStatusSuccess {
		t.Fatalf("LastFetchStatus = %q, want success", result.Source.LastFetchStatus)
	}
	if result.Source.LastFetchedAt == nil || !result.Source.LastFetchedAt.Equal(now) {
		t.Fatalf("LastFetchedAt = %#v, want %s", result.Source.LastFetchedAt, now)
	}
	if result.Source.NextFetchAt == nil || !result.Source.NextFetchAt.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("NextFetchAt = %#v, want %s", result.Source.NextFetchAt, now.Add(5*time.Minute))
	}
	if result.Source.ETag != `"etag-2"` || result.Source.LastModified != "Tue, 23 Jun 2026 14:00:00 GMT" {
		t.Fatalf("validators = %q / %q", result.Source.ETag, result.Source.LastModified)
	}
}

func TestSourceSyncServiceExecuteFetchJobRecordsFailure(t *testing.T) {
	sourceRepository := newFakeSourceRepository()
	source, err := sourceRepository.Create(context.Background(), domain.Source{
		UserID:        1,
		Name:          "Example",
		Type:          domain.SourceTypeRSS,
		URL:           "https://example.com/feed.xml",
		NormalizedURL: "https://example.com/feed.xml",
		Status:        domain.SourceStatusActive,
	})
	if err != nil {
		t.Fatalf("Create source returned error: %v", err)
	}

	fetchJobStore := &fakeSourceFetchJobStore{}
	itemEventStore := &fakeItemEventStore{}
	service := NewSourceSyncService(
		sourceRepository,
		&fakeSourceSyncItemRepository{},
		&fakeFeedFetcher{err: errors.New("network failed")},
		fetchJobStore,
		itemEventStore,
		WithSourceSyncNow(func() time.Time {
			return time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
		}),
	)

	result, err := service.ExecuteFetchJob(context.Background(), ExecuteSourceFetchJobInput{
		Job: domain.SourceFetchJob{
			ID:           8,
			UserID:       1,
			SourceID:     source.ID,
			Status:       domain.SourceFetchJobStatusRunning,
			Trigger:      domain.SourceFetchTriggerScheduled,
			AttemptCount: 3,
			MaxAttempts:  3,
		},
	})
	if err == nil {
		t.Fatal("ExecuteFetchJob returned nil error")
	}

	if result.Job.Status != domain.SourceFetchJobStatusFailed {
		t.Fatalf("Job.Status = %q, want %q", result.Job.Status, domain.SourceFetchJobStatusFailed)
	}
	if result.Attempt.Status != domain.SourceFetchAttemptStatusFailed {
		t.Fatalf("Attempt.Status = %q, want %q", result.Attempt.Status, domain.SourceFetchAttemptStatusFailed)
	}
	if result.Source.LastFetchStatus != domain.SourceLastFetchStatusFailed {
		t.Fatalf("LastFetchStatus = %q, want failed", result.Source.LastFetchStatus)
	}
	if result.Source.LastFetchItemCount == nil || *result.Source.LastFetchItemCount != 0 {
		t.Fatalf("LastFetchItemCount = %#v, want 0", result.Source.LastFetchItemCount)
	}
	if got, want := len(itemEventStore.events), 0; got != want {
		t.Fatalf("events length = %d, want %d", got, want)
	}
}

func TestSourceSyncServiceExecuteFetchJobQueuesRetry(t *testing.T) {
	now := time.Date(2026, 6, 23, 15, 30, 0, 0, time.UTC)
	sourceRepository := newFakeSourceRepository()
	source, err := sourceRepository.Create(context.Background(), domain.Source{
		UserID:        1,
		Name:          "Example",
		Type:          domain.SourceTypeRSS,
		URL:           "https://example.com/feed.xml",
		NormalizedURL: "https://example.com/feed.xml",
		Status:        domain.SourceStatusActive,
	})
	if err != nil {
		t.Fatalf("Create source returned error: %v", err)
	}

	service := NewSourceSyncService(
		sourceRepository,
		&fakeSourceSyncItemRepository{},
		&fakeFeedFetcher{err: errors.New("network failed")},
		&fakeSourceFetchJobStore{},
		&fakeItemEventStore{},
		WithSourceSyncNow(func() time.Time { return now }),
	)

	result, err := service.ExecuteFetchJob(context.Background(), ExecuteSourceFetchJobInput{
		Job: domain.SourceFetchJob{
			ID:           9,
			UserID:       1,
			SourceID:     source.ID,
			Status:       domain.SourceFetchJobStatusRunning,
			Trigger:      domain.SourceFetchTriggerScheduled,
			AttemptCount: 1,
			MaxAttempts:  3,
		},
	})
	if err == nil {
		t.Fatal("ExecuteFetchJob returned nil error")
	}

	if result.Job.Status != domain.SourceFetchJobStatusQueued {
		t.Fatalf("Job.Status = %q, want %q", result.Job.Status, domain.SourceFetchJobStatusQueued)
	}
	if result.Job.Trigger != domain.SourceFetchTriggerRetry {
		t.Fatalf("Job.Trigger = %q, want %q", result.Job.Trigger, domain.SourceFetchTriggerRetry)
	}
	if !result.Job.ScheduledAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("ScheduledAt = %s, want %s", result.Job.ScheduledAt, now.Add(time.Minute))
	}
	if result.Job.LockedBy != "" || result.Job.LockedAt != nil {
		t.Fatalf("lock fields = %q/%#v, want cleared", result.Job.LockedBy, result.Job.LockedAt)
	}
}

func TestSourceSyncServiceEnqueueDueSourcesCreatesJobs(t *testing.T) {
	now := time.Date(2026, 6, 23, 16, 0, 0, 0, time.UTC)
	sourceRepository := newFakeSourceRepository()
	dueAt := now.Add(-time.Minute)
	futureAt := now.Add(time.Hour)
	dueSource, err := sourceRepository.Create(context.Background(), domain.Source{
		UserID:               1,
		Name:                 "Due",
		Type:                 domain.SourceTypeRSS,
		URL:                  "https://due.example/feed.xml",
		NormalizedURL:        "https://due.example/feed.xml",
		Status:               domain.SourceStatusActive,
		FetchIntervalSeconds: 3600,
		NextFetchAt:          &dueAt,
		FetchPriority:        4,
	})
	if err != nil {
		t.Fatalf("Create due source returned error: %v", err)
	}
	_, err = sourceRepository.Create(context.Background(), domain.Source{
		UserID:               1,
		Name:                 "Future",
		Type:                 domain.SourceTypeRSS,
		URL:                  "https://future.example/feed.xml",
		NormalizedURL:        "https://future.example/feed.xml",
		Status:               domain.SourceStatusActive,
		FetchIntervalSeconds: 3600,
		NextFetchAt:          &futureAt,
	})
	if err != nil {
		t.Fatalf("Create future source returned error: %v", err)
	}

	fetchJobStore := &fakeSourceFetchJobStore{}
	service := NewSourceSyncService(
		sourceRepository,
		&fakeSourceSyncItemRepository{},
		&fakeFeedFetcher{},
		fetchJobStore,
		&fakeItemEventStore{},
		WithSourceSyncNow(func() time.Time { return now }),
	)

	result, err := service.EnqueueDueSources(context.Background(), EnqueueDueSourcesInput{
		Now:         now,
		Limit:       10,
		MaxAttempts: 5,
	})
	if err != nil {
		t.Fatalf("EnqueueDueSources returned error: %v", err)
	}

	if result.RequestedCount != 1 {
		t.Fatalf("RequestedCount = %d, want 1", result.RequestedCount)
	}
	if result.CreatedCount != 1 {
		t.Fatalf("CreatedCount = %d, want 1", result.CreatedCount)
	}
	if got, want := len(fetchJobStore.jobs), 1; got != want {
		t.Fatalf("jobs length = %d, want %d", got, want)
	}
	job := fetchJobStore.jobs[0]
	if job.SourceID != dueSource.ID {
		t.Fatalf("SourceID = %d, want %d", job.SourceID, dueSource.ID)
	}
	if job.Status != domain.SourceFetchJobStatusQueued {
		t.Fatalf("Status = %q, want %q", job.Status, domain.SourceFetchJobStatusQueued)
	}
	if job.MaxAttempts != 5 {
		t.Fatalf("MaxAttempts = %d, want 5", job.MaxAttempts)
	}
	if job.Priority != dueSource.FetchPriority {
		t.Fatalf("Priority = %d, want %d", job.Priority, dueSource.FetchPriority)
	}
}

func TestSourceSyncServiceRunOnceClaimsAndExecutesJobs(t *testing.T) {
	now := time.Date(2026, 6, 23, 17, 0, 0, 0, time.UTC)
	sourceRepository := newFakeSourceRepository()
	source, err := sourceRepository.Create(context.Background(), domain.Source{
		UserID:        1,
		Name:          "Queued",
		Type:          domain.SourceTypeRSS,
		URL:           "https://queued.example/feed.xml",
		NormalizedURL: "https://queued.example/feed.xml",
		Status:        domain.SourceStatusActive,
	})
	if err != nil {
		t.Fatalf("Create source returned error: %v", err)
	}
	locker := &fakeSourceSyncTaskLocker{}
	fetchJobStore := &fakeSourceFetchJobStore{
		claimJobs: []domain.SourceFetchJob{
			{
				ID:           11,
				UserID:       1,
				SourceID:     source.ID,
				Status:       domain.SourceFetchJobStatusRunning,
				Trigger:      domain.SourceFetchTriggerScheduled,
				AttemptCount: 1,
				MaxAttempts:  3,
			},
		},
	}
	service := NewSourceSyncService(
		sourceRepository,
		&fakeSourceSyncItemRepository{},
		&fakeFeedFetcher{},
		fetchJobStore,
		&fakeItemEventStore{},
		WithSourceSyncNow(func() time.Time { return now }),
		WithSourceSyncTaskLocker(locker),
	)

	result, err := service.RunOnce(context.Background(), RunSourceSyncOnceInput{
		Now:        now,
		WorkerID:   "worker-a",
		LockName:   "source-sync",
		ClaimLimit: 5,
	})
	if err != nil {
		t.Fatalf("RunOnce returned error: %v", err)
	}

	if !locker.called {
		t.Fatal("task locker was not called")
	}
	if fetchJobStore.claimInput.WorkerID != "worker-a" {
		t.Fatalf("claim WorkerID = %q, want worker-a", fetchJobStore.claimInput.WorkerID)
	}
	if result.ClaimedCount != 1 || result.SuccessCount != 1 {
		t.Fatalf("result = %#v, want one claimed success", result)
	}
}

type fakeSourceSyncItemRepository struct {
	nextID int64
	items  []domain.Item
}

func (r *fakeSourceSyncItemRepository) UpsertMany(_ context.Context, items []domain.Item) (domain.ItemUpsertResult, error) {
	if r.nextID == 0 {
		r.nextID = 100
	}
	result := domain.ItemUpsertResult{TotalCount: len(items)}
	for _, item := range items {
		item.ID = r.nextID
		r.nextID++
		r.items = append(r.items, item)
		result.CreatedCount++
		result.CreatedItems = append(result.CreatedItems, item)
	}
	return result, nil
}

type fakeSourceFetchJobStore struct {
	nextID     int64
	jobs       []domain.SourceFetchJob
	attempts   []domain.SourceFetchAttempt
	claimJobs  []domain.SourceFetchJob
	claimInput domain.SourceFetchJobClaimInput
}

func (s *fakeSourceFetchJobStore) CreateJob(_ context.Context, job domain.SourceFetchJob) (domain.SourceFetchJob, error) {
	if s.nextID == 0 {
		s.nextID = int64(len(s.jobs) + 1)
	}
	job.ID = s.nextID
	s.nextID++
	s.jobs = append(s.jobs, job)
	return job, nil
}

func (s *fakeSourceFetchJobStore) ClaimDueJobs(_ context.Context, input domain.SourceFetchJobClaimInput) ([]domain.SourceFetchJob, error) {
	s.claimInput = input
	return append([]domain.SourceFetchJob(nil), s.claimJobs...), nil
}

func (s *fakeSourceFetchJobStore) UpdateJob(_ context.Context, job domain.SourceFetchJob) (domain.SourceFetchJob, error) {
	s.jobs = append(s.jobs, job)
	return job, nil
}

func (s *fakeSourceFetchJobStore) CreateAttempt(_ context.Context, attempt domain.SourceFetchAttempt) (domain.SourceFetchAttempt, error) {
	if attempt.ID == 0 {
		attempt.ID = int64(len(s.attempts) + 1)
	}
	s.attempts = append(s.attempts, attempt)
	return attempt, nil
}

type fakeItemEventStore struct {
	events []domain.ItemEvent
}

func (s *fakeItemEventStore) Create(_ context.Context, event domain.ItemEvent) (domain.ItemEvent, error) {
	if event.ID == 0 {
		event.ID = int64(len(s.events) + 1)
	}
	s.events = append(s.events, event)
	return event, nil
}

func (r *fakeSourceRepository) ListDueForFetch(_ context.Context, options domain.SourceDueFetchOptions) ([]domain.Source, error) {
	if options.Now.IsZero() {
		options.Now = time.Now().UTC()
	}
	var sources []domain.Source
	for _, source := range r.sources {
		if !source.IsSchedulable() {
			continue
		}
		if source.NextFetchAt != nil && source.NextFetchAt.After(options.Now) {
			continue
		}
		sources = append(sources, source)
	}
	return sources, nil
}

type fakePublicationVerifier struct {
	results map[string]time.Time
	calls   int
}

func (v *fakePublicationVerifier) VerifyArticlePublicationDate(_ context.Context, rawArticleURL string, _ time.Time) (*time.Time, bool) {
	v.calls++
	if parsed, ok := v.results[rawArticleURL]; ok {
		ts := parsed.UTC()
		return &ts, true
	}
	return nil, false
}

type fakeVerificationItemRepo struct {
	fakeSourceSyncItemRepository
	pending []domain.Item
	updated map[int64]time.Time
}

func (r *fakeVerificationItemRepo) ListItemsNeedingPublicationVerification(_ context.Context, _ int) ([]domain.Item, error) {
	return append([]domain.Item(nil), r.pending...), nil
}

func (r *fakeVerificationItemRepo) UpdateItemPublicationDate(_ context.Context, itemID int64, publishedAt *time.Time, verified bool) error {
	if r.updated == nil {
		r.updated = make(map[int64]time.Time)
	}
	if publishedAt != nil && verified {
		r.updated[itemID] = *publishedAt
	}
	return nil
}

func TestSourceSyncLifecycleCreatesSourceAndAdvancesNextFetchAt(t *testing.T) {
	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	sourceRepository := newFakeSourceRepository()
	sourceService := NewSourceService(sourceRepository, WithNow(func() time.Time { return now }))
	created, err := sourceService.CreateSource(context.Background(), CreateSourceInput{
		UserID: 1,
		Name:   "Lifecycle Feed",
		URL:    "https://lifecycle.example/feed.xml",
	})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	if created.NextFetchAt == nil || !created.NextFetchAt.Equal(now) {
		t.Fatalf("initial NextFetchAt = %v, want %v", created.NextFetchAt, now)
	}

	fetchJobStore := &fakeSyncCycleJobStore{
		fakeSourceFetchJobStore: &fakeSourceFetchJobStore{},
	}
	syncService := NewSourceSyncService(
		sourceRepository,
		&fakeSourceSyncItemRepository{},
		&fakeFeedFetcher{},
		fetchJobStore,
		&fakeItemEventStore{},
		WithSourceSyncNow(func() time.Time { return now }),
	)

	first, err := syncService.RunOnce(context.Background(), RunSourceSyncOnceInput{
		Now: now, WorkerID: "worker-1", EnqueueLimit: 10, ClaimLimit: 10, DefaultMaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	if first.EnqueuedCount != 1 || first.ClaimedCount != 1 || first.SuccessCount != 1 {
		t.Fatalf("first RunOnce = %+v, want enqueued=1 claimed=1 success=1", first)
	}

	stored, err := sourceRepository.GetByID(context.Background(), 1, created.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	wantNext := now.Add(time.Hour)
	if stored.NextFetchAt == nil || !stored.NextFetchAt.Equal(wantNext) {
		t.Fatalf("NextFetchAt after sync = %v, want %v", stored.NextFetchAt, wantNext)
	}

	secondNow := now.Add(30 * time.Minute)
	second, err := syncService.RunOnce(context.Background(), RunSourceSyncOnceInput{
		Now: secondNow, WorkerID: "worker-1", EnqueueLimit: 10, ClaimLimit: 10, DefaultMaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}
	if second.EnqueuedCount != 0 || second.ClaimedCount != 0 {
		t.Fatalf("expected 0 work before next_fetch_at, got %+v", second)
	}

	dueAgainNow := now.Add(time.Hour)
	syncService.now = func() time.Time { return dueAgainNow }
	third, err := syncService.RunOnce(context.Background(), RunSourceSyncOnceInput{
		Now: dueAgainNow, WorkerID: "worker-1", EnqueueLimit: 10, ClaimLimit: 10, DefaultMaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("third RunOnce: %v", err)
	}
	if third.EnqueuedCount != 1 || third.ClaimedCount != 1 || third.SuccessCount != 1 {
		t.Fatalf("expected due sync after interval, got %+v", third)
	}
}

func TestVerifyPendingItemPublicationsRespectsCooldownAndUpdatesDB(t *testing.T) {
	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	wantPub := time.Date(2026, 12, 5, 7, 13, 38, 0, time.UTC)
	itemRepo := &fakeVerificationItemRepo{
		pending: []domain.Item{
			{ID: 101, URL: "https://www.bbc.com/zhongwen/articles/test1/trad", FetchedAt: now},
			{ID: 102, URL: "https://www.bbc.com/zhongwen/articles/missing", FetchedAt: now},
		},
	}
	verifier := &fakePublicationVerifier{
		results: map[string]time.Time{
			"https://www.bbc.com/zhongwen/articles/test1/trad": wantPub,
		},
	}
	service := NewSourceSyncService(
		newFakeSourceRepository(),
		itemRepo,
		&fakeFeedFetcher{},
		&fakeSourceFetchJobStore{},
		&fakeItemEventStore{},
		WithSourceSyncNow(func() time.Time { return now }),
		WithArticlePublicationVerifier(verifier),
	)

	checked, updated, err := service.VerifyPendingItemPublications(context.Background(), 10)
	if err != nil {
		t.Fatalf("VerifyPendingItemPublications: %v", err)
	}
	if checked != 2 || updated != 1 {
		t.Fatalf("checked=%d updated=%d, want checked=2 updated=1", checked, updated)
	}
	if got := itemRepo.updated[101]; !got.Equal(wantPub) {
		t.Fatalf("updated[101] = %v, want %v", got, wantPub)
	}

	// Second call within cooldown should not re-verify the same items.
	checked2, updated2, err := service.VerifyPendingItemPublications(context.Background(), 10)
	if err != nil {
		t.Fatalf("second VerifyPendingItemPublications: %v", err)
	}
	if checked2 != 0 || updated2 != 0 || verifier.calls != 2 {
		t.Fatalf("expected cooldown skip: checked2=%d updated2=%d calls=%d", checked2, updated2, verifier.calls)
	}
}

type fakeSyncCycleJobStore struct {
	*fakeSourceFetchJobStore
}

func (s *fakeSyncCycleJobStore) ClaimDueJobs(_ context.Context, input domain.SourceFetchJobClaimInput) ([]domain.SourceFetchJob, error) {
	s.claimInput = input
	var claimed []domain.SourceFetchJob
	for idx := range s.jobs {
		if s.jobs[idx].Status == domain.SourceFetchJobStatusQueued && !s.jobs[idx].ScheduledAt.After(input.Now) {
			s.jobs[idx].Status = domain.SourceFetchJobStatusRunning
			s.jobs[idx].AttemptCount++
			claimed = append(claimed, s.jobs[idx])
		}
	}
	return claimed, nil
}

func (s *fakeSyncCycleJobStore) UpdateJob(_ context.Context, job domain.SourceFetchJob) (domain.SourceFetchJob, error) {
	for idx := range s.jobs {
		if s.jobs[idx].ID == job.ID {
			s.jobs[idx] = job
			return job, nil
		}
	}
	s.jobs = append(s.jobs, job)
	return job, nil
}

type fakeSourceSyncTaskLocker struct {
	called bool
}

func (l *fakeSourceSyncTaskLocker) WithLock(ctx context.Context, _ string, _ time.Duration, run func(context.Context) error) error {
	l.called = true
	return run(ctx)
}
