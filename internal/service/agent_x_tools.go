package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"messagefeed/internal/agent"
	"messagefeed/internal/domain"
)

type xFollowToolArgs struct {
	Handle string `json:"handle"`
}

func (e agentP0CapabilityExecutor) executeXFollowAction(ctx context.Context, input agent.MCPCallToolInput, follow bool) (agent.MCPCallToolResult, error) {
	actionKey := "x.unfollow_user"
	actionLabel := "取消关注"
	if follow {
		actionKey = "x.follow_user"
		actionLabel = "关注"
	}
	observation := agent.CapabilityObservation{
		Capability: actionKey,
		Decision:   string(agent.PolicyDecisionPrompt),
	}
	var args xFollowToolArgs
	if err := json.Unmarshal([]byte(input.RawArguments), &args); err != nil {
		observation.Status = "failed"
		observation.Summary = "invalid arguments"
		return agent.NewMCPTextCallToolResult("工具状态：failed\n原因：参数 JSON 解析失败。", true, observation), nil
	}
	handle, err := normalizeXHandle(args.Handle)
	if err != nil {
		observation.Status = "failed"
		observation.Summary = "invalid X handle"
		return agent.NewMCPTextCallToolResult("工具状态：failed\n原因：请输入有效的 X 用户名（1-15 位字母、数字或下划线）。", true, observation), nil
	}
	if !e.xConnector.Lightweight(input.UserID) || e.repository == nil || e.xApprovalURL == nil {
		observation.Status = "failed"
		observation.Summary = "x connector unavailable"
		return agent.NewMCPTextCallToolResult("工具状态：failed\n原因：当前环境未配置 X Bridge 服务。", true, observation), nil
	}

	targetID, accountID, err := e.xConnector.resolveTarget(ctx, input.UserID, handle)
	if err != nil {
		return agent.MCPCallToolResult{}, err
	}
	token, err := newURLToken()
	if err != nil {
		return agent.MCPCallToolResult{}, err
	}
	now := e.currentTime()
	channel := input.Provider
	if channel == "" {
		channel = "web"
	}
	_, err = e.repository.CreateAgentApproval(ctx, domain.AgentApproval{
		UserID: input.UserID, Channel: channel, ApprovalTokenHash: hashSecret(token),
		Status: domain.AgentApprovalStatusPending, ExpiresAt: now.Add(15 * time.Minute),
		RequestID: input.RequestID, TraceID: input.TraceID, CreatedAt: now, UpdatedAt: now,
		Metadata: domain.AgentJSON{"x_action": actionKey, "handle": handle, "x_target_id": targetID, "x_account_id": accountID, "操作": actionLabel + " @" + handle},
	})
	if err != nil {
		return agent.MCPCallToolResult{}, err
	}
	observation.Status = "approval_created"
	observation.Summary = fmt.Sprintf("%s @%s 需要人工审批", actionLabel, handle)
	return agent.NewMCPTextCallToolResult(
		fmt.Sprintf("请打开审批链接确认%s @%s：%s", actionLabel, handle, e.xApprovalURL(token)),
		false,
		observation,
	), nil
}
