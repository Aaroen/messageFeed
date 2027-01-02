package service

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/fetcher"
	"messagefeed/internal/keenable"
)

const (
	keenableEnrichmentDefaultUserLimit  = 100
	keenableEnrichmentDefaultBatchSize  = 5
	keenableEnrichmentDefaultRecentDays = 7
	keenableEnrichmentFetchMaxChars     = 8000
	keenableEnrichmentSnippetMaxRunes   = 8000
	keenableEnrichmentShortSnippetRunes = 200
	keenableEnrichmentLockName          = "keenable_enrichment"
	keenableEnrichmentLockTTL           = 85 * time.Second
)

type KeenableTaskLocker interface {
	WithLock(ctx context.Context, name string, ttl time.Duration, run func(context.Context) error) error
}

type KeenableEnrichmentStore interface {
	ListKeenableEnrichmentUsers(ctx context.Context, limit int) ([]domain.KeenableUserSettings, error)
	ListKeenableEnrichmentItems(ctx context.Context, userID int64, since time.Time, limit int) ([]domain.Item, error)
	UpdateKeenableItemEnrichment(ctx context.Context, userID int64, itemID int64, contentSnippet string, enrichedAt time.Time) (bool, error)
}

type KeenableEnrichmentFetcher interface {
	FetchForUser(ctx context.Context, userID int64, source domain.KeenableCallSource, request keenable.FetchRequest) (keenable.FetchResponse, error)
}

type KeenableEnrichmentService struct {
	store                    KeenableEnrichmentStore
	fetcher                  KeenableEnrichmentFetcher
	taskLocker               KeenableTaskLocker
	now                      func() time.Time
	hasActiveInteractiveTurn func() bool
}

type KeenableEnrichmentServiceOption func(*KeenableEnrichmentService)

func WithKeenableEnrichmentNow(now func() time.Time) KeenableEnrichmentServiceOption {
	return func(service *KeenableEnrichmentService) {
		if now != nil {
			service.now = now
		}
	}
}

func WithKeenableEnrichmentTaskLocker(locker KeenableTaskLocker) KeenableEnrichmentServiceOption {
	return func(service *KeenableEnrichmentService) {
		service.taskLocker = locker
	}
}

func WithKeenableEnrichmentActiveTurnChecker(fn func() bool) KeenableEnrichmentServiceOption {
	return func(service *KeenableEnrichmentService) {
		service.hasActiveInteractiveTurn = fn
	}
}

func (s *KeenableEnrichmentService) SetActiveTurnChecker(fn func() bool) {
	if s != nil {
		s.hasActiveInteractiveTurn = fn
	}
}

func NewKeenableEnrichmentService(store KeenableEnrichmentStore, fetcher KeenableEnrichmentFetcher, options ...KeenableEnrichmentServiceOption) *KeenableEnrichmentService {
	service := &KeenableEnrichmentService{
		store:   store,
		fetcher: fetcher,
		now:     time.Now,
	}
	for _, option := range options {
		if option != nil {
			option(service)
		}
	}
	if service.now == nil {
		service.now = time.Now
	}
	return service
}

type RunKeenableEnrichmentOnceInput struct {
	Now        time.Time
	UserLimit  int
	BatchSize  int
	RecentDays int
}

type RunKeenableEnrichmentOnceResult struct {
	UsersChecked  int `json:"users_checked"`
	UsersSkipped  int `json:"users_skipped"`
	UsersStopped  int `json:"users_stopped"`
	ItemsScanned  int `json:"items_scanned"`
	ItemsEnriched int `json:"items_enriched"`
	ItemsFailed   int `json:"items_failed"`
	ItemsSkipped  int `json:"items_skipped"`
}

func (s *KeenableEnrichmentService) RunOnce(ctx context.Context, input RunKeenableEnrichmentOnceInput) (RunKeenableEnrichmentOnceResult, error) {
	if s == nil || s.store == nil || s.fetcher == nil {
		return RunKeenableEnrichmentOnceResult{}, errors.New("keenable enrichment service is not configured")
	}
	if s.hasActiveInteractiveTurn != nil && s.hasActiveInteractiveTurn() {
		return RunKeenableEnrichmentOnceResult{}, nil
	}
	if s.taskLocker == nil {
		return s.runOnceUnlocked(ctx, input)
	}
	var result RunKeenableEnrichmentOnceResult
	err := s.taskLocker.WithLock(ctx, keenableEnrichmentLockName, keenableEnrichmentLockTTL, func(lockCtx context.Context) error {
		var runErr error
		result, runErr = s.runOnceUnlocked(lockCtx, input)
		return runErr
	})
	if err != nil {
		if isKeenableTaskLockBusy(err) {
			return RunKeenableEnrichmentOnceResult{}, nil
		}
		return RunKeenableEnrichmentOnceResult{}, err
	}
	return result, nil
}

func (s *KeenableEnrichmentService) runOnceUnlocked(ctx context.Context, input RunKeenableEnrichmentOnceInput) (RunKeenableEnrichmentOnceResult, error) {
	now := input.Now
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}
	userLimit := input.UserLimit
	if userLimit <= 0 {
		userLimit = keenableEnrichmentDefaultUserLimit
	}
	batchSize := input.BatchSize
	if batchSize <= 0 || batchSize > keenableEnrichmentDefaultBatchSize {
		batchSize = keenableEnrichmentDefaultBatchSize
	}
	recentDays := input.RecentDays
	if recentDays <= 0 {
		recentDays = keenableEnrichmentDefaultRecentDays
	}
	since := now.Add(-time.Duration(recentDays) * 24 * time.Hour)

	users, err := s.store.ListKeenableEnrichmentUsers(ctx, userLimit)
	if err != nil {
		return RunKeenableEnrichmentOnceResult{}, err
	}
	result := RunKeenableEnrichmentOnceResult{UsersChecked: len(users)}
	for _, settings := range users {
		if s.hasActiveInteractiveTurn != nil && s.hasActiveInteractiveTurn() {
			break
		}
		if settings.UserID < 1 || !settings.Enabled || !settings.EnrichmentEnabled || strings.TrimSpace(settings.APIKeyCiphertext) == "" {
			result.UsersSkipped++
			continue
		}
		if settings.BackoffUntil != nil && now.Before(*settings.BackoffUntil) {
			result.UsersStopped++
			continue
		}
		if keenableInsufficientCreditsActive(settings, now) {
			result.UsersStopped++
			continue
		}
		items, err := s.store.ListKeenableEnrichmentItems(ctx, settings.UserID, since, batchSize)
		if err != nil {
			result.UsersStopped++
			slog.Warn("keenable enrichment list items failed", "user_id", settings.UserID, "error", sanitizeKeenableError(err, ""))
			continue
		}
		if len(items) == 0 {
			continue
		}
		result.ItemsScanned += len(items)
		validItems := make([]domain.Item, 0, len(items))
		validURLs := make([]string, 0, len(items))
		seenFetchURLs := make(map[string]struct{}, len(items))
		userDBFailed := false
		for _, item := range items {
			if item.ID < 1 {
				result.ItemsSkipped++
				continue
			}
			if item.KeenableEnrichedAt != nil {
				result.ItemsSkipped++
				continue
			}
			if len([]rune(strings.TrimSpace(item.ContentSnippet))) >= keenableEnrichmentShortSnippetRunes {
				if _, err := s.store.UpdateKeenableItemEnrichment(ctx, settings.UserID, item.ID, "", now); err != nil {
					userDBFailed = true
					slog.Warn("keenable enrichment mark skipped item failed", "user_id", settings.UserID, "item_id", item.ID, "error", sanitizeKeenableError(err, ""))
					break
				}
				result.ItemsSkipped++
				continue
			}
			if _, err := fetcher.ValidatePublicURL(ctx, item.URL); err != nil {
				if _, err := s.store.UpdateKeenableItemEnrichment(ctx, settings.UserID, item.ID, "", now); err != nil {
					userDBFailed = true
					slog.Warn("keenable enrichment mark unsafe item failed", "user_id", settings.UserID, "item_id", item.ID, "error", sanitizeKeenableError(err, ""))
					break
				}
				result.ItemsSkipped++
				continue
			}
			validItems = append(validItems, item)
			dedupeKey := normalizeKeenableArticleURL(item.URL)
			if dedupeKey == "" {
				dedupeKey = strings.TrimSpace(item.URL)
			}
			if _, exists := seenFetchURLs[dedupeKey]; !exists {
				seenFetchURLs[dedupeKey] = struct{}{}
				validURLs = append(validURLs, item.URL)
			}
		}
		if userDBFailed {
			result.UsersStopped++
			continue
		}
		if len(validItems) == 0 {
			continue
		}
		response, err := s.fetcher.FetchForUser(ctx, settings.UserID, domain.KeenableCallSourceEnrichment, keenable.FetchRequest{
			URLs:    validURLs,
			Content: &keenable.FetchContent{MaxChars: keenableEnrichmentFetchMaxChars},
		})
		if err != nil {
			if keenable.IsTargetBlocked(err) {
				result.ItemsFailed += len(validItems)
				slog.Info("keenable enrichment target blocked", "user_id", settings.UserID, "urls", len(validURLs), "error", sanitizeKeenableError(err, ""))
				continue
			}
			result.UsersStopped++
			slog.Warn("keenable enrichment stopped for user", "user_id", settings.UserID, "error", sanitizeKeenableError(err, ""))
			continue
		}
		singleURLBatch := len(validURLs) == 1
		for _, item := range validItems {
			fetchResult, found := findKeenableFetchResult(response.Results, item.URL, singleURLBatch)
			if !found || !keenableFetchResultSucceeded(fetchResult) {
				if _, err := s.store.UpdateKeenableItemEnrichment(ctx, settings.UserID, item.ID, "", now); err != nil {
					result.UsersStopped++
					slog.Warn("keenable enrichment mark failed item failed", "user_id", settings.UserID, "item_id", item.ID, "error", sanitizeKeenableError(err, ""))
					break
				}
				result.ItemsFailed++
				continue
			}
			snippet := truncateRunes(normalizeKeenableMarkdown(fetchResult.Content), keenableEnrichmentSnippetMaxRunes)
			if snippet == "" {
				if _, err := s.store.UpdateKeenableItemEnrichment(ctx, settings.UserID, item.ID, "", now); err != nil {
					result.UsersStopped++
					slog.Warn("keenable enrichment mark empty item failed", "user_id", settings.UserID, "item_id", item.ID, "error", sanitizeKeenableError(err, ""))
					break
				}
				result.ItemsFailed++
				continue
			}
			if _, err := s.store.UpdateKeenableItemEnrichment(ctx, settings.UserID, item.ID, snippet, now); err != nil {
				result.UsersStopped++
				slog.Warn("keenable enrichment update item failed", "user_id", settings.UserID, "item_id", item.ID, "error", sanitizeKeenableError(err, ""))
				break
			}
			result.ItemsEnriched++
		}
	}
	return result, nil
}

func isKeenableTaskLockBusy(err error) bool {
	var appErr *domain.AppError
	return errors.As(err, &appErr) && appErr.Code == "TASK_LOCK_BUSY"
}

func findKeenableFetchResult(results []keenable.FetchResult, itemURL string, singleURLBatch bool) (keenable.FetchResult, bool) {
	trimmed := strings.TrimSpace(itemURL)
	for _, result := range results {
		if strings.TrimSpace(result.URL) == trimmed {
			return result, true
		}
	}
	normalizedItemURL := normalizeKeenableArticleURL(itemURL)
	if normalizedItemURL != "" {
		for _, result := range results {
			if normalizeKeenableArticleURL(result.URL) == normalizedItemURL {
				return result, true
			}
		}
	}
	if singleURLBatch && len(results) == 1 && strings.TrimSpace(results[0].URL) == "" {
		return results[0], true
	}
	return keenable.FetchResult{}, false
}

func keenableFetchResultSucceeded(result keenable.FetchResult) bool {
	if strings.TrimSpace(result.Error) != "" || strings.TrimSpace(result.Content) == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(result.Status)) {
	case "error", "failed", "failure", "paywall", "not_found", "blocked":
		return false
	default:
		return true
	}
}

func normalizeKeenableMarkdown(raw string) string {
	raw = strings.ToValidUTF8(raw, "")
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	lines := strings.Split(raw, "\n")
	cleaned := make([]string, 0, len(lines))
	blankLines := 0
	for _, line := range lines {
		line = strings.TrimRight(line, " \t")
		if strings.TrimSpace(line) == "" {
			blankLines++
			if blankLines > 1 {
				continue
			}
		} else {
			blankLines = 0
		}
		cleaned = append(cleaned, line)
	}
	return strings.TrimSpace(strings.Join(cleaned, "\n"))
}

func normalizeKeenableArticleURL(rawURL string) string {
	trimmed := strings.TrimSpace(strings.ToValidUTF8(rawURL, ""))
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Fragment = ""
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ""
	}
	if parsed.Host == "" {
		return ""
	}
	if parsed.Path == "/" {
		parsed.Path = ""
	}
	return parsed.String()
}
