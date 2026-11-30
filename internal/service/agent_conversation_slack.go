package service

import (
	"context"
	"fmt"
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
		providerMsgID = fmt.Sprintf("slack:%s:%s:%s", event.TeamID, event.ChannelID, event.MessageTS)
	}
	result, err := s.ReceiveSlackMessage(ctx, ReceiveWeChatWorkAppMessageInput{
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
	if err == nil && result.Reply != "" && s.slackSender != nil {
		_, _, _ = s.sendSlackReply(ctx, event.ChannelID, event.ThreadTS, result.Reply)
	}
	return err
}

type slackInboundStore interface {
	EnqueueSlackInbound(context.Context, domain.AgentInboundMessage, domain.AgentSession, domain.AgentTurn, domain.AgentTranscriptEntry) (domain.AgentInboundMessage, domain.AgentSession, domain.AgentTurn, error)
}

// ReceiveSlackMessage 接收 Slack 群聊 @ 与私聊消息，复用现有幂等入库、会话与 Agent 执行管线。
func (s *AgentConversationService) ReceiveSlackMessage(ctx context.Context, input ReceiveWeChatWorkAppMessageInput) (ReceiveWeChatWorkAppMessageResult, error) {
	startedAt := time.Now()
	if s == nil || s.repository == nil {
		metrics.AgentTurnsTotal.WithLabelValues(domain.AgentProviderSlack, "failed").Inc()
		metrics.AgentTurnDuration.WithLabelValues(domain.AgentProviderSlack, "failed").Observe(time.Since(startedAt).Seconds())
		return ReceiveWeChatWorkAppMessageResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_conversation_unavailable", "agent conversation service is unavailable", "service.agent.receive_slack", true, nil)
	}
	if strings.TrimSpace(input.ChatID) == "" || strings.TrimSpace(input.ThreadTS) == "" {
		return ReceiveWeChatWorkAppMessageResult{}, fmt.Errorf("%w: Slack channel and thread are required", domain.ErrInvalidInput)
	}
	input.Provider = domain.AgentProviderSlack
	input = normalizeReceiveWeChatWorkInput(input)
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
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "unauthorized").Inc()
		return ReceiveWeChatWorkAppMessageResult{Reply: reply, BindingRequired: true}, nil
	}

	now := s.now().UTC()
	if s.resolver == nil {
		status = "failed"
		opErr = fmt.Errorf("slack account resolver is unavailable")
		return ReceiveWeChatWorkAppMessageResult{}, opErr
	}
	account, err := s.resolver.ResolveExternalAccount(ctx, domain.AgentProviderSlack, input.CorpID, input.AgentID, input.ExternalUserID)
	if domain.ClassifyError(err) == domain.ErrorKindNotFound || (err == nil && account.BindingStatus != domain.ExternalAccountBindingStatusActive) {
		status = "unauthorized"
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "unauthorized").Inc()
		return ReceiveWeChatWorkAppMessageResult{Reply: "当前 Slack 账号需要完成 messageFeed 账号绑定。", BindingRequired: true}, nil
	}
	if err != nil {
		status = "failed"
		opErr = err
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "failed").Inc()
		return ReceiveWeChatWorkAppMessageResult{}, err
	}
	admission := s.agentTaskAdmissionDecision(ctx, account.UserID, "slack", 0)
	if !admission.Allowed {
		status = "throttled"
		reply := "当前 Agent 任务达到用户级运行限制。\n原因：" + admission.Reason + "\n下一步：" + admission.NextAction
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

	store, ok := s.repository.(slackInboundStore)
	if !ok {
		status = "failed"
		opErr = fmt.Errorf("slack inbound queue is unavailable")
		return ReceiveWeChatWorkAppMessageResult{}, opErr
	}
	inbound, session, turn, err := store.EnqueueSlackInbound(ctx, domain.AgentInboundMessage{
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
	}, domain.AgentSession{
		UserID: account.UserID, ExternalAccountID: account.ID, Provider: input.Provider,
		ChannelSessionKey: fmt.Sprintf("slack:%s:%s:%s:%d", input.CorpID, input.ChatID, input.ThreadTS, account.UserID),
		Status:            domain.AgentSessionStatusActive, Title: "Slack 对话", StartedAt: now, LastActiveAt: now,
	}, domain.AgentTurn{
		UserID: account.UserID, Status: domain.AgentTurnStatusQueued, InputText: input.TextContent, StartedAt: now,
	}, domain.AgentTranscriptEntry{
		UserID: account.UserID, Role: domain.AgentTranscriptRoleUser, Content: input.TextContent, CreatedAt: now,
		Metadata: domain.AgentJSON{"provider_message_id": input.ProviderMessageID, "slack_channel_id": input.ChatID, "slack_thread_ts": input.ThreadTS},
	})
	if err != nil {
		status = "failed"
		opErr = err
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "failed").Inc()
		return ReceiveWeChatWorkAppMessageResult{}, err
	}
	if turn.ID == 0 {
		status = "duplicate"
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "duplicate").Inc()
		return ReceiveWeChatWorkAppMessageResult{
			ExternalAccount: account,
			InboundMessage:  inbound,
			Duplicate:       true,
		}, nil
	}
	metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "received").Inc()

	span.SetAttributes(attribute.Int64("agent.session_id", session.ID))
	span.SetAttributes(attribute.Int64("agent.turn_id", turn.ID))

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

	return ReceiveWeChatWorkAppMessageResult{
		ExternalAccount: account,
		InboundMessage:  inbound,
		Session:         session,
		Turn:            turn,
		ProcessingAsync: true,
	}, nil
}

func (s *AgentConversationService) isSlackUserAllowed(externalUserID string) bool {
	if len(s.slackAllowedUsers) == 0 {
		return true
	}
	_, ok := s.slackAllowedUsers[strings.TrimSpace(externalUserID)]
	return ok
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
