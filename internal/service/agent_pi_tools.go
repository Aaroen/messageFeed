package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"messagefeed/internal/agent"
	"messagefeed/internal/domain"
)

const (
	PiToolFeedRecent         = "feed_recent"
	PiToolSourceLatest       = "source_latest"
	PiToolItemGet            = "item_get"
	PiToolSourceRefresh      = "source_refresh"
	PiToolHistoryQuery       = "history_query"
	PiToolMemoryRecall       = "memory_recall"
	PiToolWebSearch          = "web_search"
	PiToolWebExtract         = "web_extract"
	PiToolProactiveRules     = "proactive_rules_manage"
	PiToolSourceManage       = "source_manage"
	PiToolMCPManage          = "mcp_manage"
	PiToolItemFavorite       = "item_favorite"
	PiToolNoteExport         = "note_export_markdown"
	PiToolNotificationSend   = "notification_send"
	PiToolMarketQuote        = "market_quote"
	PiToolMarketHistory      = "market_history"
	PiToolMarketFundamentals = "market_fundamentals"
	PiToolMarketMacro        = "market_macro"
	PiToolEventResearchGet   = "event_research_get"
	PiToolEventWatchManage   = "event_watch_manage"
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
	{PiName: PiToolProactiveRules, CapabilityKey: "agent.proactive_rules"},
	{PiName: PiToolSourceManage, CapabilityKey: "source.manage_subscription"},
	{PiName: PiToolMCPManage, CapabilityKey: "mcp.manage"},
	{PiName: PiToolItemFavorite, CapabilityKey: "item.set_favorite"},
	{PiName: PiToolNoteExport, CapabilityKey: "note.export_markdown"},
	{PiName: PiToolNotificationSend, CapabilityKey: "notification.send_message"},
	{PiName: PiToolMarketQuote, CapabilityKey: "market.get_quote"},
	{PiName: PiToolMarketHistory, CapabilityKey: "market.get_history"},
	{PiName: PiToolMarketFundamentals, CapabilityKey: "market.get_fundamentals"},
	{PiName: PiToolMarketMacro, CapabilityKey: "market.get_macro"},
	{PiName: PiToolEventResearchGet, CapabilityKey: "event.research_get"},
	{PiName: PiToolEventWatchManage, CapabilityKey: "event.watch_manage"},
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
	OK                bool           `json:"ok"`
	Tool              string         `json:"tool"`
	Capability        string         `json:"capability"`
	Content           string         `json:"content"`
	StructuredContent map[string]any `json:"structured_content,omitempty"`
	Error             string         `json:"error,omitempty"`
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

func piPhase1ToolsForWebSearchMode(webSearchMode string) []string {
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
		tools = append(tools, PiToolWebSearch, PiToolWebExtract)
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
	tools := piPhase1ToolsForWebSearchMode(webSearchMode)
	if includeProactive {
		tools = append(tools, PiToolProactiveRules)
	}
	tools = append(tools, PiToolSourceManage)
	if isOwner {
		tools = append(tools, PiToolMCPManage)
	}
	tools = append(tools, PiToolItemFavorite, PiToolNoteExport, PiToolNotificationSend, PiToolEventResearchGet, PiToolEventWatchManage)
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
	if toolErr != nil {
		return ExecuteInternalToolResult{}, executor.failExecutorRun(ctx, run, toolErr)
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
	if _, recordErr := executor.recordExecutorResult(ctx, run, capability.Key, rawArgs, observation, result.Content, executionErr); recordErr != nil {
		return ExecuteInternalToolResult{}, executor.failExecutorRun(ctx, run, recordErr)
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

	switch mapping.PiName {
	case PiToolEventResearchGet:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeEventResearchGet(ctx, input.UserID, rawArgs)
		})
	case PiToolEventWatchManage:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeEventWatchManage(ctx, input.UserID, rawArgs)
		})
	case PiToolProactiveRules:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			if s.proactiveService == nil {
				return ExecuteInternalToolResult{
					OK:         false,
					Tool:       mapping.PiName,
					Capability: capability.Key,
					Content:    "主动引擎服务当前未启用。",
					Error:      "proactive service unavailable",
				}, nil
			}
			text, structured, toolErr := s.proactiveService.HandleToolCall(ctx, input.UserID, rawArgs)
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
	case PiToolSourceRefresh:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeSourceRefresh(ctx, input, rawArgs)
		})
	case PiToolSourceManage:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeSourceManageApproval(ctx, input, rawArgs)
		})
	case PiToolMCPManage:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeMCPManage(ctx, input, rawArgs)
		})
	case PiToolItemFavorite:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeItemFavoriteApproval(ctx, input, rawArgs)
		})
	case PiToolNoteExport:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeNoteExportMarkdown(ctx, input, rawArgs)
		})
	case PiToolNotificationSend:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeNotificationSend(ctx, input, rawArgs)
		})
	case PiToolItemGet:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeItemGet(ctx, input, rawArgs)
		})
	case PiToolMarketQuote:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeMarketQuote(ctx, rawArgs)
		})
	case PiToolMarketHistory:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeMarketHistory(ctx, rawArgs)
		})
	case PiToolMarketFundamentals:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeMarketFundamentals(ctx, rawArgs)
		})
	case PiToolMarketMacro:
		return s.recordDirectPiToolRun(ctx, input, capability, rawArgs, func() (ExecuteInternalToolResult, error) {
			return s.executeMarketMacro(ctx, rawArgs)
		})
	}

	provider := strings.TrimSpace(input.Provider)
	if provider == "" {
		provider = string(domain.AgentProviderWeb)
	}
	executor := s.agentCapabilityExecutor()
	res, err := executor.CallTool(ctx, agent.MCPCallToolInput{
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
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       mapping.PiName,
			Capability: capability.Key,
			Content:    "工具执行失败: " + err.Error(),
			Error:      err.Error(),
		}, nil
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
	return ExecuteInternalToolResult{
		OK:                !res.Result.IsError,
		Tool:              mapping.PiName,
		Capability:        capability.Key,
		Content:           joined,
		StructuredContent: res.Result.StructuredContent,
		Error:             errMsg,
	}, nil
}
