package repository

import (
	"context"
	"time"

	"messagefeed/internal/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type KeenableRepository struct {
	db *gorm.DB
}

func NewKeenableRepository(db *gorm.DB) *KeenableRepository {
	return &KeenableRepository{db: db}
}

type keenableUserSettingsModel struct {
	UserID                   int64      `gorm:"column:user_id;primaryKey"`
	Enabled                  bool       `gorm:"column:enabled;not null"`
	APIKeyCiphertext         string     `gorm:"column:api_key_ciphertext;not null"`
	APIKeyHint               string     `gorm:"column:api_key_hint;not null"`
	DailyCallLimit           int        `gorm:"column:daily_call_limit;not null"`
	RPSLimit                 int        `gorm:"column:rps_limit;not null"`
	EnrichmentEnabled        bool       `gorm:"column:enrichment_enabled;not null"`
	EnrichmentDailyLimit     int        `gorm:"column:enrichment_daily_limit;not null"`
	DiscoveryEnabled         bool       `gorm:"column:discovery_enabled;not null"`
	DiscoveryKeywords        []string   `gorm:"column:discovery_keywords_json;serializer:json;type:jsonb;not null"`
	DiscoveryIntervalMinutes int        `gorm:"column:discovery_interval_minutes;not null"`
	DiscoveryMaxResults      int        `gorm:"column:discovery_max_results;not null"`
	LastDiscoveryAt          *time.Time `gorm:"column:last_discovery_at"`
	CreditsRemaining         *float64   `gorm:"column:credits_remaining"`
	CreditsUpdatedAt         *time.Time `gorm:"column:credits_updated_at"`
	BackoffUntil             *time.Time `gorm:"column:backoff_until"`
	ConsecutiveFailures      int        `gorm:"column:consecutive_failures;not null"`
	LastError                string     `gorm:"column:last_error;not null"`
	CreatedAt                time.Time  `gorm:"column:created_at;not null"`
	UpdatedAt                time.Time  `gorm:"column:updated_at;not null"`
}

func (keenableUserSettingsModel) TableName() string { return "keenable_user_settings" }

type keenableDailyUsageModel struct {
	UserID          int64     `gorm:"column:user_id;primaryKey"`
	UsageDate       time.Time `gorm:"column:usage_date;primaryKey"`
	TotalCalls      int       `gorm:"column:total_calls;not null"`
	SearchCalls     int       `gorm:"column:search_calls;not null"`
	FetchCalls      int       `gorm:"column:fetch_calls;not null"`
	EnrichmentCalls int       `gorm:"column:enrichment_calls;not null"`
	DiscoveryCalls  int       `gorm:"column:discovery_calls;not null"`
	AgentCalls      int       `gorm:"column:agent_calls;not null"`
	CreditsSpent    float64   `gorm:"column:credits_spent;not null"`
	UpdatedAt       time.Time `gorm:"column:updated_at;not null"`
}

func (keenableDailyUsageModel) TableName() string { return "keenable_daily_usage" }

func keenableUserSettingsModelFromDomain(settings domain.KeenableUserSettings) keenableUserSettingsModel {
	keywords := settings.DiscoveryKeywords
	if keywords == nil {
		keywords = []string{}
	}
	return keenableUserSettingsModel{
		UserID:                   settings.UserID,
		Enabled:                  settings.Enabled,
		APIKeyCiphertext:         settings.APIKeyCiphertext,
		APIKeyHint:               settings.APIKeyHint,
		DailyCallLimit:           settings.DailyCallLimit,
		RPSLimit:                 settings.RPSLimit,
		EnrichmentEnabled:        settings.EnrichmentEnabled,
		EnrichmentDailyLimit:     settings.EnrichmentDailyLimit,
		DiscoveryEnabled:         settings.DiscoveryEnabled,
		DiscoveryKeywords:        keywords,
		DiscoveryIntervalMinutes: settings.DiscoveryIntervalMinutes,
		DiscoveryMaxResults:      settings.DiscoveryMaxResults,
		LastDiscoveryAt:          settings.LastDiscoveryAt,
		CreditsRemaining:         settings.CreditsRemaining,
		CreditsUpdatedAt:         settings.CreditsUpdatedAt,
		BackoffUntil:             settings.BackoffUntil,
		ConsecutiveFailures:      settings.ConsecutiveFailures,
		LastError:                settings.LastError,
		CreatedAt:                settings.CreatedAt,
		UpdatedAt:                settings.UpdatedAt,
	}
}

func (m keenableUserSettingsModel) toDomain() domain.KeenableUserSettings {
	keywords := append([]string(nil), m.DiscoveryKeywords...)
	if keywords == nil {
		keywords = []string{}
	}
	return domain.KeenableUserSettings{
		UserID:                   m.UserID,
		Enabled:                  m.Enabled,
		APIKeyCiphertext:         m.APIKeyCiphertext,
		APIKeyHint:               m.APIKeyHint,
		DailyCallLimit:           m.DailyCallLimit,
		RPSLimit:                 m.RPSLimit,
		EnrichmentEnabled:        m.EnrichmentEnabled,
		EnrichmentDailyLimit:     m.EnrichmentDailyLimit,
		DiscoveryEnabled:         m.DiscoveryEnabled,
		DiscoveryKeywords:        keywords,
		DiscoveryIntervalMinutes: m.DiscoveryIntervalMinutes,
		DiscoveryMaxResults:      m.DiscoveryMaxResults,
		LastDiscoveryAt:          m.LastDiscoveryAt,
		CreditsRemaining:         m.CreditsRemaining,
		CreditsUpdatedAt:         m.CreditsUpdatedAt,
		BackoffUntil:             m.BackoffUntil,
		ConsecutiveFailures:      m.ConsecutiveFailures,
		LastError:                m.LastError,
		CreatedAt:                m.CreatedAt,
		UpdatedAt:                m.UpdatedAt,
	}
}

func (m keenableDailyUsageModel) toDomain() domain.KeenableDailyUsage {
	return domain.KeenableDailyUsage{
		UserID:          m.UserID,
		UsageDate:       m.UsageDate,
		TotalCalls:      m.TotalCalls,
		SearchCalls:     m.SearchCalls,
		FetchCalls:      m.FetchCalls,
		EnrichmentCalls: m.EnrichmentCalls,
		DiscoveryCalls:  m.DiscoveryCalls,
		AgentCalls:      m.AgentCalls,
		CreditsSpent:    m.CreditsSpent,
		UpdatedAt:       m.UpdatedAt,
	}
}

func (r *KeenableRepository) GetKeenableUserSettings(ctx context.Context, userID int64) (domain.KeenableUserSettings, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.settings.get", "select", "keenable_user_settings")
	var opErr error
	defer func() { finish(opErr) }()

	var model keenableUserSettingsModel
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).First(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.KeenableUserSettings{}, opErr
	}
	return model.toDomain(), nil
}

func (r *KeenableRepository) SaveKeenableUserSettings(ctx context.Context, settings domain.KeenableUserSettings) (domain.KeenableUserSettings, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.settings.save", "upsert", "keenable_user_settings")
	var opErr error
	defer func() { finish(opErr) }()

	now := settings.UpdatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if settings.CreatedAt.IsZero() {
		settings.CreatedAt = now
	}
	settings.UpdatedAt = now
	model := keenableUserSettingsModelFromDomain(settings)
	err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"enabled", "api_key_ciphertext", "api_key_hint", "daily_call_limit", "rps_limit",
			"enrichment_enabled", "enrichment_daily_limit", "discovery_enabled",
			"discovery_keywords_json", "discovery_interval_minutes", "discovery_max_results",
			"last_discovery_at", "credits_remaining", "credits_updated_at", "backoff_until",
			"consecutive_failures", "last_error", "updated_at",
		}),
	}).Create(&model).Error
	if err != nil {
		opErr = mapRepositoryError(err)
		return domain.KeenableUserSettings{}, opErr
	}
	return model.toDomain(), nil
}

func (r *KeenableRepository) GetKeenableDailyUsage(ctx context.Context, userID int64, usageDate time.Time) (domain.KeenableDailyUsage, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.usage.get", "select", "keenable_daily_usage")
	var opErr error
	defer func() { finish(opErr) }()

	var model keenableDailyUsageModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND usage_date = ?", userID, keenableUsageDateParam(usageDate)).
		First(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.KeenableDailyUsage{}, opErr
	}
	return model.toDomain(), nil
}

func (r *KeenableRepository) ConsumeKeenableDailyCall(
	ctx context.Context,
	userID int64,
	usageDate time.Time,
	kind domain.KeenableCallKind,
	dailyCallLimit int,
	enrichmentDailyLimit int,
) (domain.KeenableDailyUsage, bool, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.usage.consume", "update", "keenable_daily_usage")
	var opErr error
	defer func() { finish(opErr) }()

	if !kind.Valid() {
		opErr = domain.ErrInvalidInput
		return domain.KeenableDailyUsage{}, false, opErr
	}
	date := normalizeKeenableUsageDate(usageDate)
	now := time.Now().UTC()
	var result domain.KeenableDailyUsage
	allowed := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(
			`INSERT INTO keenable_daily_usage (user_id, usage_date, updated_at) VALUES (?, ?, ?)
			 ON CONFLICT (user_id, usage_date) DO NOTHING`,
			userID, keenableUsageDateParam(date), now,
		).Error; err != nil {
			return err
		}
		var model keenableDailyUsageModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ? AND usage_date = ?", userID, keenableUsageDateParam(date)).
			First(&model).Error; err != nil {
			return err
		}
		if model.TotalCalls >= dailyCallLimit {
			result = model.toDomain()
			return nil
		}
		if kind == domain.KeenableCallKindEnrichment && model.EnrichmentCalls >= enrichmentDailyLimit {
			result = model.toDomain()
			return nil
		}
		column := keenableUsageKindColumn(kind)
		updates := map[string]any{
			"total_calls": gorm.Expr("total_calls + 1"),
			column:        gorm.Expr(column + " + 1"),
			"updated_at":  now,
		}
		if err := tx.Model(&keenableDailyUsageModel{}).
			Where("user_id = ? AND usage_date = ?", userID, keenableUsageDateParam(date)).
			Updates(updates).Error; err != nil {
			return err
		}
		model.TotalCalls++
		switch kind {
		case domain.KeenableCallKindSearch:
			model.SearchCalls++
		case domain.KeenableCallKindFetch:
			model.FetchCalls++
		case domain.KeenableCallKindEnrichment:
			model.EnrichmentCalls++
		case domain.KeenableCallKindDiscovery:
			model.DiscoveryCalls++
		case domain.KeenableCallKindAgent:
			model.AgentCalls++
		}
		model.UpdatedAt = now
		result = model.toDomain()
		allowed = true
		return nil
	})
	if err != nil {
		opErr = mapRepositoryError(err)
		return domain.KeenableDailyUsage{}, false, opErr
	}
	return result, allowed, nil
}

func (r *KeenableRepository) AddKeenableDailyCredits(ctx context.Context, userID int64, usageDate time.Time, creditsSpent float64) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.usage.add_credits", "update", "keenable_daily_usage")
	var opErr error
	defer func() { finish(opErr) }()

	if creditsSpent <= 0 {
		return nil
	}
	now := time.Now().UTC()
	err := r.db.WithContext(ctx).Model(&keenableDailyUsageModel{}).
		Where("user_id = ? AND usage_date = ?", userID, keenableUsageDateParam(usageDate)).
		Updates(map[string]any{
			"credits_spent": gorm.Expr("credits_spent + ?", creditsSpent),
			"updated_at":    now,
		}).Error
	if err != nil {
		opErr = mapRepositoryError(err)
		return opErr
	}
	return nil
}

func (r *KeenableRepository) RecordKeenableSuccess(
	ctx context.Context,
	userID int64,
	usageDate time.Time,
	creditsRemaining *float64,
	startedAt time.Time,
	completedAt time.Time,
) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.record_success", "update", "keenable_user_settings")
	var opErr error
	defer func() { finish(opErr) }()

	if completedAt.IsZero() {
		completedAt = time.Now().UTC()
	} else {
		completedAt = completedAt.UTC()
	}
	if startedAt.IsZero() {
		startedAt = completedAt
	} else {
		startedAt = startedAt.UTC()
	}

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var model keenableUserSettingsModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ?", userID).
			First(&model).Error; err != nil {
			return err
		}

		updates := map[string]any{
			"consecutive_failures": 0,
			"backoff_until":        nil,
			"last_error":           "",
			"updated_at":           completedAt,
		}
		spent := 0.0
		if creditsRemaining != nil {
			// 并发请求乱序回写时，早发起但晚返回的更高余额不应覆盖更新后的更低余额，避免后续请求重复计费。
			staleConcurrent := model.CreditsRemaining != nil &&
				model.CreditsUpdatedAt != nil &&
				startedAt.Before(*model.CreditsUpdatedAt) &&
				*creditsRemaining > *model.CreditsRemaining
			if !staleConcurrent {
				if model.CreditsRemaining != nil && *creditsRemaining < *model.CreditsRemaining {
					spent = *model.CreditsRemaining - *creditsRemaining
				}
				updates["credits_remaining"] = *creditsRemaining
				updates["credits_updated_at"] = completedAt
			}
		}

		if err := tx.Model(&keenableUserSettingsModel{}).
			Where("user_id = ?", userID).
			Updates(updates).Error; err != nil {
			return err
		}
		if spent > 0 {
			if err := tx.Model(&keenableDailyUsageModel{}).
				Where("user_id = ? AND usage_date = ?", userID, keenableUsageDateParam(usageDate)).
				Updates(map[string]any{
					"credits_spent": gorm.Expr("credits_spent + ?", spent),
					"updated_at":    completedAt,
				}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		opErr = mapRepositoryError(err)
		return opErr
	}
	return nil
}

func (r *KeenableRepository) RecordKeenableFailure(ctx context.Context, userID int64, consecutiveFailures int, backoffUntil time.Time, lastError string, now time.Time) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.record_failure", "update", "keenable_user_settings")
	var opErr error
	defer func() { finish(opErr) }()

	if now.IsZero() {
		now = time.Now().UTC()
	}
	if err := r.db.WithContext(ctx).Model(&keenableUserSettingsModel{}).
		Where("user_id = ?", userID).
		Updates(map[string]any{
			"consecutive_failures": consecutiveFailures,
			"backoff_until":        backoffUntil,
			"last_error":           lastError,
			"updated_at":           now,
		}).Error; err != nil {
		opErr = mapRepositoryError(err)
		return opErr
	}
	return nil
}

func (r *KeenableRepository) RecordKeenableInsufficientCredits(ctx context.Context, userID int64, now time.Time) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.record_insufficient_credits", "update", "keenable_user_settings")
	var opErr error
	defer func() { finish(opErr) }()

	if now.IsZero() {
		now = time.Now().UTC()
	}
	if err := r.db.WithContext(ctx).Model(&keenableUserSettingsModel{}).
		Where("user_id = ?", userID).
		Updates(map[string]any{
			"credits_remaining":  0.0,
			"credits_updated_at": now,
			"last_error":         "insufficient credits",
			"updated_at":         now,
		}).Error; err != nil {
		opErr = mapRepositoryError(err)
		return opErr
	}
	return nil
}

const (
	defaultKeenableUserBatchLimit = 100
	maxKeenableUserBatchLimit     = 500
	defaultKeenableItemBatchLimit = 5
	maxKeenableItemBatchLimit     = 50
)

func normalizeKeenableUserBatchLimit(limit int) int {
	if limit <= 0 {
		return defaultKeenableUserBatchLimit
	}
	if limit > maxKeenableUserBatchLimit {
		return maxKeenableUserBatchLimit
	}
	return limit
}

func normalizeKeenableItemBatchLimit(limit int) int {
	if limit <= 0 {
		return defaultKeenableItemBatchLimit
	}
	if limit > maxKeenableItemBatchLimit {
		return maxKeenableItemBatchLimit
	}
	return limit
}

func (r *KeenableRepository) ListKeenableEnrichmentUsers(ctx context.Context, limit int) ([]domain.KeenableUserSettings, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.list_enrichment_users", "select", "keenable_user_settings")
	var opErr error
	defer func() { finish(opErr) }()

	var models []keenableUserSettingsModel
	err := r.db.WithContext(ctx).
		Model(&keenableUserSettingsModel{}).
		Select("keenable_user_settings.*").
		Joins("JOIN users ON users.id = keenable_user_settings.user_id").
		Where("keenable_user_settings.enabled = TRUE").
		Where("keenable_user_settings.enrichment_enabled = TRUE").
		Where("keenable_user_settings.api_key_ciphertext <> ''").
		Where("users.status = ?", string(domain.UserStatusActive)).
		Order("keenable_user_settings.user_id ASC").
		Limit(normalizeKeenableUserBatchLimit(limit)).
		Find(&models).Error
	if err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	users := make([]domain.KeenableUserSettings, 0, len(models))
	for _, model := range models {
		users = append(users, model.toDomain())
	}
	return users, nil
}

func (r *KeenableRepository) ListKeenableDiscoveryUsers(ctx context.Context, now time.Time, limit int) ([]domain.KeenableUserSettings, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.list_discovery_users", "select", "keenable_user_settings")
	var opErr error
	defer func() { finish(opErr) }()

	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	var models []keenableUserSettingsModel
	err := r.db.WithContext(ctx).
		Model(&keenableUserSettingsModel{}).
		Select("keenable_user_settings.*").
		Joins("JOIN users ON users.id = keenable_user_settings.user_id").
		Where("keenable_user_settings.enabled = TRUE").
		Where("keenable_user_settings.discovery_enabled = TRUE").
		Where("keenable_user_settings.api_key_ciphertext <> ''").
		Where("users.status = ?", string(domain.UserStatusActive)).
		Where("(keenable_user_settings.last_discovery_at IS NULL OR keenable_user_settings.last_discovery_at <= CAST(? AS timestamptz) - (keenable_user_settings.discovery_interval_minutes * INTERVAL '1 minute'))", now).
		Order("keenable_user_settings.user_id ASC").
		Limit(normalizeKeenableUserBatchLimit(limit)).
		Find(&models).Error
	if err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	users := make([]domain.KeenableUserSettings, 0, len(models))
	for _, model := range models {
		users = append(users, model.toDomain())
	}
	return users, nil
}

func (r *KeenableRepository) ListKeenableEnrichmentItems(ctx context.Context, userID int64, since time.Time, limit int) ([]domain.Item, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.list_enrichment_items", "select", "items")
	var opErr error
	defer func() { finish(opErr) }()

	if userID < 1 {
		opErr = domain.ErrInvalidInput
		return nil, opErr
	}
	if since.IsZero() {
		since = time.Now().UTC().Add(-7 * 24 * time.Hour)
	} else {
		since = since.UTC()
	}
	var models []itemModel
	err := r.db.WithContext(ctx).
		Table("items").
		Select("items.*").
		Joins("JOIN sources ON sources.id = items.source_id").
		Where("sources.user_id = ?", userID).
		Where("items.keenable_enriched_at IS NULL").
		Where("length(trim(COALESCE(items.content_snippet, ''))) < 200").
		Where("(LOWER(items.url) LIKE 'http://%' OR LOWER(items.url) LIKE 'https://%')").
		Where("(items.fetched_at >= ? OR items.published_at >= ?)", since, since).
		Order("items.fetched_at DESC, items.id DESC").
		Limit(normalizeKeenableItemBatchLimit(limit)).
		Find(&models).Error
	if err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	items := make([]domain.Item, 0, len(models))
	for _, model := range models {
		items = append(items, itemModelToDomain(model))
	}
	return items, nil
}

func (r *KeenableRepository) UpdateKeenableItemEnrichment(ctx context.Context, userID int64, itemID int64, contentSnippet string, enrichedAt time.Time) (bool, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.update_item_enrichment", "update", "items")
	var opErr error
	defer func() { finish(opErr) }()

	if userID < 1 || itemID < 1 {
		opErr = domain.ErrInvalidInput
		return false, opErr
	}
	if enrichedAt.IsZero() {
		enrichedAt = time.Now().UTC()
	} else {
		enrichedAt = enrichedAt.UTC()
	}
	result := r.db.WithContext(ctx).Exec(
		`UPDATE items SET content_snippet = CASE WHEN ? <> '' THEN ? ELSE content_snippet END, keenable_enriched_at = ?, updated_at = ?
		 WHERE id = ? AND EXISTS (SELECT 1 FROM sources WHERE sources.id = items.source_id AND sources.user_id = ?)`,
		contentSnippet, contentSnippet, enrichedAt, enrichedAt, itemID, userID,
	)
	if result.Error != nil {
		opErr = mapRepositoryError(result.Error)
		return false, opErr
	}
	return result.RowsAffected > 0, nil
}

func (r *KeenableRepository) UpdateKeenableLastDiscoveryAt(ctx context.Context, userID int64, discoveredAt time.Time) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.update_last_discovery_at", "update", "keenable_user_settings")
	var opErr error
	defer func() { finish(opErr) }()

	if userID < 1 {
		opErr = domain.ErrInvalidInput
		return opErr
	}
	if discoveredAt.IsZero() {
		discoveredAt = time.Now().UTC()
	} else {
		discoveredAt = discoveredAt.UTC()
	}
	result := r.db.WithContext(ctx).Model(&keenableUserSettingsModel{}).
		Where("user_id = ?", userID).
		Updates(map[string]any{
			"last_discovery_at": discoveredAt,
			"updated_at":        discoveredAt,
		})
	if result.Error != nil {
		opErr = mapRepositoryError(result.Error)
		return opErr
	}
	if result.RowsAffected == 0 {
		opErr = domain.ErrNotFound
		return opErr
	}
	return nil
}

func keenableUsageKindColumn(kind domain.KeenableCallKind) string {
	switch kind {
	case domain.KeenableCallKindSearch:
		return "search_calls"
	case domain.KeenableCallKindFetch:
		return "fetch_calls"
	case domain.KeenableCallKindEnrichment:
		return "enrichment_calls"
	case domain.KeenableCallKindDiscovery:
		return "discovery_calls"
	case domain.KeenableCallKindAgent:
		return "agent_calls"
	default:
		return "total_calls"
	}
}

func normalizeKeenableUsageDate(value time.Time) time.Time {
	utc := value.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
}

func keenableUsageDateParam(value time.Time) string {
	return normalizeKeenableUsageDate(value).Format("2006-01-02")
}
