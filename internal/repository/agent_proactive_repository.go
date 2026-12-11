package repository

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"messagefeed/internal/domain"

	"gorm.io/gorm/clause"
)

type agentProactiveRuleModel struct {
	ID              int64      `gorm:"primaryKey"`
	UserID          int64      `gorm:"not null"`
	Name            string     `gorm:"not null"`
	RuleType        string     `gorm:"not null"`
	TriggerKind     string     `gorm:"not null"`
	SkillName       string     `gorm:"not null"`
	ScheduleCron    string     `gorm:"not null"`
	Timezone        string     `gorm:"not null"`
	PromptTemplate  string     `gorm:"not null"`
	Keywords        []string   `gorm:"column:keywords_json;serializer:json;type:jsonb;not null"`
	TargetChannel   string     `gorm:"not null"`
	CooldownMinutes int        `gorm:"not null"`
	Enabled         bool       `gorm:"not null"`
	NextRunAt       *time.Time `gorm:""`
	LastRunAt       *time.Time `gorm:""`
	LastPushedAt    *time.Time `gorm:""`
	LastStatus      string     `gorm:"not null"`
	LastSummary     string     `gorm:"not null"`
	CreatedAt       time.Time  `gorm:"not null"`
	UpdatedAt       time.Time  `gorm:"not null"`
}

func (agentProactiveRuleModel) TableName() string {
	return "agent_proactive_rules"
}

type agentProactiveRunModel struct {
	ID           int64      `gorm:"primaryKey"`
	RuleID       int64      `gorm:"not null"`
	UserID       int64      `gorm:"not null"`
	TriggerKind  string     `gorm:"not null"`
	Status       string     `gorm:"not null"`
	TurnID       *int64     `gorm:""`
	SlackChannel string     `gorm:"not null"`
	SlackTS      string     `gorm:"not null"`
	Summary      string     `gorm:"not null"`
	ErrorMessage string     `gorm:"not null"`
	CreatedAt    time.Time  `gorm:"not null"`
	CompletedAt  *time.Time `gorm:""`
}

func (agentProactiveRunModel) TableName() string {
	return "agent_proactive_runs"
}

func (r *AgentRepository) CreateAgentProactiveRule(ctx context.Context, rule domain.AgentProactiveRule) (domain.AgentProactiveRule, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.agent_proactive_rule.create", "insert", "agent_proactive_rules")
	var opErr error
	defer func() { finish(opErr) }()

	model := agentProactiveRuleModelFromDomain(rule)
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentProactiveRule{}, opErr
	}
	return agentProactiveRuleModelToDomain(model), nil
}

func (r *AgentRepository) GetAgentProactiveRule(ctx context.Context, userID int64, ruleID int64) (domain.AgentProactiveRule, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.agent_proactive_rule.get", "select", "agent_proactive_rules")
	var opErr error
	defer func() { finish(opErr) }()

	var model agentProactiveRuleModel
	if err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", ruleID, userID).First(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentProactiveRule{}, opErr
	}
	return agentProactiveRuleModelToDomain(model), nil
}

func (r *AgentRepository) ListAgentProactiveRules(ctx context.Context, userID int64, limit int) ([]domain.AgentProactiveRule, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.agent_proactive_rule.list", "select", "agent_proactive_rules")
	var opErr error
	defer func() { finish(opErr) }()

	if limit < 1 || limit > 200 {
		limit = 50
	}
	var models []agentProactiveRuleModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("id DESC").
		Limit(limit).
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	out := make([]domain.AgentProactiveRule, 0, len(models))
	for _, m := range models {
		out = append(out, agentProactiveRuleModelToDomain(m))
	}
	return out, nil
}

func (r *AgentRepository) ListDueAgentProactiveRules(ctx context.Context, now time.Time, limit int) ([]domain.AgentProactiveRule, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.agent_proactive_rule.list_due", "select", "agent_proactive_rules")
	var opErr error
	defer func() { finish(opErr) }()

	if limit < 1 || limit > 100 {
		limit = 20
	}
	var models []agentProactiveRuleModel
	if err := r.db.WithContext(ctx).
		Where("enabled = ? AND trigger_kind = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", true, domain.AgentProactiveTriggerSchedule, now.UTC()).
		Order("next_run_at ASC, id ASC").
		Limit(limit).
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	out := make([]domain.AgentProactiveRule, 0, len(models))
	for _, m := range models {
		out = append(out, agentProactiveRuleModelToDomain(m))
	}
	return out, nil
}

func (r *AgentRepository) ListEnabledEventProactiveRules(ctx context.Context, limit int) ([]domain.AgentProactiveRule, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.agent_proactive_rule.list_event", "select", "agent_proactive_rules")
	var opErr error
	defer func() { finish(opErr) }()

	if limit < 1 || limit > 100 {
		limit = 20
	}
	var models []agentProactiveRuleModel
	if err := r.db.WithContext(ctx).
		Where("enabled = ? AND trigger_kind = ?", true, domain.AgentProactiveTriggerEvent).
		Order("id ASC").
		Limit(limit).
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	out := make([]domain.AgentProactiveRule, 0, len(models))
	for _, m := range models {
		out = append(out, agentProactiveRuleModelToDomain(m))
	}
	return out, nil
}

func (r *AgentRepository) UpdateAgentProactiveRule(ctx context.Context, rule domain.AgentProactiveRule) (domain.AgentProactiveRule, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.agent_proactive_rule.update", "update", "agent_proactive_rules")
	var opErr error
	defer func() { finish(opErr) }()

	model := agentProactiveRuleModelFromDomain(rule)
	keywords := model.Keywords
	if keywords == nil {
		keywords = []string{}
	}
	kwJSON, marshalErr := json.Marshal(keywords)
	if marshalErr != nil {
		kwJSON = []byte("[]")
	}
	res := r.db.WithContext(ctx).
		Model(&agentProactiveRuleModel{}).
		Where("id = ? AND user_id = ?", rule.ID, rule.UserID).
		Updates(map[string]any{
			"name":             model.Name,
			"rule_type":        model.RuleType,
			"trigger_kind":     model.TriggerKind,
			"skill_name":       model.SkillName,
			"schedule_cron":    model.ScheduleCron,
			"timezone":         model.Timezone,
			"prompt_template":  model.PromptTemplate,
			"keywords_json":    clause.Expr{SQL: "?::jsonb", Vars: []any{string(kwJSON)}},
			"target_channel":   model.TargetChannel,
			"cooldown_minutes": model.CooldownMinutes,
			"enabled":          model.Enabled,
			"next_run_at":      model.NextRunAt,
			"last_run_at":      model.LastRunAt,
			"last_pushed_at":   model.LastPushedAt,
			"last_status":      model.LastStatus,
			"last_summary":     model.LastSummary,
			"updated_at":       model.UpdatedAt,
		})
	if res.Error != nil {
		opErr = mapRepositoryError(res.Error)
		return domain.AgentProactiveRule{}, opErr
	}
	if res.RowsAffected == 0 {
		opErr = domain.ErrNotFound
		return domain.AgentProactiveRule{}, opErr
	}
	return r.GetAgentProactiveRule(ctx, rule.UserID, rule.ID)
}

func (r *AgentRepository) DeleteAgentProactiveRule(ctx context.Context, userID int64, ruleID int64) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.agent_proactive_rule.delete", "delete", "agent_proactive_rules")
	var opErr error
	defer func() { finish(opErr) }()

	res := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", ruleID, userID).
		Delete(&agentProactiveRuleModel{})
	if res.Error != nil {
		opErr = mapRepositoryError(res.Error)
		return opErr
	}
	if res.RowsAffected == 0 {
		opErr = domain.ErrNotFound
		return opErr
	}
	return nil
}

func (r *AgentRepository) CreateAgentProactiveRun(ctx context.Context, run domain.AgentProactiveRun) (domain.AgentProactiveRun, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.agent_proactive_run.create", "insert", "agent_proactive_runs")
	var opErr error
	defer func() { finish(opErr) }()

	model := agentProactiveRunModelFromDomain(run)
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentProactiveRun{}, opErr
	}
	return agentProactiveRunModelToDomain(model), nil
}

func (r *AgentRepository) UpdateAgentProactiveRun(ctx context.Context, run domain.AgentProactiveRun) (domain.AgentProactiveRun, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.agent_proactive_run.update", "update", "agent_proactive_runs")
	var opErr error
	defer func() { finish(opErr) }()

	model := agentProactiveRunModelFromDomain(run)
	if err := r.db.WithContext(ctx).
		Model(&agentProactiveRunModel{}).
		Where("id = ? AND user_id = ?", run.ID, run.UserID).
		Updates(map[string]any{
			"status":        model.Status,
			"turn_id":       model.TurnID,
			"slack_channel": model.SlackChannel,
			"slack_ts":      model.SlackTS,
			"summary":       model.Summary,
			"error_message": model.ErrorMessage,
			"completed_at":  model.CompletedAt,
		}).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.AgentProactiveRun{}, opErr
	}
	return run, nil
}

func (r *AgentRepository) ListAgentProactiveRuns(ctx context.Context, userID int64, limit int) ([]domain.AgentProactiveRun, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.agent_proactive_run.list", "select", "agent_proactive_runs")
	var opErr error
	defer func() { finish(opErr) }()

	if limit < 1 || limit > 100 {
		limit = 20
	}
	var models []agentProactiveRunModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("id DESC").
		Limit(limit).
		Find(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	out := make([]domain.AgentProactiveRun, 0, len(models))
	for _, m := range models {
		out = append(out, agentProactiveRunModelToDomain(m))
	}
	return out, nil
}

func agentProactiveRuleModelFromDomain(rule domain.AgentProactiveRule) agentProactiveRuleModel {
	keywords := make([]string, 0, len(rule.Keywords))
	for _, kw := range rule.Keywords {
		if trimmed := strings.TrimSpace(kw); trimmed != "" {
			keywords = append(keywords, trimmed)
		}
	}
	return agentProactiveRuleModel{
		ID:              rule.ID,
		UserID:          rule.UserID,
		Name:            strings.TrimSpace(rule.Name),
		RuleType:        strings.TrimSpace(rule.RuleType),
		TriggerKind:     strings.TrimSpace(rule.TriggerKind),
		SkillName:       strings.TrimSpace(rule.SkillName),
		ScheduleCron:    strings.TrimSpace(rule.ScheduleCron),
		Timezone:        strings.TrimSpace(rule.Timezone),
		PromptTemplate:  strings.TrimSpace(rule.PromptTemplate),
		Keywords:        keywords,
		TargetChannel:   strings.TrimSpace(rule.TargetChannel),
		CooldownMinutes: rule.CooldownMinutes,
		Enabled:         rule.Enabled,
		NextRunAt:       rule.NextRunAt,
		LastRunAt:       rule.LastRunAt,
		LastPushedAt:    rule.LastPushedAt,
		LastStatus:      strings.TrimSpace(rule.LastStatus),
		LastSummary:     strings.TrimSpace(rule.LastSummary),
		CreatedAt:       rule.CreatedAt,
		UpdatedAt:       rule.UpdatedAt,
	}
}

func agentProactiveRuleModelToDomain(model agentProactiveRuleModel) domain.AgentProactiveRule {
	keywords := make([]string, 0, len(model.Keywords))
	for _, kw := range model.Keywords {
		if trimmed := strings.TrimSpace(kw); trimmed != "" {
			keywords = append(keywords, trimmed)
		}
	}
	return domain.AgentProactiveRule{
		ID:              model.ID,
		UserID:          model.UserID,
		Name:            model.Name,
		RuleType:        model.RuleType,
		TriggerKind:     model.TriggerKind,
		SkillName:       model.SkillName,
		ScheduleCron:    model.ScheduleCron,
		Timezone:        model.Timezone,
		PromptTemplate:  model.PromptTemplate,
		Keywords:        keywords,
		TargetChannel:   model.TargetChannel,
		CooldownMinutes: model.CooldownMinutes,
		Enabled:         model.Enabled,
		NextRunAt:       model.NextRunAt,
		LastRunAt:       model.LastRunAt,
		LastPushedAt:    model.LastPushedAt,
		LastStatus:      model.LastStatus,
		LastSummary:     model.LastSummary,
		CreatedAt:       model.CreatedAt,
		UpdatedAt:       model.UpdatedAt,
	}
}

func agentProactiveRunModelFromDomain(run domain.AgentProactiveRun) agentProactiveRunModel {
	var turnPtr *int64
	if run.TurnID > 0 {
		t := run.TurnID
		turnPtr = &t
	}
	return agentProactiveRunModel{
		ID:           run.ID,
		RuleID:       run.RuleID,
		UserID:       run.UserID,
		TriggerKind:  strings.TrimSpace(run.TriggerKind),
		Status:       strings.TrimSpace(run.Status),
		TurnID:       turnPtr,
		SlackChannel: strings.TrimSpace(run.SlackChannel),
		SlackTS:      strings.TrimSpace(run.SlackTS),
		Summary:      strings.TrimSpace(run.Summary),
		ErrorMessage: strings.TrimSpace(run.ErrorMessage),
		CreatedAt:    run.CreatedAt,
		CompletedAt:  run.CompletedAt,
	}
}

func agentProactiveRunModelToDomain(model agentProactiveRunModel) domain.AgentProactiveRun {
	var turnID int64
	if model.TurnID != nil {
		turnID = *model.TurnID
	}
	return domain.AgentProactiveRun{
		ID:           model.ID,
		RuleID:       model.RuleID,
		UserID:       model.UserID,
		TriggerKind:  model.TriggerKind,
		Status:       model.Status,
		TurnID:       turnID,
		SlackChannel: model.SlackChannel,
		SlackTS:      model.SlackTS,
		Summary:      model.Summary,
		ErrorMessage: model.ErrorMessage,
		CreatedAt:    model.CreatedAt,
		CompletedAt:  model.CompletedAt,
	}
}

// ResolveUserSlackChannel resolves the user's most recent Slack channel ID (DM or channel)
// from inbound Slack messages or Slack sessions when no explicit target_channel or env default is set.
func (r *AgentRepository) ResolveUserSlackChannel(ctx context.Context, userID int64) (string, error) {
	if r == nil || r.db == nil {
		return "", nil
	}
	var chatID string
	if userID > 0 {
		err := r.db.WithContext(ctx).
			Table("agent_inbound_messages").
			Select("chat_id").
			Where("user_id = ? AND provider = ? AND COALESCE(chat_id, '') <> ''", userID, domain.AgentProviderSlack).
			Order("created_at DESC, id DESC").
			Limit(1).
			Scan(&chatID).Error
		if err == nil && strings.TrimSpace(chatID) != "" {
			return strings.TrimSpace(chatID), nil
		}
		var sessionKey string
		err = r.db.WithContext(ctx).
			Table("agent_sessions").
			Select("channel_session_key").
			Where("user_id = ? AND provider = ? AND COALESCE(channel_session_key, '') <> ''", userID, domain.AgentProviderSlack).
			Order("last_active_at DESC, id DESC").
			Limit(1).
			Scan(&sessionKey).Error
		if err == nil {
			if ch := extractSlackChannelFromSessionKey(sessionKey); ch != "" {
				return ch, nil
			}
		}
	}
	// Final fallback: most recent Slack inbound channel in the workspace (single-owner deployments).
	chatID = ""
	err := r.db.WithContext(ctx).
		Table("agent_inbound_messages").
		Select("chat_id").
		Where("provider = ? AND COALESCE(chat_id, '') <> ''", domain.AgentProviderSlack).
		Order("created_at DESC, id DESC").
		Limit(1).
		Scan(&chatID).Error
	if err != nil {
		return "", mapRepositoryError(err)
	}
	return strings.TrimSpace(chatID), nil
}

func extractSlackChannelFromSessionKey(sessionKey string) string {
	for _, part := range strings.Split(strings.TrimSpace(sessionKey), ":") {
		p := strings.TrimSpace(part)
		if len(p) >= 8 && (strings.HasPrefix(p, "C") || strings.HasPrefix(p, "D") || strings.HasPrefix(p, "G")) {
			return p
		}
	}
	return ""
}
