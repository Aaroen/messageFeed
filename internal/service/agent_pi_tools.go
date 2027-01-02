package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"messagefeed/internal/agent"
	"messagefeed/internal/domain"
)

type activeAgentTurnContextKey struct{}

// internalToolTimeoutOverride 仅用于单元测试覆盖默认工具超时，生产环境保持为 0。
var internalToolTimeoutOverride time.Duration

func withActiveAgentTurn(ctx context.Context, turnID int64) context.Context {
	if turnID <= 0 {
		return ctx
	}
	return context.WithValue(ctx, activeAgentTurnContextKey{}, turnID)
}

func isInsideActiveAgentTurn(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	turnID, ok := ctx.Value(activeAgentTurnContextKey{}).(int64)
	return ok && turnID > 0
}

func resolveInternalToolTimeout(toolName string) time.Duration {
	if internalToolTimeoutOverride > 0 {
		return internalToolTimeoutOverride
	}
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case PiToolSourceRefresh:
		return 42 * time.Second
	case PiToolWebSearch, PiToolWebExtract, PiToolMarketFundamentals:
		return 32 * time.Second
	case PiToolKeenableSearch, PiToolKeenableFetch:
		return 42 * time.Second
	default:
		return 28 * time.Second
	}
}

func normalizeToolTimeoutResult(
	toolName string,
	capabilityKey string,
	timeout time.Duration,
	res ExecuteInternalToolResult,
	err error,
	toolCtx context.Context,
	parentCtx context.Context,
) (ExecuteInternalToolResult, error) {
	parentAlive := parentCtx == nil || parentCtx.Err() == nil
	timedOut := parentAlive && (errors.Is(err, context.DeadlineExceeded) || (toolCtx != nil && errors.Is(toolCtx.Err(), context.DeadlineExceeded)))
	if timedOut {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       toolName,
			Capability: capabilityKey,
			Content:    fmt.Sprintf("工具 %s 执行超时（超过 %s），已自动中止。", toolName, timeout.Round(time.Second)),
			Error:      "tool_timeout",
		}, nil
	}
	return res, err
}

const (
	PiToolFeedRecent         = "feed_recent"
	PiToolSourceLatest       = "source_latest"
	PiToolItemGet            = "item_get"
	PiToolSourceRefresh      = "source_refresh"
	PiToolHistoryQuery       = "history_query"
	PiToolMemoryRecall       = "memory_recall"
	PiToolWebSearch          = "web_search"
	PiToolWebExtract         = "web_extract"
	PiToolKeenableSearch     = "keenable_search"
	PiToolKeenableFetch      = "keenable_fetch"
	PiToolProactiveRules     = "proactive_rules_manage"
	PiToolSourceManage       = "source_manage"
	PiToolMCPManage          = "mcp_manage"
	PiToolItemFavorite       = "item_favorite"
	PiToolNoteExport         = "note_export_markdown"
	PiToolNotificationSend   = "notification_send"
	PiToolSlackManage        = "slack_manage"
	PiToolMarketQuote        = "market_quote"
	PiToolMarketHistory      = "market_history"
	PiToolMarketFundamentals = "market_fundamentals"
	PiToolMarketMacro        = "market_macro"
	PiToolMarketAlertManage  = "market_alert_manage"
	PiToolEventResearchGet   = "event_research_get"
	PiToolEventWatchManage   = "event_watch_manage"
	PiToolRenderChart        = "render_chart"
)

type AgentProactiveRuleManager interface {
	HandleToolCall(ctx context.Context, userID int64, rawArgs string) (string, map[string]any, error)
}

type AgentEventWatchToolManager interface {
	HandleResearchGetToolCall(ctx context.Context, userID int64, rawArgs string) (string, map[string]any, error)
	HandleWatchManageToolCall(ctx context.Context, userID int64, rawArgs string) (string, map[string]any, error)
}

type piToolMapping struct {
	PiName        string
	CapabilityKey string
}

var phase1PiToolMappings = []piToolMapping{
	{PiName: PiToolFeedRecent, CapabilityKey: "feed.query_recent_items"},
	{PiName: PiToolSourceLatest, CapabilityKey: "source.query_latest_items"},
	{PiName: PiToolItemGet, CapabilityKey: "item.get_full_text"},
	{PiName: PiToolSourceRefresh, CapabilityKey: "source.refresh"},
	{PiName: PiToolHistoryQuery, CapabilityKey: "conversation.query_history"},
	{PiName: PiToolMemoryRecall, CapabilityKey: "memory.fact_recall"},
	{PiName: PiToolWebSearch, CapabilityKey: "web.search"},
	{PiName: PiToolWebExtract, CapabilityKey: "web.extract_page"},
	{PiName: PiToolKeenableSearch, CapabilityKey: "keenable.search"},
	{PiName: PiToolKeenableFetch, CapabilityKey: "keenable.fetch"},
	{PiName: PiToolProactiveRules, CapabilityKey: "agent.proactive_rules"},
	{PiName: PiToolSourceManage, CapabilityKey: "source.manage_subscription"},
	{PiName: PiToolMCPManage, CapabilityKey: "mcp.manage"},
	{PiName: PiToolItemFavorite, CapabilityKey: "item.set_favorite"},
	{PiName: PiToolNoteExport, CapabilityKey: "note.export_markdown"},
	{PiName: PiToolNotificationSend, CapabilityKey: "notification.send_message"},
	{PiName: PiToolSlackManage, CapabilityKey: "slack.manage"},
	{PiName: PiToolMarketQuote, CapabilityKey: "market.get_quote"},
	{PiName: PiToolMarketHistory, CapabilityKey: "market.get_history"},
	{PiName: PiToolMarketFundamentals, CapabilityKey: "market.get_fundamentals"},
	{PiName: PiToolMarketMacro, CapabilityKey: "market.get_macro"},
	{PiName: PiToolMarketAlertManage, CapabilityKey: "market.manage_alerts"},
	{PiName: PiToolEventResearchGet, CapabilityKey: "event.research_get"},
	{PiName: PiToolEventWatchManage, CapabilityKey: "event.watch_manage"},
	{PiName: PiToolRenderChart, CapabilityKey: "chart.render"},
}

type ExecuteInternalToolInput struct {
	UserID          int64           `json:"user_id"`
	SessionID       int64           `json:"session_id"`
	TurnID          int64           `json:"turn_id"`
	ControllerRunID int64           `json:"controller_run_id"`
	CallID          string          `json:"call_id"`
	Tool            string          `json:"tool"`
	Arguments       json.RawMessage `json:"arguments"`
	Message         string          `json:"message"`
	RequestID       string          `json:"request_id"`
	TraceID         string          `json:"trace_id"`
	Provider        string          `json:"provider"`
	ExternalUserID  string          `json:"external_user_id"`
	ChatID          string          `json:"chat_id"`
	ThreadTS        string          `json:"thread_ts"`
}

type ExecuteInternalToolResult struct {
	OK                bool                     `json:"ok"`
	Tool              string                   `json:"tool"`
	Capability        string                   `json:"capability"`
	Content           string                   `json:"content"`
	StructuredContent map[string]any           `json:"structured_content,omitempty"`
	Images            []domain.AgentImageInput `json:"images,omitempty"`
	Error             string                   `json:"error,omitempty"`
}

func resolvePhase1PiToolCapability(toolName string) (piToolMapping, bool) {
	normalized := strings.ToLower(strings.TrimSpace(toolName))
	for _, mapping := range phase1PiToolMappings {
		if normalized == mapping.PiName || normalized == mapping.CapabilityKey {
			return mapping, true
		}
	}
	return piToolMapping{}, false
}

func piPhase1ToolsForSearchStatus(webSearchMode string, status userSearchBackendStatus) []string {
	tools := []string{
		PiToolFeedRecent,
		PiToolSourceLatest,
		PiToolItemGet,
		PiToolSourceRefresh,
		PiToolHistoryQuery,
		PiToolMemoryRecall,
		PiToolMarketQuote,
		PiToolMarketHistory,
		PiToolMarketFundamentals,
		PiToolMarketMacro,
	}
	if !strings.EqualFold(strings.TrimSpace(webSearchMode), "off") {
		if status.KeenableRegistered {
			tools = append(tools, PiToolKeenableSearch, PiToolKeenableFetch, PiToolWebSearch, PiToolWebExtract)
		} else {
			tools = append(tools, PiToolWebSearch, PiToolWebExtract)
		}
	}
	return tools
}

// isOwner 在未注入判定函数或判定出错时返回 false，确保仅 owner 可用的能力默认关闭。
func (s *AgentConversationService) isOwner(ctx context.Context, userID int64) bool {
	if s == nil || s.ownerChecker == nil || userID < 1 {
		return false
	}
	ok, err := s.ownerChecker(ctx, userID)
	if err != nil {
		return false
	}
	return ok
}

func piInteractiveToolsForWebSearchMode(webSearchMode string, includeProactive bool, isOwner bool) []string {
	return piInteractiveToolsForSearchStatus(webSearchMode, includeProactive, isOwner, userSearchBackendStatus{})
}

func piInteractiveToolsForSearchStatus(webSearchMode string, includeProactive bool, isOwner bool, status userSearchBackendStatus) []string {
	tools := piPhase1ToolsForSearchStatus(webSearchMode, status)
	if includeProactive {
		tools = append(tools, PiToolProactiveRules)
	}
	tools = append(tools, PiToolSourceManage)
	if isOwner {
		tools = append(tools, PiToolMCPManage)
	}
	tools = append(tools, PiToolItemFavorite, PiToolNoteExport, PiToolNotificationSend, PiToolSlackManage, PiToolRenderChart, PiToolEventResearchGet, PiToolEventWatchManage, PiToolMarketAlertManage)
	return tools
}

// recordDirectPiToolRun 为直连 Pi 工具补齐与 agentRunRecordingExecutor 一致的工具调用记录。
func (s *AgentConversationService) recordDirectPiToolRun(
	ctx context.Context,
	input ExecuteInternalToolInput,
	capability agent.Capability,
	rawArgs string,
	execute func() (ExecuteInternalToolResult, error),
) (ExecuteInternalToolResult, error) {
	if s.runManager == nil || input.SessionID < 1 || input.TurnID < 1 {
		return execute()
	}
	executor := s.agentCapabilityExecutor()
	run, runErr := executor.createExecutorRun(ctx, input.ControllerRunID, input.SessionID, input.TurnID, capability, domain.AgentJSON{
		"message":        safeSummary(input.Message, 500),
		"capability_key": capability.Key,
		"tool_call_id":   strings.TrimSpace(input.CallID),
		"tool_arguments": safeSummary(rawArgs, 1000),
	})
	if runErr != nil {
		return ExecuteInternalToolResult{}, runErr
	}
	result, toolErr := execute()
	recordCtx, recordCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer recordCancel()
	if toolErr != nil {
		return ExecuteInternalToolResult{}, executor.failExecutorRun(recordCtx, run, toolErr)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		timeoutErr := ctx.Err()
		result.OK = false
		if strings.TrimSpace(result.Error) == "" {
			result.Error = "tool_timeout"
		}
		_ = executor.failExecutorRun(recordCtx, run, timeoutErr)
		return result, timeoutErr
	}
	status := "succeeded"
	var executionErr error
	if !result.OK {
		status = "failed"
		executionErr = errors.New(result.Error)
	}
	observation := agent.CapabilityObservation{
		Capability: capability.Key,
		Status:     status,
		Summary:    result.Content,
	}
	if _, recordErr := executor.recordExecutorResult(recordCtx, run, capability.Key, rawArgs, observation, result.Content, executionErr); recordErr != nil {
		return ExecuteInternalToolResult{}, executor.failExecutorRun(recordCtx, run, recordErr)
	}
	return result, nil
}

func (s *AgentConversationService) ExecuteInternalTool(ctx context.Context, input ExecuteInternalToolInput) (ExecuteInternalToolResult, error) {
	if s == nil {
		return ExecuteInternalToolResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_service_unavailable", "agent service is unavailable", "service.agent_pi_tools.execute", true, nil)
	}
	if input.UserID < 1 {
		return ExecuteInternalToolResult{}, fmt.Errorf("%w: user_id is required", domain.ErrInvalidInput)
	}
	mapping, allowed := resolvePhase1PiToolCapability(input.Tool)
	if !allowed {
		return ExecuteInternalToolResult{}, domain.NewAppError(domain.ErrorKindForbidden, "agent_internal_tool_forbidden", fmt.Sprintf("tool %q is not enabled in Phase 1", strings.TrimSpace(input.Tool)), "service.agent_pi_tools.execute", false, nil)
	}

	registry := s.capabilityRegistry
	if registry == nil {
		registry = agent.NewP0CapabilityRegistry()
	}
	capability, ok := registry.Get(mapping.CapabilityKey)
	if !ok {
		return ExecuteInternalToolResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_capability_missing", fmt.Sprintf("capability %q is not registered", mapping.CapabilityKey), "service.agent_pi_tools.execute", false, nil)
	}

	rawArgs := strings.TrimSpace(string(input.Arguments))
	if rawArgs == "" || rawArgs == "null" {
		rawArgs = "{}"
	}
	if err := capability.ValidateArguments(rawArgs); err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       mapping.PiName,
			Capability: capability.Key,
			Content:    "参数校验失败: " + err.Error(),
			Error:      err.Error(),
		}, nil
	}

	// 独立事件研究会话强制只读：拦截任何记忆写操作，防止后台研究污染用户长期记忆。
	if mapping.PiName == PiToolMemoryRecall && strings.EqualFold(strings.TrimSpace(input.Provider), "event_research") {
		var actionProbe struct {
			Action string `json:"action"`
		}
		_ = json.Unmarshal([]byte(rawArgs), &actionProbe)
		act := strings.ToLower(strings.TrimSpace(actionProbe.Action))
		if act != "" && act != "recall" && act != "list" {
			return ExecuteInternalToolResult{
				OK:         false,
				Tool:       mapping.PiName,
				Capability: capability.Key,
				Content:    "独立研究会话为只读模式，禁止新增或删除长期记忆。",
				Error:      "read_only_memory",
			}, nil
		}
	}

	toolTimeout := resolveInternalToolTimeout(mapping.PiName)
	toolCtx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	if input.TurnID > 0 {
		toolCtx = withActiveAgentTurn(toolCtx, input.TurnID)
	}

	var (
		directRes ExecuteInternalToolResult
		directErr error
	)
	switch mapping.PiName {
	case PiToolEventResearchGet:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeEventResearchGet(toolCtx, input.UserID, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolEventWatchManage:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeEventWatchManage(toolCtx, input.UserID, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolProactiveRules:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			if s.proactiveService == nil {
				return ExecuteInternalToolResult{
					OK:         false,
					Tool:       mapping.PiName,
					Capability: capability.Key,
					Content:    "主动引擎服务当前未启用。",
					Error:      "proactive service unavailable",
				}, nil
			}
			text, structured, toolErr := s.proactiveService.HandleToolCall(toolCtx, input.UserID, rawArgs)
			if toolErr != nil {
				return ExecuteInternalToolResult{
					OK:         false,
					Tool:       mapping.PiName,
					Capability: capability.Key,
					Content:    "规则操作失败: " + toolErr.Error(),
					Error:      toolErr.Error(),
				}, nil
			}
			return ExecuteInternalToolResult{
				OK:                true,
				Tool:              mapping.PiName,
				Capability:        capability.Key,
				Content:           text,
				StructuredContent: structured,
			}, nil
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolSourceRefresh:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeSourceRefresh(toolCtx, input, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolSourceManage:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeSourceManageApproval(toolCtx, input, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolMCPManage:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeMCPManage(toolCtx, input, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolItemFavorite:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeItemFavoriteApproval(toolCtx, input, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolNoteExport:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeNoteExportMarkdown(toolCtx, input, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolNotificationSend:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeNotificationSend(toolCtx, input, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolSlackManage:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeSlackManage(toolCtx, input, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolKeenableSearch:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeKeenableSearch(toolCtx, input, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolKeenableFetch:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeKeenableFetch(toolCtx, input, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolItemGet:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeItemGet(toolCtx, input, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolMarketQuote:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeMarketQuote(toolCtx, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolMarketHistory:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeMarketHistory(toolCtx, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolMarketFundamentals:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeMarketFundamentals(toolCtx, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolMarketMacro:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeMarketMacro(toolCtx, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolRenderChart:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeRenderChart(toolCtx, input, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	case PiToolMarketAlertManage:
		directRes, directErr = s.recordDirectPiToolRun(toolCtx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeMarketAlertManage(toolCtx, input.UserID, rawArgs)
		})
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, directRes, directErr, toolCtx, ctx)
	}

	provider := strings.TrimSpace(input.Provider)
	if provider == "" {
		provider = string(domain.AgentProviderWeb)
	}
	executor := s.agentCapabilityExecutor()
	res, err := executor.CallTool(toolCtx, agent.MCPCallToolInput{
		Capability:      capability,
		Tool:            capability.MCPDescriptor(),
		UserID:          input.UserID,
		SessionID:       input.SessionID,
		TurnID:          input.TurnID,
		ControllerRunID: input.ControllerRunID,
		Message:         strings.TrimSpace(input.Message),
		ExternalUserID:  strings.TrimSpace(input.ExternalUserID),
		Provider:        provider,
		ChatID:          strings.TrimSpace(input.ChatID),
		ThreadTS:        strings.TrimSpace(input.ThreadTS),
		CallID:          strings.TrimSpace(input.CallID),
		Name:            capability.Key,
		RawArguments:    rawArgs,
		RequestID:       strings.TrimSpace(input.RequestID),
		TraceID:         strings.TrimSpace(input.TraceID),
	})
	if err != nil {
		return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, ExecuteInternalToolResult{
			OK:         false,
			Tool:       mapping.PiName,
			Capability: capability.Key,
			Content:    "工具执行失败: " + err.Error(),
			Error:      err.Error(),
		}, nil, toolCtx, ctx)
	}

	parts := make([]string, 0, len(res.Result.Content))
	for _, item := range res.Result.Content {
		if text := strings.TrimSpace(item.Text); text != "" {
			parts = append(parts, text)
		}
	}
	joined := strings.Join(parts, "\n\n")
	errMsg := ""
	if res.Result.IsError {
		errMsg = joined
		if errMsg == "" {
			errMsg = "tool returned error"
		}
	}
	return normalizeToolTimeoutResult(mapping.PiName, capability.Key, toolTimeout, ExecuteInternalToolResult{
		OK:                !res.Result.IsError,
		Tool:              mapping.PiName,
		Capability:        capability.Key,
		Content:           joined,
		StructuredContent: res.Result.StructuredContent,
		Error:             errMsg,
	}, nil, toolCtx, ctx)
}
