package repository

import (
	"context"
	"errors"
	"fmt"
	"messagefeed/internal/domain"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

type SourceRepository struct {
	db *gorm.DB
}

const (
	defaultDueSourceFetchLimit = 50
	maxDueSourceFetchLimit     = 200
)

func NewSourceRepository(db *gorm.DB) *SourceRepository {
	return &SourceRepository{db: db}
}

type sourceModel struct {
	ID                   int64    `gorm:"primaryKey"`
	UserID               int64    `gorm:"not null"`
	Name                 string   `gorm:"not null"`
	Type                 string   `gorm:"not null"`
	URL                  string   `gorm:"column:url;not null"`
	NormalizedURL        string   `gorm:"not null"`
	Status               string   `gorm:"not null"`
	FetchIntervalSeconds int      `gorm:"not null"`
	Tags                 []string `gorm:"serializer:json;type:jsonb;not null"`
	Weight               int
	LastFetchedAt        *time.Time
	LastFetchStatus      string
	LastFetchError       string
	LastFetchDurationMS  *int
	LastFetchItemCount   *int
	NextFetchAt          *time.Time
	ETag                 string `gorm:"column:etag"`
	LastModified         string
	FetchPriority        int
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

func (sourceModel) TableName() string {
	return "sources"
}

func (r *SourceRepository) Create(ctx context.Context, source domain.Source) (domain.Source, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.source.create", "create", "sources")
	var opErr error
	defer func() { finish(opErr) }()

	model := sourceModelFromDomain(source)
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.Source{}, opErr
	}
	return sourceModelToDomain(model), nil
}

func (r *SourceRepository) ListByUser(ctx context.Context, userID int64) ([]domain.Source, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.source.list_by_user", "select", "sources")
	var opErr error
	defer func() { finish(opErr) }()

	var models []sourceModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("id ASC").
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}

	sources := make([]domain.Source, 0, len(models))
	for _, model := range models {
		sources = append(sources, sourceModelToDomain(model))
	}
	return sources, nil
}

func (r *SourceRepository) GetByID(ctx context.Context, userID int64, id int64) (domain.Source, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.source.get_by_id", "select", "sources")
	var opErr error
	defer func() { finish(opErr) }()

	var model sourceModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND id = ?", userID, id).
		First(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.Source{}, opErr
	}
	return sourceModelToDomain(model), nil
}

func (r *SourceRepository) ListDueForFetch(ctx context.Context, options domain.SourceDueFetchOptions) ([]domain.Source, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.source.list_due_for_fetch", "select", "sources")
	var opErr error
	defer func() { finish(opErr) }()

	options = normalizeSourceDueFetchOptions(options)
	var models []sourceModel
	if err := r.db.WithContext(ctx).
		Where("status = ? AND fetch_interval_seconds > 0 AND url NOT LIKE ? AND url NOT LIKE ?", string(domain.SourceStatusActive), "messagefeed://ai/%", "keenable://%").
		Where("next_fetch_at IS NULL OR next_fetch_at <= ?", options.Now).
		Where("EXISTS (SELECT 1 FROM users u WHERE u.id = sources.user_id AND u.status = ?)", string(domain.UserStatusActive)).
		Where("NOT EXISTS (SELECT 1 FROM source_fetch_jobs j WHERE j.user_id = sources.user_id AND j.source_id = sources.id AND j.status IN (?, ?))", string(domain.SourceFetchJobStatusQueued), string(domain.SourceFetchJobStatusRunning)).
		Order("fetch_priority DESC, next_fetch_at ASC NULLS FIRST, id ASC").
		Limit(options.Limit).
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}

	sources := make([]domain.Source, 0, len(models))
	for _, model := range models {
		sources = append(sources, sourceModelToDomain(model))
	}
	return sources, nil
}

func (r *SourceRepository) Update(ctx context.Context, source domain.Source) (domain.Source, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.source.update", "update", "sources")
	var opErr error
	defer func() { finish(opErr) }()

	model := sourceModelFromDomain(source)
	result := r.db.WithContext(ctx).
		Model(&model).
		Select("Name", "Type", "URL", "NormalizedURL", "Status", "FetchIntervalSeconds", "Tags", "Weight", "NextFetchAt", "ETag", "LastModified", "FetchPriority").
		Where("user_id = ? AND id = ?", source.UserID, source.ID).
		Updates(&model)
	if result.Error != nil {
		opErr = mapRepositoryError(result.Error)
		return domain.Source{}, opErr
	}
	if result.RowsAffected == 0 {
		opErr = domain.ErrNotFound
		return domain.Source{}, opErr
	}
	updated, err := r.GetByID(ctx, source.UserID, source.ID)
	if err != nil {
		opErr = err
		return domain.Source{}, opErr
	}
	return updated, nil
}

func (r *SourceRepository) UpdateFetchResult(ctx context.Context, source domain.Source) (domain.Source, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.source.update_fetch_result", "update", "sources")
	var opErr error
	defer func() { finish(opErr) }()

	model := sourceModelFromDomain(source)
	updates := map[string]any{
		"last_fetched_at": model.LastFetchedAt, "last_fetch_status": model.LastFetchStatus,
		"last_fetch_error": model.LastFetchError, "last_fetch_duration_ms": model.LastFetchDurationMS,
		"last_fetch_item_count": model.LastFetchItemCount,
		"etag":                  model.ETag, "last_modified": model.LastModified,
	}
	if model.LastFetchedAt != nil {
		updates["next_fetch_at"] = gorm.Expr(
			"CASE WHEN status = ? AND fetch_interval_seconds > 0 THEN CAST(? AS timestamptz) + fetch_interval_seconds * interval '1 second' ELSE NULL END",
			string(domain.SourceStatusActive),
			model.LastFetchedAt,
		)
	}
	result := r.db.WithContext(ctx).
		Model(&model).
		Where("user_id = ? AND id = ?", source.UserID, source.ID).
		Updates(updates)
	if result.Error != nil {
		opErr = mapRepositoryError(result.Error)
		return domain.Source{}, opErr
	}
	if result.RowsAffected == 0 {
		opErr = domain.ErrNotFound
		return domain.Source{}, opErr
	}
	updated, err := r.GetByID(ctx, source.UserID, source.ID)
	if err != nil {
		opErr = err
		return domain.Source{}, opErr
	}
	return updated, nil
}

// GetSchedulingStats returns aggregate scheduling health counts for active sources.
func (r *SourceRepository) GetSchedulingStats(ctx context.Context, now time.Time, overdueGrace time.Duration) (domain.SourceSchedulingStats, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.source.scheduling_stats", "select", "sources")
	var opErr error
	defer func() { finish(opErr) }()

	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if overdueGrace < 0 {
		overdueGrace = 0
	}
	overdueCutoff := now.Add(-overdueGrace)

	var row struct {
		ActiveSchedulableCount int64
		MissingNextFetchCount  int64
		OverdueCount           int64
		EarliestNextFetchAt    *time.Time
		LatestLastFetchedAt    *time.Time
	}
	err := r.db.WithContext(ctx).
		Model(&sourceModel{}).
		Select(
			"COUNT(*) FILTER (WHERE status = ? AND fetch_interval_seconds > 0) AS active_schedulable_count, "+
				"COUNT(*) FILTER (WHERE status = ? AND fetch_interval_seconds > 0 AND next_fetch_at IS NULL) AS missing_next_fetch_count, "+
				"COUNT(*) FILTER (WHERE status = ? AND fetch_interval_seconds > 0 AND next_fetch_at IS NOT NULL AND next_fetch_at <= ?) AS overdue_count, "+
				"MIN(next_fetch_at) FILTER (WHERE status = ? AND fetch_interval_seconds > 0) AS earliest_next_fetch_at, "+
				"MAX(last_fetched_at) FILTER (WHERE status = ? AND fetch_interval_seconds > 0) AS latest_last_fetched_at",
			string(domain.SourceStatusActive),
			string(domain.SourceStatusActive),
			string(domain.SourceStatusActive),
			overdueCutoff,
			string(domain.SourceStatusActive),
			string(domain.SourceStatusActive),
		).
		Scan(&row).Error
	if err != nil {
		opErr = mapRepositoryError(err)
		return domain.SourceSchedulingStats{}, opErr
	}
	return domain.SourceSchedulingStats{
		ActiveSchedulableCount: row.ActiveSchedulableCount,
		MissingNextFetchCount:  row.MissingNextFetchCount,
		OverdueCount:           row.OverdueCount,
		EarliestNextFetchAt:    row.EarliestNextFetchAt,
		LatestLastFetchedAt:    row.LatestLastFetchedAt,
	}, nil
}

func normalizeSourceDueFetchOptions(options domain.SourceDueFetchOptions) domain.SourceDueFetchOptions {
	if options.Now.IsZero() {
		options.Now = time.Now().UTC()
	} else {
		options.Now = options.Now.UTC()
	}
	if options.Limit <= 0 {
		options.Limit = defaultDueSourceFetchLimit
	}
	if options.Limit > maxDueSourceFetchLimit {
		options.Limit = maxDueSourceFetchLimit
	}
	return options
}

func sourceModelFromDomain(source domain.Source) sourceModel {
	return sourceModel{
		ID:                   source.ID,
		UserID:               source.UserID,
		Name:                 source.Name,
		Type:                 string(source.Type),
		URL:                  source.URL,
		NormalizedURL:        source.NormalizedURL,
		Status:               string(source.Status),
		FetchIntervalSeconds: source.FetchIntervalSeconds,
		Tags:                 append([]string(nil), source.Tags...),
		Weight:               source.Weight,
		LastFetchedAt:        source.LastFetchedAt,
		LastFetchStatus:      source.LastFetchStatus,
		LastFetchError:       source.LastFetchError,
		LastFetchDurationMS:  source.LastFetchDurationMS,
		LastFetchItemCount:   source.LastFetchItemCount,
		NextFetchAt:          source.NextFetchAt,
		ETag:                 source.ETag,
		LastModified:         source.LastModified,
		FetchPriority:        source.FetchPriority,
		CreatedAt:            source.CreatedAt,
		UpdatedAt:            source.UpdatedAt,
	}
}

func sourceModelToDomain(model sourceModel) domain.Source {
	return domain.Source{
		ID:                   model.ID,
		UserID:               model.UserID,
		Name:                 model.Name,
		Type:                 domain.SourceType(model.Type),
		URL:                  model.URL,
		NormalizedURL:        model.NormalizedURL,
		Status:               domain.SourceStatus(model.Status),
		FetchIntervalSeconds: model.FetchIntervalSeconds,
		Tags:                 append([]string(nil), model.Tags...),
		Weight:               model.Weight,
		LastFetchedAt:        model.LastFetchedAt,
		LastFetchStatus:      model.LastFetchStatus,
		LastFetchError:       model.LastFetchError,
		LastFetchDurationMS:  model.LastFetchDurationMS,
		LastFetchItemCount:   model.LastFetchItemCount,
		NextFetchAt:          model.NextFetchAt,
		ETag:                 model.ETag,
		LastModified:         model.LastModified,
		FetchPriority:        model.FetchPriority,
		CreatedAt:            model.CreatedAt,
		UpdatedAt:            model.UpdatedAt,
	}
}

func mapRepositoryError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.ErrNotFound
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return domain.ErrConflict
	}

	return fmt.Errorf("repository: %w", err)
}
