package repository

import (
	"context"
	"strings"
	"time"

	"messagefeed/internal/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type AgentEventWatchRepository struct {
	db *gorm.DB
}

func NewAgentEventWatchRepository(db *gorm.DB) *AgentEventWatchRepository {
	return &AgentEventWatchRepository{db: db}
}

type agentEventWatchSettingsModel struct {
	UserID                   int64     `gorm:"primaryKey"`
	Enabled                  bool      `gorm:"not null"`
	Mode                     string    `gorm:"not null"`
	TriageThreshold          int       `gorm:"not null"`
	CriticalThreshold        int       `gorm:"not null"`
	DebounceSeconds          int       `gorm:"not null"`
	FreshnessHours           int       `gorm:"not null"`
	DailyResearchLimit       int       `gorm:"not null"`
	DailyPushLimit           int       `gorm:"not null"`
	ClusterCooldownMinutes   int       `gorm:"not null"`
	AllowCriticalBreakQuiet  bool      `gorm:"not null"`
	AllowUnverifiedRumorPush bool      `gorm:"not null"`
	SoftToolCalls            int       `gorm:"not null"`
	HardToolCalls            int       `gorm:"not null"`
	SoftDurationSeconds      int       `gorm:"not null"`
	HardDurationSeconds      int       `gorm:"not null"`
	TriageModel              string    `gorm:"not null"`
	ResearchModel            string    `gorm:"not null"`
	VerifierModel            string    `gorm:"not null"`
	TargetChannel            string    `gorm:"column:target_channel;not null"`
	FallbackChannel          string    `gorm:"column:fallback_channel;not null"`
	WatchlistKeywords        []string  `gorm:"column:watchlist_keywords;serializer:json;type:jsonb;not null"`
	WatchlistSourceIDs       []int64   `gorm:"column:watchlist_source_ids;serializer:json;type:jsonb;not null"`
	BlocklistKeywords        []string  `gorm:"column:blocklist_keywords;serializer:json;type:jsonb;not null"`
	BlocklistSourceIDs       []int64   `gorm:"column:blocklist_source_ids;serializer:json;type:jsonb;not null"`
	CreatedAt                time.Time `gorm:"not null"`
	UpdatedAt                time.Time `gorm:"not null"`
}

func (agentEventWatchSettingsModel) TableName() string {
	return "agent_event_watch_settings"
}

type agentEventClusterModel struct {
	ID                 int64      `gorm:"primaryKey"`
	UserID             int64      `gorm:"not null"`
	Fingerprint        string     `gorm:"not null"`
	CanonicalTitle     string     `gorm:"not null"`
	PrimaryItemID      int64      `gorm:"not null"`
	PrimarySourceID    int64      `gorm:"not null"`
	PrimarySourceName  string     `gorm:"not null"`
	PrimaryURL         string     `gorm:"not null"`
	SourceTier         string     `gorm:"not null"`
	ItemIDs            []int64    `gorm:"column:item_ids;serializer:json;type:jsonb;not null"`
	SourceIDs          []int64    `gorm:"column:source_ids;serializer:json;type:jsonb;not null"`
	ItemCount          int        `gorm:"not null"`
	SourceCount        int        `gorm:"not null"`
	HardScore          int        `gorm:"not null"`
	TriageScore        int        `gorm:"not null"`
	TriageReason       string     `gorm:"not null"`
	Status             string     `gorm:"not null"`
	Verdict            string     `gorm:"not null"`
	Urgency            string     `gorm:"not null"`
	VerificationStatus string     `gorm:"not null"`
	Confidence         float64    `gorm:"not null"`
	PushedCount        int        `gorm:"not null"`
	PushTitle          string     `gorm:"not null"`
	PushMarkdown       string     `gorm:"not null"`
	PrimaryBrief       string     `gorm:"not null"`
	EvidenceURLs       []string   `gorm:"column:evidence_urls;serializer:json;type:jsonb;not null"`
	CriticDecision     string     `gorm:"not null"`
	CriticReason       string     `gorm:"not null"`
	DropReason         string     `gorm:"not null"`
	WatchReason        string     `gorm:"not null"`
	RecheckCount       int        `gorm:"not null"`
	MaxRechecks        int        `gorm:"not null"`
	DebounceUntil      time.Time  `gorm:"not null"`
	NextRecheckAt      *time.Time `gorm:""`
	DeferredUntil      *time.Time `gorm:""`
	DeferredSince      *time.Time `gorm:"column:deferred_since"`
	DeliveryChannel    string     `gorm:"column:delivery_channel;not null"`
	LastDeliveryError  string     `gorm:"column:last_delivery_error;not null"`
	LastPushedAt       *time.Time `gorm:""`
	PublishedAt        *time.Time `gorm:""`
	CreatedAt          time.Time  `gorm:"not null"`
	UpdatedAt          time.Time  `gorm:"not null"`
}

func (agentEventClusterModel) TableName() string {
	return "agent_event_clusters"
}

type agentEventResearchRunModel struct {
	ID               int64      `gorm:"primaryKey"`
	ClusterID        int64      `gorm:"not null"`
	UserID           int64      `gorm:"not null"`
	RunKind          string     `gorm:"not null"`
	TriageModel      string     `gorm:"not null"`
	ResearchModel    string     `gorm:"not null"`
	VerifierModel    string     `gorm:"not null"`
	TriageScore      int        `gorm:"not null"`
	ToolCallsCount   int        `gorm:"not null"`
	WrapUpTriggered  bool       `gorm:"not null"`
	DurationMS       int        `gorm:"not null"`
	ResearchVerdict  string     `gorm:"not null"`
	CriticDecision   string     `gorm:"not null"`
	CriticReason     string     `gorm:"not null"`
	FinalAction      string     `gorm:"not null"`
	ReportMarkdown   string     `gorm:"not null"`
	EvidenceSnapshot []string   `gorm:"column:evidence_snapshot;serializer:json;type:jsonb;not null"`
	ErrorMessage     string     `gorm:"not null"`
	CreatedAt        time.Time  `gorm:"not null"`
	CompletedAt      *time.Time `gorm:""`
}

func (agentEventResearchRunModel) TableName() string {
	return "agent_event_research_runs"
}

func (r *AgentEventWatchRepository) GetEventWatchSettings(ctx context.Context, userID int64) (domain.AgentEventWatchSettings, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_watch_settings.get", "select", "agent_event_watch_settings")
	var opErr error
	defer func() { finish(opErr) }()

	var model agentEventWatchSettingsModel
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).First(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentEventWatchSettings{}, opErr
	}
	return eventWatchSettingsToDomain(model), nil
}

func (r *AgentEventWatchRepository) UpsertEventWatchSettings(ctx context.Context, settings domain.AgentEventWatchSettings) (domain.AgentEventWatchSettings, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_watch_settings.upsert", "upsert", "agent_event_watch_settings")
	var opErr error
	defer func() { finish(opErr) }()

	model := eventWatchSettingsFromDomain(settings)
	now := time.Now().UTC()
	if model.CreatedAt.IsZero() {
		model.CreatedAt = now
	}
	model.UpdatedAt = now
	if err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"enabled", "mode", "triage_threshold", "critical_threshold",
			"debounce_seconds", "freshness_hours", "daily_research_limit", "daily_push_limit",
			"cluster_cooldown_minutes", "allow_critical_break_quiet", "allow_unverified_rumor_push",
			"soft_tool_calls", "hard_tool_calls", "soft_duration_seconds", "hard_duration_seconds",
			"triage_model", "research_model", "verifier_model",
			"target_channel", "fallback_channel",
			"watchlist_keywords", "watchlist_source_ids", "blocklist_keywords", "blocklist_source_ids",
			"updated_at",
		}),
	}).Create(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentEventWatchSettings{}, opErr
	}
	return eventWatchSettingsToDomain(model), nil
}

func (r *AgentEventWatchRepository) FindRecentEventClusters(ctx context.Context, userID int64, since time.Time, limit int) ([]domain.AgentEventCluster, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_cluster.find_recent", "select", "agent_event_clusters")
	var opErr error
	defer func() { finish(opErr) }()

	if limit <= 0 || limit > 300 {
		limit = 150
	}
	var models []agentEventClusterModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND created_at >= ?", userID, since.UTC()).
		Order("updated_at DESC, id DESC").
		Limit(limit).
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	out := make([]domain.AgentEventCluster, 0, len(models))
	for _, m := range models {
		out = append(out, eventClusterToDomain(m))
	}
	return out, nil
}

func (r *AgentEventWatchRepository) CreateEventCluster(ctx context.Context, cluster domain.AgentEventCluster) (domain.AgentEventCluster, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_cluster.create", "insert", "agent_event_clusters")
	var opErr error
	defer func() { finish(opErr) }()

	model := eventClusterFromDomain(cluster)
	now := time.Now().UTC()
	if model.CreatedAt.IsZero() {
		model.CreatedAt = now
	}
	if model.UpdatedAt.IsZero() {
		model.UpdatedAt = now
	}
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentEventCluster{}, opErr
	}
	return eventClusterToDomain(model), nil
}

func (r *AgentEventWatchRepository) UpdateEventCluster(ctx context.Context, cluster domain.AgentEventCluster) (domain.AgentEventCluster, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_cluster.update", "update", "agent_event_clusters")
	var opErr error
	defer func() { finish(opErr) }()

	model := eventClusterFromDomain(cluster)
	model.UpdatedAt = time.Now().UTC()
	if err := r.db.WithContext(ctx).Save(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentEventCluster{}, opErr
	}
	return eventClusterToDomain(model), nil
}

func (r *AgentEventWatchRepository) GetEventCluster(ctx context.Context, userID int64, clusterID int64) (domain.AgentEventCluster, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_cluster.get", "select", "agent_event_clusters")
	var opErr error
	defer func() { finish(opErr) }()

	var model agentEventClusterModel
	if err := r.db.WithContext(ctx).Where("user_id = ? AND id = ?", userID, clusterID).First(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentEventCluster{}, opErr
	}
	return eventClusterToDomain(model), nil
}

func (r *AgentEventWatchRepository) ListEventClusters(ctx context.Context, userID int64, status string, limit int) ([]domain.AgentEventCluster, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_cluster.list", "select", "agent_event_clusters")
	var opErr error
	defer func() { finish(opErr) }()

	if limit <= 0 || limit > 100 {
		limit = 30
	}
	query := r.db.WithContext(ctx).Where("user_id = ?", userID)
	if trimmed := strings.TrimSpace(status); trimmed != "" && trimmed != "all" {
		query = query.Where("status = ?", trimmed)
	}
	var models []agentEventClusterModel
	if err := query.Order("updated_at DESC, id DESC").Limit(limit).Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	out := make([]domain.AgentEventCluster, 0, len(models))
	for _, m := range models {
		out = append(out, eventClusterToDomain(m))
	}
	return out, nil
}

func (r *AgentEventWatchRepository) ReclaimStuckResearchClusters(ctx context.Context, staleBefore time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Model(&agentEventClusterModel{}).
		Where("status = ? AND updated_at < ?", domain.AgentEventClusterStatusResearching, staleBefore.UTC()).
		Updates(map[string]any{
			"status":     gorm.Expr("CASE WHEN pushed_count > 0 THEN ? ELSE ? END", domain.AgentEventClusterStatusWatch, domain.AgentEventClusterStatusCollecting),
			"updated_at": time.Now().UTC(),
		})
	return res.RowsAffected, mapRepositoryError(res.Error)
}

func (r *AgentEventWatchRepository) ClaimNextPendingEventCluster(ctx context.Context, now time.Time) (domain.AgentEventCluster, bool, string, bool, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_cluster.claim_next", "update", "agent_event_clusters")
	var opErr error
	defer func() { finish(opErr) }()

	var (
		claimed    agentEventClusterModel
		found      bool
		isRecheck  bool
		prevStatus string
	)
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var model agentEventClusterModel
		qErr := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where(
				"(status IN (?, ?, ?) AND debounce_until <= ?) OR (status IN (?, ?)) OR (next_recheck_at IS NOT NULL AND next_recheck_at <= ? AND status IN (?, ?) AND recheck_count < max_rechecks)",
				domain.AgentEventClusterStatusCollecting,
				domain.AgentEventClusterStatusTriaged,
				domain.AgentEventClusterStatusReady,
				now.UTC(),
				domain.AgentEventClusterStatusTriaged,
				domain.AgentEventClusterStatusReady,
				now.UTC(),
				domain.AgentEventClusterStatusWatch,
				domain.AgentEventClusterStatusPushed,
			).
			Where("EXISTS (SELECT 1 FROM users u WHERE u.id = agent_event_clusters.user_id AND u.status = ?)", string(domain.UserStatusActive)).
			Order("CASE WHEN status = 'ready' THEN 0 WHEN next_recheck_at IS NOT NULL AND status IN ('watch', 'pushed') THEN 1 ELSE 2 END ASC, hard_score DESC, debounce_until ASC, id ASC").
			First(&model).Error
		if qErr != nil {
			if qErr == gorm.ErrRecordNotFound {
				return nil
			}
			return qErr
		}
		found = true
		prevStatus = model.Status
		isRecheck = (model.Status == domain.AgentEventClusterStatusWatch || model.Status == domain.AgentEventClusterStatusPushed) && model.NextRecheckAt != nil
		model.Status = domain.AgentEventClusterStatusResearching
		model.UpdatedAt = now.UTC()
		if err := tx.Save(&model).Error; err != nil {
			return err
		}
		claimed = model
		return nil
	})
	if err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentEventCluster{}, false, "", false, opErr
	}
	if !found {
		return domain.AgentEventCluster{}, false, "", false, nil
	}
	return eventClusterToDomain(claimed), true, prevStatus, isRecheck, nil
}

func (r *AgentEventWatchRepository) ListDueDeferredQuietClusters(ctx context.Context, now time.Time, limit int) ([]domain.AgentEventCluster, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var models []agentEventClusterModel
	if err := r.db.WithContext(ctx).
		Where("status = ? AND deferred_until IS NOT NULL AND deferred_until <= ?", domain.AgentEventClusterStatusDeferredQuiet, now.UTC()).
		Where("EXISTS (SELECT 1 FROM users u WHERE u.id = agent_event_clusters.user_id AND u.status = ?)", string(domain.UserStatusActive)).
		Order("user_id ASC, created_at ASC").
		Limit(limit).
		Find(&models).Error; err != nil {
		return nil, mapRepositoryError(err)
	}
	out := make([]domain.AgentEventCluster, 0, len(models))
	for _, m := range models {
		out = append(out, eventClusterToDomain(m))
	}
	return out, nil
}

func (r *AgentEventWatchRepository) ExpireStaleDeferredChannelClusters(ctx context.Context, cutoff time.Time, now time.Time) (int64, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_cluster.expire_deferred", "update", "agent_event_clusters")
	var opErr error
	defer func() { finish(opErr) }()

	res := r.db.WithContext(ctx).Model(&agentEventClusterModel{}).
		Where("status = ? AND COALESCE(deferred_since, created_at) < ?", domain.AgentEventClusterStatusDeferredChannel, cutoff.UTC()).
		Updates(map[string]any{
			"status":              domain.AgentEventClusterStatusExpired,
			"deferred_until":      nil,
			"watch_reason":        "",
			"drop_reason":         "",
			"last_delivery_error": gorm.Expr("CASE WHEN COALESCE(last_delivery_error, '') = '' THEN ? ELSE last_delivery_error END", "推送等待超时已自动归档"),
			"updated_at":          now.UTC(),
		})
	if res.Error != nil {
		opErr = mapRepositoryError(res.Error)
		return 0, opErr
	}
	return res.RowsAffected, nil
}

func (r *AgentEventWatchRepository) ListDueCollectingEventClusters(ctx context.Context, now time.Time, limit int) ([]domain.AgentEventCluster, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_cluster.list_due_collecting", "select", "agent_event_clusters")
	var opErr error
	defer func() { finish(opErr) }()

	if limit <= 0 || limit > 32 {
		limit = 8
	}
	var models []agentEventClusterModel
	if err := r.db.WithContext(ctx).
		Where("status = ? AND debounce_until <= ?", domain.AgentEventClusterStatusCollecting, now.UTC()).
		Where("EXISTS (SELECT 1 FROM users u WHERE u.id = agent_event_clusters.user_id AND u.status = ?)", string(domain.UserStatusActive)).
		Order("hard_score DESC, debounce_until ASC, id ASC").
		Limit(limit).
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	out := make([]domain.AgentEventCluster, 0, len(models))
	for _, m := range models {
		out = append(out, eventClusterToDomain(m))
	}
	return out, nil
}

func (r *AgentEventWatchRepository) UpdateEventClusterTriageOutcome(ctx context.Context, userID int64, clusterID int64, status string, triageScore int, triageReason string, urgency string, dropReason string, watchReason string, now time.Time) (bool, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_cluster.update_triage", "update", "agent_event_clusters")
	var opErr error
	defer func() { finish(opErr) }()

	if strings.TrimSpace(urgency) == "" {
		urgency = domain.AgentEventUrgencyNormal
	}
	res := r.db.WithContext(ctx).Model(&agentEventClusterModel{}).
		Where("user_id = ? AND id = ? AND status = ?", userID, clusterID, domain.AgentEventClusterStatusCollecting).
		Updates(map[string]any{
			"status":        status,
			"triage_score":  triageScore,
			"triage_reason": triageReason,
			"urgency":       urgency,
			"drop_reason":   dropReason,
			"watch_reason":  watchReason,
			"updated_at":    now.UTC(),
		})
	if res.Error != nil {
		opErr = mapRepositoryError(res.Error)
		return false, opErr
	}
	return res.RowsAffected > 0, nil
}

func (r *AgentEventWatchRepository) ClaimNextResearchEventCluster(ctx context.Context, now time.Time) (domain.AgentEventCluster, bool, string, bool, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_cluster.claim_next_research", "update", "agent_event_clusters")
	var opErr error
	defer func() { finish(opErr) }()

	var (
		claimed    agentEventClusterModel
		found      bool
		isRecheck  bool
		prevStatus string
	)
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var model agentEventClusterModel
		qErr := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where(
				"(status IN (?, ?)) OR (next_recheck_at IS NOT NULL AND next_recheck_at <= ? AND status IN (?, ?) AND recheck_count < max_rechecks)",
				domain.AgentEventClusterStatusTriaged,
				domain.AgentEventClusterStatusReady,
				now.UTC(),
				domain.AgentEventClusterStatusWatch,
				domain.AgentEventClusterStatusPushed,
			).
			Where("EXISTS (SELECT 1 FROM users u WHERE u.id = agent_event_clusters.user_id AND u.status = ?)", string(domain.UserStatusActive)).
			Order("CASE WHEN status = 'ready' THEN 0 WHEN status = 'triaged' AND urgency = 'critical' THEN 1 WHEN status = 'triaged' THEN 2 ELSE 3 END ASC, triage_score DESC, hard_score DESC, debounce_until ASC, id ASC").
			First(&model).Error
		if qErr != nil {
			if qErr == gorm.ErrRecordNotFound {
				return nil
			}
			return qErr
		}
		found = true
		prevStatus = model.Status
		isRecheck = (model.Status == domain.AgentEventClusterStatusWatch || model.Status == domain.AgentEventClusterStatusPushed) && model.NextRecheckAt != nil
		model.Status = domain.AgentEventClusterStatusResearching
		model.UpdatedAt = now.UTC()
		if err := tx.Save(&model).Error; err != nil {
			return err
		}
		claimed = model
		return nil
	})
	if err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentEventCluster{}, false, "", false, opErr
	}
	if !found {
		return domain.AgentEventCluster{}, false, "", false, nil
	}
	return eventClusterToDomain(claimed), true, prevStatus, isRecheck, nil
}

func (r *AgentEventWatchRepository) ListDueDeferredChannelClusters(ctx context.Context, now time.Time, oldest time.Time, limit int) ([]domain.AgentEventCluster, error) {
	if limit <= 0 || limit > 20 {
		limit = 10
	}
	var models []agentEventClusterModel
	if err := r.db.WithContext(ctx).
		Where("status = ? AND (deferred_until IS NULL OR deferred_until <= ?) AND COALESCE(deferred_since, created_at) >= ?", domain.AgentEventClusterStatusDeferredChannel, now.UTC(), oldest.UTC()).
		Where("EXISTS (SELECT 1 FROM users u WHERE u.id = agent_event_clusters.user_id AND u.status = ?)", string(domain.UserStatusActive)).
		Order("created_at ASC").
		Limit(limit).
		Find(&models).Error; err != nil {
		return nil, mapRepositoryError(err)
	}
	out := make([]domain.AgentEventCluster, 0, len(models))
	for _, m := range models {
		out = append(out, eventClusterToDomain(m))
	}
	return out, nil
}

func (r *AgentEventWatchRepository) CreateEventResearchRun(ctx context.Context, run domain.AgentEventResearchRun) (domain.AgentEventResearchRun, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_research_run.create", "insert", "agent_event_research_runs")
	var opErr error
	defer func() { finish(opErr) }()

	model := eventResearchRunFromDomain(run)
	if model.CreatedAt.IsZero() {
		model.CreatedAt = time.Now().UTC()
	}
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentEventResearchRun{}, opErr
	}
	return eventResearchRunToDomain(model), nil
}

func (r *AgentEventWatchRepository) UpdateEventResearchRun(ctx context.Context, run domain.AgentEventResearchRun) (domain.AgentEventResearchRun, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.event_research_run.update", "update", "agent_event_research_runs")
	var opErr error
	defer func() { finish(opErr) }()

	model := eventResearchRunFromDomain(run)
	if err := r.db.WithContext(ctx).Save(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentEventResearchRun{}, opErr
	}
	return eventResearchRunToDomain(model), nil
}

func (r *AgentEventWatchRepository) ListEventResearchRunsByCluster(ctx context.Context, userID int64, clusterID int64, limit int) ([]domain.AgentEventResearchRun, error) {
	if limit <= 0 || limit > 30 {
		limit = 10
	}
	var models []agentEventResearchRunModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND cluster_id = ?", userID, clusterID).
		Order("created_at DESC, id DESC").
		Limit(limit).
		Find(&models).Error; err != nil {
		return nil, mapRepositoryError(err)
	}
	out := make([]domain.AgentEventResearchRun, 0, len(models))
	for _, m := range models {
		out = append(out, eventResearchRunToDomain(m))
	}
	return out, nil
}

func (r *AgentEventWatchRepository) CountEventWatchDailyUsage(ctx context.Context, userID int64, sinceUTC time.Time) (int, int, error) {
	var researchCount int64
	if err := r.db.WithContext(ctx).Model(&agentEventResearchRunModel{}).
		Where("user_id = ? AND created_at >= ? AND run_kind <> ? AND tool_calls_count >= 0 AND research_verdict <> ''", userID, sinceUTC.UTC(), domain.AgentEventRunKindManual).
		Count(&researchCount).Error; err != nil {
		return 0, 0, mapRepositoryError(err)
	}
	var pushCount int64
	if err := r.db.WithContext(ctx).Model(&agentEventClusterModel{}).
		Where("user_id = ? AND last_pushed_at IS NOT NULL AND last_pushed_at >= ?", userID, sinceUTC.UTC()).
		Count(&pushCount).Error; err != nil {
		return 0, 0, mapRepositoryError(err)
	}
	return int(researchCount), int(pushCount), nil
}

func (r *AgentEventWatchRepository) ListRecentPushedEventClusters(ctx context.Context, userID int64, sinceUTC time.Time, limit int) ([]domain.AgentEventCluster, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var models []agentEventClusterModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND last_pushed_at IS NOT NULL AND last_pushed_at >= ?", userID, sinceUTC.UTC()).
		Order("last_pushed_at DESC, id DESC").
		Limit(limit).
		Find(&models).Error; err != nil {
		return nil, mapRepositoryError(err)
	}
	out := make([]domain.AgentEventCluster, 0, len(models))
	for _, m := range models {
		out = append(out, eventClusterToDomain(m))
	}
	return out, nil
}

func eventWatchSettingsToDomain(m agentEventWatchSettingsModel) domain.AgentEventWatchSettings {
	return domain.AgentEventWatchSettings{
		UserID:                   m.UserID,
		Enabled:                  m.Enabled,
		Mode:                     m.Mode,
		TriageThreshold:          m.TriageThreshold,
		CriticalThreshold:        m.CriticalThreshold,
		DebounceSeconds:          m.DebounceSeconds,
		FreshnessHours:           m.FreshnessHours,
		DailyResearchLimit:       m.DailyResearchLimit,
		DailyPushLimit:           m.DailyPushLimit,
		ClusterCooldownMinutes:   m.ClusterCooldownMinutes,
		AllowCriticalBreakQuiet:  m.AllowCriticalBreakQuiet,
		AllowUnverifiedRumorPush: m.AllowUnverifiedRumorPush,
		SoftToolCalls:            m.SoftToolCalls,
		HardToolCalls:            m.HardToolCalls,
		SoftDurationSeconds:      m.SoftDurationSeconds,
		HardDurationSeconds:      m.HardDurationSeconds,
		TriageModel:              m.TriageModel,
		ResearchModel:            m.ResearchModel,
		VerifierModel:            m.VerifierModel,
		TargetChannel:            m.TargetChannel,
		FallbackChannel:          m.FallbackChannel,
		WatchlistKeywords:        nonNilStrings(m.WatchlistKeywords),
		WatchlistSourceIDs:       nonNilInt64s(m.WatchlistSourceIDs),
		BlocklistKeywords:        nonNilStrings(m.BlocklistKeywords),
		BlocklistSourceIDs:       nonNilInt64s(m.BlocklistSourceIDs),
		CreatedAt:                m.CreatedAt,
		UpdatedAt:                m.UpdatedAt,
	}
}

func eventWatchSettingsFromDomain(s domain.AgentEventWatchSettings) agentEventWatchSettingsModel {
	return agentEventWatchSettingsModel{
		UserID:                   s.UserID,
		Enabled:                  s.Enabled,
		Mode:                     s.Mode,
		TriageThreshold:          s.TriageThreshold,
		CriticalThreshold:        s.CriticalThreshold,
		DebounceSeconds:          s.DebounceSeconds,
		FreshnessHours:           s.FreshnessHours,
		DailyResearchLimit:       s.DailyResearchLimit,
		DailyPushLimit:           s.DailyPushLimit,
		ClusterCooldownMinutes:   s.ClusterCooldownMinutes,
		AllowCriticalBreakQuiet:  s.AllowCriticalBreakQuiet,
		AllowUnverifiedRumorPush: s.AllowUnverifiedRumorPush,
		SoftToolCalls:            s.SoftToolCalls,
		HardToolCalls:            s.HardToolCalls,
		SoftDurationSeconds:      s.SoftDurationSeconds,
		HardDurationSeconds:      s.HardDurationSeconds,
		TriageModel:              strings.TrimSpace(s.TriageModel),
		ResearchModel:            strings.TrimSpace(s.ResearchModel),
		VerifierModel:            strings.TrimSpace(s.VerifierModel),
		TargetChannel:            strings.TrimSpace(s.TargetChannel),
		FallbackChannel:          strings.TrimSpace(s.FallbackChannel),
		WatchlistKeywords:        nonNilStrings(s.WatchlistKeywords),
		WatchlistSourceIDs:       nonNilInt64s(s.WatchlistSourceIDs),
		BlocklistKeywords:        nonNilStrings(s.BlocklistKeywords),
		BlocklistSourceIDs:       nonNilInt64s(s.BlocklistSourceIDs),
		CreatedAt:                s.CreatedAt,
		UpdatedAt:                s.UpdatedAt,
	}
}

func eventClusterToDomain(m agentEventClusterModel) domain.AgentEventCluster {
	return domain.AgentEventCluster{
		ID:                 m.ID,
		UserID:             m.UserID,
		Fingerprint:        m.Fingerprint,
		CanonicalTitle:     m.CanonicalTitle,
		PrimaryItemID:      m.PrimaryItemID,
		PrimarySourceID:    m.PrimarySourceID,
		PrimarySourceName:  m.PrimarySourceName,
		PrimaryURL:         m.PrimaryURL,
		SourceTier:         m.SourceTier,
		ItemIDs:            nonNilInt64s(m.ItemIDs),
		SourceIDs:          nonNilInt64s(m.SourceIDs),
		ItemCount:          m.ItemCount,
		SourceCount:        m.SourceCount,
		HardScore:          m.HardScore,
		TriageScore:        m.TriageScore,
		TriageReason:       m.TriageReason,
		Status:             m.Status,
		Verdict:            m.Verdict,
		Urgency:            m.Urgency,
		VerificationStatus: m.VerificationStatus,
		Confidence:         m.Confidence,
		PushedCount:        m.PushedCount,
		PushTitle:          m.PushTitle,
		PushMarkdown:       m.PushMarkdown,
		PrimaryBrief:       m.PrimaryBrief,
		EvidenceURLs:       nonNilStrings(m.EvidenceURLs),
		CriticDecision:     m.CriticDecision,
		CriticReason:       m.CriticReason,
		DropReason:         m.DropReason,
		WatchReason:        m.WatchReason,
		RecheckCount:       m.RecheckCount,
		MaxRechecks:        m.MaxRechecks,
		DebounceUntil:      m.DebounceUntil,
		NextRecheckAt:      m.NextRecheckAt,
		DeferredUntil:      m.DeferredUntil,
		DeferredSince:      m.DeferredSince,
		DeliveryChannel:    m.DeliveryChannel,
		LastDeliveryError:  m.LastDeliveryError,
		LastPushedAt:       m.LastPushedAt,
		PublishedAt:        m.PublishedAt,
		CreatedAt:          m.CreatedAt,
		UpdatedAt:          m.UpdatedAt,
	}
}

func eventClusterFromDomain(c domain.AgentEventCluster) agentEventClusterModel {
	urgency := strings.TrimSpace(c.Urgency)
	if urgency == "" {
		urgency = domain.AgentEventUrgencyNormal
	}
	tier := strings.TrimSpace(c.SourceTier)
	if tier == "" {
		tier = domain.AgentEventSourceTierUnknown
	}
	verification := strings.TrimSpace(c.VerificationStatus)
	if verification == "" {
		verification = domain.AgentEventVerificationUnverified
	}
	return agentEventClusterModel{
		ID:                 c.ID,
		UserID:             c.UserID,
		Fingerprint:        c.Fingerprint,
		CanonicalTitle:     c.CanonicalTitle,
		PrimaryItemID:      c.PrimaryItemID,
		PrimarySourceID:    c.PrimarySourceID,
		PrimarySourceName:  c.PrimarySourceName,
		PrimaryURL:         c.PrimaryURL,
		SourceTier:         tier,
		ItemIDs:            nonNilInt64s(c.ItemIDs),
		SourceIDs:          nonNilInt64s(c.SourceIDs),
		ItemCount:          c.ItemCount,
		SourceCount:        c.SourceCount,
		HardScore:          c.HardScore,
		TriageScore:        c.TriageScore,
		TriageReason:       c.TriageReason,
		Status:             c.Status,
		Verdict:            c.Verdict,
		Urgency:            urgency,
		VerificationStatus: verification,
		Confidence:         c.Confidence,
		PushedCount:        c.PushedCount,
		PushTitle:          c.PushTitle,
		PushMarkdown:       c.PushMarkdown,
		PrimaryBrief:       c.PrimaryBrief,
		EvidenceURLs:       nonNilStrings(c.EvidenceURLs),
		CriticDecision:     c.CriticDecision,
		CriticReason:       c.CriticReason,
		DropReason:         c.DropReason,
		WatchReason:        c.WatchReason,
		RecheckCount:       c.RecheckCount,
		MaxRechecks:        c.MaxRechecks,
		DebounceUntil:      c.DebounceUntil,
		NextRecheckAt:      c.NextRecheckAt,
		DeferredUntil:      c.DeferredUntil,
		DeferredSince:      c.DeferredSince,
		DeliveryChannel:    strings.TrimSpace(c.DeliveryChannel),
		LastDeliveryError:  strings.TrimSpace(c.LastDeliveryError),
		LastPushedAt:       c.LastPushedAt,
		PublishedAt:        c.PublishedAt,
		CreatedAt:          c.CreatedAt,
		UpdatedAt:          c.UpdatedAt,
	}
}

func eventResearchRunToDomain(m agentEventResearchRunModel) domain.AgentEventResearchRun {
	return domain.AgentEventResearchRun{
		ID:               m.ID,
		ClusterID:        m.ClusterID,
		UserID:           m.UserID,
		RunKind:          m.RunKind,
		TriageModel:      m.TriageModel,
		ResearchModel:    m.ResearchModel,
		VerifierModel:    m.VerifierModel,
		TriageScore:      m.TriageScore,
		ToolCallsCount:   m.ToolCallsCount,
		WrapUpTriggered:  m.WrapUpTriggered,
		DurationMS:       m.DurationMS,
		ResearchVerdict:  m.ResearchVerdict,
		CriticDecision:   m.CriticDecision,
		CriticReason:     m.CriticReason,
		FinalAction:      m.FinalAction,
		ReportMarkdown:   m.ReportMarkdown,
		EvidenceSnapshot: nonNilStrings(m.EvidenceSnapshot),
		ErrorMessage:     m.ErrorMessage,
		CreatedAt:        m.CreatedAt,
		CompletedAt:      m.CompletedAt,
	}
}

func eventResearchRunFromDomain(r domain.AgentEventResearchRun) agentEventResearchRunModel {
	return agentEventResearchRunModel{
		ID:               r.ID,
		ClusterID:        r.ClusterID,
		UserID:           r.UserID,
		RunKind:          r.RunKind,
		TriageModel:      r.TriageModel,
		ResearchModel:    r.ResearchModel,
		VerifierModel:    r.VerifierModel,
		TriageScore:      r.TriageScore,
		ToolCallsCount:   r.ToolCallsCount,
		WrapUpTriggered:  r.WrapUpTriggered,
		DurationMS:       r.DurationMS,
		ResearchVerdict:  r.ResearchVerdict,
		CriticDecision:   r.CriticDecision,
		CriticReason:     r.CriticReason,
		FinalAction:      r.FinalAction,
		ReportMarkdown:   r.ReportMarkdown,
		EvidenceSnapshot: nonNilStrings(r.EvidenceSnapshot),
		ErrorMessage:     r.ErrorMessage,
		CreatedAt:        r.CreatedAt,
		CompletedAt:      r.CompletedAt,
	}
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func nonNilInt64s(in []int64) []int64 {
	if in == nil {
		return []int64{}
	}
	return in
}
