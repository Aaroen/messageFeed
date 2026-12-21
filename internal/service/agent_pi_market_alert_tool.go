package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"messagefeed/internal/domain"
)

type AgentMarketAlertManager interface {
	HandleToolCall(ctx context.Context, userID int64, rawArgs string) (string, map[string]any, error)
}

func (s *AgentConversationService) executeMarketAlertManage(ctx context.Context, userID int64, rawArgs string) (ExecuteInternalToolResult, error) {
	if s == nil || s.marketAlertService == nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolMarketAlertManage,
			Capability: "market.manage_alerts",
			Content:    "行情告警服务当前未启用。",
			Error:      "market alert service unavailable",
		}, nil
	}
	text, structured, err := s.marketAlertService.HandleToolCall(ctx, userID, rawArgs)
	if err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolMarketAlertManage,
			Capability: "market.manage_alerts",
			Content:    "行情告警操作失败: " + err.Error(),
			Error:      err.Error(),
		}, nil
	}
	return ExecuteInternalToolResult{
		OK:                true,
		Tool:              PiToolMarketAlertManage,
		Capability:        "market.manage_alerts",
		Content:           text,
		StructuredContent: structured,
	}, nil
}

type marketAlertToolArgs struct {
	Action          string   `json:"action"`
	ID              int64    `json:"id"`
	Name            *string  `json:"name"`
	Symbol          *string  `json:"symbol"`
	ConditionType   *string  `json:"condition_type"`
	Threshold       *float64 `json:"threshold"`
	StepPct         *float64 `json:"step_pct"`
	Hysteresis      *float64 `json:"hysteresis"`
	CooldownMinutes *int     `json:"cooldown_minutes"`
	ActionMode      *string  `json:"action_mode"`
	PromptTemplate  *string  `json:"prompt_template"`
	Enabled         *bool    `json:"enabled"`
}

func (s *MarketWatcherService) HandleToolCall(ctx context.Context, userID int64, rawArgs string) (string, map[string]any, error) {
	if s == nil {
		return "", nil, domain.NewAppError(domain.ErrorKindUnavailable, "market_watcher_unavailable", "market watcher service is unavailable", "service.market_watcher.tool", true, nil)
	}
	var args marketAlertToolArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", nil, fmt.Errorf("%w: invalid arguments: %v", domain.ErrInvalidInput, err)
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	switch action {
	case "list":
		rules, err := s.ListRules(ctx, userID, 100)
		if err != nil {
			return "", nil, err
		}
		if len(rules) == 0 {
			return "当前没有行情告警规则。", map[string]any{"rules": []any{}}, nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "当前共有 %d 条行情告警规则：\n", len(rules))
		for _, rule := range rules {
			fmt.Fprintf(&b, "- id=%d 名称=%s 标的=%s 条件=%s 阈值=%g 档位步长=%g 冷却=%d分钟 模式=%s 启用=%v 已触发=%d次\n",
				rule.ID, rule.Name, rule.Symbol, rule.ConditionType, rule.Threshold, rule.StepPct,
				rule.CooldownMinutes, rule.ActionMode, rule.Enabled, rule.TriggerCount)
		}
		return strings.TrimSpace(b.String()), map[string]any{"rules": rules}, nil
	case "create":
		if args.Symbol == nil || strings.TrimSpace(*args.Symbol) == "" {
			return "", nil, fmt.Errorf("%w: symbol is required", domain.ErrInvalidInput)
		}
		if args.ConditionType == nil || strings.TrimSpace(*args.ConditionType) == "" {
			return "", nil, fmt.Errorf("%w: condition_type is required", domain.ErrInvalidInput)
		}
		if args.Threshold == nil {
			return "", nil, fmt.Errorf("%w: threshold is required", domain.ErrInvalidInput)
		}
		input := CreateMarketAlertRuleInput{
			Name:            derefString(args.Name),
			Symbol:          *args.Symbol,
			ConditionType:   *args.ConditionType,
			Threshold:       *args.Threshold,
			Hysteresis:      args.Hysteresis,
			CooldownMinutes: args.CooldownMinutes,
			ActionMode:      derefString(args.ActionMode),
			PromptTemplate:  derefString(args.PromptTemplate),
			Enabled:         args.Enabled,
		}
		if args.StepPct != nil {
			input.StepPct = *args.StepPct
		}
		rule, err := s.CreateRule(ctx, userID, input)
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("已创建行情告警规则「%s」：%s %s 阈值 %g，模式 %s，冷却 %d 分钟。",
				marketAlertDisplayName(rule), rule.Symbol, rule.ConditionType, rule.Threshold, rule.ActionMode, rule.CooldownMinutes),
			map[string]any{"rule": rule}, nil
	case "update":
		if args.ID < 1 {
			return "", nil, fmt.Errorf("%w: id is required", domain.ErrInvalidInput)
		}
		input := UpdateMarketAlertRuleInput{
			Name:            args.Name,
			Symbol:          args.Symbol,
			ConditionType:   args.ConditionType,
			Threshold:       args.Threshold,
			StepPct:         args.StepPct,
			Hysteresis:      args.Hysteresis,
			CooldownMinutes: args.CooldownMinutes,
			ActionMode:      args.ActionMode,
			PromptTemplate:  args.PromptTemplate,
			Enabled:         args.Enabled,
		}
		rule, err := s.UpdateRule(ctx, userID, args.ID, input)
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("已更新行情告警规则「%s」（id=%d）：%s %s 阈值 %g，模式 %s，启用=%v。",
				marketAlertDisplayName(rule), rule.ID, rule.Symbol, rule.ConditionType, rule.Threshold, rule.ActionMode, rule.Enabled),
			map[string]any{"rule": rule}, nil
	case "toggle":
		if args.ID < 1 {
			return "", nil, fmt.Errorf("%w: id is required", domain.ErrInvalidInput)
		}
		target := false
		if args.Enabled != nil {
			target = *args.Enabled
		} else {
			existing, err := s.GetRule(ctx, userID, args.ID)
			if err != nil {
				return "", nil, err
			}
			target = !existing.Enabled
		}
		rule, err := s.UpdateRuleEnabled(ctx, userID, args.ID, target)
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("行情告警规则「%s」（id=%d）已%s。", marketAlertDisplayName(rule), rule.ID, map[bool]string{true: "启用", false: "停用"}[rule.Enabled]),
			map[string]any{"rule": rule}, nil
	case "delete":
		if args.ID < 1 {
			return "", nil, fmt.Errorf("%w: id is required", domain.ErrInvalidInput)
		}
		if err := s.DeleteRule(ctx, userID, args.ID); err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("已删除行情告警规则 id=%d。", args.ID), map[string]any{"deleted_rule_id": args.ID}, nil
	default:
		return "", nil, fmt.Errorf("%w: unsupported action %q", domain.ErrInvalidInput, args.Action)
	}
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
