package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	slackchannel "messagefeed/internal/channel/slack"
	"messagefeed/internal/domain"
	"messagefeed/internal/metrics"
	"messagefeed/internal/notifier"
	"messagefeed/internal/observability"

	"go.opentelemetry.io/otel/attribute"
)

// AgentSlackSender 抽象 Slack 出站消息能力，便于测试和与企业微信通道解耦。
type AgentSlackSender interface {
	PostMessage(ctx context.Context, message notifier.SlackMessage) (notifier.SlackSendResult, error)
}

func WithAgentConversationSlackSender(sender AgentSlackSender) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.slackSender = sender
	}
}

func WithAgentConversationSlackAllowedUsers(userIDs []string) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		allowed := make(map[string]struct{}, len(userIDs))
		for _, id := range userIDs {
			trimmed := strings.TrimSpace(id)
			if trimmed != "" {
				allowed[trimmed] = struct{}{}
			}
		}
		service.slackAllowedUsers = allowed
	}
}

// ReceiveSlackEvent 是 Slack Socket Mode 监听器的直接回调入口。
func (s *AgentConversationService) ReceiveSlackEvent(ctx context.Context, event slackchannel.InboundEvent) error {
	providerMsgID := strings.TrimSpace(event.EventID)
	if event.ChannelID != "" && event.MessageTS != "" {
		providerMsgID = fmt.Sprintf("slack:%s:%s", event.ChannelID, event.MessageTS)
	}
	_, err := s.ReceiveSlackMessage(ctx, ReceiveWeChatWorkAppMessageInput{
		Provider:          domain.AgentProviderSlack,
		ProviderMessageID: providerMsgID,
		CorpID:            event.TeamID,
		AgentID:           event.BotUserID,
		ExternalUserID:    event.ExternalUserID,
		ChatID:            event.ChannelID,
		ChatType:          event.ChatType,
		ThreadTS:          event.ThreadTS,
		MsgType:           "text",
		TextContent:       event.Text,
		EventType:         event.EventType,
		RequestID:         event.EventID,
	})
	return err
}

// ReceiveSlackMessage 接收 Slack 群聊 @ 与私聊消息，复用现有幂等入库、会话与 Agent 执行管线。
func (s *AgentConversationService) ReceiveSlackMessage(ctx context.Context, input ReceiveWeChatWorkAppMessageInput) (ReceiveWeChatWorkAppMessageResult, error) {
	ctx = context.WithValue(ctx, agentTurnRoutingKey{}, &agentTurnRouting{})
	startedAt := time.Now()
	if s == nil || s.repository == nil {
		metrics.AgentTurnsTotal.WithLabelValues(domain.AgentProviderSlack, "failed").Inc()
		metrics.AgentTurnDuration.WithLabelValues(domain.AgentProviderSlack, "failed").Observe(time.Since(startedAt).Seconds())
		return ReceiveWeChatWorkAppMessageResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_conversation_unavailable", "agent conversation service is unavailable", "service.agent.receive_slack", true, nil)
	}
	input.Provider = domain.AgentProviderSlack
	input = normalizeReceiveWeChatWorkInput(input)
	if input.CorpID == "" {
		input.CorpID = "slack"
	}
	if input.AgentID == "" {
		input.AgentID = "slack-bot"
	}
	if input.MsgType == "" {
		input.MsgType = "text"
	}

	status := "succeeded"
	ctx, span := observability.StartSpan(ctx, "service.agent.receive_slack",
		attribute.String("agent.provider", input.Provider),
		attribute.String("message.type", input.MsgType),
		attribute.String("message.chat_type", input.ChatType),
		attribute.Int("message.text_chars", len([]rune(input.TextContent))),
	)
	var opErr error
	defer func() {
		span.SetAttributes(attribute.String("agent.turn.status", status))
		metrics.AgentTurnsTotal.WithLabelValues(input.Provider, status).Inc()
		metrics.AgentTurnDuration.WithLabelValues(input.Provider, status).Observe(time.Since(startedAt).Seconds())
		observability.EndSpan(span, opErr)
	}()

	if err := validateReceiveWeChatWorkInput(input); err != nil {
		status = "failed"
		opErr = err
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "failed").Inc()
		return ReceiveWeChatWorkAppMessageResult{}, err
	}

	if !s.isSlackUserAllowed(input.ExternalUserID) {
		status = "unauthorized"
		reply := "当前 Slack 账号不在 messageFeed 允许名单中，无法触发 Agent。"
		if s.shouldSendSlackReply(input) {
			_, _, _ = s.sendSlackReply(ctx, input.ChatID, input.ThreadTS, reply)
		}
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "unauthorized").Inc()
		return ReceiveWeChatWorkAppMessageResult{Reply: reply, BindingRequired: true}, nil
	}

	now := s.now().UTC()
	account, err := s.resolveOrEnsureSlackAccount(ctx, input, now)
	if err != nil {
		status = "failed"
		opErr = err
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "failed").Inc()
		return ReceiveWeChatWorkAppMessageResult{}, err
	}
	if account.BindingStatus == domain.ExternalAccountBindingStatusDisabled {
		status = "failed"
		opErr = domain.NewAppError(domain.ErrorKindUnavailable, "agent_external_account_disabled", "external account binding is disabled", "service.agent.receive_slack", false, nil)
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "failed").Inc()
		return ReceiveWeChatWorkAppMessageResult{}, opErr
	}

	admission := s.agentTaskAdmissionDecision(ctx, account.UserID, "slack", 0)
	if !admission.Allowed {
		status = "throttled"
		reply := "当前 Agent 任务达到用户级运行限制。\n原因：" + admission.Reason + "\n下一步：" + admission.NextAction
		if s.shouldSendSlackReply(input) {
			_, _, _ = s.sendSlackReply(ctx, input.ChatID, input.ThreadTS, reply)
		}
		_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
			UserID:    account.UserID,
			EventType: "agent.task_admission_throttled",
			Status:    admission.Status,
			Message:   admission.Reason,
			Metadata:  admission.Metadata,
			RequestID: input.RequestID,
			TraceID:   input.TraceID,
			CreatedAt: now,
		})
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "throttled").Inc()
		return ReceiveWeChatWorkAppMessageResult{ExternalAccount: account, Reply: reply}, nil
	}

	inbound, created, err := s.repository.CreateInboundMessage(ctx, domain.AgentInboundMessage{
		UserID:            account.UserID,
		ExternalAccountID: account.ID,
		Provider:          input.Provider,
		ProviderMessageID: input.ProviderMessageID,
		CorpID:            input.CorpID,
		AgentID:           input.AgentID,
		ExternalUserID:    input.ExternalUserID,
		ChatID:            input.ChatID,
		ChatType:          input.ChatType,
		MsgType:           input.MsgType,
		TextContent:       input.TextContent,
		Payload: domain.AgentJSON{
			"event_type": input.EventType,
			"event_key":  input.EventKey,
			"thread_ts":  input.ThreadTS,
		},
		RequestID: input.RequestID,
		TraceID:   input.TraceID,
		Status:    domain.AgentInboundMessageStatusReceived,
	})
	if err != nil {
		status = "failed"
		opErr = err
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "failed").Inc()
		return ReceiveWeChatWorkAppMessageResult{}, err
	}
	if !created {
		status = "duplicate"
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "duplicate").Inc()
		return ReceiveWeChatWorkAppMessageResult{
			ExternalAccount: account,
			InboundMessage:  inbound,
			Duplicate:       true,
		}, nil
	}
	metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "received").Inc()

	session, err := s.resolveConversationSession(ctx, account, input, now)
	if err != nil {
		status = "failed"
		opErr = err
		return ReceiveWeChatWorkAppMessageResult{}, err
	}
	span.SetAttributes(attribute.Int64("agent.session_id", session.ID))

	turn, userTranscript, err := s.createAgentTurnFromInbound(ctx, inbound, session, domain.AgentJSON{
		"provider_message_id": input.ProviderMessageID,
		"slack_channel_id":    input.ChatID,
		"slack_thread_ts":     input.ThreadTS,
	}, now)
	if err != nil {
		status = "failed"
		opErr = err
		return ReceiveWeChatWorkAppMessageResult{}, err
	}
	span.SetAttributes(attribute.Int64("agent.turn_id", turn.ID))

	if s.processInline {
		s.captureMemoryCandidateFromTranscript(ctx, userTranscript)
	}

	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		SessionID: session.ID,
		TurnID:    turn.ID,
		UserID:    account.UserID,
		EventType: "slack.inbound_queued",
		Status:    "queued",
		Message:   "slack inbound message queued for turn processing",
		Metadata: domain.AgentJSON{
			"provider_message_id": input.ProviderMessageID,
			"channel_id":          input.ChatID,
			"thread_ts":           input.ThreadTS,
			"chat_type":           input.ChatType,
			"admission_policy":    admission.Metadata,
		},
		RequestID: input.RequestID,
		TraceID:   input.TraceID,
		CreatedAt: now,
	})

	if s.processInline {
		if handled, handledResult, err := s.handleMultiTurnMessage(ctx, account, inbound, session, turn, input); err != nil {
			status = "failed"
			opErr = err
			return ReceiveWeChatWorkAppMessageResult{}, err
		} else if handled {
			return handledResult, nil
		}
	}

	result := ReceiveWeChatWorkAppMessageResult{
		ExternalAccount: account,
		InboundMessage:  inbound,
		Session:         session,
		Turn:            turn,
		ProcessingAsync: !s.processInline,
	}
	if s.processInline {
		processed, err := s.processTurn(context.WithoutCancel(ctx), account, inbound, session, turn, input)
		if err != nil {
			status = "failed"
			opErr = err
			return processed, err
		}
		return processed, nil
	}
	if s.persistentQueue {
		return result, nil
	}

	processCtx := context.WithoutCancel(ctx)
	go func() {
		s.sendWeChatWorkTaskAcceptedFeedback(processCtx, account, session, turn, input)
		runCtx, cancel := context.WithTimeout(processCtx, s.processTimeout)
		defer cancel()
		if err := s.processQueuedWeChatWorkTurn(runCtx, account, inbound, session, turn, input, userTranscript); err != nil {
			slog.ErrorContext(processCtx, "异步 Slack Agent 调用失败", "turn_id", turn.ID, "error", err)
		}
	}()

	return result, nil
}

func (s *AgentConversationService) isSlackUserAllowed(externalUserID string) bool {
	if len(s.slackAllowedUsers) == 0 {
		return true
	}
	_, ok := s.slackAllowedUsers[strings.TrimSpace(externalUserID)]
	return ok
}

func (s *AgentConversationService) resolveOrEnsureSlackAccount(ctx context.Context, input ReceiveWeChatWorkAppMessageInput, now time.Time) (domain.ExternalAccount, error) {
	if s.resolver != nil {
		account, err := s.resolver.ResolveExternalAccount(ctx, domain.AgentProviderSlack, input.CorpID, input.AgentID, input.ExternalUserID)
		if err == nil {
			return account, nil
		}
		if domain.ClassifyError(err) != domain.ErrorKindNotFound {
			return domain.ExternalAccount{}, err
		}
	}
	ownerID := s.ownerID
	if ownerID < 1 {
		ownerID = defaultAgentOwnerUserID
	}
	verifiedAt := now
	return s.repository.EnsureExternalAccount(ctx, domain.ExternalAccount{
		UserID:         ownerID,
		Provider:       domain.AgentProviderSlack,
		CorpID:         input.CorpID,
		AgentID:        input.AgentID,
		ExternalUserID: input.ExternalUserID,
		DisplayName:    "Slack:" + input.ExternalUserID,
		BindingStatus:  domain.ExternalAccountBindingStatusActive,
		VerifiedAt:     &verifiedAt,
		LastSeenAt:     &verifiedAt,
	})
}

func (s *AgentConversationService) shouldSendSlackReply(input ReceiveWeChatWorkAppMessageInput) bool {
	return s != nil &&
		s.slackSender != nil &&
		input.Provider == domain.AgentProviderSlack &&
		strings.TrimSpace(input.ChatID) != ""
}

func (s *AgentConversationService) sendSlackReply(ctx context.Context, channelID string, threadTS string, reply string) (notifier.WeChatWorkSendResult, int, error) {
	chunks := splitUTF8Bytes(reply, notifier.SlackTextByteLimit)
	ctx, span := observability.StartSpan(ctx, "service.agent.send_slack_reply",
		attribute.Int("agent.reply_chunks", len(chunks)),
		attribute.Int("agent.reply_bytes", len([]byte(reply))),
	)
	sendCtx, cancelSend := s.outboundNotificationContext(ctx)
	defer cancelSend()
	var sendErr error
	defer func() {
		status := "success"
		if sendErr != nil {
			status = "failed"
		}
		span.SetAttributes(attribute.String("agent.reply_send.status", status))
		observability.EndSpan(span, sendErr)
	}()

	var lastResult notifier.WeChatWorkSendResult
	for i, chunk := range chunks {
		res, err := s.slackSender.PostMessage(sendCtx, notifier.SlackMessage{
			Channel:  strings.TrimSpace(channelID),
			Text:     chunk,
			ThreadTS: strings.TrimSpace(threadTS),
		})
		lastResult = notifier.WeChatWorkSendResult{
			MessageID:    res.TS,
			ResponseBody: res.ResponseBody,
		}
		if err != nil {
			sendErr = err
			return lastResult, i, err
		}
	}
	return lastResult, len(chunks), nil
}

func (s *AgentConversationService) sendSlackProgressDelivery(ctx context.Context, input ReceiveWeChatWorkAppMessageInput, plan domain.AgentPlan, fallbackText string) agentWeChatProgressDeliveryResult {
	text := strings.TrimSpace(fallbackText)
	progressURL := s.agentPlanURL(plan.ID)
	if progressURL != "" && !strings.Contains(text, progressURL) {
		text = text + "\n详情：" + progressURL
	}
	sendResult, sendCount, err := s.sendSlackReply(ctx, input.ChatID, input.ThreadTS, text)
	result := agentWeChatProgressDeliveryResult{
		SendResult:     sendResult,
		SendCount:      sendCount,
		DeliveryMode:   "slack_thread",
		TemplateStatus: "unsupported",
		FallbackStatus: "succeeded",
	}
	if err != nil {
		result.FallbackStatus = "failed"
		result.FallbackError = strings.TrimSpace(err.Error())
	}
	return result
}

func (s *AgentConversationService) sendSlackFinalReportDelivery(ctx context.Context, input ReceiveWeChatWorkAppMessageInput, plan domain.AgentPlan, reply string) (agentWeChatFinalReportDeliveryResult, error) {
	progressURL := ""
	if plan.ID > 0 {
		progressURL = s.agentPlanURL(plan.ID)
	}
	text := strings.TrimSpace(reply)
	if progressURL != "" && !strings.Contains(text, progressURL) {
		if text == "" {
			text = "详情：" + progressURL
		} else {
			text = text + "\n\n详情：" + progressURL
		}
	}
	chunks := splitUTF8Bytes(text, notifier.SlackTextByteLimit)
	result := agentWeChatFinalReportDeliveryResult{
		DeliveryMode:   "slack_thread",
		TemplateStatus: "unsupported",
		TextStatus:     "not_attempted",
		ProgressURL:    progressURL,
		ReplyBytes:     len([]byte(text)),
		TextChunkCount: len(chunks),
		TextChunkBytes: utf8ByteLengths(chunks),
	}
	sendResult, sendCount, err := s.sendSlackReply(ctx, input.ChatID, input.ThreadTS, text)
	result.SendResult = sendResult
	result.SendCount = sendCount
	if err != nil {
		result.TextStatus = "failed"
		result.TextError = strings.TrimSpace(err.Error())
		return result, err
	}
	result.TextStatus = "succeeded"
	return result, nil
}
