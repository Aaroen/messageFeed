package repository

import (
	"context"
	"math"
	"math/rand/v2"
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
	UserID           int64     `gorm:"column:user_id;primaryKey"`
	UsageDate        time.Time `gorm:"column:usage_date;primaryKey"`
	TotalCalls       int       `gorm:"column:total_calls;not null"`
	SearchCalls      int       `gorm:"column:search_calls;not null"`
	FetchCalls       int       `gorm:"column:fetch_calls;not null"`
	EnrichmentCalls  int       `gorm:"column:enrichment_calls;not null"`
	DiscoveryCalls   int       `gorm:"column:discovery_calls;not null"`
	AgentCalls       int       `gorm:"column:agent_calls;not null"`
	InteractiveCalls int       `gorm:"column:interactive_calls;not null"`
	BackgroundCalls  int       `gorm:"column:background_calls;not null"`
	CreditsSpent     float64   `gorm:"column:credits_spent;not null"`
	UpdatedAt        time.Time `gorm:"column:updated_at;not null"`
}

type keenableCircuitStateModel struct {
	UserID              int64      `gorm:"column:user_id;primaryKey"`
	Pool                string     `gorm:"column:pool;primaryKey"`
	State               string     `gorm:"column:state;not null"`
	ConsecutiveFailures int        `gorm:"column:consecutive_failures;not null"`
	WindowStartedAt     *time.Time `gorm:"column:window_started_at"`
	BackoffUntil        *time.Time `gorm:"column:backoff_until"`
	ProbeLeasedUntil    *time.Time `gorm:"column:probe_leased_until"`
	LastErrorClass      string     `gorm:"column:last_error_class;not null"`
	LastError           string     `gorm:"column:last_error;not null"`
	UpdatedAt           time.Time  `gorm:"column:updated_at;not null"`
}

func (keenableCircuitStateModel) TableName() string { return "keenable_circuit_states" }

func (m keenableCircuitStateModel) toDomain() domain.KeenableCircuitState {
	return domain.KeenableCircuitState{
		UserID:              m.UserID,
		Pool:                domain.KeenablePool(m.Pool),
		State:               domain.KeenableCircuitStateName(m.State),
		ConsecutiveFailures: m.ConsecutiveFailures,
		WindowStartedAt:     m.WindowStartedAt,
		BackoffUntil:        m.BackoffUntil,
		ProbeLeasedUntil:    m.ProbeLeasedUntil,
		LastErrorClass:      domain.KeenableErrorClass(m.LastErrorClass),
		LastError:           m.LastError,
		UpdatedAt:           m.UpdatedAt,
	}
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
		UserID:           m.UserID,
		UsageDate:        m.UsageDate,
		TotalCalls:       m.TotalCalls,
		SearchCalls:      m.SearchCalls,
		FetchCalls:       m.FetchCalls,
		EnrichmentCalls:  m.EnrichmentCalls,
		DiscoveryCalls:   m.DiscoveryCalls,
		AgentCalls:       m.AgentCalls,
		InteractiveCalls: m.InteractiveCalls,
		BackgroundCalls:  m.BackgroundCalls,
		CreditsSpent:     m.CreditsSpent,
		UpdatedAt:        m.UpdatedAt,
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

const (
	keenableCircuitFailureWindow    = 5 * time.Minute
	keenableCircuitOpenBaseCooldown = 4 * time.Minute
	keenableCircuitExtendedCooldown = 15 * time.Minute
	keenableCircuitCreditsCooldown  = time.Hour
	keenableCircuitRateLimitBase    = 30 * time.Second
	keenableCircuitRateLimitMax     = 30 * time.Minute
	keenableCircuitOpenThreshold    = 3
)

// keenableAllPoolsOrdered 统一按字典序锁定双池行，避免并发账号级状态变更产生行锁死锁。
var keenableAllPoolsOrdered = []domain.KeenablePool{
	domain.KeenablePoolBackground,
	domain.KeenablePoolInteractive,
}

func jitterKeenableDuration(base time.Duration) time.Duration {
	if base <= 0 {
		return 0
	}
	factor := 0.75 + rand.Float64()*0.50
	return time.Duration(float64(base) * factor)
}

func keenableRateLimitBackoff(failures int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		return retryAfter
	}
	if failures < 1 {
		failures = 1
	}
	delay := keenableCircuitRateLimitBase
	for i := 1; i < failures && delay < keenableCircuitRateLimitMax; i++ {
		delay *= 2
	}
	if delay > keenableCircuitRateLimitMax {
		delay = keenableCircuitRateLimitMax
	}
	return jitterKeenableDuration(delay)
}

func (r *KeenableRepository) ensureCircuitRowTx(tx *gorm.DB, userID int64, pool domain.KeenablePool, now time.Time) (keenableCircuitStateModel, error) {
	if err := tx.Exec(
		`INSERT INTO keenable_circuit_states (user_id, pool, state, consecutive_failures, last_error_class, last_error, updated_at)
		 VALUES (?, ?, ?, 0, '', '', ?)
		 ON CONFLICT (user_id, pool) DO NOTHING`,
		userID, string(pool), string(domain.KeenableCircuitClosed), now,
	).Error; err != nil {
		return keenableCircuitStateModel{}, err
	}
	var model keenableCircuitStateModel
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("user_id = ? AND pool = ?", userID, string(pool)).
		First(&model).Error; err != nil {
		return keenableCircuitStateModel{}, err
	}
	return model, nil
}

func (r *KeenableRepository) ListKeenableCircuitStates(ctx context.Context, userID int64) ([]domain.KeenableCircuitState, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.circuit.list", "select", "keenable_circuit_states")
	var opErr error
	defer func() { finish(opErr) }()

	var models []keenableCircuitStateModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("pool ASC").
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	states := make([]domain.KeenableCircuitState, 0, len(models))
	for _, m := range models {
		states = append(states, m.toDomain())
	}
	return states, nil
}

func (r *KeenableRepository) AcquireKeenableCircuitGate(ctx context.Context, userID int64, pool domain.KeenablePool, now time.Time, probeLeaseDuration time.Duration) (domain.KeenableCircuitGateResult, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.circuit.acquire", "update", "keenable_circuit_states")
	var opErr error
	defer func() { finish(opErr) }()

	if !pool.Valid() {
		opErr = domain.ErrInvalidInput
		return domain.KeenableCircuitGateResult{}, opErr
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if probeLeaseDuration <= 0 {
		probeLeaseDuration = 30 * time.Second
	}
	var gate domain.KeenableCircuitGateResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		model, err := r.ensureCircuitRowTx(tx, userID, pool, now)
		if err != nil {
			return err
		}
		if model.LastErrorClass == string(domain.KeenableErrorClassAuthError) {
			gate = domain.KeenableCircuitGateResult{Allowed: false, State: model.toDomain()}
			return nil
		}
		switch domain.KeenableCircuitStateName(model.State) {
		case domain.KeenableCircuitClosed, "":
			gate = domain.KeenableCircuitGateResult{Allowed: true, Probe: false, State: model.toDomain()}
			return nil
		case domain.KeenableCircuitOpen, domain.KeenableCircuitOpenExtended:
			if model.BackoffUntil != nil && now.Before(*model.BackoffUntil) {
				gate = domain.KeenableCircuitGateResult{Allowed: false, State: model.toDomain()}
				return nil
			}
			nextState := domain.KeenableCircuitHalfOpen
			if domain.KeenableCircuitStateName(model.State) == domain.KeenableCircuitOpenExtended {
				nextState = domain.KeenableCircuitHalfOpenExtended
			}
			leaseUntil := now.Add(probeLeaseDuration)
			if err := tx.Model(&keenableCircuitStateModel{}).
				Where("user_id = ? AND pool = ?", userID, string(pool)).
				Updates(map[string]any{
					"state":              string(nextState),
					"probe_leased_until": leaseUntil,
					"updated_at":         now,
				}).Error; err != nil {
				return err
			}
			model.State = string(nextState)
			model.ProbeLeasedUntil = &leaseUntil
			model.UpdatedAt = now
			gate = domain.KeenableCircuitGateResult{Allowed: true, Probe: true, State: model.toDomain()}
			return nil
		case domain.KeenableCircuitHalfOpen, domain.KeenableCircuitHalfOpenExtended:
			if model.ProbeLeasedUntil != nil && now.Before(*model.ProbeLeasedUntil) {
				gate = domain.KeenableCircuitGateResult{Allowed: false, State: model.toDomain()}
				return nil
			}
			leaseUntil := now.Add(probeLeaseDuration)
			if err := tx.Model(&keenableCircuitStateModel{}).
				Where("user_id = ? AND pool = ?", userID, string(pool)).
				Updates(map[string]any{
					"probe_leased_until": leaseUntil,
					"updated_at":         now,
				}).Error; err != nil {
				return err
			}
			model.ProbeLeasedUntil = &leaseUntil
			model.UpdatedAt = now
			gate = domain.KeenableCircuitGateResult{Allowed: true, Probe: true, State: model.toDomain()}
			return nil
		default:
			gate = domain.KeenableCircuitGateResult{Allowed: true, State: model.toDomain()}
			return nil
		}
	})
	if err != nil {
		opErr = mapRepositoryError(err)
		return domain.KeenableCircuitGateResult{}, opErr
	}
	return gate, nil
}

func (r *KeenableRepository) RecordKeenableCircuitSuccess(ctx context.Context, userID int64, pool domain.KeenablePool, now time.Time) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.circuit.success", "update", "keenable_circuit_states")
	var opErr error
	defer func() { finish(opErr) }()

	if !pool.Valid() {
		opErr = domain.ErrInvalidInput
		return opErr
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, targetPool := range keenableAllPoolsOrdered {
			if _, err := r.ensureCircuitRowTx(tx, userID, targetPool, now); err != nil {
				return err
			}
		}
		reset := map[string]any{
			"state":                string(domain.KeenableCircuitClosed),
			"consecutive_failures": 0,
			"window_started_at":    nil,
			"backoff_until":        nil,
			"probe_leased_until":   nil,
			"last_error_class":     "",
			"last_error":           "",
			"updated_at":           now,
		}
		if err := tx.Model(&keenableCircuitStateModel{}).
			Where("user_id = ? AND pool = ?", userID, string(pool)).
			Updates(reset).Error; err != nil {
			return err
		}
		// 若账号级错误（余额耗尽或鉴权失败）已恢复，同步解除另一池的账号级阻断。
		if err := tx.Model(&keenableCircuitStateModel{}).
			Where("user_id = ? AND last_error_class IN ?", userID, []string{
				string(domain.KeenableErrorClassInsufficientCredits),
				string(domain.KeenableErrorClassAuthError),
			}).
			Updates(reset).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		opErr = mapRepositoryError(err)
		return opErr
	}
	return nil
}

func (r *KeenableRepository) RecordKeenableCircuitFailure(ctx context.Context, userID int64, pool domain.KeenablePool, input domain.KeenableCircuitFailureInput) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.circuit.failure", "update", "keenable_circuit_states")
	var opErr error
	defer func() { finish(opErr) }()

	if !pool.Valid() {
		opErr = domain.ErrInvalidInput
		return opErr
	}
	now := input.Now
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		switch input.ErrorClass {
		case domain.KeenableErrorClassAuthError:
			for _, targetPool := range keenableAllPoolsOrdered {
				if _, err := r.ensureCircuitRowTx(tx, userID, targetPool, now); err != nil {
					return err
				}
				if err := tx.Model(&keenableCircuitStateModel{}).
					Where("user_id = ? AND pool = ?", userID, string(targetPool)).
					Updates(map[string]any{
						"state":              string(domain.KeenableCircuitOpenExtended),
						"backoff_until":      nil,
						"probe_leased_until": nil,
						"last_error_class":   string(domain.KeenableErrorClassAuthError),
						"last_error":         input.LastError,
						"updated_at":         now,
					}).Error; err != nil {
					return err
				}
			}
			return tx.Model(&keenableUserSettingsModel{}).
				Where("user_id = ?", userID).
				Updates(map[string]any{"last_error": input.LastError, "updated_at": now}).Error

		case domain.KeenableErrorClassInsufficientCredits:
			backoffUntil := now.Add(keenableCircuitCreditsCooldown)
			for _, targetPool := range keenableAllPoolsOrdered {
				if _, err := r.ensureCircuitRowTx(tx, userID, targetPool, now); err != nil {
					return err
				}
				if err := tx.Model(&keenableCircuitStateModel{}).
					Where("user_id = ? AND pool = ?", userID, string(targetPool)).
					Updates(map[string]any{
						"state":              string(domain.KeenableCircuitOpen),
						"backoff_until":      backoffUntil,
						"probe_leased_until": nil,
						"last_error_class":   string(domain.KeenableErrorClassInsufficientCredits),
						"last_error":         input.LastError,
						"updated_at":         now,
					}).Error; err != nil {
					return err
				}
			}
			return tx.Model(&keenableUserSettingsModel{}).
				Where("user_id = ?", userID).
				Updates(map[string]any{
					"credits_remaining":  0.0,
					"credits_updated_at": now,
					"last_error":         "insufficient credits",
					"updated_at":         now,
				}).Error

		case domain.KeenableErrorClassRateLimit:
			model, err := r.ensureCircuitRowTx(tx, userID, pool, now)
			if err != nil {
				return err
			}
			failures := model.ConsecutiveFailures + 1
			delay := keenableRateLimitBackoff(failures, input.RetryAfter)
			nextState := domain.KeenableCircuitOpen
			if model.State == string(domain.KeenableCircuitHalfOpen) || model.State == string(domain.KeenableCircuitHalfOpenExtended) {
				nextState = domain.KeenableCircuitOpenExtended
				if delay < keenableCircuitExtendedCooldown {
					delay = keenableCircuitExtendedCooldown
				}
			}
			backoffUntil := now.Add(delay)
			if err := tx.Model(&keenableCircuitStateModel{}).
				Where("user_id = ? AND pool = ?", userID, string(pool)).
				Updates(map[string]any{
					"state":                string(nextState),
					"consecutive_failures": failures,
					"backoff_until":        backoffUntil,
					"probe_leased_until":   nil,
					"last_error_class":     string(domain.KeenableErrorClassRateLimit),
					"last_error":           input.LastError,
					"updated_at":           now,
				}).Error; err != nil {
				return err
			}
			return tx.Model(&keenableUserSettingsModel{}).
				Where("user_id = ?", userID).
				Updates(map[string]any{
					"last_error": input.LastError,
					"updated_at": now,
				}).Error

		default: // server_error / timeout / network
			model, err := r.ensureCircuitRowTx(tx, userID, pool, now)
			if err != nil {
				return err
			}
			if model.State == string(domain.KeenableCircuitHalfOpen) || model.State == string(domain.KeenableCircuitHalfOpenExtended) {
				backoffUntil := now.Add(keenableCircuitExtendedCooldown)
				return tx.Model(&keenableCircuitStateModel{}).
					Where("user_id = ? AND pool = ?", userID, string(pool)).
					Updates(map[string]any{
						"state":                string(domain.KeenableCircuitOpenExtended),
						"consecutive_failures": model.ConsecutiveFailures + 1,
						"backoff_until":        backoffUntil,
						"probe_leased_until":   nil,
						"last_error_class":     string(domain.KeenableErrorClassServerError),
						"last_error":           input.LastError,
						"updated_at":           now,
					}).Error
			}
			windowStart := now
			failures := 1
			if model.WindowStartedAt != nil && now.Sub(*model.WindowStartedAt) <= keenableCircuitFailureWindow {
				windowStart = *model.WindowStartedAt
				failures = model.ConsecutiveFailures + 1
			}
			updates := map[string]any{
				"consecutive_failures": failures,
				"window_started_at":    windowStart,
				"probe_leased_until":   nil,
				"last_error_class":     string(domain.KeenableErrorClassServerError),
				"last_error":           input.LastError,
				"updated_at":           now,
			}
			if failures >= keenableCircuitOpenThreshold {
				updates["state"] = string(domain.KeenableCircuitOpen)
				updates["backoff_until"] = now.Add(jitterKeenableDuration(keenableCircuitOpenBaseCooldown))
			}
			return tx.Model(&keenableCircuitStateModel{}).
				Where("user_id = ? AND pool = ?", userID, string(pool)).
				Updates(updates).Error
		}
	})
	if err != nil {
		opErr = mapRepositoryError(err)
		return opErr
	}
	return nil
}

func (r *KeenableRepository) ResetKeenableCircuitStates(ctx context.Context, userID int64, now time.Time) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.circuit.reset", "update", "keenable_circuit_states")
	var opErr error
	defer func() { finish(opErr) }()

	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if err := r.db.WithContext(ctx).Model(&keenableCircuitStateModel{}).
		Where("user_id = ?", userID).
		Updates(map[string]any{
			"state":                string(domain.KeenableCircuitClosed),
			"consecutive_failures": 0,
			"window_started_at":    nil,
			"backoff_until":        nil,
			"probe_leased_until":   nil,
			"last_error_class":     "",
			"last_error":           "",
			"updated_at":           now,
		}).Error; err != nil {
		opErr = mapRepositoryError(err)
		return opErr
	}
	return nil
}

func (r *KeenableRepository) ConsumeKeenableDailyCallForPool(
	ctx context.Context,
	userID int64,
	usageDate time.Time,
	kind domain.KeenableCallKind,
	pool domain.KeenablePool,
	dailyCallLimit int,
	enrichmentDailyLimit int,
	backgroundMaxRatio float64,
) (domain.KeenableDailyUsage, bool, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.keenable.usage.consume_pool", "update", "keenable_daily_usage")
	var opErr error
	defer func() { finish(opErr) }()

	if !kind.Valid() || !pool.Valid() {
		opErr = domain.ErrInvalidInput
		return domain.KeenableDailyUsage{}, false, opErr
	}
	if backgroundMaxRatio <= 0 || backgroundMaxRatio > 1 {
		backgroundMaxRatio = 0.60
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
		if pool == domain.KeenablePoolBackground {
			bgCap := int(math.Floor(float64(dailyCallLimit) * backgroundMaxRatio))
			if model.BackgroundCalls >= bgCap {
				result = model.toDomain()
				return nil
			}
		}
		column := keenableUsageKindColumn(kind)
		poolColumn := "interactive_calls"
		if pool == domain.KeenablePoolBackground {
			poolColumn = "background_calls"
		}
		updates := map[string]any{
			"total_calls": gorm.Expr("total_calls + 1"),
			column:        gorm.Expr(column + " + 1"),
			poolColumn:    gorm.Expr(poolColumn + " + 1"),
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
		if pool == domain.KeenablePoolBackground {
			model.BackgroundCalls++
		} else {
			model.InteractiveCalls++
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
