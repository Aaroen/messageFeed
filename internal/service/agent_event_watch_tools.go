package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"messagefeed/internal/domain"
)

func (s *AgentConversationService) HasActiveInteractiveTurn() bool {
	if s == nil {
		return false
	}
	if s.activeInteractiveTurns.Load() > 0 {
		return true
	}
	s.activeProcessMu.Lock()
	active := len(s.activeByTurnID) > 0
	s.activeProcessMu.Unlock()
	return active
}

// AppendPrimaryEventBrief 在事件推送成功后向主会话零 Token 回填精炼简报（同时写 Pi JSONL 与 Postgres transcript）。
func (s *AgentConversationService) AppendPrimaryEventBrief(
	ctx context.Context,
	userID int64,
	clusterID int64,
	title string,
	badge string,
	brief string,
	urls []string,
) error {
	if s == nil || s.repository == nil || userID < 1 {
		return nil
	}
	now := s.now().UTC()
	var b strings.Builder
	b.WriteString("[系统已主动推送 · 仅归档参考，非用户发言]\n")
	fmt.Fprintf(&b, "[事件研究简报] %s %s\n", strings.TrimSpace(badge), strings.TrimSpace(title))
	if trimmed := strings.TrimSpace(brief); trimmed != "" {
		b.WriteString(trimmed)
		b.WriteByte('\n')
	}
	if len(urls) > 0 {
		fmt.Fprintf(&b, "来源：%s", strings.Join(urls, " , "))
	}
	content := strings.TrimSpace(b.String())

	externalUserID := fmt.Sprintf("web:%d", userID)
	account, err := s.repository.EnsureExternalAccount(ctx, domain.ExternalAccount{
		UserID:         userID,
		Provider:       domain.AgentProviderWeb,
		CorpID:         domain.AgentProviderWeb,
		AgentID:        "assistant",
		ExternalUserID: externalUserID,
		BindingStatus:  domain.ExternalAccountBindingStatusActive,
		VerifiedAt:     &now,
		LastSeenAt:     &now,
	})
	if err != nil {
		return err
	}
	session, err := s.resolveWebConversationSession(ctx, account, 0, "assistant", now)
	if err != nil {
		return err
	}

	if s.piClient != nil && strings.EqualFold(strings.TrimSpace(s.agentEngine), "pi") {
		if _, appErr := s.piClient.AppendSessionEntry(ctx, AgentPiSessionAppendRequest{
			SessionKey: session.ChannelSessionKey,
			CustomType: "event_research_brief",
			Content:    content,
			Display:    true,
			Details: map[string]any{
				"cluster_id": clusterID,
				"title":      title,
				"badge":      badge,
				"urls":       urls,
			},
		}); appErr != nil {
			slog.Warn("append pi session event brief failed", "user_id", userID, "cluster_id", clusterID, "error", appErr)
		}
	}

	inbound, _, inErr := s.repository.CreateInboundMessage(ctx, domain.AgentInboundMessage{
		UserID:            account.UserID,
		ExternalAccountID: account.ID,
		Provider:          domain.AgentProviderWeb,
		ProviderMessageID: fmt.Sprintf("event_brief:%d:%d:%d", userID, clusterID, now.UnixNano()),
		CorpID:            domain.AgentProviderWeb,
		AgentID:           "event_watch",
		ExternalUserID:    externalUserID,
		ChatID:            session.ChannelSessionKey,
		ChatType:          "proactive",
		MsgType:           "event_brief",
		TextContent:       fmt.Sprintf("[主动引擎 · 突发核实] %s", strings.TrimSpace(title)),
		Payload: domain.AgentJSON{
			"proactive":  true,
			"cluster_id": clusterID,
			"badge":      badge,
		},
		Status: domain.AgentInboundMessageStatusSucceeded,
	})
	if inErr != nil {
		return inErr
	}

	turn, turnErr := s.repository.CreateTurn(ctx, domain.AgentTurn{
		SessionID:        session.ID,
		InboundMessageID: inbound.ID,
		UserID:           userID,
		Status:           domain.AgentTurnStatusSucceeded,
		InputText:        fmt.Sprintf("[主动引擎 · 突发核实] %s", strings.TrimSpace(title)),
		OutputText:       content,
		ModelProvider:    "event_watch",
		Model:            "brief_sync",
		DeliveryStatus:   "succeeded",
		StartedAt:        now,
		FinishedAt:       &now,
		CreatedAt:        now,
		UpdatedAt:        now,
	})
	if turnErr != nil {
		return turnErr
	}

	_, err = s.repository.AppendTranscriptEntry(ctx, domain.AgentTranscriptEntry{
		SessionID: session.ID,
		TurnID:    turn.ID,
		UserID:    userID,
		Role:      domain.AgentTranscriptRoleAssistant,
		Content:   content,
		Metadata: domain.AgentJSON{
			"proactive":  true,
			"event_sync": true,
			"cluster_id": clusterID,
			"badge":      badge,
		},
		CreatedAt: now,
	})
	return err
}

func (s *AgentConversationService) executeEventResearchGet(ctx context.Context, userID int64, rawArgs string) (ExecuteInternalToolResult, error) {
	if s.eventWatchService == nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolEventResearchGet,
			Capability: "event.research_get",
			Content:    "事件主动引擎当前未启用。",
			Error:      "event watch service unavailable",
		}, nil
	}
	text, structured, err := s.eventWatchService.HandleResearchGetToolCall(ctx, userID, rawArgs)
	if err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolEventResearchGet,
			Capability: "event.research_get",
			Content:    "查询事件研报失败: " + err.Error(),
			Error:      err.Error(),
		}, nil
	}
	return ExecuteInternalToolResult{
		OK:                true,
		Tool:              PiToolEventResearchGet,
		Capability:        "event.research_get",
		Content:           text,
		StructuredContent: structured,
	}, nil
}

func (s *AgentConversationService) executeEventWatchManage(ctx context.Context, userID int64, rawArgs string) (ExecuteInternalToolResult, error) {
	if s.eventWatchService == nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolEventWatchManage,
			Capability: "event.watch_manage",
			Content:    "事件主动引擎当前未启用。",
			Error:      "event watch service unavailable",
		}, nil
	}
	text, structured, err := s.eventWatchService.HandleWatchManageToolCall(ctx, userID, rawArgs)
	if err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolEventWatchManage,
			Capability: "event.watch_manage",
			Content:    "操作事件主动引擎失败: " + err.Error(),
			Error:      err.Error(),
		}, nil
	}
	return ExecuteInternalToolResult{
		OK:                true,
		Tool:              PiToolEventWatchManage,
		Capability:        "event.watch_manage",
		Content:           text,
		StructuredContent: structured,
	}, nil
}
