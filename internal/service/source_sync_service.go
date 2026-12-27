package service

import (
	"context"
	"fmt"
	"messagefeed/internal/domain"
	"messagefeed/internal/metrics"
	"messagefeed/internal/observability"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

const sourceSyncLastFetchErrorMaxLength = 2000

type SourceFetchJobStore interface {
	CreateJob(ctx context.Context, job domain.SourceFetchJob) (domain.SourceFetchJob, error)
	ClaimDueJobs(ctx context.Context, input domain.SourceFetchJobClaimInput) ([]domain.SourceFetchJob, error)
	UpdateJob(ctx context.Context, job domain.SourceFetchJob) (domain.SourceFetchJob, error)
	CreateAttempt(ctx context.Context, attempt domain.SourceFetchAttempt) (domain.SourceFetchAttempt, error)
}

type ownedSourceFetchJobStore interface {
	UpdateJobIfOwned(ctx context.Context, job domain.SourceFetchJob, workerID string) (domain.SourceFetchJob, error)
}

type batchSourceFetchJobStore interface {
	CreateJobsBatch(ctx context.Context, jobs []domain.SourceFetchJob) ([]domain.SourceFetchJob, error)
}

type batchItemEventStore interface {
	CreateBatch(ctx context.Context, events []domain.ItemEvent) (int, error)
}

type SourceSyncTaskLocker interface {
	WithLock(ctx context.Context, name string, ttl time.Duration, run func(context.Context) error) error
}

type DueSourceRepository interface {
	SourceRepository
	ListDueForFetch(ctx context.Context, options domain.SourceDueFetchOptions) ([]domain.Source, error)
}

type ItemEventStore interface {
	Create(ctx context.Context, event domain.ItemEvent) (domain.ItemEvent, error)
}

type sourceSchedulingStatsReader interface {
	GetSchedulingStats(ctx context.Context, now time.Time, overdueGrace time.Duration) (domain.SourceSchedulingStats, error)
}

type publicationVerificationItemStore interface {
	ListItemsNeedingPublicationVerification(ctx context.Context, limit int) ([]domain.Item, error)
	UpdateItemPublicationDate(ctx context.Context, itemID int64, publishedAt *time.Time, verified bool) error
}

type articlePublicationVerifier interface {
	VerifyArticlePublicationDate(ctx context.Context, rawArticleURL string, fetchedAt time.Time) (*time.Time, bool)
}

const (
	publicationVerifyCooldown     = 6 * time.Hour
	publicationVerifyMaxCooldown  = 2048
	defaultSourceSyncConcurrency  = 10
	defaultSourceSyncDBWriteLimit = 4
)

type SourceSyncService struct {
	sourceRepository        DueSourceRepository
	itemRepository          ItemRepository
	feedFetcher             FeedFetcher
	fetchJobRepository      SourceFetchJobStore
	itemEventStore          ItemEventStore
	taskLocker              SourceSyncTaskLocker
	articleVerifier         articlePublicationVerifier
	now                     func() time.Time
	fetchConcurrency        int
	dbWriteSem              chan struct{}
	pubVerifyMu             sync.Mutex
	pubVerifyCooldown       map[int64]time.Time
	lastRecordedSuccessUnix atomic.Int64
}

type SourceSyncServiceOption func(*SourceSyncService)

func WithSourceSyncNow(now func() time.Time) SourceSyncServiceOption {
	return func(service *SourceSyncService) {
		if now != nil {
			service.now = now
		}
	}
}

func WithSourceSyncTaskLocker(locker SourceSyncTaskLocker) SourceSyncServiceOption {
	return func(service *SourceSyncService) {
		service.taskLocker = locker
	}
}

func WithArticlePublicationVerifier(verifier articlePublicationVerifier) SourceSyncServiceOption {
	return func(service *SourceSyncService) {
		service.articleVerifier = verifier
	}
}

func WithSourceSyncConcurrency(limit int) SourceSyncServiceOption {
	return func(service *SourceSyncService) {
		if limit > 0 {
			service.fetchConcurrency = limit
		}
	}
}

func WithSourceSyncDBWriteConcurrency(limit int) SourceSyncServiceOption {
	return func(service *SourceSyncService) {
		if limit > 0 {
			service.dbWriteSem = make(chan struct{}, limit)
		}
	}
}

func NewSourceSyncService(
	sourceRepository DueSourceRepository,
	itemRepository ItemRepository,
	feedFetcher FeedFetcher,
	fetchJobRepository SourceFetchJobStore,
	itemEventStore ItemEventStore,
	options ...SourceSyncServiceOption,
) *SourceSyncService {
	service := &SourceSyncService{
		sourceRepository:   sourceRepository,
		itemRepository:     itemRepository,
		feedFetcher:        feedFetcher,
		fetchJobRepository: fetchJobRepository,
		itemEventStore:     itemEventStore,
		now:                time.Now,
		fetchConcurrency:   defaultSourceSyncConcurrency,
		dbWriteSem:         make(chan struct{}, defaultSourceSyncDBWriteLimit),
		pubVerifyCooldown:  make(map[int64]time.Time),
	}
	for _, option := range options {
		option(service)
	}
	return service
}

type ExecuteSourceFetchJobInput struct {
	Job domain.SourceFetchJob
}

type EnqueueDueSourcesInput struct {
	Now         time.Time
	Limit       int
	MaxAttempts int
}

type EnqueueDueSourcesResult struct {
	RequestedCount int
	CreatedCount   int
	Jobs           []domain.SourceFetchJob
}

type RunSourceSyncOnceInput struct {
	Now                time.Time
	WorkerID           string
	LockName           string
	LockTTL            time.Duration
	EnqueueLimit       int
	ClaimLimit         int
	DefaultMaxAttempts int
	LeaseDuration      time.Duration
}

type RunSourceSyncOnceResult struct {
	EnqueuedCount int
	ClaimedCount  int
	SuccessCount  int
	FailureCount  int
	RetryCount    int
	Errors        []SourceSyncJobError
}

type SourceSyncJobError struct {
	JobID    int64
	SourceID int64
	Message  string
}

type ExecuteSourceFetchJobResult struct {
	Job          domain.SourceFetchJob
	Attempt      domain.SourceFetchAttempt
	Source       domain.Source
	ItemCount    int
	CreatedCount int
	UpdatedCount int
	EventCount   int
}

func (s *SourceSyncService) RunOnce(ctx context.Context, input RunSourceSyncOnceInput) (RunSourceSyncOnceResult, error) {
	if input.LockName == "" {
		input.LockName = "source-sync"
	}
	if input.LockTTL <= 0 {
		input.LockTTL = time.Minute
	}

	if s == nil || s.fetchJobRepository == nil {
		return RunSourceSyncOnceResult{}, fmt.Errorf("source sync service is not configured")
	}
	if s.taskLocker == nil {
		return s.runOnceUnlocked(ctx, input)
	}

	now := input.Now
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}
	maxAttempts := input.DefaultMaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	var enqueued EnqueueDueSourcesResult
	if err := s.taskLocker.WithLock(ctx, input.LockName, input.LockTTL, func(lockCtx context.Context) error {
		var err error
		enqueued, err = s.EnqueueDueSources(lockCtx, EnqueueDueSourcesInput{
			Now: now, Limit: input.EnqueueLimit, MaxAttempts: maxAttempts,
		})
		return err
	}); err != nil {
		return RunSourceSyncOnceResult{}, err
	}
	return s.runOnceAfterEnqueue(ctx, input, enqueued, now)
}

func (s *SourceSyncService) runOnceUnlocked(ctx context.Context, input RunSourceSyncOnceInput) (RunSourceSyncOnceResult, error) {
	if s == nil || s.fetchJobRepository == nil {
		return RunSourceSyncOnceResult{}, fmt.Errorf("source sync service is not configured")
	}
	now := input.Now
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}
	defaultMaxAttempts := input.DefaultMaxAttempts
	if defaultMaxAttempts <= 0 {
		defaultMaxAttempts = 3
	}

	enqueued, err := s.EnqueueDueSources(ctx, EnqueueDueSourcesInput{
		Now:         now,
		Limit:       input.EnqueueLimit,
		MaxAttempts: defaultMaxAttempts,
	})
	if err != nil {
		return RunSourceSyncOnceResult{}, err
	}
	return s.runOnceAfterEnqueue(ctx, input, enqueued, now)
}

func (s *SourceSyncService) runOnceAfterEnqueue(ctx context.Context, input RunSourceSyncOnceInput, enqueued EnqueueDueSourcesResult, now time.Time) (RunSourceSyncOnceResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source_sync.run_once",
		attribute.String("worker.id", input.WorkerID),
		attribute.Int("claim.limit", input.ClaimLimit),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	jobs, err := s.fetchJobRepository.ClaimDueJobs(ctx, domain.SourceFetchJobClaimInput{
		Now:           now,
		WorkerID:      input.WorkerID,
		Limit:         input.ClaimLimit,
		LeaseDuration: input.LeaseDuration,
	})
	if err != nil {
		opErr = err
		return RunSourceSyncOnceResult{}, opErr
	}

	result := RunSourceSyncOnceResult{
		EnqueuedCount: enqueued.CreatedCount,
		ClaimedCount:  len(jobs),
		Errors:        make([]SourceSyncJobError, 0),
	}
	maxWorkers := s.fetchConcurrency
	if maxWorkers < 1 {
		maxWorkers = defaultSourceSyncConcurrency
	}
	sem := make(chan struct{}, maxWorkers)
	var resultMu sync.Mutex
	var wg sync.WaitGroup
loop:
	for _, job := range jobs {
		if ctx.Err() != nil {
			break loop
		}
		job := job
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		observability.SafeGo(nil, "service.source_sync.job", func() {
			defer wg.Done()
			defer func() { <-sem }()
			jobCtx, jobCancel := context.WithTimeout(ctx, 45*time.Second)
			defer jobCancel()
			execution, err := s.ExecuteFetchJob(jobCtx, ExecuteSourceFetchJobInput{Job: job})
			resultMu.Lock()
			defer resultMu.Unlock()
			if err != nil {
				if execution.Job.Status == domain.SourceFetchJobStatusQueued {
					result.RetryCount++
				} else {
					result.FailureCount++
				}
				result.Errors = append(result.Errors, SourceSyncJobError{
					JobID:    job.ID,
					SourceID: job.SourceID,
					Message:  err.Error(),
				})
				return
			}
			result.SuccessCount++
		})
	}
	wg.Wait()
	span.SetAttributes(
		attribute.Int("source_fetch_job.enqueued", result.EnqueuedCount),
		attribute.Int("source_fetch_job.claimed", result.ClaimedCount),
		attribute.Int("source_fetch_job.success", result.SuccessCount),
		attribute.Int("source_fetch_job.failed", result.FailureCount),
		attribute.Int("source_fetch_job.retry", result.RetryCount),
	)
	return result, nil
}

func (s *SourceSyncService) EnqueueDueSources(ctx context.Context, input EnqueueDueSourcesInput) (EnqueueDueSourcesResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source_sync.enqueue_due_sources",
		attribute.Int("limit", input.Limit),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.sourceRepository == nil || s.fetchJobRepository == nil {
		opErr = fmt.Errorf("source sync service is not configured")
		return EnqueueDueSourcesResult{}, opErr
	}
	now := input.Now
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}
	maxAttempts := input.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 3
	}

	sources, err := s.sourceRepository.ListDueForFetch(ctx, domain.SourceDueFetchOptions{
		Now:   now,
		Limit: input.Limit,
	})
	if err != nil {
		opErr = err
		return EnqueueDueSourcesResult{}, opErr
	}

	result := EnqueueDueSourcesResult{
		RequestedCount: len(sources),
		Jobs:           make([]domain.SourceFetchJob, 0, len(sources)),
	}
	if batchStore, ok := s.fetchJobRepository.(batchSourceFetchJobStore); ok && len(sources) > 0 {
		candidates := make([]domain.SourceFetchJob, 0, len(sources))
		for _, source := range sources {
			candidates = append(candidates, domain.SourceFetchJob{
				UserID:      source.UserID,
				SourceID:    source.ID,
				Status:      domain.SourceFetchJobStatusQueued,
				Trigger:     domain.SourceFetchTriggerScheduled,
				ScheduledAt: now,
				MaxAttempts: maxAttempts,
				Priority:    source.FetchPriority,
			})
		}
		createdJobs, err := batchStore.CreateJobsBatch(ctx, candidates)
		if err != nil {
			opErr = err
			return EnqueueDueSourcesResult{}, opErr
		}
		result.CreatedCount = len(createdJobs)
		result.Jobs = createdJobs
	} else {
		for _, source := range sources {
			job, err := s.fetchJobRepository.CreateJob(ctx, domain.SourceFetchJob{
				UserID:      source.UserID,
				SourceID:    source.ID,
				Status:      domain.SourceFetchJobStatusQueued,
				Trigger:     domain.SourceFetchTriggerScheduled,
				ScheduledAt: now,
				MaxAttempts: maxAttempts,
				Priority:    source.FetchPriority,
			})
			if err != nil {
				opErr = err
				return EnqueueDueSourcesResult{}, opErr
			}
			result.CreatedCount++
			result.Jobs = append(result.Jobs, job)
		}
	}
	span.SetAttributes(
		attribute.Int("source.due_count", result.RequestedCount),
		attribute.Int("source_fetch_job.created", result.CreatedCount),
	)
	return result, nil
}

func (s *SourceSyncService) ExecuteFetchJob(ctx context.Context, input ExecuteSourceFetchJobInput) (ExecuteSourceFetchJobResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source_sync.execute_fetch_job",
		attribute.Int64("user.id", input.Job.UserID),
		attribute.Int64("source.id", input.Job.SourceID),
		attribute.Int64("source_fetch_job.id", input.Job.ID),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.sourceRepository == nil || s.itemRepository == nil || s.feedFetcher == nil || s.fetchJobRepository == nil || s.itemEventStore == nil {
		opErr = fmt.Errorf("source sync service is not configured")
		return ExecuteSourceFetchJobResult{}, opErr
	}
	if input.Job.ID < 1 {
		opErr = fmt.Errorf("%w: source fetch job id must be positive", domain.ErrInvalidInput)
		return ExecuteSourceFetchJobResult{}, opErr
	}
	if input.Job.UserID < 1 {
		opErr = fmt.Errorf("%w: user id must be positive", domain.ErrInvalidInput)
		return ExecuteSourceFetchJobResult{}, opErr
	}
	if input.Job.SourceID < 1 {
		opErr = fmt.Errorf("%w: source id must be positive", domain.ErrInvalidInput)
		return ExecuteSourceFetchJobResult{}, opErr
	}

	source, err := s.sourceRepository.GetByID(ctx, input.Job.UserID, input.Job.SourceID)
	if err != nil {
		opErr = err
		return ExecuteSourceFetchJobResult{}, opErr
	}

	sourceLabel := strconv.FormatInt(source.ID, 10)
	startedAt := s.now().UTC()
	fetchResult, err := s.feedFetcher.Fetch(ctx, source)
	duration := s.now().UTC().Sub(startedAt)
	durationMS := int(duration.Milliseconds())
	if err != nil {
		metrics.FeedFetchesTotal.WithLabelValues(sourceLabel, "failed").Inc()
		metrics.FeedFetchesByOriginTotal.WithLabelValues("scheduler", "failed").Inc()
		metrics.FeedFetchDuration.Observe(duration.Seconds())
		result, recordErr := s.recordFetchJobFailure(ctx, input.Job, source, startedAt, durationMS, err)
		if recordErr != nil {
			opErr = recordErr
			return ExecuteSourceFetchJobResult{}, opErr
		}
		opErr = err
		return result, opErr
	}

	releaseDB, dbSlotErr := s.acquireDBWriteSlot(ctx)
	if dbSlotErr != nil {
		opErr = dbSlotErr
		return ExecuteSourceFetchJobResult{}, opErr
	}
	defer releaseDB()

	var upsertResult domain.ItemUpsertResult
	itemCount := 0
	if !fetchResult.NotModified {
		upsertResult, err = s.itemRepository.UpsertMany(ctx, fetchResult.Items)
		if err != nil {
			metrics.FeedFetchesTotal.WithLabelValues(sourceLabel, "failed").Inc()
			metrics.FeedFetchesByOriginTotal.WithLabelValues("scheduler", "failed").Inc()
			metrics.FeedFetchDuration.Observe(duration.Seconds())
			result, recordErr := s.recordFetchJobFailure(ctx, input.Job, source, startedAt, durationMS, err)
			if recordErr != nil {
				opErr = recordErr
				return ExecuteSourceFetchJobResult{}, opErr
			}
			opErr = err
			return result, opErr
		}
		itemCount = len(fetchResult.Items)
	}
	metrics.FeedFetchesTotal.WithLabelValues(sourceLabel, "success").Inc()
	metrics.FeedFetchesByOriginTotal.WithLabelValues("scheduler", "success").Inc()
	metrics.FeedFetchDuration.Observe(duration.Seconds())
	metrics.FeedFetchItemsTotal.WithLabelValues(sourceLabel, "parsed").Add(float64(itemCount))
	metrics.FeedFetchItemsTotal.WithLabelValues(sourceLabel, "created").Add(float64(upsertResult.CreatedCount))
	metrics.FeedFetchItemsTotal.WithLabelValues(sourceLabel, "updated").Add(float64(upsertResult.UpdatedCount))
	isInitialSync := source.LastFetchedAt == nil
	updatedSource, err := s.recordSourceFetchSuccess(ctx, source, durationMS, itemCount, fetchResult)
	if err != nil {
		opErr = err
		return ExecuteSourceFetchJobResult{}, opErr
	}
	if updatedSource.LastFetchedAt != nil {
		lastUnix := updatedSource.LastFetchedAt.UTC().Unix()
		if lastUnix > s.lastRecordedSuccessUnix.Load() {
			s.lastRecordedSuccessUnix.Store(lastUnix)
			metrics.SourceSyncLastSuccessTimestamp.Set(float64(lastUnix))
		}
	}

	eventCount, err := s.createItemCreatedEvents(ctx, source, upsertResult.CreatedItems, isInitialSync)
	if err != nil {
		opErr = err
		return ExecuteSourceFetchJobResult{}, opErr
	}

	attempt, err := s.fetchJobRepository.CreateAttempt(ctx, domain.SourceFetchAttempt{
		JobID:         input.Job.ID,
		SourceID:      source.ID,
		AttemptNumber: sourceFetchJobAttemptNumber(input.Job),
		Status:        domain.SourceFetchAttemptStatusSucceeded,
		StartedAt:     startedAt,
		FinishedAt:    timePtr(s.now().UTC()),
		DurationMS:    &durationMS,
		ItemCount:     itemCount,
		CreatedCount:  upsertResult.CreatedCount,
		UpdatedCount:  upsertResult.UpdatedCount,
	})
	if err != nil {
		opErr = err
		return ExecuteSourceFetchJobResult{}, opErr
	}

	job := input.Job
	workerID := job.LockedBy
	job.Status = domain.SourceFetchJobStatusSucceeded
	job.FinishedAt = timePtr(s.now().UTC())
	job.LastError = ""
	job.LockedBy = ""
	job.LockedAt = nil
	job.LeaseUntil = nil
	updatedJob, err := s.updateFetchJobOwned(ctx, job, workerID)
	if err != nil {
		opErr = err
		return ExecuteSourceFetchJobResult{}, opErr
	}

	span.SetAttributes(
		attribute.Bool("feed.not_modified", fetchResult.NotModified),
		attribute.Int("feed.items", itemCount),
		attribute.Int("feed.items_created", upsertResult.CreatedCount),
		attribute.Int("feed.items_updated", upsertResult.UpdatedCount),
		attribute.Int("item_events.created", eventCount),
	)
	return ExecuteSourceFetchJobResult{
		Job:          updatedJob,
		Attempt:      attempt,
		Source:       updatedSource,
		ItemCount:    itemCount,
		CreatedCount: upsertResult.CreatedCount,
		UpdatedCount: upsertResult.UpdatedCount,
		EventCount:   eventCount,
	}, nil
}

func (s *SourceSyncService) recordFetchJobFailure(
	ctx context.Context,
	job domain.SourceFetchJob,
	source domain.Source,
	startedAt time.Time,
	durationMS int,
	err error,
) (ExecuteSourceFetchJobResult, error) {
	message := truncateError(err.Error(), sourceSyncLastFetchErrorMaxLength)
	updatedSource := source
	fetchedAt := s.now().UTC()
	itemCount := 0
	updatedSource.LastFetchedAt = &fetchedAt
	updatedSource.LastFetchStatus = domain.SourceLastFetchStatusFailed
	updatedSource.LastFetchError = message
	updatedSource.LastFetchDurationMS = &durationMS
	updatedSource.LastFetchItemCount = &itemCount
	updatedSource.NextFetchAt = nextScheduledFetchAt(updatedSource, fetchedAt)
	updatedSource, updateErr := s.sourceRepository.UpdateFetchResult(ctx, updatedSource)
	if updateErr != nil {
		return ExecuteSourceFetchJobResult{}, updateErr
	}

	attempt, attemptErr := s.fetchJobRepository.CreateAttempt(ctx, domain.SourceFetchAttempt{
		JobID:         job.ID,
		SourceID:      source.ID,
		AttemptNumber: sourceFetchJobAttemptNumber(job),
		Status:        domain.SourceFetchAttemptStatusFailed,
		StartedAt:     startedAt,
		FinishedAt:    timePtr(s.now().UTC()),
		DurationMS:    &durationMS,
		ErrorMessage:  message,
	})
	if attemptErr != nil {
		return ExecuteSourceFetchJobResult{}, attemptErr
	}

	workerID := job.LockedBy
	job.Status = domain.SourceFetchJobStatusFailed
	if shouldRetrySourceFetchJob(job) {
		job.Status = domain.SourceFetchJobStatusQueued
		job.Trigger = domain.SourceFetchTriggerRetry
		job.ScheduledAt = s.now().UTC().Add(sourceFetchRetryDelay(job))
		job.StartedAt = nil
		job.FinishedAt = nil
		job.LockedAt = nil
		job.LockedBy = ""
	} else {
		job.FinishedAt = timePtr(s.now().UTC())
	}
	job.LastError = message
	job.LeaseUntil = nil
	updatedJob, jobErr := s.updateFetchJobOwned(ctx, job, workerID)
	if jobErr != nil {
		return ExecuteSourceFetchJobResult{}, jobErr
	}
	if updatedJob.Status == domain.SourceFetchJobStatusQueued {
		metrics.TaskQueueRetriesTotal.WithLabelValues("source_fetch").Inc()
	} else if updatedJob.Status == domain.SourceFetchJobStatusFailed {
		metrics.TaskQueueDeadLettersTotal.WithLabelValues("source_fetch").Inc()
	}

	return ExecuteSourceFetchJobResult{
		Job:     updatedJob,
		Attempt: attempt,
		Source:  updatedSource,
	}, nil
}

func (s *SourceSyncService) updateFetchJobOwned(ctx context.Context, job domain.SourceFetchJob, workerID string) (domain.SourceFetchJob, error) {
	if owned, ok := s.fetchJobRepository.(ownedSourceFetchJobStore); ok && strings.TrimSpace(workerID) != "" {
		return owned.UpdateJobIfOwned(ctx, job, workerID)
	}
	return s.fetchJobRepository.UpdateJob(ctx, job)
}

func (s *SourceSyncService) recordSourceFetchSuccess(ctx context.Context, source domain.Source, durationMS int, itemCount int, fetchResult domain.FeedFetchResult) (domain.Source, error) {
	fetchedAt := s.now().UTC()
	source.LastFetchedAt = &fetchedAt
	source.LastFetchStatus = domain.SourceLastFetchStatusSuccess
	source.LastFetchError = ""
	source.LastFetchDurationMS = &durationMS
	source.LastFetchItemCount = &itemCount
	source.ETag = fetchResult.ETag
	source.LastModified = fetchResult.LastModified
	source.NextFetchAt = nextScheduledFetchAt(source, fetchedAt)
	return s.sourceRepository.UpdateFetchResult(ctx, source)
}

// CollectSchedulingStats refreshes Prometheus scheduling health gauges and returns current stats.
func (s *SourceSyncService) CollectSchedulingStats(ctx context.Context, overdueGrace time.Duration) (domain.SourceSchedulingStats, bool, error) {
	if s == nil || s.sourceRepository == nil {
		return domain.SourceSchedulingStats{}, false, nil
	}
	reader, ok := s.sourceRepository.(sourceSchedulingStatsReader)
	if !ok {
		return domain.SourceSchedulingStats{}, false, nil
	}
	stats, err := reader.GetSchedulingStats(ctx, s.now().UTC(), overdueGrace)
	if err != nil {
		return domain.SourceSchedulingStats{}, true, err
	}
	metrics.SourcesSchedulableTotal.Set(float64(stats.ActiveSchedulableCount))
	metrics.SourcesMissingNextFetch.Set(float64(stats.MissingNextFetchCount))
	metrics.SourcesOverdueTotal.Set(float64(stats.OverdueCount))
	if stats.LatestLastFetchedAt != nil {
		latestUnix := stats.LatestLastFetchedAt.UTC().Unix()
		if latestUnix > s.lastRecordedSuccessUnix.Load() {
			s.lastRecordedSuccessUnix.Store(latestUnix)
			metrics.SourceSyncLastSuccessTimestamp.Set(float64(latestUnix))
		}
	}
	return stats, true, nil
}

// VerifyPendingItemPublications backfills missing or unverified publication timestamps asynchronously.
func (s *SourceSyncService) VerifyPendingItemPublications(ctx context.Context, limit int) (int, int, error) {
	if s == nil || s.articleVerifier == nil || s.itemRepository == nil {
		return 0, 0, nil
	}
	store, ok := s.itemRepository.(publicationVerificationItemStore)
	if !ok {
		return 0, 0, nil
	}
	items, err := store.ListItemsNeedingPublicationVerification(ctx, limit)
	if err != nil {
		return 0, 0, err
	}

	now := s.now().UTC()
	checked := 0
	updated := 0
	for _, item := range items {
		if ctx.Err() != nil {
			break
		}
		if s.inPublicationVerifyCooldown(item.ID, now) {
			continue
		}
		checked++
		verifyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		publishedAt, verified := s.articleVerifier.VerifyArticlePublicationDate(verifyCtx, item.URL, item.FetchedAt)
		cancel()
		s.markPublicationVerifyAttempt(item.ID, now)
		if !verified || publishedAt == nil {
			continue
		}
		if err := store.UpdateItemPublicationDate(ctx, item.ID, publishedAt, true); err != nil {
			return checked, updated, err
		}
		updated++
	}
	return checked, updated, nil
}

func (s *SourceSyncService) inPublicationVerifyCooldown(itemID int64, now time.Time) bool {
	s.pubVerifyMu.Lock()
	defer s.pubVerifyMu.Unlock()
	attemptedAt, ok := s.pubVerifyCooldown[itemID]
	if !ok {
		return false
	}
	if now.Sub(attemptedAt) >= publicationVerifyCooldown {
		delete(s.pubVerifyCooldown, itemID)
		return false
	}
	return true
}

func (s *SourceSyncService) markPublicationVerifyAttempt(itemID int64, now time.Time) {
	s.pubVerifyMu.Lock()
	defer s.pubVerifyMu.Unlock()
	if s.pubVerifyCooldown == nil {
		s.pubVerifyCooldown = make(map[int64]time.Time)
	}
	if len(s.pubVerifyCooldown) >= publicationVerifyMaxCooldown {
		clear(s.pubVerifyCooldown)
	}
	s.pubVerifyCooldown[itemID] = now
}

func (s *SourceSyncService) createItemCreatedEvents(ctx context.Context, source domain.Source, items []domain.Item, isInitialSync bool) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	now := s.now().UTC()
	if batchStore, ok := s.itemEventStore.(batchItemEventStore); ok {
		events := make([]domain.ItemEvent, 0, len(items))
		for _, item := range items {
			if item.ID < 1 {
				continue
			}
			events = append(events, domain.ItemEvent{
				UserID:      source.UserID,
				SourceID:    source.ID,
				ItemID:      item.ID,
				EventType:   domain.ItemEventTypeItemCreated,
				Status:      domain.ItemEventStatusPending,
				Payload:     itemCreatedEventPayload(source, item, isInitialSync),
				DedupeKey:   itemCreatedEventDedupeKey(item.ID),
				AvailableAt: now,
			})
		}
		if len(events) == 0 {
			return 0, nil
		}
		return batchStore.CreateBatch(ctx, events)
	}
	count := 0
	for _, item := range items {
		if item.ID < 1 {
			continue
		}
		_, err := s.itemEventStore.Create(ctx, domain.ItemEvent{
			UserID:      source.UserID,
			SourceID:    source.ID,
			ItemID:      item.ID,
			EventType:   domain.ItemEventTypeItemCreated,
			Status:      domain.ItemEventStatusPending,
			Payload:     itemCreatedEventPayload(source, item, isInitialSync),
			DedupeKey:   itemCreatedEventDedupeKey(item.ID),
			AvailableAt: now,
		})
		if err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func itemCreatedEventPayload(source domain.Source, item domain.Item, isInitialSync bool) domain.ItemEventPayload {
	payload := domain.ItemEventPayload{
		"title":          item.Title,
		"url":            item.URL,
		"normalized_url": item.NormalizedURL,
		"initial_sync":   isInitialSync,
		"source_name":    source.Name,
		"source_url":     source.URL,
		"source_tags":    source.Tags,
		"source_weight":  source.Weight,
	}
	if !item.FetchedAt.IsZero() {
		payload["fetched_at"] = item.FetchedAt.UTC().Format(time.RFC3339)
	}
	if item.PublishedAt != nil && !item.PublishedAt.IsZero() {
		payload["published_at"] = item.PublishedAt.UTC().Format(time.RFC3339)
	}
	if summary := strings.TrimSpace(item.Summary); summary != "" {
		runes := []rune(summary)
		if len(runes) > 600 {
			summary = string(runes[:600])
		}
		payload["summary"] = summary
	}
	return payload
}

func itemCreatedEventDedupeKey(itemID int64) string {
	return "item.created:" + strconv.FormatInt(itemID, 10)
}

func sourceFetchJobAttemptNumber(job domain.SourceFetchJob) int {
	if job.AttemptCount > 0 {
		return job.AttemptCount
	}
	return 1
}

func shouldRetrySourceFetchJob(job domain.SourceFetchJob) bool {
	return job.MaxAttempts > 0 && job.AttemptCount < job.MaxAttempts
}

func sourceFetchRetryDelay(job domain.SourceFetchJob) time.Duration {
	attempt := job.AttemptCount
	if attempt < 1 {
		attempt = 1
	}
	return time.Duration(attempt) * time.Minute
}

func timePtr(value time.Time) *time.Time {
	return &value
}

func (s *SourceSyncService) acquireDBWriteSlot(ctx context.Context) (func(), error) {
	if s == nil || s.dbWriteSem == nil {
		return func() {}, nil
	}
	select {
	case s.dbWriteSem <- struct{}{}:
		return func() { <-s.dbWriteSem }, nil
	case <-ctx.Done():
		return func() {}, ctx.Err()
	}
}

type RunSourceSyncWorkerPoolInput struct {
	WorkerID           string
	LockName           string
	LockTTL            time.Duration
	EnqueueLimit       int
	MaxConcurrency     int
	DefaultMaxAttempts int
	LeaseDuration      time.Duration
	PollInterval       time.Duration
	EnqueueInterval    time.Duration
	JobTimeout         time.Duration
	OnBatchLog         func(enqueued, claimed int)
	OnJobError         func(job domain.SourceFetchJob, err error)
	OnEnqueueError     func(err error)
	OnClaimError       func(err error)
	OnPeriodicTick     func(now time.Time)
}

// RunWorkerPool 以常驻有界槽位池持续消费 RSS 抓取任务，彻底消除整批 wg.Wait() 木桶效应。
func (s *SourceSyncService) RunWorkerPool(ctx context.Context, input RunSourceSyncWorkerPoolInput) {
	if s == nil || s.fetchJobRepository == nil {
		return
	}
	maxConcurrency := input.MaxConcurrency
	if maxConcurrency < 1 {
		maxConcurrency = s.fetchConcurrency
	}
	if maxConcurrency < 1 {
		maxConcurrency = defaultSourceSyncConcurrency
	}
	lockName := input.LockName
	if lockName == "" {
		lockName = "source-sync"
	}
	lockTTL := input.LockTTL
	if lockTTL <= 0 {
		lockTTL = 30 * time.Second
	}
	enqueueLimit := input.EnqueueLimit
	if enqueueLimit < 1 {
		enqueueLimit = 50
	}
	maxAttempts := input.DefaultMaxAttempts
	if maxAttempts < 1 {
		maxAttempts = 3
	}
	pollInterval := input.PollInterval
	if pollInterval <= 0 {
		pollInterval = 2 * time.Second
	}
	enqueueInterval := input.EnqueueInterval
	if enqueueInterval <= 0 {
		enqueueInterval = 10 * time.Second
	}
	jobTimeout := input.JobTimeout
	if jobTimeout <= 0 {
		jobTimeout = 45 * time.Second
	}

	var (
		activeCount atomic.Int64
		wg          sync.WaitGroup
		slotFreedCh = make(chan struct{}, maxConcurrency)
		lastEnqueue time.Time
	)

	tryEnqueue := func(now time.Time) int {
		if !lastEnqueue.IsZero() && now.Sub(lastEnqueue) < enqueueInterval {
			return 0
		}
		lastEnqueue = now
		enqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		var res EnqueueDueSourcesResult
		var err error
		if s.taskLocker != nil {
			err = s.taskLocker.WithLock(enqCtx, lockName, lockTTL, func(lockCtx context.Context) error {
				var e error
				res, e = s.EnqueueDueSources(lockCtx, EnqueueDueSourcesInput{
					Now:         now.UTC(),
					Limit:       enqueueLimit,
					MaxAttempts: maxAttempts,
				})
				return e
			})
		} else {
			res, err = s.EnqueueDueSources(enqCtx, EnqueueDueSourcesInput{
				Now:         now.UTC(),
				Limit:       enqueueLimit,
				MaxAttempts: maxAttempts,
			})
		}
		if err != nil && ctx.Err() == nil && input.OnEnqueueError != nil {
			input.OnEnqueueError(err)
		}
		return res.CreatedCount
	}

	pollTicker := time.NewTicker(pollInterval)
	defer pollTicker.Stop()

	for {
		if ctx.Err() != nil {
			break
		}
		now := s.now().UTC()
		if input.OnPeriodicTick != nil {
			input.OnPeriodicTick(now)
		}
		enqueued := tryEnqueue(now)

		free := maxConcurrency - int(activeCount.Load())
		claimedCount := 0
		if free > 0 {
			claimCtx, claimCancel := context.WithTimeout(ctx, 15*time.Second)
			jobs, claimErr := s.fetchJobRepository.ClaimDueJobs(claimCtx, domain.SourceFetchJobClaimInput{
				Now:           now,
				WorkerID:      input.WorkerID,
				Limit:         free,
				LeaseDuration: input.LeaseDuration,
			})
			claimCancel()
			if claimErr != nil {
				if ctx.Err() == nil && input.OnClaimError != nil {
					input.OnClaimError(claimErr)
				}
			} else {
				claimedCount = len(jobs)
				for _, job := range jobs {
					job := job
					activeCount.Add(1)
					wg.Add(1)
					observability.SafeGo(nil, "service.source_sync.pool_job", func() {
						defer wg.Done()
						defer func() {
							activeCount.Add(-1)
							select {
							case slotFreedCh <- struct{}{}:
							default:
							}
						}()
						jobCtx, jobCancel := context.WithTimeout(ctx, jobTimeout)
						defer jobCancel()
						if _, err := s.ExecuteFetchJob(jobCtx, ExecuteSourceFetchJobInput{Job: job}); err != nil && ctx.Err() == nil && input.OnJobError != nil {
							input.OnJobError(job, err)
						}
					})
				}
			}
		}
		if (enqueued > 0 || claimedCount > 0) && input.OnBatchLog != nil {
			input.OnBatchLog(enqueued, claimedCount)
		}

		// 若刚刚拉满空闲槽位且池内还有剩余槽位，直接继续尝试补槽；否则等待槽位释放或轮询 tick。
		if claimedCount > 0 && int(activeCount.Load()) < maxConcurrency {
			continue
		}
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-slotFreedCh:
		case <-pollTicker.C:
		}
	}
	wg.Wait()
}
