package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
)

type ProactivePrimaryTurnInput struct {
	UserID            int64
	RuleID            int64
	RuleName          string
	TriggerKind       string
	SkillName         string
	TargetChannel     string
	Prompt            string
	UntrustedExternal bool
}

type ProactivePrimaryTurnResult struct {
	SessionID     int64
	TurnID        int64
	Reply         string
	SkippedNoPush bool
	SkipReason    string
	ModelKey      string
	// Notified 表示本轮已经通过 notification_send 成功推送，框架不应再做兜底转发。
	Notified      bool
	NotifyChannel string
	NotifyTS      string
}

// proactiveNotificationRecord 记录主动轮次内 notification_send 成功发送的结果。
type proactiveNotificationRecord struct {
	Channel string
	TS      string
	At      time.Time
}

// proactiveNotificationTTL 限定通知记录的有效期，避免状态泄漏到后续轮次。
const proactiveNotificationTTL = 30 * time.Minute

// setProactiveTurnDefaults 在主动轮次开始前设置默认推送频道。
func (s *AgentConversationService) setProactiveTurnDefaults(sessionID int64, targetChannel string) {
	if s == nil || sessionID < 1 {
		return
	}
	s.proactiveNotifyMu.Lock()
	defer s.proactiveNotifyMu.Unlock()
	if s.proactiveChannel == nil {
		s.proactiveChannel = map[int64]string{}
	}
	if s.proactiveNotify == nil {
		s.proactiveNotify = map[int64]proactiveNotificationRecord{}
	}
	s.proactiveChannel[sessionID] = strings.TrimSpace(targetChannel)
	delete(s.proactiveNotify, sessionID)
}

// recordProactiveNotification 记录主动轮次内通过 notification_send 完成的推送。
func (s *AgentConversationService) recordProactiveNotification(sessionID int64, channel string, ts string, now time.Time) {
	if s == nil || sessionID < 1 {
		return
	}
	s.proactiveNotifyMu.Lock()
	defer s.proactiveNotifyMu.Unlock()
	if s.proactiveNotify == nil {
		s.proactiveNotify = map[int64]proactiveNotificationRecord{}
	}
	s.proactiveNotify[sessionID] = proactiveNotificationRecord{Channel: strings.TrimSpace(channel), TS: strings.TrimSpace(ts), At: now}
}

// takeProactiveNotification 取出并清除本轮的推送记录，过期记录直接丢弃。
func (s *AgentConversationService) takeProactiveNotification(sessionID int64, now time.Time) (proactiveNotificationRecord, bool) {
	if s == nil || sessionID < 1 {
		return proactiveNotificationRecord{}, false
	}
	s.proactiveNotifyMu.Lock()
	defer s.proactiveNotifyMu.Unlock()
	record, ok := s.proactiveNotify[sessionID]
	delete(s.proactiveNotify, sessionID)
	if !ok || now.Sub(record.At) > proactiveNotificationTTL {
		return proactiveNotificationRecord{}, false
	}
	return record, true
}

// clearProactiveTurnState 在主动轮次结束后清理默认频道与残留记录。
func (s *AgentConversationService) clearProactiveTurnState(sessionID int64) {
	if s == nil || sessionID < 1 {
		return
	}
	s.proactiveNotifyMu.Lock()
	defer s.proactiveNotifyMu.Unlock()
	delete(s.proactiveChannel, sessionID)
	delete(s.proactiveNotify, sessionID)
}

// proactiveChannelFor 返回当前主动轮次继承的规则频道。
func (s *AgentConversationService) proactiveChannelFor(sessionID int64) string {
	if s == nil || sessionID < 1 {
		return ""
	}
	s.proactiveNotifyMu.Lock()
	defer s.proactiveNotifyMu.Unlock()
	return strings.TrimSpace(s.proactiveChannel[sessionID])
}

func proactivePiEnabledTools(untrustedExternal bool) []string {
	return proactivePiEnabledToolsForStatus(untrustedExternal, userSearchBackendStatus{})
}

func proactivePiEnabledToolsForStatus(untrustedExternal bool, status userSearchBackendStatus) []string {
	tools := []string{
		PiToolFeedRecent,
		PiToolSourceLatest,
		PiToolHistoryQuery,
		PiToolMemoryRecall,
		PiToolMarketQuote,
		PiToolMarketHistory,
		PiToolMarketFundamentals,
		PiToolMarketMacro,
	}
	if status.KeenableRegistered {
		tools = append(tools, PiToolKeenableSearch, PiToolKeenableFetch, PiToolWebSearch, PiToolWebExtract)
	} else {
		tools = append(tools, PiToolWebSearch, PiToolWebExtract)
	}
	tools = append(tools, PiToolNotificationSend, PiToolSlackManage, PiToolRenderChart)
	if !untrustedExternal {
		tools = append(tools,
			PiToolSourceRefresh,
			PiToolProactiveRules,
			PiToolMarketAlertManage,
			PiToolItemFavorite,
			PiToolNoteExport,
		)
	}
	return tools
}

func IsProactiveNoPushReply(reply string) (bool, string) {
	trimmed := strings.TrimSpace(reply)
	upper := strings.ToUpper(trimmed)
	if !strings.HasPrefix(upper, "NO_PUSH") {
		return false, ""
	}
	reason := strings.TrimSpace(strings.TrimPrefix(trimmed[len("NO_PUSH"):], ":"))
	reason = strings.TrimSpace(strings.TrimPrefix(reason, "："))
	if reason == "" {
		reason = "no noteworthy updates"
	}
	return true, reason
}

func (s *AgentConversationService) RunProactivePrimaryTurn(ctx context.Context, input ProactivePrimaryTurnInput) (ProactivePrimaryTurnResult, error) {
	if s == nil || s.repository == nil {
		return ProactivePrimaryTurnResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_service_unavailable", "agent conversation service is unavailable", "service.agent_conversation.proactive", true, nil)
	}
	if input.UserID < 1 {
		return ProactivePrimaryTurnResult{}, fmt.Errorf("%w: user_id is required", domain.ErrInvalidInput)
	}
	now := s.now().UTC()
	externalUserID := fmt.Sprintf("web:%d", input.UserID)
	account, err := s.repository.EnsureExternalAccount(ctx, domain.ExternalAccount{
		UserID:         input.UserID,
		Provider:       domain.AgentProviderWeb,
		CorpID:         domain.AgentProviderWeb,
		AgentID:        "assistant",
		ExternalUserID: externalUserID,
		BindingStatus:  domain.ExternalAccountBindingStatusActive,
		VerifiedAt:     &now,
		LastSeenAt:     &now,
	})
	if err != nil {
		return ProactivePrimaryTurnResult{}, err
	}

	session, err := s.resolveWebConversationSession(ctx, account, 0, "assistant", now)
	if err != nil {
		return ProactivePrimaryTurnResult{}, err
	}
	// 主动轮次内 notification_send 未显式传频道时继承规则频道，并跟踪本轮是否已推送。
	s.setProactiveTurnDefaults(session.ID, input.TargetChannel)
	defer s.clearProactiveTurnState(session.ID)

	userContextText := ""
	if s.userCtx != nil {
		if uc, ucErr := s.userCtx.BuildAgentUserContext(ctx, input.UserID); ucErr == nil {
			userContextText = strings.TrimSpace(uc.Prompt.PlainText)
		}
	}

	var (
		reply    string
		modelKey string
	)

	// pi 引擎下不允许静默回退到无工具 Chat：侧车、模型配置、流式结果任一环节失败都必须暴露真实错误。
	if strings.EqualFold(strings.TrimSpace(s.agentEngine), "pi") {
		if s.piClient == nil {
			return ProactivePrimaryTurnResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_pi_unavailable", "pi engine client is not configured", "service.agent_conversation.proactive", true, nil)
		}
		llmRuntime := s.resolvePiLLMRuntime()
		if llmRuntime == nil {
			return ProactivePrimaryTurnResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_llm_runtime_unavailable", "llm runtime is not configured for pi engine", "service.agent_conversation.proactive", true, nil)
		}
		directLLM, cfgErr := llmRuntime.ResolveDirectConfig(ctx, input.UserID)
		if cfgErr != nil {
			return ProactivePrimaryTurnResult{}, cfgErr
		}
		if strings.TrimSpace(directLLM.BaseURL) == "" && strings.EqualFold(directLLM.Provider, "openai") {
			directLLM.BaseURL = "https://api.openai.com/v1"
		}
		searchBackendStatus := s.resolveUserSearchBackendStatusForPool(ctx, input.UserID, "auto", domain.KeenablePoolBackground)
		piRes, piErr := s.piClient.StreamTurn(ctx, AgentPiTurnRequest{
			SessionKey:           session.ChannelSessionKey,
			SessionID:            session.ID,
			TurnID:               0,
			UserID:               input.UserID,
			Channel:              "proactive",
			Message:              input.Prompt,
			UserContext:          userContextText,
			EnabledTools:         proactivePiEnabledToolsForStatus(input.UntrustedExternal, searchBackendStatus),
			SearchBackendContext: searchBackendStatus.Context,
			ActiveSkill:          strings.TrimSpace(input.SkillName),
			Capabilities:         buildAgentPiCapabilities(s.isOwner(ctx, input.UserID)),
			Proactive: &AgentPiProactiveContext{
				TriggerKind: input.TriggerKind,
				RuleName:    input.RuleName,
				RuleID:      input.RuleID,
			},
			LLM: AgentPiLLMConfig{
				Provider:        directLLM.Provider,
				BaseURL:         directLLM.BaseURL,
				APIKey:          directLLM.APIKey,
				Model:           directLLM.Model,
				ModelKey:        directLLM.ModelKey,
				ReasoningEffort: directLLM.ReasoningEffort,
				ContextWindow:   directLLM.ContextWindow,
			},
		}, nil)
		if piErr != nil {
			return ProactivePrimaryTurnResult{}, piErr
		}
		llmRuntime.recordPiUsageWithSource(
			ctx,
			"proactive",
			input.UserID,
			directLLM.ConfigUserID,
			session.ID,
			0,
			directLLM.Provider,
			directLLM.Model,
			piRes.UsageSummary,
		)
		reply = strings.TrimSpace(piRes.Reply)
		modelKey = piRes.ModelKey
	} else {
		if s.llmClient == nil {
			return ProactivePrimaryTurnResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "llm_unavailable", "no llm engine available for proactive turn", "service.agent_conversation.proactive", true, nil)
		}
		chatCtx := withAgentLLMUserID(ctx, input.UserID)
		resp, chatErr := s.llmClient.Chat(chatCtx, llm.ChatRequest{
			Messages: []llm.ChatMessage{
				{Role: "system", Content: strings.TrimSpace("你是 messageFeed 主动引擎。如果近期没有值得推送的重要变化，请只回复 NO_PUSH: <简短原因>。\n" + userContextText)},
				{Role: "user", Content: input.Prompt},
			},
			MaxTokens:   1200,
			Temperature: 0.2,
		})
		if chatErr != nil {
			return ProactivePrimaryTurnResult{}, chatErr
		}
		reply = strings.TrimSpace(resp.Content)
		modelKey = resp.Provider + "/" + resp.Model
	}

	if noPush, reason := IsProactiveNoPushReply(reply); noPush {
		notify, notified := s.takeProactiveNotification(session.ID, s.now().UTC())
		return ProactivePrimaryTurnResult{
			SessionID:     session.ID,
			Reply:         reply,
			SkippedNoPush: !notified,
			SkipReason:    reason,
			ModelKey:      modelKey,
			Notified:      notified,
			NotifyChannel: notify.Channel,
			NotifyTS:      notify.TS,
		}, nil
	}
	if reply == "" {
		return ProactivePrimaryTurnResult{
			SessionID:     session.ID,
			SkippedNoPush: true,
			SkipReason:    "empty reply",
		}, nil
	}
	// 本轮已经通过 notification_send 推送成功时，框架只记录结果，不再做二次转发。
	notify, notified := s.takeProactiveNotification(session.ID, s.now().UTC())

	// Persist a primary-session assistant entry so Web UI and Slack share the pushed briefing.
	completedAt := s.now().UTC()
	promptSummary := fmt.Sprintf("[主动引擎 · %s]", strings.TrimSpace(input.RuleName))
	inbound, _, inErr := s.repository.CreateInboundMessage(ctx, domain.AgentInboundMessage{
		UserID:            account.UserID,
		ExternalAccountID: account.ID,
		Provider:          domain.AgentProviderWeb,
		ProviderMessageID: fmt.Sprintf("proactive:%d:%d:%d", input.UserID, input.RuleID, completedAt.UnixNano()),
		CorpID:            domain.AgentProviderWeb,
		AgentID:           "proactive",
		ExternalUserID:    externalUserID,
		ChatID:            session.ChannelSessionKey,
		ChatType:          "proactive",
		MsgType:           "proactive",
		TextContent:       promptSummary,
		Payload: domain.AgentJSON{
			"proactive":    true,
			"rule_id":      input.RuleID,
			"rule_name":    input.RuleName,
			"trigger_kind": input.TriggerKind,
			"skill_name":   input.SkillName,
		},
		Status: domain.AgentInboundMessageStatusSucceeded,
	})
	if inErr != nil {
		return ProactivePrimaryTurnResult{
			SessionID:     session.ID,
			Reply:         reply,
			ModelKey:      modelKey,
			Notified:      notified,
			NotifyChannel: notify.Channel,
			NotifyTS:      notify.TS,
		}, nil
	}

	turn, turnErr := s.repository.CreateTurn(ctx, domain.AgentTurn{
		SessionID:        session.ID,
		InboundMessageID: inbound.ID,
		UserID:           input.UserID,
		Status:           domain.AgentTurnStatusSucceeded,
		InputText:        promptSummary,
		OutputText:       reply,
		ModelProvider:    "pi",
		Model:            modelKey,
		DeliveryStatus:   "succeeded",
		StartedAt:        now,
		FinishedAt:       &completedAt,
		CreatedAt:        now,
		UpdatedAt:        completedAt,
	})
	if turnErr != nil {
		return ProactivePrimaryTurnResult{
			SessionID:     session.ID,
			Reply:         reply,
			ModelKey:      modelKey,
			Notified:      notified,
			NotifyChannel: notify.Channel,
			NotifyTS:      notify.TS,
		}, nil
	}
	if _, trErr := s.repository.AppendTranscriptEntry(ctx, domain.AgentTranscriptEntry{
		SessionID: session.ID,
		TurnID:    turn.ID,
		UserID:    input.UserID,
		Role:      domain.AgentTranscriptRoleAssistant,
		Content:   reply,
		Metadata: domain.AgentJSON{
			"proactive":    true,
			"rule_id":      input.RuleID,
			"rule_name":    input.RuleName,
			"trigger_kind": input.TriggerKind,
			"skill_name":   input.SkillName,
		},
		CreatedAt: completedAt,
	}); trErr != nil {
		slog.Warn("append proactive transcript entry failed", "user_id", input.UserID, "session_id", session.ID, "turn_id", turn.ID, "error", trErr)
	}

	return ProactivePrimaryTurnResult{
		SessionID:     session.ID,
		TurnID:        turn.ID,
		Reply:         reply,
		ModelKey:      modelKey,
		Notified:      notified,
		NotifyChannel: notify.Channel,
		NotifyTS:      notify.TS,
	}, nil
}
