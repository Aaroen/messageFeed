package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

// proactiveSkillSlugPattern 校验关联 Skill 名称，与 agent-engine 侧的 skill slug 规则一致。
var proactiveSkillSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

type AgentProactiveStore interface {
	CreateAgentProactiveRule(ctx context.Context, rule domain.AgentProactiveRule) (domain.AgentProactiveRule, error)
	GetAgentProactiveRule(ctx context.Context, userID int64, ruleID int64) (domain.AgentProactiveRule, error)
	ListAgentProactiveRules(ctx context.Context, userID int64, limit int) ([]domain.AgentProactiveRule, error)
	ListDueAgentProactiveRules(ctx context.Context, now time.Time, limit int) ([]domain.AgentProactiveRule, error)
	ListEnabledEventProactiveRules(ctx context.Context, limit int) ([]domain.AgentProactiveRule, error)
	UpdateAgentProactiveRule(ctx context.Context, rule domain.AgentProactiveRule) (domain.AgentProactiveRule, error)
	DeleteAgentProactiveRule(ctx context.Context, userID int64, ruleID int64) error
	CreateAgentProactiveRun(ctx context.Context, run domain.AgentProactiveRun) (domain.AgentProactiveRun, error)
	UpdateAgentProactiveRun(ctx context.Context, run domain.AgentProactiveRun) (domain.AgentProactiveRun, error)
	ListAgentProactiveRuns(ctx context.Context, userID int64, limit int) ([]domain.AgentProactiveRun, error)
	GetAgentNotificationPreference(ctx context.Context, userID int64) (domain.AgentNotificationPreference, error)
}

type ProactiveFeedItemLister interface {
	ListByUser(ctx context.Context, options domain.ItemListOptions) (domain.ItemListResult, error)
}

type ProactivePrimaryTurnRunner interface {
	RunProactivePrimaryTurn(ctx context.Context, input ProactivePrimaryTurnInput) (ProactivePrimaryTurnResult, error)
}

type EventWatchContextProvider interface {
	BuildRecentPushedContext(ctx context.Context, userID int64, hours int) string
}

type AgentProactiveServiceOptions struct {
	Store                AgentProactiveStore
	Conversation         ProactivePrimaryTurnRunner
	ItemLister           ProactiveFeedItemLister
	EventWatchContext    EventWatchContextProvider
	SlackSender          AgentSlackSender
	SlackDefaultChannel  string
	SlackChannelResolver func(ctx context.Context, userID int64) (string, error)
	WeChatSender         AgentWeChatILinkSender
	DeliveryRouter       *ProactiveDeliveryRouter
	OwnerChecker         func(ctx context.Context, userID int64) (bool, error)
	AccountDirectory     externalAccountDirectory
	Now                  func() time.Time
}

type AgentProactiveService struct {
	store                AgentProactiveStore
	conversation         ProactivePrimaryTurnRunner
	itemLister           ProactiveFeedItemLister
	eventWatchContext    EventWatchContextProvider
	slackSender          AgentSlackSender
	slackDefaultChannel  string
	slackChannelResolver func(ctx context.Context, userID int64) (string, error)
	wechatSender         AgentWeChatILinkSender
	deliveryRouter       *ProactiveDeliveryRouter
	ownerChecker         channelOwnerChecker
	accountDirectory     externalAccountDirectory
	now                  func() time.Time
	retryMu              sync.Mutex
	retryCounts          map[int64]int
}

func NewAgentProactiveService(options AgentProactiveServiceOptions) *AgentProactiveService {
	nowFn := options.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &AgentProactiveService{
		store:                options.Store,
		conversation:         options.Conversation,
		itemLister:           options.ItemLister,
		eventWatchContext:    options.EventWatchContext,
		slackSender:          options.SlackSender,
		slackDefaultChannel:  strings.TrimSpace(options.SlackDefaultChannel),
		slackChannelResolver: options.SlackChannelResolver,
		wechatSender:         options.WeChatSender,
		deliveryRouter:       options.DeliveryRouter,
		ownerChecker:         options.OwnerChecker,
		accountDirectory:     options.AccountDirectory,
		now:                  nowFn,
		retryCounts:          map[int64]int{},
	}
}

type CreateAgentProactiveRuleInput struct {
	Name            string   `json:"name"`
	RuleType        string   `json:"rule_type"`
	TriggerKind     string   `json:"trigger_kind"`
	SkillName       string   `json:"skill_name"`
	ScheduleCron    string   `json:"schedule_cron"`
	Timezone        string   `json:"timezone"`
	PromptTemplate  string   `json:"prompt_template"`
	Keywords        []string `json:"keywords"`
	TargetChannel   string   `json:"target_channel"`
	CooldownMinutes int      `json:"cooldown_minutes"`
	Enabled         *bool    `json:"enabled"`
}

type UpdateAgentProactiveRuleInput struct {
	Name            *string  `json:"name"`
	RuleType        *string  `json:"rule_type"`
	TriggerKind     *string  `json:"trigger_kind"`
	SkillName       *string  `json:"skill_name"`
	ScheduleCron    *string  `json:"schedule_cron"`
	Timezone        *string  `json:"timezone"`
	PromptTemplate  *string  `json:"prompt_template"`
	Keywords        []string `json:"keywords"`
	KeywordsSet     bool     `json:"-"`
	TargetChannel   *string  `json:"target_channel"`
	CooldownMinutes *int     `json:"cooldown_minutes"`
	Enabled         *bool    `json:"enabled"`
}

type AgentProactiveRuleResponse struct {
	ID              int64    `json:"id"`
	Name            string   `json:"name"`
	RuleType        string   `json:"rule_type"`
	TriggerKind     string   `json:"trigger_kind"`
	SkillName       string   `json:"skill_name"`
	ScheduleCron    string   `json:"schedule_cron"`
	Timezone        string   `json:"timezone"`
	PromptTemplate  string   `json:"prompt_template"`
	Keywords        []string `json:"keywords"`
	TargetChannel   string   `json:"target_channel"`
	CooldownMinutes int      `json:"cooldown_minutes"`
	Enabled         bool     `json:"enabled"`
	NextRunAt       string   `json:"next_run_at,omitempty"`
	LastRunAt       string   `json:"last_run_at,omitempty"`
	LastPushedAt    string   `json:"last_pushed_at,omitempty"`
	LastStatus      string   `json:"last_status,omitempty"`
	LastSummary     string   `json:"last_summary,omitempty"`
	CreatedAt       string   `json:"created_at,omitempty"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
}

type AgentProactiveRunResponse struct {
	ID           int64  `json:"id"`
	RuleID       int64  `json:"rule_id"`
	TriggerKind  string `json:"trigger_kind"`
	Status       string `json:"status"`
	TurnID       int64  `json:"turn_id,omitempty"`
	SlackChannel string `json:"slack_channel,omitempty"`
	SlackTS      string `json:"slack_ts,omitempty"`
	Summary      string `json:"summary,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
	CompletedAt  string `json:"completed_at,omitempty"`
}

type AgentProactiveListResponse struct {
	Rules      []AgentProactiveRuleResponse `json:"rules"`
	RecentRuns []AgentProactiveRunResponse  `json:"recent_runs"`
}

type AgentProactiveDueResult struct {
	CheckedCount   int `json:"checked_count"`
	TriggeredCount int `json:"triggered_count"`
	PushedCount    int `json:"pushed_count"`
	NoPushCount    int `json:"no_push_count"`
	DeferredCount  int `json:"deferred_count"`
	FailedCount    int `json:"failed_count"`
}

func (s *AgentProactiveService) ListRules(ctx context.Context, auth CurrentAuth) (AgentProactiveListResponse, error) {
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentProactiveListResponse{}, domain.ErrInvalidInput
	}
	if s == nil || s.store == nil {
		return AgentProactiveListResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_proactive_unavailable", "agent proactive service is unavailable", "service.agent_proactive.list", true, nil)
	}
	rules, err := s.store.ListAgentProactiveRules(ctx, auth.User.ID, 50)
	if err != nil {
		return AgentProactiveListResponse{}, err
	}
	runs, err := s.store.ListAgentProactiveRuns(ctx, auth.User.ID, 20)
	if err != nil {
		return AgentProactiveListResponse{}, err
	}
	resp := AgentProactiveListResponse{
		Rules:      make([]AgentProactiveRuleResponse, 0, len(rules)),
		RecentRuns: make([]AgentProactiveRunResponse, 0, len(runs)),
	}
	for _, r := range rules {
		resp.Rules = append(resp.Rules, agentProactiveRuleResponse(r))
	}
	for _, run := range runs {
		resp.RecentRuns = append(resp.RecentRuns, agentProactiveRunResponse(run))
	}
	return resp, nil
}

func (s *AgentProactiveService) CreateRule(ctx context.Context, auth CurrentAuth, input CreateAgentProactiveRuleInput) (AgentProactiveRuleResponse, error) {
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentProactiveRuleResponse{}, domain.ErrInvalidInput
	}
	if s == nil || s.store == nil {
		return AgentProactiveRuleResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_proactive_unavailable", "agent proactive service is unavailable", "service.agent_proactive.create", true, nil)
	}
	rule, err := s.normalizeNewRule(auth.User.ID, input, s.now().UTC())
	if err != nil {
		return AgentProactiveRuleResponse{}, err
	}
	created, err := s.store.CreateAgentProactiveRule(ctx, rule)
	if err != nil {
		return AgentProactiveRuleResponse{}, err
	}
	return agentProactiveRuleResponse(created), nil
}

func (s *AgentProactiveService) UpdateRule(ctx context.Context, auth CurrentAuth, ruleID int64, input UpdateAgentProactiveRuleInput) (AgentProactiveRuleResponse, error) {
	if !auth.Authenticated || auth.User.ID < 1 || ruleID < 1 {
		return AgentProactiveRuleResponse{}, domain.ErrInvalidInput
	}
	if s == nil || s.store == nil {
		return AgentProactiveRuleResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_proactive_unavailable", "agent proactive service is unavailable", "service.agent_proactive.update", true, nil)
	}
	existing, err := s.store.GetAgentProactiveRule(ctx, auth.User.ID, ruleID)
	if err != nil {
		return AgentProactiveRuleResponse{}, err
	}
	now := s.now().UTC()
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" {
			return AgentProactiveRuleResponse{}, fmt.Errorf("%w: rule name is required", domain.ErrInvalidInput)
		}
		existing.Name = name
	}
	if input.RuleType != nil {
		rt, err := normalizeProactiveRuleType(*input.RuleType)
		if err != nil {
			return AgentProactiveRuleResponse{}, err
		}
		existing.RuleType = rt
	}
	if input.TriggerKind != nil {
		tk, err := normalizeProactiveTriggerKind(*input.TriggerKind)
		if err != nil {
			return AgentProactiveRuleResponse{}, err
		}
		existing.TriggerKind = tk
	}
	if input.SkillName != nil {
		existing.SkillName = normalizeProactiveSkillName(*input.SkillName, existing.RuleType)
	}
	if input.Timezone != nil {
		tz, err := normalizeProactiveTimezone(*input.Timezone)
		if err != nil {
			return AgentProactiveRuleResponse{}, err
		}
		existing.Timezone = tz
	}
	if input.ScheduleCron != nil {
		existing.ScheduleCron = strings.TrimSpace(*input.ScheduleCron)
	}
	if input.PromptTemplate != nil {
		existing.PromptTemplate = strings.TrimSpace(*input.PromptTemplate)
	}
	if input.KeywordsSet {
		existing.Keywords = sanitizeProactiveKeywords(input.Keywords)
	}
	if input.TargetChannel != nil {
		existing.TargetChannel = strings.TrimSpace(*input.TargetChannel)
	}
	if input.CooldownMinutes != nil {
		existing.CooldownMinutes = clampCooldown(*input.CooldownMinutes)
	}
	if input.Enabled != nil {
		existing.Enabled = *input.Enabled
	}
	if existing.TriggerKind == domain.AgentProactiveTriggerSchedule && existing.Enabled {
		nextAt, err := NextProactiveRunTime(existing.ScheduleCron, existing.Timezone, now)
		if err != nil {
			return AgentProactiveRuleResponse{}, err
		}
		existing.NextRunAt = &nextAt
	} else if existing.TriggerKind != domain.AgentProactiveTriggerSchedule {
		existing.NextRunAt = nil
	}
	existing.UpdatedAt = now
	updated, err := s.store.UpdateAgentProactiveRule(ctx, existing)
	if err != nil {
		return AgentProactiveRuleResponse{}, err
	}
	return agentProactiveRuleResponse(updated), nil
}

func (s *AgentProactiveService) DeleteRule(ctx context.Context, auth CurrentAuth, ruleID int64) error {
	if !auth.Authenticated || auth.User.ID < 1 || ruleID < 1 {
		return domain.ErrInvalidInput
	}
	if s == nil || s.store == nil {
		return domain.NewAppError(domain.ErrorKindUnavailable, "agent_proactive_unavailable", "agent proactive service is unavailable", "service.agent_proactive.delete", true, nil)
	}
	return s.store.DeleteAgentProactiveRule(ctx, auth.User.ID, ruleID)
}

func (s *AgentProactiveService) RunRuleNow(ctx context.Context, auth CurrentAuth, ruleID int64) (AgentProactiveRunResponse, error) {
	if !auth.Authenticated || auth.User.ID < 1 || ruleID < 1 {
		return AgentProactiveRunResponse{}, domain.ErrInvalidInput
	}
	if s == nil || s.store == nil {
		return AgentProactiveRunResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_proactive_unavailable", "agent proactive service is unavailable", "service.agent_proactive.run_now", true, nil)
	}
	rule, err := s.store.GetAgentProactiveRule(ctx, auth.User.ID, ruleID)
	if err != nil {
		return AgentProactiveRunResponse{}, err
	}
	run := s.executeRule(ctx, rule, "manual", nil, false)
	return agentProactiveRunResponse(run), nil
}

func (s *AgentProactiveService) RunDueOnce(ctx context.Context, limit int) (AgentProactiveDueResult, error) {
	if s == nil || s.store == nil {
		return AgentProactiveDueResult{}, nil
	}
	if limit < 1 {
		limit = 10
	}
	now := s.now().UTC()
	var res AgentProactiveDueResult

	dueRules, err := s.store.ListDueAgentProactiveRules(ctx, now, limit)
	if err != nil {
		return res, err
	}
	for _, rule := range dueRules {
		res.CheckedCount++
		res.TriggeredCount++
		run := s.executeRule(ctx, rule, domain.AgentProactiveTriggerSchedule, nil, true)
		accumulateDueResult(&res, run.Status)
	}

	eventRules, err := s.store.ListEnabledEventProactiveRules(ctx, limit)
	if err != nil {
		return res, err
	}
	for _, rule := range eventRules {
		res.CheckedCount++
		matchedItems, matched := s.matchEventRuleItems(ctx, rule, now)
		if !matched {
			continue
		}
		res.TriggeredCount++
		run := s.executeRule(ctx, rule, domain.AgentProactiveTriggerEvent, matchedItems, true)
		accumulateDueResult(&res, run.Status)
	}
	return res, nil
}

func (s *AgentProactiveService) matchEventRuleItems(ctx context.Context, rule domain.AgentProactiveRule, now time.Time) ([]domain.Item, bool) {
	if s.itemLister == nil || len(rule.Keywords) == 0 {
		return nil, false
	}
	if rule.LastPushedAt != nil && rule.CooldownMinutes > 0 {
		if now.Sub(*rule.LastPushedAt) < time.Duration(rule.CooldownMinutes)*time.Minute {
			return nil, false
		}
	}
	since := now.Add(-2 * time.Hour)
	if rule.LastRunAt != nil && rule.LastRunAt.After(since) {
		since = *rule.LastRunAt
	}
	listRes, err := s.itemLister.ListByUser(ctx, domain.ItemListOptions{
		UserID: rule.UserID,
		Limit:  30,
	})
	if err != nil || len(listRes.Items) == 0 {
		return nil, false
	}
	var matched []domain.Item
	for _, item := range listRes.Items {
		if !item.FetchedAt.IsZero() && !item.FetchedAt.After(since) {
			continue
		}
		haystack := strings.ToLower(item.Title + "\n" + item.Summary + "\n" + item.ContentSnippet + "\n" + item.SourceName)
		for _, kw := range rule.Keywords {
			needle := strings.ToLower(strings.TrimSpace(kw))
			if needle != "" && strings.Contains(haystack, needle) {
				matched = append(matched, item)
				break
			}
		}
	}
	return matched, len(matched) > 0
}

func (s *AgentProactiveService) executeRule(
	ctx context.Context,
	rule domain.AgentProactiveRule,
	triggerKind string,
	matchedItems []domain.Item,
	respectQuietHours bool,
) domain.AgentProactiveRun {
	now := s.now().UTC()
	run, err := s.store.CreateAgentProactiveRun(ctx, domain.AgentProactiveRun{
		RuleID:      rule.ID,
		UserID:      rule.UserID,
		TriggerKind: triggerKind,
		Status:      domain.AgentProactiveRunStatusRunning,
		CreatedAt:   now,
	})
	if err != nil {
		run = domain.AgentProactiveRun{RuleID: rule.ID, UserID: rule.UserID, TriggerKind: triggerKind, CreatedAt: now}
	}

	finishRun := func(status, slackChannel, slackTS, summary, errMsg string, turnID int64, pushed bool) domain.AgentProactiveRun {
		doneAt := s.now().UTC()
		prevStatus := rule.LastStatus
		prevRunAt := rule.LastRunAt

		shouldAlert := false
		if rule.TriggerKind == domain.AgentProactiveTriggerSchedule && rule.Enabled && status != domain.AgentProactiveRunStatusDeferredQuietHours {
			if status == domain.AgentProactiveRunStatusFailed && triggerKind != "manual" {
				if isNonRetryableProactiveChannelError(errMsg) {
					shouldAlert = true
					if nextAt, nextErr := NextProactiveRunTime(rule.ScheduleCron, rule.Timezone, doneAt); nextErr == nil {
						rule.NextRunAt = &nextAt
					}
				} else if !s.markProactiveRetryAttempt(rule.ID, prevStatus, prevRunAt, doneAt) {
					retryAt := doneAt.Add(2 * time.Minute)
					rule.NextRunAt = &retryAt
					if summary != "" {
						summary += "（将在 2 分钟后自动重试）"
					} else {
						summary = "执行失败，将在 2 分钟后自动重试"
					}
				} else {
					shouldAlert = true
					if nextAt, nextErr := NextProactiveRunTime(rule.ScheduleCron, rule.Timezone, doneAt); nextErr == nil {
						rule.NextRunAt = &nextAt
					}
				}
			} else {
				if triggerKind != "manual" || status == domain.AgentProactiveRunStatusPushed {
					s.resetProactiveRetryAttempt(rule.ID)
				}
				shouldAdvance := triggerKind != "manual" || rule.NextRunAt == nil || !rule.NextRunAt.After(doneAt)
				if shouldAdvance {
					if nextAt, nextErr := NextProactiveRunTime(rule.ScheduleCron, rule.Timezone, doneAt); nextErr == nil {
						rule.NextRunAt = &nextAt
					}
				}
			}
		}

		run.Status = status
		run.SlackChannel = slackChannel
		run.SlackTS = slackTS
		run.Summary = safeSummary(summary, 500)
		run.ErrorMessage = safeSummary(errMsg, 500)
		run.TurnID = turnID
		run.CompletedAt = &doneAt
		if run.ID > 0 {
			if updated, upErr := s.store.UpdateAgentProactiveRun(ctx, run); upErr == nil {
				run = updated
			}
		}
		if status != domain.AgentProactiveRunStatusDeferredQuietHours {
			rule.LastRunAt = &doneAt
		}
		if pushed {
			rule.LastPushedAt = &doneAt
		}
		rule.LastStatus = status
		if summary != "" {
			rule.LastSummary = safeSummary(summary, 300)
		} else if errMsg != "" {
			rule.LastSummary = safeSummary(errMsg, 300)
		}
		rule.UpdatedAt = doneAt
		_, _ = s.store.UpdateAgentProactiveRule(ctx, rule)
		if shouldAlert {
			s.sendProactiveFailureAlert(ctx, rule, run.ID, errMsg)
		}
		return run
	}

	if respectQuietHours {
		pref := defaultAgentNotificationPreference(rule.UserID, now)
		if loadedPref, prefErr := s.store.GetAgentNotificationPreference(ctx, rule.UserID); prefErr == nil {
			pref = loadedPref
		}
		if inQuiet, resumeAt := IsInQuietHours(now, pref); inQuiet {
			if rule.TriggerKind == domain.AgentProactiveTriggerSchedule {
				rule.NextRunAt = &resumeAt
			}
			return finishRun(
				domain.AgentProactiveRunStatusDeferredQuietHours,
				"",
				"",
				"静默时段内延迟至 "+resumeAt.Format(time.RFC3339),
				"",
				0,
				false,
			)
		}
	}

	if triggerKind == domain.AgentProactiveTriggerEvent && rule.LastPushedAt != nil && rule.CooldownMinutes > 0 {
		if now.Sub(*rule.LastPushedAt) < time.Duration(rule.CooldownMinutes)*time.Minute {
			return finishRun(domain.AgentProactiveRunStatusSkippedCooldown, "", "", "事件冷却期内跳过", "", 0, false)
		}
	}

	if s.conversation == nil {
		return finishRun(domain.AgentProactiveRunStatusFailed, "", "", "", "conversation runner unavailable", 0, false)
	}

	recentBreaking := ""
	if s.eventWatchContext != nil {
		recentBreaking = s.eventWatchContext.BuildRecentPushedContext(ctx, rule.UserID, 24)
	}
	prompt := buildProactiveRulePrompt(rule, triggerKind, matchedItems)
	if recentBreaking != "" {
		prompt += "\n\n<recent_breaking_pushes>\n过去 24 小时事件边缘引擎已向用户推送过以下突发快报；若无实质新进展（新数字/官方定性/政策变化），请不要重复占用篇幅，最多在文末用一句“今日已快报”收口：\n" + recentBreaking + "\n</recent_breaking_pushes>"
	}
	ruleCtx, ruleCancel := context.WithTimeout(ctx, 420*time.Second)
	defer ruleCancel()
	effectiveTarget := strings.TrimSpace(rule.TargetChannel)
	if effectiveTarget == "" && s.deliveryRouter != nil {
		route := s.deliveryRouter.ResolveRoute(ctx, rule.UserID, "", "", "")
		if route.PrimaryChannel == domain.AgentPushChannelSlack {
			if ch, rErr := s.deliveryRouter.ResolveSlackChannel(ctx, rule.UserID, route.PrimaryTarget); rErr == nil && ch != "" {
				effectiveTarget = ch
			} else {
				effectiveTarget = domain.AgentPushChannelSlack
			}
		} else if route.PrimaryChannel != "" {
			effectiveTarget = route.PrimaryChannel
		}
	}
	turnRes, err := s.conversation.RunProactivePrimaryTurn(ruleCtx, ProactivePrimaryTurnInput{
		UserID:        rule.UserID,
		RuleID:        rule.ID,
		RuleName:      rule.Name,
		TriggerKind:   triggerKind,
		SkillName:     rule.SkillName,
		TargetChannel: effectiveTarget,
		Prompt:        prompt,
	})
	if err != nil {
		return finishRun(domain.AgentProactiveRunStatusFailed, "", "", "", err.Error(), 0, false)
	}
	// 模型已经通过 notification_send 推送：直接标记 pushed，跳过引擎的兜底转发。
	if turnRes.Notified {
		return finishRun(
			domain.AgentProactiveRunStatusPushed,
			strings.TrimSpace(turnRes.NotifyChannel),
			strings.TrimSpace(turnRes.NotifyTS),
			turnRes.Reply,
			"",
			turnRes.TurnID,
			true,
		)
	}
	if turnRes.SkippedNoPush {
		return finishRun(domain.AgentProactiveRunStatusSkippedNoPush, "", "", turnRes.SkipReason, "", 0, false)
	}

	targetChannel := strings.TrimSpace(rule.TargetChannel)
	formatted := formatProactiveSlackBrief(rule, turnRes.Reply)
	if s.deliveryRouter != nil {
		delRes, delErr := s.deliveryRouter.Deliver(ctx, ProactiveDeliveryRequest{
			UserID:          rule.UserID,
			ExplicitChannel: targetChannel,
			IdempotencyKey:  fmt.Sprintf("proactive:%d:%d", rule.ID, run.ID),
			Text:            formatted,
		})
		if delErr != nil {
			return finishRun(domain.AgentProactiveRunStatusFailed, firstNonEmptyString(delRes.Target, delRes.Channel, targetChannel), "", turnRes.Reply, delErr.Error(), turnRes.TurnID, false)
		}
		return finishRun(domain.AgentProactiveRunStatusPushed, firstNonEmptyString(delRes.Target, delRes.Channel), delRes.MessageID, turnRes.Reply, "", turnRes.TurnID, true)
	}
	policy := s.channelPolicy()
	userIsOwner := policy.isOwner(ctx, rule.UserID)
	if strings.EqualFold(targetChannel, domain.AgentProviderWeChatILink) {
		var weErr error
		if bindErr := policy.verifyWeChatTarget(ctx, rule.UserID, domain.AgentProviderWeChatILink, ""); bindErr != nil {
			weErr = bindErr
		} else if s.wechatSender != nil {
			sendRes, _, sendErr := s.wechatSender.SendProactive(ctx, rule.UserID, "", fmt.Sprintf("proactive:%d:%d", rule.ID, run.ID), formatted)
			if sendErr == nil {
				return finishRun(domain.AgentProactiveRunStatusPushed, domain.AgentProviderWeChatILink, sendRes.MessageID, turnRes.Reply, "", turnRes.TurnID, true)
			}
			weErr = sendErr
		} else {
			weErr = ErrWeChatUnavailable
		}
		if !userIsOwner || !shouldFallbackWeChatToSlack(weErr) || s.slackSender == nil {
			return finishRun(domain.AgentProactiveRunStatusFailed, domain.AgentProviderWeChatILink, "", turnRes.Reply, weErr.Error(), turnRes.TurnID, false)
		}
		targetChannel = ""
	}

	if s.slackSender == nil {
		return finishRun(domain.AgentProactiveRunStatusFailed, targetChannel, "", turnRes.Reply, "slack sender not configured", turnRes.TurnID, false)
	}
	var channelID string
	if userIsOwner {
		channelID = targetChannel
		if channelID == "" {
			channelID = slackOwnerDefaultChannel(ctx, s.slackSender, s.slackDefaultChannel, rule.UserID)
		}
		if channelID == "" && s.slackChannelResolver != nil {
			if resolved, resolveErr := s.slackChannelResolver(ctx, rule.UserID); resolveErr == nil {
				channelID = strings.TrimSpace(resolved)
			}
		}
	} else {
		resolved, resolveErr := policy.resolveMemberSlackChannel(ctx, rule.UserID, targetChannel)
		if resolveErr != nil {
			return finishRun(domain.AgentProactiveRunStatusFailed, targetChannel, "", turnRes.Reply, resolveErr.Error(), turnRes.TurnID, false)
		}
		channelID = resolved
	}
	if channelID == "" {
		return finishRun(domain.AgentProactiveRunStatusFailed, "", "", turnRes.Reply, "未找到可用的 Slack 推送频道：请在规则中指定 target_channel、配置 SLACK_DEFAULT_CHANNEL_ID，或先在 Slack 中向机器人发送一条消息以绑定默认频道", turnRes.TurnID, false)
	}

	chunks := splitUTF8Bytes(formatted, notifier.SlackTextByteLimit)
	var lastTS string
	for _, chunk := range chunks {
		sendRes, sendErr := s.slackSender.PostMessage(ctx, rule.UserID, notifier.SlackMessage{
			Channel: channelID,
			Text:    chunk,
		})
		if sendErr != nil {
			return finishRun(domain.AgentProactiveRunStatusFailed, channelID, sendRes.TS, turnRes.Reply, sendErr.Error(), turnRes.TurnID, false)
		}
		lastTS = sendRes.TS
	}
	return finishRun(domain.AgentProactiveRunStatusPushed, channelID, lastTS, turnRes.Reply, "", turnRes.TurnID, true)
}

func (s *AgentProactiveService) markProactiveRetryAttempt(ruleID int64, prevStatus string, prevRunAt *time.Time, now time.Time) bool {
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	if s.retryCounts == nil {
		s.retryCounts = map[int64]int{}
	}
	inMemRetried := s.retryCounts[ruleID] > 0
	crossRestartRetried := prevStatus == domain.AgentProactiveRunStatusFailed && prevRunAt != nil && now.Sub(*prevRunAt) <= 10*time.Minute
	if inMemRetried || crossRestartRetried {
		s.retryCounts[ruleID] = 0
		return true
	}
	s.retryCounts[ruleID] = 1
	return false
}

func (s *AgentProactiveService) resetProactiveRetryAttempt(ruleID int64) {
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	delete(s.retryCounts, ruleID)
}

func (s *AgentProactiveService) sendProactiveFailureAlert(ctx context.Context, rule domain.AgentProactiveRule, runID int64, errMsg string) {
	reason := safeSummary(strings.TrimSpace(errMsg), 220)
	if reason == "" {
		reason = "未知错误"
	}
	alertText := fmt.Sprintf("「%s」定时任务连续执行失败（已自动重试），暂未能生成本次推送。\n原因：%s", rule.Name, reason)
	targetChannel := strings.TrimSpace(rule.TargetChannel)
	policy := s.channelPolicy()
	userIsOwner := policy.isOwner(ctx, rule.UserID)
	if strings.EqualFold(targetChannel, domain.AgentProviderWeChatILink) {
		if bindErr := policy.verifyWeChatTarget(ctx, rule.UserID, domain.AgentProviderWeChatILink, ""); bindErr != nil {
			return
		}
		if s.wechatSender != nil {
			_, _, weErr := s.wechatSender.SendProactive(ctx, rule.UserID, "", fmt.Sprintf("proactive-alert:%d:%d", rule.ID, runID), alertText)
			if weErr == nil || !userIsOwner || !shouldFallbackWeChatToSlack(weErr) {
				return
			}
		}
		targetChannel = ""
	}
	if s.slackSender == nil {
		return
	}
	var channelID string
	if userIsOwner {
		channelID = targetChannel
		if channelID == "" {
			channelID = slackOwnerDefaultChannel(ctx, s.slackSender, s.slackDefaultChannel, rule.UserID)
		}
		if channelID == "" && s.slackChannelResolver != nil {
			if resolved, resolveErr := s.slackChannelResolver(ctx, rule.UserID); resolveErr == nil {
				channelID = strings.TrimSpace(resolved)
			}
		}
	} else {
		resolved, resolveErr := policy.resolveMemberSlackChannel(ctx, rule.UserID, targetChannel)
		if resolveErr != nil {
			return
		}
		channelID = resolved
	}
	if channelID == "" {
		return
	}
	_, _ = s.slackSender.PostMessage(ctx, rule.UserID, notifier.SlackMessage{
		Channel: channelID,
		Text:    alertText,
	})
}

func (s *AgentProactiveService) HandleToolCall(ctx context.Context, userID int64, rawArgs string) (string, map[string]any, error) {
	var args struct {
		Action          string   `json:"action"`
		RuleID          int64    `json:"rule_id"`
		Name            string   `json:"name"`
		RuleType        string   `json:"rule_type"`
		TriggerKind     string   `json:"trigger_kind"`
		SkillName       string   `json:"skill_name"`
		ScheduleCron    string   `json:"schedule_cron"`
		Timezone        string   `json:"timezone"`
		PromptTemplate  string   `json:"prompt_template"`
		Keywords        []string `json:"keywords"`
		TargetChannel   string   `json:"target_channel"`
		CooldownMinutes int      `json:"cooldown_minutes"`
		Enabled         *bool    `json:"enabled"`
		Limit           int      `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", nil, fmt.Errorf("%w: invalid arguments: %v", domain.ErrInvalidInput, err)
	}
	// rawFields 用于区分字段未提供与显式传入空值（清空）两种语义。
	rawFields := map[string]json.RawMessage{}
	_ = json.Unmarshal([]byte(rawArgs), &rawFields)
	_, hasKeywords := rawFields["keywords"]
	_, hasTargetChannel := rawFields["target_channel"]
	auth := CurrentAuth{Authenticated: true, User: domain.User{ID: userID}}
	action := strings.ToLower(strings.TrimSpace(args.Action))

	switch action {
	case "list":
		listed, err := s.ListRules(ctx, auth)
		if err != nil {
			return "", nil, err
		}
		if len(listed.Rules) == 0 {
			return "当前没有配置任何主动推送规则。", map[string]any{"rules": listed.Rules, "recent_runs": listed.RecentRuns}, nil
		}
		latestRunByRule := map[int64]AgentProactiveRunResponse{}
		for _, run := range listed.RecentRuns {
			if _, exists := latestRunByRule[run.RuleID]; !exists {
				latestRunByRule[run.RuleID] = run
			}
		}
		var b strings.Builder
		fmt.Fprintf(&b, "当前共有 %d 条主动推送规则：\n", len(listed.Rules))
		for _, r := range listed.Rules {
			state := "启用"
			if !r.Enabled {
				state = "暂停"
			}
			line := fmt.Sprintf("- #%d 「%s」[%s | %s | skill=%s | %s] 下次=%s 最近状态=%s",
				r.ID, r.Name, state, r.TriggerKind, r.SkillName, r.ScheduleCron, r.NextRunAt, firstNonEmptyString(r.LastStatus, "未执行"))
			if r.LastRunAt != "" {
				line += " 时间=" + r.LastRunAt
			}
			if lastRun, ok := latestRunByRule[r.ID]; ok {
				if durMS := proactiveRunDurationMS(lastRun); durMS > 0 {
					line += fmt.Sprintf(" 耗时=%dms", durMS)
				}
				if summary := safeSummary(firstNonEmptyString(r.LastSummary, lastRun.Summary), 120); summary != "" {
					line += " 摘要=" + summary
				}
				if errMsg := safeSummary(lastRun.ErrorMessage, 120); errMsg != "" {
					line += " 错误=" + errMsg
				}
			} else if summary := safeSummary(r.LastSummary, 120); summary != "" {
				line += " 摘要=" + summary
			}
			b.WriteString(line + "\n")
		}
		return b.String(), map[string]any{"rules": listed.Rules, "recent_runs": listed.RecentRuns}, nil

	case "runs":
		listed, err := s.ListRules(ctx, auth)
		if err != nil {
			return "", nil, err
		}
		ruleNames := map[int64]string{}
		for _, r := range listed.Rules {
			ruleNames[r.ID] = r.Name
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 10
		}
		if limit > 30 {
			limit = 30
		}
		filtered := make([]AgentProactiveRunResponse, 0, min(limit, len(listed.RecentRuns)))
		for _, run := range listed.RecentRuns {
			if args.RuleID > 0 && run.RuleID != args.RuleID {
				continue
			}
			filtered = append(filtered, run)
			if len(filtered) >= limit {
				break
			}
		}
		if len(filtered) == 0 {
			return "暂无匹配的主动规则执行记录。", map[string]any{"runs": filtered}, nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "最近 %d 条主动规则执行明细：\n", len(filtered))
		for _, run := range filtered {
			line := fmt.Sprintf("- run#%d 规则#%d「%s」[%s | %s] 开始=%s",
				run.ID, run.RuleID, firstNonEmptyString(ruleNames[run.RuleID], "未知规则"), run.TriggerKind, run.Status, run.CreatedAt)
			if durMS := proactiveRunDurationMS(run); durMS > 0 {
				line += fmt.Sprintf(" 耗时=%dms", durMS)
			}
			if run.TurnID > 0 {
				line += fmt.Sprintf(" turn=%d", run.TurnID)
			}
			if summary := safeSummary(run.Summary, 160); summary != "" {
				line += " 摘要=" + summary
			}
			if errMsg := safeSummary(run.ErrorMessage, 160); errMsg != "" {
				line += " 错误=" + errMsg
			}
			b.WriteString(line + "\n")
		}
		return b.String(), map[string]any{"runs": filtered}, nil

	case "create":
		created, err := s.CreateRule(ctx, auth, CreateAgentProactiveRuleInput{
			Name:            args.Name,
			RuleType:        args.RuleType,
			TriggerKind:     args.TriggerKind,
			SkillName:       args.SkillName,
			ScheduleCron:    args.ScheduleCron,
			Timezone:        args.Timezone,
			PromptTemplate:  args.PromptTemplate,
			Keywords:        args.Keywords,
			TargetChannel:   args.TargetChannel,
			CooldownMinutes: args.CooldownMinutes,
			Enabled:         args.Enabled,
		})
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("已创建主动规则 #%d 「%s」（%s，skill=%s，下次触发：%s）。", created.ID, created.Name, created.ScheduleCron, created.SkillName, created.NextRunAt), map[string]any{"rule": created}, nil

	case "toggle":
		if args.RuleID < 1 {
			return "", nil, fmt.Errorf("%w: rule_id is required for toggle", domain.ErrInvalidInput)
		}
		enabled := true
		if args.Enabled != nil {
			enabled = *args.Enabled
		}
		updated, err := s.UpdateRule(ctx, auth, args.RuleID, UpdateAgentProactiveRuleInput{Enabled: &enabled})
		if err != nil {
			return "", nil, err
		}
		state := "已启用"
		if !updated.Enabled {
			state = "已暂停"
		}
		return fmt.Sprintf("主动规则 #%d 「%s」%s。", updated.ID, updated.Name, state), map[string]any{"rule": updated}, nil

	case "delete":
		if args.RuleID < 1 {
			return "", nil, fmt.Errorf("%w: rule_id is required for delete", domain.ErrInvalidInput)
		}
		if err := s.DeleteRule(ctx, auth, args.RuleID); err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("已删除主动规则 #%d。", args.RuleID), map[string]any{"deleted_rule_id": args.RuleID}, nil

	case "update":
		if args.RuleID < 1 {
			return "", nil, fmt.Errorf("%w: rule_id is required for update", domain.ErrInvalidInput)
		}
		upInput := UpdateAgentProactiveRuleInput{Enabled: args.Enabled}
		if strings.TrimSpace(args.Name) != "" {
			v := args.Name
			upInput.Name = &v
		}
		if strings.TrimSpace(args.RuleType) != "" {
			v := args.RuleType
			upInput.RuleType = &v
		}
		if strings.TrimSpace(args.TriggerKind) != "" {
			v := args.TriggerKind
			upInput.TriggerKind = &v
		}
		if strings.TrimSpace(args.SkillName) != "" {
			v := args.SkillName
			upInput.SkillName = &v
		}
		if strings.TrimSpace(args.ScheduleCron) != "" {
			v := args.ScheduleCron
			upInput.ScheduleCron = &v
		}
		if strings.TrimSpace(args.Timezone) != "" {
			v := args.Timezone
			upInput.Timezone = &v
		}
		if strings.TrimSpace(args.PromptTemplate) != "" {
			v := args.PromptTemplate
			upInput.PromptTemplate = &v
		}
		if hasTargetChannel {
			v := strings.TrimSpace(args.TargetChannel)
			upInput.TargetChannel = &v
		}
		if hasKeywords {
			upInput.Keywords = args.Keywords
			upInput.KeywordsSet = true
		}
		if args.CooldownMinutes > 0 {
			v := args.CooldownMinutes
			upInput.CooldownMinutes = &v
		}
		updated, err := s.UpdateRule(ctx, auth, args.RuleID, upInput)
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("已更新主动规则 #%d 「%s」（cron=%s，target_channel=%s，下次触发=%s）。", updated.ID, updated.Name, updated.ScheduleCron, defaultString(updated.TargetChannel, "自动解析"), updated.NextRunAt), map[string]any{"rule": updated}, nil

	case "run_now":
		if args.RuleID < 1 {
			return "", nil, fmt.Errorf("%w: rule_id is required for run_now", domain.ErrInvalidInput)
		}
		// 避免在活跃主会话 turn 内同步调用 RunRuleNow 导致与 Pi sessionLocks 发生自死锁。
		if isInsideActiveAgentTurn(ctx) {
			rule, err := s.store.GetAgentProactiveRule(ctx, userID, args.RuleID)
			if err != nil {
				return "", nil, err
			}
			go func(r domain.AgentProactiveRule) {
				bgCtx, cancel := context.WithTimeout(context.Background(), 450*time.Second)
				defer cancel()
				_ = s.executeRule(bgCtx, r, "manual", nil, false)
			}(rule)
			return fmt.Sprintf("已将主动规则 #%d 「%s」排入后台立即执行（为避免阻塞当前对话，将在本轮回复完成后自动运行并推送）。", rule.ID, rule.Name), map[string]any{
				"queued":    true,
				"rule_id":   rule.ID,
				"rule_name": rule.Name,
			}, nil
		}
		run, err := s.RunRuleNow(ctx, auth, args.RuleID)
		if err != nil {
			return "", nil, err
		}
		msg := fmt.Sprintf("已触发主动规则 #%d：状态=%s", args.RuleID, run.Status)
		if run.SlackChannel != "" {
			msg += fmt.Sprintf("，频道=%s", run.SlackChannel)
		}
		if run.ErrorMessage != "" {
			msg += fmt.Sprintf("，失败原因=%s", safeSummary(run.ErrorMessage, 240))
		}
		if run.Summary != "" {
			msg += fmt.Sprintf("，摘要=%s", safeSummary(run.Summary, 200))
		}
		return msg, map[string]any{"run": run}, nil

	default:
		return "", nil, fmt.Errorf("%w: unsupported action %q", domain.ErrInvalidInput, args.Action)
	}
}

func (s *AgentProactiveService) normalizeNewRule(userID int64, input CreateAgentProactiveRuleInput, now time.Time) (domain.AgentProactiveRule, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return domain.AgentProactiveRule{}, fmt.Errorf("%w: rule name is required", domain.ErrInvalidInput)
	}
	ruleType, err := normalizeProactiveRuleType(input.RuleType)
	if err != nil {
		return domain.AgentProactiveRule{}, err
	}
	triggerKind, err := normalizeProactiveTriggerKind(input.TriggerKind)
	if err != nil {
		return domain.AgentProactiveRule{}, err
	}
	tz, err := normalizeProactiveTimezone(input.Timezone)
	if err != nil {
		return domain.AgentProactiveRule{}, err
	}
	skillName := normalizeProactiveSkillName(input.SkillName, ruleType)
	scheduleCron := strings.TrimSpace(input.ScheduleCron)
	if triggerKind == domain.AgentProactiveTriggerSchedule && scheduleCron == "" {
		if ruleType == domain.AgentProactiveRuleTypeDailyDigest {
			scheduleCron = "0 8 * * *"
		} else {
			scheduleCron = "every:2h"
		}
	}
	keywords := sanitizeProactiveKeywords(input.Keywords)
	if triggerKind == domain.AgentProactiveTriggerEvent && len(keywords) == 0 {
		return domain.AgentProactiveRule{}, fmt.Errorf("%w: keywords are required for event rules", domain.ErrInvalidInput)
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	var nextRunAt *time.Time
	if triggerKind == domain.AgentProactiveTriggerSchedule && enabled {
		next, err := NextProactiveRunTime(scheduleCron, tz, now)
		if err != nil {
			return domain.AgentProactiveRule{}, err
		}
		nextRunAt = &next
	}
	return domain.AgentProactiveRule{
		UserID:          userID,
		Name:            name,
		RuleType:        ruleType,
		TriggerKind:     triggerKind,
		SkillName:       skillName,
		ScheduleCron:    scheduleCron,
		Timezone:        tz,
		PromptTemplate:  strings.TrimSpace(input.PromptTemplate),
		Keywords:        keywords,
		TargetChannel:   strings.TrimSpace(input.TargetChannel),
		CooldownMinutes: clampCooldown(input.CooldownMinutes),
		Enabled:         enabled,
		NextRunAt:       nextRunAt,
		CreatedAt:       now,
		UpdatedAt:       now,
	}, nil
}

func normalizeProactiveRuleType(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", domain.AgentProactiveRuleTypeTopicWatch:
		return domain.AgentProactiveRuleTypeTopicWatch, nil
	case domain.AgentProactiveRuleTypeDailyDigest:
		return domain.AgentProactiveRuleTypeDailyDigest, nil
	case domain.AgentProactiveRuleTypeCustomPrompt:
		return domain.AgentProactiveRuleTypeCustomPrompt, nil
	default:
		return "", fmt.Errorf("%w: unsupported rule_type %q", domain.ErrInvalidInput, raw)
	}
}

func normalizeProactiveTriggerKind(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", domain.AgentProactiveTriggerSchedule:
		return domain.AgentProactiveTriggerSchedule, nil
	case domain.AgentProactiveTriggerEvent:
		return domain.AgentProactiveTriggerEvent, nil
	default:
		return "", fmt.Errorf("%w: unsupported trigger_kind %q", domain.ErrInvalidInput, raw)
	}
}

func normalizeProactiveSkillName(raw, ruleType string) string {
	name := strings.TrimSpace(raw)
	if name != "" && proactiveSkillSlugPattern.MatchString(name) {
		return name
	}
	if ruleType == domain.AgentProactiveRuleTypeDailyDigest {
		return "daily-digest"
	}
	return "proactive-watch"
}

func sanitizeProactiveKeywords(keywords []string) []string {
	out := make([]string, 0, len(keywords))
	seen := map[string]struct{}{}
	for _, kw := range keywords {
		trimmed := strings.TrimSpace(kw)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if _, ok := seen[lower]; ok {
			continue
		}
		seen[lower] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func clampCooldown(minutes int) int {
	if minutes <= 0 {
		return 60
	}
	if minutes > 10080 {
		return 10080
	}
	return minutes
}

func buildProactiveRulePrompt(rule domain.AgentProactiveRule, triggerKind string, matchedItems []domain.Item) string {
	var b strings.Builder
	fmt.Fprintf(&b, "主动推送任务「%s」（规则类型=%s，触发方式=%s）。\n", rule.Name, rule.RuleType, triggerKind)
	if len(matchedItems) > 0 {
		b.WriteString("关键词已初步命中以下最近入库条目：\n")
		for i, item := range matchedItems {
			if i >= 8 {
				break
			}
			fmt.Fprintf(&b, "%d. %s [%s] %s\n", i+1, item.Title, item.SourceName, item.URL)
		}
	}
	if rule.PromptTemplate != "" {
		fmt.Fprintf(&b, "用户补充要求：%s\n", rule.PromptTemplate)
	}
	if rule.RuleType == domain.AgentProactiveRuleTypeDailyDigest {
		b.WriteString("请生成今日订阅精选日报；若过去 24 小时确无新订阅条目，请输出 NO_PUSH: 过去 24 小时无新条目。")
	} else {
		b.WriteString("请用工具核查最新资讯与历史记忆，仅当发现真正值得提醒用户的新变化时输出简明 Slack 简报；否则只回复一行 NO_PUSH: <简短原因>。")
	}
	return b.String()
}

func formatProactiveSlackBrief(rule domain.AgentProactiveRule, reply string) string {
	header := fmt.Sprintf("*[%s]*\n", rule.Name)
	return header + strings.TrimSpace(reply)
}

func accumulateDueResult(res *AgentProactiveDueResult, status string) {
	switch status {
	case domain.AgentProactiveRunStatusPushed:
		res.PushedCount++
	case domain.AgentProactiveRunStatusSkippedNoPush:
		res.NoPushCount++
	case domain.AgentProactiveRunStatusDeferredQuietHours, domain.AgentProactiveRunStatusSkippedCooldown:
		res.DeferredCount++
	case domain.AgentProactiveRunStatusFailed:
		res.FailedCount++
	}
}

func agentProactiveRuleResponse(rule domain.AgentProactiveRule) AgentProactiveRuleResponse {
	return AgentProactiveRuleResponse{
		ID:              rule.ID,
		Name:            rule.Name,
		RuleType:        rule.RuleType,
		TriggerKind:     rule.TriggerKind,
		SkillName:       rule.SkillName,
		ScheduleCron:    rule.ScheduleCron,
		Timezone:        rule.Timezone,
		PromptTemplate:  rule.PromptTemplate,
		Keywords:        append([]string{}, rule.Keywords...),
		TargetChannel:   rule.TargetChannel,
		CooldownMinutes: rule.CooldownMinutes,
		Enabled:         rule.Enabled,
		NextRunAt:       formatOptionalTime(rule.NextRunAt),
		LastRunAt:       formatOptionalTime(rule.LastRunAt),
		LastPushedAt:    formatOptionalTime(rule.LastPushedAt),
		LastStatus:      rule.LastStatus,
		LastSummary:     rule.LastSummary,
		CreatedAt:       formatOptionalTime(&rule.CreatedAt),
		UpdatedAt:       formatOptionalTime(&rule.UpdatedAt),
	}
}

func agentProactiveRunResponse(run domain.AgentProactiveRun) AgentProactiveRunResponse {
	return AgentProactiveRunResponse{
		ID:           run.ID,
		RuleID:       run.RuleID,
		TriggerKind:  run.TriggerKind,
		Status:       run.Status,
		TurnID:       run.TurnID,
		SlackChannel: run.SlackChannel,
		SlackTS:      run.SlackTS,
		Summary:      run.Summary,
		ErrorMessage: run.ErrorMessage,
		CreatedAt:    formatOptionalTime(&run.CreatedAt),
		CompletedAt:  formatOptionalTime(run.CompletedAt),
	}
}

func proactiveRunDurationMS(run AgentProactiveRunResponse) int64 {
	if run.CreatedAt == "" || run.CompletedAt == "" {
		return 0
	}
	start, err1 := time.Parse(time.RFC3339, run.CreatedAt)
	end, err2 := time.Parse(time.RFC3339, run.CompletedAt)
	if err1 != nil || err2 != nil || !end.After(start) {
		return 0
	}
	return end.Sub(start).Milliseconds()
}

func isNonRetryableProactiveChannelError(errMsg string) bool {
	lower := strings.ToLower(strings.TrimSpace(errMsg))
	if lower == "" {
		return false
	}
	for _, marker := range []string{
		"prepare failed",
		"session timeout",
		"ret=-2",
		"ret=-14",
		"未绑定",
		"not configured",
		"slack_unavailable",
		"invalid_auth",
		"token_revoked",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
