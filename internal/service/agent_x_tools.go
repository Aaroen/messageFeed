package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"messagefeed/internal/agent"
	"messagefeed/internal/domain"
)

type xFollowToolArgs struct {
	Handle    string `json:"handle"`
	Confirmed bool   `json:"confirmed"`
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
		Decision:   string(agent.PolicyDecisionAllow),
		Status:     "succeeded",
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
	if !args.Confirmed {
		observation.Decision = string(agent.PolicyDecisionPrompt)
		observation.Status = "requires_confirmation"
		observation.Summary = fmt.Sprintf("%s @%s requires user confirmation", actionKey, handle)
		return agent.NewMCPTextCallToolResult(
			fmt.Sprintf("工具状态：requires_confirmation\n操作：%s @%s\n说明：该操作会修改你的 X 账号关注列表；请先向用户确认，用户确认后必须再次调用 %s 并传 confirmed=true。", actionLabel, handle, actionKey),
			false,
			observation,
		), nil
	}
	if e.xConnector == nil {
		observation.Status = "failed"
		observation.Summary = "x connector unavailable"
		return agent.NewMCPTextCallToolResult("工具状态：failed\n原因：当前环境未配置 X Bridge 服务。", true, observation), nil
	}

	var result XWriteResult
	if follow {
		result, err = e.xConnector.FollowUser(ctx, input.UserID, handle)
	} else {
		result, err = e.xConnector.UnfollowUser(ctx, input.UserID, handle)
	}
	auditStatus := "succeeded"
	auditMsg := fmt.Sprintf("%s @%s succeeded", actionKey, handle)
	if err != nil {
		auditStatus = "failed"
		auditMsg = err.Error()
	}
	if e.repository != nil {
		_, _ = e.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
			SessionID: input.SessionID,
			TurnID:    input.TurnID,
			UserID:    input.UserID,
			EventType: actionKey,
			Status:    auditStatus,
			Message:   auditMsg,
			Metadata: domain.AgentJSON{
				"handle":          handle,
				"x_user_id":       result.UserID,
				"daily_remaining": result.DailyRemaining,
			},
			RequestID: input.RequestID,
			TraceID:   input.TraceID,
			CreatedAt: e.currentTime(),
		})
	}
	if err != nil {
		observation.Status = "failed"
		observation.Summary = truncateError(err.Error(), 200)
		return agent.NewMCPTextCallToolResult(fmt.Sprintf("工具状态：failed\n操作：%s @%s\n原因：%s", actionLabel, handle, strings.TrimSpace(err.Error())), true, observation), nil
	}

	observation.Summary = fmt.Sprintf("%s @%s succeeded (remaining=%d)", actionKey, handle, result.DailyRemaining)
	return agent.NewMCPTextCallToolResult(
		fmt.Sprintf("工具状态：succeeded\n操作：已%s @%s（user_id: %s）\n今日剩余同类配额：%d\n说明：X 关注动态 RSS 将自动反映本次变更。", actionLabel, result.Handle, result.UserID, result.DailyRemaining),
		false,
		observation,
	), nil
}
