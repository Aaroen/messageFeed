package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/keenable"
)

const (
	keenableDiscoveryDefaultUserLimit    = 5
	keenableDiscoveryDefaultKeywordLimit = 3
	keenableDiscoveryLockName            = "keenable_discovery"
	keenableDiscoveryLockTTL             = 115 * time.Second
	keenableDiscoverySnippetMaxRunes     = 2000
)

type KeenableDiscoveryStore interface {
	ListKeenableDiscoveryUsers(ctx context.Context, now time.Time, limit int) ([]domain.KeenableUserSettings, error)
	UpdateKeenableLastDiscoveryAt(ctx context.Context, userID int64, discoveredAt time.Time) error
}

type KeenableDiscoverySourceRepository interface {
	ListByUser(ctx context.Context, userID int64) ([]domain.Source, error)
	Create(ctx context.Context, source domain.Source) (domain.Source, error)
}

type KeenableDiscoveryItemRepository interface {
	UpsertMany(ctx context.Context, items []domain.Item) (domain.ItemUpsertResult, error)
}

type KeenableDiscoverySearcher interface {
	SearchForUser(ctx context.Context, userID int64, source domain.KeenableCallSource, request keenable.SearchRequest) (keenable.SearchResponse, error)
}

type KeenableDiscoveryServiceOptions struct {
	Store                    KeenableDiscoveryStore
	Sources                  KeenableDiscoverySourceRepository
	Items                    KeenableDiscoveryItemRepository
	Events                   ItemEventStore
	Searcher                 KeenableDiscoverySearcher
	TaskLocker               KeenableTaskLocker
	Now                      func() time.Time
	HasActiveInteractiveTurn func() bool
	MaxKeywordsPerTick       int
}

type KeenableDiscoveryService struct {
	store                    KeenableDiscoveryStore
	sources                  KeenableDiscoverySourceRepository
	items                    KeenableDiscoveryItemRepository
	events                   ItemEventStore
	searcher                 KeenableDiscoverySearcher
	taskLocker               KeenableTaskLocker
	now                      func() time.Time
	hasActiveInteractiveTurn func() bool
	maxKeywordsPerTick       int
}

func NewKeenableDiscoveryService(options KeenableDiscoveryServiceOptions) *KeenableDiscoveryService {
	nowFn := options.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	maxKW := options.MaxKeywordsPerTick
	if maxKW <= 0 {
		maxKW = keenableDiscoveryDefaultKeywordLimit
	}
	return &KeenableDiscoveryService{
		store:                    options.Store,
		sources:                  options.Sources,
		items:                    options.Items,
		events:                   options.Events,
		searcher:                 options.Searcher,
		taskLocker:               options.TaskLocker,
		now:                      nowFn,
		hasActiveInteractiveTurn: options.HasActiveInteractiveTurn,
		maxKeywordsPerTick:       maxKW,
	}
}

func (s *KeenableDiscoveryService) SetActiveTurnChecker(fn func() bool) {
	if s != nil {
		s.hasActiveInteractiveTurn = fn
	}
}

type RunKeenableDiscoveryOnceInput struct {
	Now       time.Time
	UserLimit int
}

type RunKeenableDiscoveryOnceResult struct {
	UsersChecked int `json:"users_checked"`
	UsersSkipped int `json:"users_skipped"`
	UsersStopped int `json:"users_stopped"`
	Searches     int `json:"searches"`
	ItemsCreated int `json:"items_created"`
	ItemsUpdated int `json:"items_updated"`
}

func (s *KeenableDiscoveryService) RunOnce(ctx context.Context, input RunKeenableDiscoveryOnceInput) (RunKeenableDiscoveryOnceResult, error) {
	if s == nil || s.store == nil || s.sources == nil || s.items == nil || s.searcher == nil {
		return RunKeenableDiscoveryOnceResult{}, fmt.Errorf("keenable discovery service is not configured")
	}
	if s.hasActiveInteractiveTurn != nil && s.hasActiveInteractiveTurn() {
		return RunKeenableDiscoveryOnceResult{}, nil
	}
	if s.taskLocker == nil {
		return s.runOnceUnlocked(ctx, input)
	}
	var result RunKeenableDiscoveryOnceResult
	err := s.taskLocker.WithLock(ctx, keenableDiscoveryLockName, keenableDiscoveryLockTTL, func(lockCtx context.Context) error {
		var runErr error
		result, runErr = s.runOnceUnlocked(lockCtx, input)
		return runErr
	})
	if err != nil {
		if isKeenableTaskLockBusy(err) {
			return RunKeenableDiscoveryOnceResult{}, nil
		}
		return RunKeenableDiscoveryOnceResult{}, err
	}
	return result, nil
}

func (s *KeenableDiscoveryService) runOnceUnlocked(ctx context.Context, input RunKeenableDiscoveryOnceInput) (RunKeenableDiscoveryOnceResult, error) {
	now := input.Now
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}
	userLimit := input.UserLimit
	if userLimit <= 0 {
		userLimit = keenableDiscoveryDefaultUserLimit
	}
	users, err := s.store.ListKeenableDiscoveryUsers(ctx, now, userLimit)
	if err != nil {
		return RunKeenableDiscoveryOnceResult{}, err
	}
	result := RunKeenableDiscoveryOnceResult{UsersChecked: len(users)}
	for _, settings := range users {
		if settings.UserID < 1 || !settings.Enabled || !settings.DiscoveryEnabled || strings.TrimSpace(settings.APIKeyCiphertext) == "" {
			result.UsersSkipped++
			continue
		}
		settings = normalizeKeenableSettings(settings)
		keywords, keywordErr := normalizeKeenableDiscoveryKeywords(settings.DiscoveryKeywords)
		if keywordErr != nil || len(keywords) == 0 {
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
		source, err := s.ensureDiscoverySource(ctx, settings.UserID)
		if err != nil {
			slog.Warn("keenable discovery source unavailable", "user_id", settings.UserID, "error", sanitizeKeenableError(err, ""))
			result.UsersSkipped++
			continue
		}
		publishedAfter := "24h"
		if settings.LastDiscoveryAt != nil && !settings.LastDiscoveryAt.IsZero() {
			publishedAfter = settings.LastDiscoveryAt.UTC().Format(time.RFC3339)
		}
		isInitialSync := settings.LastDiscoveryAt == nil
		seenURLs := map[string]struct{}{}
		userStopped := false
		keywordLimit := s.maxKeywordsPerTick
		if keywordLimit > 0 && len(keywords) > keywordLimit {
			keywords = keywords[:keywordLimit]
		}
		for _, keyword := range keywords {
			if s.hasActiveInteractiveTurn != nil && s.hasActiveInteractiveTurn() {
				userStopped = true
				break
			}
			result.Searches++
			response, searchErr := s.searcher.SearchForUser(ctx, settings.UserID, domain.KeenableCallSourceDiscovery, keenable.SearchRequest{
				Query:          keyword,
				Mode:           "realtime",
				MaxResults:     settings.DiscoveryMaxResults,
				PublishedAfter: publishedAfter,
			})
			if searchErr != nil {
				userStopped = true
				result.UsersStopped++
				slog.Warn("keenable discovery stopped for user", "user_id", settings.UserID, "error", sanitizeKeenableError(searchErr, ""))
				break
			}
			items := make([]domain.Item, 0, len(response.Results))
			for _, searchResult := range response.Results {
				normalizedURL := normalizeKeenableArticleURL(searchResult.URL)
				if normalizedURL == "" {
					continue
				}
				if _, exists := seenURLs[normalizedURL]; exists {
					continue
				}
				seenURLs[normalizedURL] = struct{}{}
				title := strings.TrimSpace(strings.ToValidUTF8(searchResult.Title, ""))
				if title == "" {
					title = normalizedURL
				}
				snippet := truncateRunes(strings.Join(strings.Fields(strings.ToValidUTF8(searchResult.Snippet, "")), " "), keenableDiscoverySnippetMaxRunes)
				items = append(items, domain.Item{
					SourceID:       source.ID,
					SourceName:     source.Name,
					Title:          title,
					URL:            normalizedURL,
					NormalizedURL:  normalizedURL,
					ContentHash:    keenableContentHash(title, normalizedURL, snippet),
					ContentSnippet: snippet,
					Author:         "Keenable",
					PublishedAt:    parseKeenablePublishedAt(searchResult.PublishedAt),
					FetchedAt:      now,
				})
			}
			if len(items) == 0 {
				continue
			}
			upsertResult, upsertErr := s.items.UpsertMany(ctx, items)
			if upsertErr != nil {
				userStopped = true
				result.UsersStopped++
				slog.Warn("keenable discovery upsert items failed", "user_id", settings.UserID, "error", sanitizeKeenableError(upsertErr, ""))
				break
			}
			result.ItemsCreated += upsertResult.CreatedCount
			result.ItemsUpdated += upsertResult.UpdatedCount
			if s.events != nil {
				for _, item := range upsertResult.CreatedItems {
					if item.ID < 1 {
						continue
					}
					if _, eventErr := s.events.Create(ctx, domain.ItemEvent{
						UserID:      settings.UserID,
						SourceID:    source.ID,
						ItemID:      item.ID,
						EventType:   domain.ItemEventTypeItemCreated,
						Status:      domain.ItemEventStatusPending,
						Payload:     itemCreatedEventPayload(source, item, isInitialSync),
						DedupeKey:   itemCreatedEventDedupeKey(item.ID),
						AvailableAt: now,
					}); eventErr != nil {
						userStopped = true
						result.UsersStopped++
						slog.Warn("keenable discovery create event failed", "user_id", settings.UserID, "error", sanitizeKeenableError(eventErr, ""))
						break
					}
				}
				if userStopped {
					break
				}
			}
		}
		if !userStopped {
			if err := s.store.UpdateKeenableLastDiscoveryAt(ctx, settings.UserID, now); err != nil {
				slog.Warn("keenable discovery update cursor failed", "user_id", settings.UserID, "error", sanitizeKeenableError(err, ""))
			}
		}
	}
	return result, nil
}

func (s *KeenableDiscoveryService) ensureDiscoverySource(ctx context.Context, userID int64) (domain.Source, error) {
	sources, err := s.sources.ListByUser(ctx, userID)
	if err != nil {
		return domain.Source{}, err
	}
	for _, source := range sources {
		if source.UserID == userID && source.Type == domain.SourceTypeInternal && source.NormalizedURL == domain.KeenableDiscoverySourceURL {
			return source, nil
		}
	}
	source, err := s.sources.Create(ctx, domain.Source{
		UserID:               userID,
		Name:                 domain.KeenableDiscoverySourceName,
		Type:                 domain.SourceTypeInternal,
		URL:                  domain.KeenableDiscoverySourceURL,
		NormalizedURL:        domain.KeenableDiscoverySourceURL,
		Status:               domain.SourceStatusActive,
		FetchIntervalSeconds: 0,
		Tags:                 []string{"keenable", "discovery"},
		Weight:               0,
	})
	if err == nil {
		return source, nil
	}
	if !errors.Is(err, domain.ErrConflict) {
		return domain.Source{}, err
	}
	sources, err = s.sources.ListByUser(ctx, userID)
	if err != nil {
		return domain.Source{}, err
	}
	for _, existing := range sources {
		if existing.UserID == userID && existing.Type == domain.SourceTypeInternal && existing.NormalizedURL == domain.KeenableDiscoverySourceURL {
			return existing, nil
		}
	}
	return domain.Source{}, domain.ErrConflict
}

func parseKeenablePublishedAt(raw string) *time.Time {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			value := parsed.UTC()
			return &value
		}
	}
	return nil
}

func keenableContentHash(parts ...string) string {
	hash := sha256.New()
	for _, part := range parts {
		_, _ = hash.Write([]byte(part))
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}
