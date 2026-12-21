package repository

import (
	"context"
	"encoding/json"
	"time"

	"messagefeed/internal/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type MarketAlertRepository struct {
	db *gorm.DB
}

func NewMarketAlertRepository(db *gorm.DB) *MarketAlertRepository {
	return &MarketAlertRepository{db: db}
}

type marketAlertRuleModel struct {
	ID              int64                       `gorm:"primaryKey"`
	UserID          int64                       `gorm:"not null"`
	Name            string                      `gorm:"not null"`
	Symbol          string                      `gorm:"not null"`
	ConditionType   string                      `gorm:"not null"`
	Threshold       float64                     `gorm:"not null"`
	StepPct         float64                     `gorm:"not null"`
	Hysteresis      float64                     `gorm:"not null"`
	CooldownMinutes int                         `gorm:"not null"`
	ActionMode      string                      `gorm:"not null"`
	PromptTemplate  string                      `gorm:"not null"`
	Enabled         bool                        `gorm:"not null"`
	LastState       domain.MarketAlertRuleState `gorm:"column:last_state_json;serializer:json;type:jsonb;not null"`
	LastTriggeredAt *time.Time
	TriggerCount    int `gorm:"not null"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (marketAlertRuleModel) TableName() string {
	return "market_alert_rules"
}

type inboundWebhookTriggerModel struct {
	ID              int64  `gorm:"primaryKey"`
	UserID          int64  `gorm:"not null"`
	Name            string `gorm:"not null"`
	TokenHash       string `gorm:"not null"`
	SourceKind      string `gorm:"not null"`
	ActionMode      string `gorm:"not null"`
	PromptTemplate  string `gorm:"not null"`
	CooldownSeconds int    `gorm:"not null"`
	Enabled         bool   `gorm:"not null"`
	LastTriggeredAt *time.Time
	TriggerCount    int `gorm:"not null"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (inboundWebhookTriggerModel) TableName() string {
	return "inbound_webhook_triggers"
}

func (r *MarketAlertRepository) CreateMarketAlertRule(ctx context.Context, rule domain.MarketAlertRule) (domain.MarketAlertRule, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.market_alert_rule.create", "insert", "market_alert_rules")
	var opErr error
	defer func() { finish(opErr) }()

	model := marketAlertRuleModelFromDomain(rule)
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.MarketAlertRule{}, opErr
	}
	return marketAlertRuleModelToDomain(model), nil
}

func (r *MarketAlertRepository) GetMarketAlertRule(ctx context.Context, userID int64, ruleID int64) (domain.MarketAlertRule, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.market_alert_rule.get", "select", "market_alert_rules")
	var opErr error
	defer func() { finish(opErr) }()

	var model marketAlertRuleModel
	if err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", ruleID, userID).First(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.MarketAlertRule{}, opErr
	}
	return marketAlertRuleModelToDomain(model), nil
}

func (r *MarketAlertRepository) ListMarketAlertRulesByUser(ctx context.Context, userID int64, limit int) ([]domain.MarketAlertRule, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.market_alert_rule.list_by_user", "select", "market_alert_rules")
	var opErr error
	defer func() { finish(opErr) }()

	if limit < 1 || limit > 200 {
		limit = 100
	}
	var models []marketAlertRuleModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("id DESC").
		Limit(limit).
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	rules := make([]domain.MarketAlertRule, 0, len(models))
	for _, model := range models {
		rules = append(rules, marketAlertRuleModelToDomain(model))
	}
	return rules, nil
}

func (r *MarketAlertRepository) ListEnabledMarketAlertRules(ctx context.Context, limit int) ([]domain.MarketAlertRule, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.market_alert_rule.list_enabled", "select", "market_alert_rules")
	var opErr error
	defer func() { finish(opErr) }()

	if limit < 1 || limit > 1000 {
		limit = 500
	}
	var models []marketAlertRuleModel
	if err := r.db.WithContext(ctx).
		Where("enabled = ?", true).
		Where("EXISTS (SELECT 1 FROM users u WHERE u.id = market_alert_rules.user_id AND u.status = ?)", string(domain.UserStatusActive)).
		Order("id ASC").
		Limit(limit).
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	rules := make([]domain.MarketAlertRule, 0, len(models))
	for _, model := range models {
		rules = append(rules, marketAlertRuleModelToDomain(model))
	}
	return rules, nil
}

func (r *MarketAlertRepository) CountEnabledMarketAlertRulesByUser(ctx context.Context, userID int64) (int64, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.market_alert_rule.count_enabled", "select", "market_alert_rules")
	var opErr error
	defer func() { finish(opErr) }()

	var count int64
	if err := r.db.WithContext(ctx).
		Model(&marketAlertRuleModel{}).
		Where("user_id = ? AND enabled = ?", userID, true).
		Count(&count).Error; err != nil {
		opErr = mapRepositoryError(err)
		return 0, opErr
	}
	return count, nil
}

func (r *MarketAlertRepository) UpdateMarketAlertRule(ctx context.Context, rule domain.MarketAlertRule) (domain.MarketAlertRule, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.market_alert_rule.update", "update", "market_alert_rules")
	var opErr error
	defer func() { finish(opErr) }()

	model := marketAlertRuleModelFromDomain(rule)
	stateJSON, marshalErr := json.Marshal(model.LastState)
	if marshalErr != nil {
		return domain.MarketAlertRule{}, marshalErr
	}
	result := r.db.WithContext(ctx).
		Model(&marketAlertRuleModel{}).
		Where("id = ? AND user_id = ?", rule.ID, rule.UserID).
		Updates(map[string]any{
			"name":              model.Name,
			"symbol":            model.Symbol,
			"condition_type":    model.ConditionType,
			"threshold":         model.Threshold,
			"step_pct":          model.StepPct,
			"hysteresis":        model.Hysteresis,
			"cooldown_minutes":  model.CooldownMinutes,
			"action_mode":       model.ActionMode,
			"prompt_template":   model.PromptTemplate,
			"enabled":           model.Enabled,
			"last_state_json":   clause.Expr{SQL: "?::jsonb", Vars: []any{string(stateJSON)}},
			"last_triggered_at": model.LastTriggeredAt,
			"trigger_count":     model.TriggerCount,
			"updated_at":        model.UpdatedAt,
		})
	if result.Error != nil {
		opErr = mapRepositoryError(result.Error)
		return domain.MarketAlertRule{}, opErr
	}
	if result.RowsAffected == 0 {
		opErr = domain.ErrNotFound
		return domain.MarketAlertRule{}, opErr
	}
	return rule, nil
}

func (r *MarketAlertRepository) DeleteMarketAlertRule(ctx context.Context, userID int64, ruleID int64) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.market_alert_rule.delete", "delete", "market_alert_rules")
	var opErr error
	defer func() { finish(opErr) }()

	result := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", ruleID, userID).
		Delete(&marketAlertRuleModel{})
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

func (r *MarketAlertRepository) CreateInboundWebhookTrigger(ctx context.Context, trigger domain.InboundWebhookTrigger) (domain.InboundWebhookTrigger, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.inbound_webhook_trigger.create", "insert", "inbound_webhook_triggers")
	var opErr error
	defer func() { finish(opErr) }()

	model := inboundWebhookTriggerModelFromDomain(trigger)
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.InboundWebhookTrigger{}, opErr
	}
	return inboundWebhookTriggerModelToDomain(model), nil
}

func (r *MarketAlertRepository) GetInboundWebhookTrigger(ctx context.Context, userID int64, triggerID int64) (domain.InboundWebhookTrigger, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.inbound_webhook_trigger.get", "select", "inbound_webhook_triggers")
	var opErr error
	defer func() { finish(opErr) }()

	var model inboundWebhookTriggerModel
	if err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", triggerID, userID).First(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.InboundWebhookTrigger{}, opErr
	}
	return inboundWebhookTriggerModelToDomain(model), nil
}

func (r *MarketAlertRepository) FindInboundWebhookTriggerByTokenHash(ctx context.Context, tokenHash string) (domain.InboundWebhookTrigger, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.inbound_webhook_trigger.find_by_token_hash", "select", "inbound_webhook_triggers")
	var opErr error
	defer func() { finish(opErr) }()

	var model inboundWebhookTriggerModel
	if err := r.db.WithContext(ctx).
		Where("token_hash = ?", tokenHash).
		Where("EXISTS (SELECT 1 FROM users u WHERE u.id = inbound_webhook_triggers.user_id AND u.status = ?)", string(domain.UserStatusActive)).
		First(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.InboundWebhookTrigger{}, opErr
	}
	return inboundWebhookTriggerModelToDomain(model), nil
}

func (r *MarketAlertRepository) ClaimInboundWebhookTrigger(ctx context.Context, triggerID int64, now time.Time, cooldownSeconds int) (domain.InboundWebhookTrigger, bool, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.inbound_webhook_trigger.claim", "update", "inbound_webhook_triggers")
	var opErr error
	defer func() { finish(opErr) }()

	now = now.UTC()
	if cooldownSeconds < 0 {
		cooldownSeconds = 0
	}
	cutoff := now.Add(-time.Duration(cooldownSeconds) * time.Second)
	var model inboundWebhookTriggerModel
	result := r.db.WithContext(ctx).
		Model(&model).
		Clauses(clause.Returning{}).
		Where("id = ? AND enabled = ?", triggerID, true).
		Where("(last_triggered_at IS NULL OR last_triggered_at <= ?)", cutoff).
		Where("EXISTS (SELECT 1 FROM users u WHERE u.id = inbound_webhook_triggers.user_id AND u.status = ?)", string(domain.UserStatusActive)).
		Updates(map[string]any{
			"last_triggered_at": now,
			"trigger_count":     gorm.Expr("trigger_count + 1"),
			"updated_at":        now,
		})
	if result.Error != nil {
		opErr = mapRepositoryError(result.Error)
		return domain.InboundWebhookTrigger{}, false, opErr
	}
	if result.RowsAffected == 0 {
		return domain.InboundWebhookTrigger{}, false, nil
	}
	return inboundWebhookTriggerModelToDomain(model), true, nil
}

func (r *MarketAlertRepository) ListInboundWebhookTriggersByUser(ctx context.Context, userID int64, limit int) ([]domain.InboundWebhookTrigger, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.inbound_webhook_trigger.list_by_user", "select", "inbound_webhook_triggers")
	var opErr error
	defer func() { finish(opErr) }()

	if limit < 1 || limit > 200 {
		limit = 100
	}
	var models []inboundWebhookTriggerModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("id DESC").
		Limit(limit).
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	triggers := make([]domain.InboundWebhookTrigger, 0, len(models))
	for _, model := range models {
		triggers = append(triggers, inboundWebhookTriggerModelToDomain(model))
	}
	return triggers, nil
}

func (r *MarketAlertRepository) CountInboundWebhookTriggersByUser(ctx context.Context, userID int64) (int64, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.inbound_webhook_trigger.count", "select", "inbound_webhook_triggers")
	var opErr error
	defer func() { finish(opErr) }()

	var count int64
	if err := r.db.WithContext(ctx).
		Model(&inboundWebhookTriggerModel{}).
		Where("user_id = ?", userID).
		Count(&count).Error; err != nil {
		opErr = mapRepositoryError(err)
		return 0, opErr
	}
	return count, nil
}

func (r *MarketAlertRepository) UpdateInboundWebhookTrigger(ctx context.Context, trigger domain.InboundWebhookTrigger) (domain.InboundWebhookTrigger, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.inbound_webhook_trigger.update", "update", "inbound_webhook_triggers")
	var opErr error
	defer func() { finish(opErr) }()

	model := inboundWebhookTriggerModelFromDomain(trigger)
	result := r.db.WithContext(ctx).
		Model(&inboundWebhookTriggerModel{}).
		Where("id = ? AND user_id = ?", trigger.ID, trigger.UserID).
		Updates(map[string]any{
			"name":              model.Name,
			"source_kind":       model.SourceKind,
			"action_mode":       model.ActionMode,
			"prompt_template":   model.PromptTemplate,
			"cooldown_seconds":  model.CooldownSeconds,
			"enabled":           model.Enabled,
			"last_triggered_at": model.LastTriggeredAt,
			"trigger_count":     model.TriggerCount,
			"updated_at":        model.UpdatedAt,
		})
	if result.Error != nil {
		opErr = mapRepositoryError(result.Error)
		return domain.InboundWebhookTrigger{}, opErr
	}
	if result.RowsAffected == 0 {
		opErr = domain.ErrNotFound
		return domain.InboundWebhookTrigger{}, opErr
	}
	return trigger, nil
}

func (r *MarketAlertRepository) DeleteInboundWebhookTrigger(ctx context.Context, userID int64, triggerID int64) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.inbound_webhook_trigger.delete", "delete", "inbound_webhook_triggers")
	var opErr error
	defer func() { finish(opErr) }()

	result := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", triggerID, userID).
		Delete(&inboundWebhookTriggerModel{})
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

func marketAlertRuleModelFromDomain(rule domain.MarketAlertRule) marketAlertRuleModel {
	return marketAlertRuleModel{
		ID:              rule.ID,
		UserID:          rule.UserID,
		Name:            rule.Name,
		Symbol:          rule.Symbol,
		ConditionType:   string(rule.ConditionType),
		Threshold:       rule.Threshold,
		StepPct:         rule.StepPct,
		Hysteresis:      rule.Hysteresis,
		CooldownMinutes: rule.CooldownMinutes,
		ActionMode:      string(rule.ActionMode),
		PromptTemplate:  rule.PromptTemplate,
		Enabled:         rule.Enabled,
		LastState:       rule.LastState,
		LastTriggeredAt: rule.LastTriggeredAt,
		TriggerCount:    rule.TriggerCount,
		CreatedAt:       rule.CreatedAt,
		UpdatedAt:       rule.UpdatedAt,
	}
}

func marketAlertRuleModelToDomain(model marketAlertRuleModel) domain.MarketAlertRule {
	return domain.MarketAlertRule{
		ID:              model.ID,
		UserID:          model.UserID,
		Name:            model.Name,
		Symbol:          model.Symbol,
		ConditionType:   domain.MarketAlertConditionType(model.ConditionType),
		Threshold:       model.Threshold,
		StepPct:         model.StepPct,
		Hysteresis:      model.Hysteresis,
		CooldownMinutes: model.CooldownMinutes,
		ActionMode:      domain.MarketAlertActionMode(model.ActionMode),
		PromptTemplate:  model.PromptTemplate,
		Enabled:         model.Enabled,
		LastState:       model.LastState,
		LastTriggeredAt: model.LastTriggeredAt,
		TriggerCount:    model.TriggerCount,
		CreatedAt:       model.CreatedAt,
		UpdatedAt:       model.UpdatedAt,
	}
}

func inboundWebhookTriggerModelFromDomain(trigger domain.InboundWebhookTrigger) inboundWebhookTriggerModel {
	return inboundWebhookTriggerModel{
		ID:              trigger.ID,
		UserID:          trigger.UserID,
		Name:            trigger.Name,
		TokenHash:       trigger.TokenHash,
		SourceKind:      string(trigger.SourceKind),
		ActionMode:      string(trigger.ActionMode),
		PromptTemplate:  trigger.PromptTemplate,
		CooldownSeconds: trigger.CooldownSeconds,
		Enabled:         trigger.Enabled,
		LastTriggeredAt: trigger.LastTriggeredAt,
		TriggerCount:    trigger.TriggerCount,
		CreatedAt:       trigger.CreatedAt,
		UpdatedAt:       trigger.UpdatedAt,
	}
}

func inboundWebhookTriggerModelToDomain(model inboundWebhookTriggerModel) domain.InboundWebhookTrigger {
	return domain.InboundWebhookTrigger{
		ID:              model.ID,
		UserID:          model.UserID,
		Name:            model.Name,
		TokenHash:       model.TokenHash,
		SourceKind:      domain.InboundWebhookSourceKind(model.SourceKind),
		ActionMode:      domain.MarketAlertActionMode(model.ActionMode),
		PromptTemplate:  model.PromptTemplate,
		CooldownSeconds: model.CooldownSeconds,
		Enabled:         model.Enabled,
		LastTriggeredAt: model.LastTriggeredAt,
		TriggerCount:    model.TriggerCount,
		CreatedAt:       model.CreatedAt,
		UpdatedAt:       model.UpdatedAt,
	}
}
