package service

import (
	"context"
	"fmt"
	"messagefeed/internal/domain"
	"messagefeed/internal/observability"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

const (
	itemEventLastErrorMaxLength = 2000
	itemEventDefaultBatchLimit  = 100
	itemEventDefaultConcurrency = 4
)

type ItemEventQueueStore interface {
	ClaimPending(ctx context.Context, input domain.ItemEventClaimInput) ([]domain.ItemEvent, error)
	MarkProcessed(ctx context.Context, userID int64, id int64, now time.Time) (domain.ItemEvent, error)
	MarkFailed(ctx context.Context, userID int64, id int64, message string, now time.Time) (domain.ItemEvent, error)
}

type ownedItemEventQueueStore interface {
	MarkProcessedOwned(ctx context.Context, userID int64, id int64, now time.Time, workerID string) (domain.ItemEvent, error)
	MarkFailedOwned(ctx context.Context, userID int64, id int64, message string, now time.Time, workerID string) (domain.ItemEvent, error)
}

type batchOwnedItemEventQueueStore interface {
	MarkProcessedBatchOwned(ctx context.Context, ids []int64, workerID string, now time.Time) (int64, error)
}

type ItemEventProcessor interface {
	ProcessItemEvent(ctx context.Context, input ProcessItemEventInput) (ProcessItemEventResult, error)
}

type ItemEventWorkerService struct {
	eventStore ItemEventQueueStore
	processor  ItemEventProcessor
	taskLocker ItemEventWorkerTaskLocker
	now        func() time.Time
}

type ItemEventWorkerTaskLocker interface {
	WithLock(ctx context.Context, name string, ttl time.Duration, run func(context.Context) error) error
}

type ItemEventWorkerServiceOption func(*ItemEventWorkerService)

func WithItemEventWorkerNow(now func() time.Time) ItemEventWorkerServiceOption {
	return func(service *ItemEventWorkerService) {
		if now != nil {
			service.now = now
		}
	}
}

func WithItemEventWorkerTaskLocker(locker ItemEventWorkerTaskLocker) ItemEventWorkerServiceOption {
	return func(service *ItemEventWorkerService) {
		service.taskLocker = locker
	}
}

func NewItemEventWorkerService(
	eventStore ItemEventQueueStore,
	processor ItemEventProcessor,
	options ...ItemEventWorkerServiceOption,
) *ItemEventWorkerService {
	service := &ItemEventWorkerService{
		eventStore: eventStore,
		processor:  processor,
		now:        time.Now,
	}
	for _, option := range options {
		option(service)
	}
	return service
}

type RunItemEventWorkerOnceInput struct {
	Now            time.Time
	WorkerID       string
	Limit          int
	Concurrency    int
	LeaseDuration  time.Duration
	LockName       string
	LockTTL        time.Duration
	SkipGlobalLock bool
}

type RunItemEventWorkerOnceResult struct {
	ClaimedCount   int
	ProcessedCount int
	FailureCount   int
	CandidateCount int
	Errors         []ItemEventProcessingError
}

type ItemEventProcessingError struct {
	EventID int64
	UserID  int64
	Message string
}

func (s *ItemEventWorkerService) RunOnce(ctx context.Context, input RunItemEventWorkerOnceInput) (RunItemEventWorkerOnceResult, error) {
	if input.LockName == "" {
		input.LockName = "item-event-prefilter"
	}
	if input.LockTTL <= 0 {
		input.LockTTL = time.Minute
	}

	var result RunItemEventWorkerOnceResult
	run := func(runCtx context.Context) error {
		var err error
		result, err = s.runOnceUnlocked(runCtx, input)
		return err
	}
	if s != nil && s.taskLocker != nil && !input.SkipGlobalLock {
		if err := s.taskLocker.WithLock(ctx, input.LockName, input.LockTTL, run); err != nil {
			return RunItemEventWorkerOnceResult{}, err
		}
		return result, nil
	}
	if err := run(ctx); err != nil {
		return RunItemEventWorkerOnceResult{}, err
	}
	return result, nil
}

func (s *ItemEventWorkerService) runOnceUnlocked(ctx context.Context, input RunItemEventWorkerOnceInput) (RunItemEventWorkerOnceResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.item_event_worker.run_once",
		attribute.Int("claim.limit", input.Limit),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.eventStore == nil || s.processor == nil {
		opErr = fmt.Errorf("item event worker service is not configured")
		return RunItemEventWorkerOnceResult{}, opErr
	}
	now := input.Now
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}
	workerID := input.WorkerID
	if workerID == "" {
		workerID = "item-event-worker"
	}

	limit := input.Limit
	if limit <= 0 {
		limit = itemEventDefaultBatchLimit
	}
	events, err := s.eventStore.ClaimPending(ctx, domain.ItemEventClaimInput{
		Now:           now,
		WorkerID:      workerID,
		Limit:         limit,
		LeaseDuration: input.LeaseDuration,
	})
	if err != nil {
		opErr = err
		return RunItemEventWorkerOnceResult{}, opErr
	}

	result := RunItemEventWorkerOnceResult{
		ClaimedCount: len(events),
		Errors:       make([]ItemEventProcessingError, 0),
	}
	if len(events) == 0 {
		return result, nil
	}

	// 按 user_id 分片：同用户内保持严格串行（避免事件聚类写竞态），跨用户有界并发。
	userOrder := make([]int64, 0, len(events))
	byUser := make(map[int64][]domain.ItemEvent)
	for _, event := range events {
		if _, exists := byUser[event.UserID]; !exists {
			userOrder = append(userOrder, event.UserID)
		}
		byUser[event.UserID] = append(byUser[event.UserID], event)
	}

	concurrency := input.Concurrency
	if concurrency < 1 {
		concurrency = itemEventDefaultConcurrency
	}
	if concurrency > len(userOrder) {
		concurrency = len(userOrder)
	}
	batchStore, supportsBatchAck := s.eventStore.(batchOwnedItemEventQueueStore)

	var (
		mu           sync.Mutex
		succeededIDs = make([]int64, 0, len(events))
		fatalErr     error
		sem          = make(chan struct{}, concurrency)
		wg           sync.WaitGroup
	)
loop:
	for _, uid := range userOrder {
		if ctx.Err() != nil {
			break loop
		}
		shard := byUser[uid]
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		observability.SafeGo(nil, "service.item_event_worker.shard", func() {
			defer wg.Done()
			defer func() { <-sem }()
			localOK := make([]int64, 0, len(shard))
			localCandidates := 0
			localFailures := 0
			var localErrors []ItemEventProcessingError
			for _, event := range shard {
				if ctx.Err() != nil {
					break
				}
				processing, procErr := s.processor.ProcessItemEvent(ctx, ProcessItemEventInput{Event: event})
				if procErr != nil {
					message := truncateError(procErr.Error(), itemEventLastErrorMaxLength)
					if _, markErr := s.markFailed(ctx, event, message, now, workerID); markErr != nil {
						mu.Lock()
						if fatalErr == nil {
							fatalErr = markErr
						}
						mu.Unlock()
						return
					}
					localFailures++
					localErrors = append(localErrors, ItemEventProcessingError{
						EventID: event.ID,
						UserID:  event.UserID,
						Message: message,
					})
					continue
				}
				if !supportsBatchAck {
					if _, markErr := s.markProcessed(ctx, event, now, workerID); markErr != nil {
						mu.Lock()
						if fatalErr == nil {
							fatalErr = markErr
						}
						mu.Unlock()
						return
					}
				}
				localOK = append(localOK, event.ID)
				localCandidates += processing.CandidateCount
			}
			mu.Lock()
			succeededIDs = append(succeededIDs, localOK...)
			result.CandidateCount += localCandidates
			result.FailureCount += localFailures
			result.Errors = append(result.Errors, localErrors...)
			mu.Unlock()
		})
	}
	wg.Wait()

	if supportsBatchAck && len(succeededIDs) > 0 {
		if _, ackErr := batchStore.MarkProcessedBatchOwned(ctx, succeededIDs, workerID, now); ackErr != nil {
			opErr = ackErr
			return result, opErr
		}
	}
	result.ProcessedCount = len(succeededIDs)
	if fatalErr != nil {
		opErr = fatalErr
		return result, opErr
	}
	span.SetAttributes(
		attribute.Int("item_event.claimed", result.ClaimedCount),
		attribute.Int("item_event.processed", result.ProcessedCount),
		attribute.Int("item_event.failed", result.FailureCount),
		attribute.Int("alert_candidate.created", result.CandidateCount),
	)
	return result, nil
}

func (s *ItemEventWorkerService) markProcessed(ctx context.Context, event domain.ItemEvent, now time.Time, workerID string) (domain.ItemEvent, error) {
	if owned, ok := s.eventStore.(ownedItemEventQueueStore); ok {
		return owned.MarkProcessedOwned(ctx, event.UserID, event.ID, now, workerID)
	}
	return s.eventStore.MarkProcessed(ctx, event.UserID, event.ID, now)
}

func (s *ItemEventWorkerService) markFailed(ctx context.Context, event domain.ItemEvent, message string, now time.Time, workerID string) (domain.ItemEvent, error) {
	if owned, ok := s.eventStore.(ownedItemEventQueueStore); ok {
		return owned.MarkFailedOwned(ctx, event.UserID, event.ID, message, now, workerID)
	}
	return s.eventStore.MarkFailed(ctx, event.UserID, event.ID, message, now)
}
