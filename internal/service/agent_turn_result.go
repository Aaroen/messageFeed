package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"messagefeed/internal/agent"
	"messagefeed/internal/domain"
	"messagefeed/internal/metrics"
	"messagefeed/internal/notifier"
	"strings"
)

// finishTurnWithReply 记录直接回复并关闭当前 turn。
func (s *AgentConversationService) finishTurnWithReply(
	ctx context.Context,
	account domain.ExternalAccount,
	inbound domain.AgentInboundMessage,
	session domain.AgentSession,
	turn domain.AgentTurn,
	input ReceiveChannelMessageInput,
	plan domain.AgentPlan,
	reply string,
	observations []agent.CapabilityObservation,
	auditStatus string,
) (ReceiveChannelMessageResult, error) {
	now := s.now().UTC()
	reply = sanitizeAgentReportText(reply)
	if strings.TrimSpace(reply) == "" {
		cause := domain.NewAppError(domain.ErrorKindUnavailable, "agent_direct_reply_empty", "agent direct reply is empty", "service.agent.finish_turn", true, nil)
		if auditStatus == "failed" {
			return ReceiveChannelMessageResult{}, cause
		}
		return s.failTurnWithFeedback(ctx, account, inbound, session, turn, input, plan, cause)
	}
	failureRequested := auditStatus == "failed"
	failureMessage := turn.ErrorMessage
	turn.Status = domain.AgentTurnStatusSucceeded
	turn.OutputText = reply
	turn.ErrorMessage = ""
	if failureRequested {
		turn.Status = domain.AgentTurnStatusFailed
		turn.ErrorMessage = failureMessage
	} else {
		turn.ErrorCode = ""
	}
	completionPlan := domain.AgentPlan{}
	controllerRunID := int64(0)
	if plan.ID > 0 && plan.TurnID == turn.ID && plan.FailedAt == nil && (failureRequested || plan.Status == domain.AgentPlanStatusCompleted || plan.Status == domain.AgentPlanStatusFailed) {
		plan.Metadata = cloneApprovalMetadata(plan.Metadata)
		delete(plan.Metadata, "answer_quality")
		delete(plan.Metadata, "result_quality")
		if failureRequested {
			plan.Status = domain.AgentPlanStatusFailed
			plan.ErrorMessage = turn.ErrorMessage
			for index, step := range plan.Steps {
				plan.Steps[index] = convergeUnobservedPlanStep(step, now)
			}
		}
		if plan.Status == domain.AgentPlanStatusFailed {
			turn.Status = domain.AgentTurnStatusFailed
			turn.ErrorMessage = plan.ErrorMessage
		}
		plan.Metadata["execution_completeness"] = buildAgentExecutionCompletenessMetadata(plan, now)
		plan.Metadata["handoff"] = buildAgentHandoffMetadata(plan, s.agentNotificationPreference(ctx, account.UserID), now)
		plan.Metadata["runtime_observability"] = buildAgentRuntimeObservabilityMetadata(plan, metadataMap(plan.Metadata, "admission_policy"), now)
		completionPlan = plan
		controllerRunID = plan.ControllerRunID
	}
	if turn.Status == domain.AgentTurnStatusFailed {
		if !failureRequested {
			reply = s.generateAgentFeedbackText(ctx, agentFeedbackRequest{Stage: "failed", UserMessage: input.TextContent, Plan: plan, ErrorText: turn.ErrorMessage, ProgressURL: s.agentPlanURLIfAvailable(plan.ID)})
		}
		turn.OutputText = reply
		if turn.ErrorCode == "" {
			turn.ErrorCode = "agent_turn_failed"
		}
		auditStatus = "failed"
	}
	turn.DeliveryStatus = "not_required"
	notificationKind := "final"
	if turn.Status == domain.AgentTurnStatusFailed {
		notificationKind = "failure"
	}
	supersededWeChat := input.Provider == domain.AgentProviderWeChatILink && s.isWeChatTurnStaleOrSuperseded(turn.UserID, input.ExternalUserID, turn.ID)
	shouldNotify := !supersededWeChat && s.shouldSendWeChatWorkNotification(ctx, account.UserID, input, notificationKind)
	queueEffects := (s.persistentQueue || input.Provider == domain.AgentProviderSlack || (input.Provider == domain.AgentProviderWeChatILink && !supersededWeChat)) && !s.processInline
	if shouldNotify || queueEffects && input.Provider == domain.AgentProviderWeb && input.ChatType != "assistant" && plan.ID > 0 && s.sender != nil {
		turn.DeliveryStatus = "pending"
	}
	now = s.now().UTC()
	completed, err := s.repository.CommitAgentTurnResult(ctx, domain.AgentTurnCompletion{
		Turn: turn, Plan: completionPlan, ControllerRunID: controllerRunID, WorkerID: turn.LockedBy, CompletedAt: now,
		QueueEffects: queueEffects, DeliveryPlanID: plan.ID,
		TranscriptMetadata: domain.AgentJSON{"model_provider": turn.ModelProvider, "model": turn.Model, "observations": agent.ObservationMetadata(observations)},
	})
	if err != nil {
		return ReceiveChannelMessageResult{ExternalAccount: account, InboundMessage: inbound, Session: session, Plan: plan}, err
	}
	turn, inbound = completed.Turn, completed.InboundMessage
	if completed.Plan.ID > 0 {
		plan = completed.Plan
	}
	sendResult := notifier.ChannelSendResult{}
	sendCount := 0
	finalDelivery := agentFinalReportDeliveryResult{}
	replyChunks := splitUTF8Bytes(reply, notifier.ChannelTextByteLimit)
	if shouldNotify && !queueEffects {
		if completionPlan.ID > 0 {
			var delivery agentFinalReportDeliveryResult
			var sendErr error
			if input.Provider == domain.AgentProviderSlack {
				delivery, sendErr = s.sendSlackFinalReportDelivery(ctx, slackDeliveryUserID(input.SlackOwnerUserID, account.UserID), input, reply)
			} else {
				delivery, sendErr = s.sendWeChatWorkFinalReportDelivery(ctx, input.ExternalUserID, plan, reply, string(plan.Status))
			}
			finalDelivery = delivery
			sendResult, sendCount, err = delivery.SendResult, delivery.SendCount, sendErr
			traceStatus := domain.AgentTraceEventSucceeded
			if sendErr != nil {
				traceStatus = domain.AgentTraceEventFailed
			}
			s.recordAgentNotificationTraceEvent(ctx, input, account, session, turn, plan, "final_report_delivery", traceStatus, sendCount, sendErr, agentFinalReportMetadata(delivery))
		} else if input.Provider == domain.AgentProviderSlack {
			sendResult, sendCount, err = s.sendSlackReply(ctx, slackDeliveryUserID(input.SlackOwnerUserID, account.UserID), input.ChatID, reply)
		} else if input.Provider == domain.AgentProviderWeChatILink {
			sendResult, sendCount, err = s.sendWeChatILinkReply(ctx, account.UserID, input.ExternalUserID, turn.ID, reply)
		} else {
			sendResult, sendCount, err = s.sendWeChatWorkReply(ctx, input.ExternalUserID, reply)
		}
		status, message := "succeeded", ""
		if err != nil {
			status, message = "failed", err.Error()
		}
		updated, deliveryErr := s.repository.UpdateAgentTurnDelivery(ctx, account.UserID, turn.ID, status, message, s.now().UTC())
		if deliveryErr != nil {
			return ReceiveChannelMessageResult{ExternalAccount: account, InboundMessage: inbound, Session: session, Turn: turn, Plan: plan, Reply: reply}, deliveryErr
		}
		turn = updated
		if err != nil {
			return ReceiveChannelMessageResult{ExternalAccount: account, InboundMessage: inbound, Session: session, Turn: turn, Plan: plan, Reply: reply}, err
		}
	}
	if auditStatus == "" {
		auditStatus = "succeeded"
	}
	eventType, eventMessage := "agent.turn_reply", "agent turn completed with direct reply"
	if completionPlan.ID > 0 && turn.Status == domain.AgentTurnStatusSucceeded {
		eventType, eventMessage = "agent.turn_completed", "agent turn completed"
		if sendCount > 0 {
			eventType, eventMessage = "wechat_work.reply_sent", "wechat work reply sent"
		}
	}
	if turn.Status == domain.AgentTurnStatusFailed {
		eventType, eventMessage = "agent.turn_failed", turn.ErrorMessage
	}
	metrics.AgentReplyBytes.WithLabelValues(input.Provider, auditStatus).Observe(float64(len([]byte(reply))))
	metrics.AgentReplyChunksTotal.WithLabelValues(input.Provider, auditStatus).Add(float64(sendCount))
	_, err = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		SessionID: session.ID,
		TurnID:    turn.ID,
		UserID:    account.UserID,
		EventType: eventType,
		Status:    auditStatus,
		Message:   eventMessage,
		Metadata: domain.AgentJSON{
			"provider_message_id": input.ProviderMessageID,
			"send_count":          sendCount,
			"reply_bytes":         len([]byte(reply)),
			"text_chunks":         len(replyChunks),
			"text_chunk_bytes":    utf8ByteLengths(replyChunks),
			"observations":        agent.ObservationMetadata(observations),
			"message_type":        finalDelivery.DeliveryMode,
			"template_status":     finalDelivery.TemplateStatus,
			"text_status":         finalDelivery.TextStatus,
			"template_error":      finalDelivery.TemplateError,
			"text_error":          finalDelivery.TextError,
			"progress_url":        finalDelivery.ProgressURL,
		},
		RequestID: input.RequestID,
		TraceID:   input.TraceID,
		CreatedAt: s.now().UTC(),
	})
	if err != nil {
		slog.WarnContext(ctx, "回合审计记录写入失败", "turn_id", turn.ID, "error", err)
	}
	if turn.Status == domain.AgentTurnStatusFailed {
		_, err = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{UserID: account.UserID, SessionID: session.ID, TurnID: turn.ID, EventType: "agent.turn_failure_feedback", Status: turn.DeliveryStatus, Message: "agent turn failure feedback generated", Metadata: domain.AgentJSON{"failure_reason": turn.ErrorMessage, "delivery_status": turn.DeliveryStatus}, RequestID: input.RequestID, TraceID: input.TraceID, CreatedAt: s.now().UTC()})
		if err != nil {
			slog.WarnContext(ctx, "失败反馈审计记录写入失败", "turn_id", turn.ID, "error", err)
		}
	}
	return ReceiveChannelMessageResult{
		ExternalAccount: account,
		InboundMessage:  inbound,
		Session:         session,
		Turn:            turn,
		Plan:            plan,
		Reply:           reply,
		SendResult:      sendResult,
	}, nil
}

// failTurnWithFeedback 关闭失败 turn，并按通知策略生成降级反馈。
func (s *AgentConversationService) failTurnWithFeedback(
	ctx context.Context,
	account domain.ExternalAccount,
	inbound domain.AgentInboundMessage,
	session domain.AgentSession,
	turn domain.AgentTurn,
	input ReceiveChannelMessageInput,
	plan domain.AgentPlan,
	cause error,
) (ReceiveChannelMessageResult, error) {
	if cause == nil {
		cause = fmt.Errorf("agent turn failed")
	}
	if input.Provider == domain.AgentProviderWeChatILink && s.isWeChatTurnStaleOrSuperseded(turn.UserID, input.ExternalUserID, turn.ID) {
		turn.CancelRequested = true
		turn.CancelReason = "已被后续微信消息引导合并"
	}
	turn.ErrorMessage = cause.Error()
	turn.ErrorCode = agentTurnErrorCode(cause)
	reply := strings.TrimSpace(s.generateAgentFeedbackText(ctx, agentFeedbackRequest{Stage: "failed", UserMessage: input.TextContent, Plan: plan, ErrorText: cause.Error(), Cause: cause, ProgressURL: s.agentPlanURLIfAvailable(plan.ID)}))
	if reply == "" {
		reply = agentUserFacingFailureReason(cause.Error())
	}
	return s.finishTurnWithReply(ctx, account, inbound, session, turn, input, plan, reply, nil, "failed")
}

func agentTurnErrorCode(cause error) string {
	var appError *domain.AppError
	if errors.As(cause, &appError) && appError.Code != "" {
		return appError.Code
	}
	if errors.Is(cause, context.DeadlineExceeded) {
		return "agent_turn_timeout"
	}
	if errors.Is(cause, context.Canceled) {
		return "agent_turn_interrupted"
	}
	return "agent_turn_failed"
}
