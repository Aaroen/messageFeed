package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	wechatchannel "messagefeed/internal/channel/wechat"
	"messagefeed/internal/domain"
	"messagefeed/internal/metrics"
	"messagefeed/internal/notifier"
	"messagefeed/internal/observability"

	"go.opentelemetry.io/otel/attribute"
)

const (
	wechatCoalesceIdleWindow = 1200 * time.Millisecond
	wechatCoalesceMaxWindow  = 4000 * time.Millisecond
	wechatCoalesceMaxCount   = 3
	wechatTypingCallTimeout  = 15 * time.Second
)

var wechatTypingRenewInterval = 8 * time.Second

type wechatInboundBurst struct {
	UserID     int64
	ExtID      string
	FirstMsgID string
	Parts      []string
	Images     []domain.AgentImageRef
	StartedAt  time.Time
	Count      int
	Timer      *time.Timer
}

func (s *AgentConversationService) ReceiveWeChatEvent(ctx context.Context, dispatch WeChatInboundDispatch) error {
	if s == nil || s.repository == nil {
		metrics.AgentTurnsTotal.WithLabelValues(domain.AgentProviderWeChatILink, "failed").Inc()
		return domain.NewAppError(domain.ErrorKindUnavailable, "agent_conversation_unavailable", "agent conversation service is unavailable", "service.agent.receive_wechat_ilink", true, nil)
	}
	extID := strings.TrimSpace(dispatch.Event.ExternalUserID)
	msgID := strings.TrimSpace(dispatch.Event.MessageID)
	if dispatch.UserID < 1 || extID == "" {
		return fmt.Errorf("%w: user id and external user id are required", domain.ErrInvalidInput)
	}
	if msgID == "" {
		msgID = fmt.Sprintf("ts-%d", s.now().UTC().UnixNano())
	}

	if s.wechatILinkSender != nil {
		sender := s.wechatILinkSender
		observability.SafeGo(nil, "service.agent.wechat_typing_start", func() {
			tCtx, cancel := context.WithTimeout(context.Background(), wechatTypingCallTimeout)
			defer cancel()
			sender.SendTyping(tCtx, extID, true)
		})
	}

	var imgRefs []domain.AgentImageRef
	if s.wechatILinkSender != nil && len(dispatch.Event.Media) > 0 {
		var imgInputs []domain.AgentImageInput
		for i, media := range dispatch.Event.Media {
			if media.ItemType != wechatchannel.ItemTypeImage {
				continue
			}
			if len(imgInputs) >= domain.AgentMaxImagesPerMessage {
				break
			}
			rawBytes, mimeType, dlErr := s.wechatILinkSender.DownloadInboundMedia(ctx, media.Raw)
			if dlErr != nil {
				continue
			}
			imgInputs = append(imgInputs, domain.AgentImageInput{
				Data:     base64.StdEncoding.EncodeToString(rawBytes),
				MimeType: mimeType,
				Name:     fmt.Sprintf("wechat-%d.jpg", i+1),
			})
		}
		if len(imgInputs) > 0 {
			if stored, storeErr := s.persistAgentImages(ctx, dispatch.UserID, imgInputs); storeErr == nil {
				imgRefs = agentImageRefs(stored)
			}
		}
	}

	text := strings.TrimSpace(dispatch.Event.Text)
	if strings.TrimSpace(dispatch.QuotedText) != "" {
		text = strings.TrimSpace("[引用消息]\n" + strings.TrimSpace(dispatch.QuotedText) + "\n\n" + text)
	} else if dispatch.HasQuoteRef {
		text = strings.TrimSpace("[引用消息：原文已过期或不可见]\n\n" + text)
	}
	if text == "" && len(imgRefs) > 0 {
		text = "请结合我发送的图片回答。"
	}
	if text == "" {
		return nil
	}

	s.enqueueCoalescedWeChatBurst(dispatch.UserID, extID, msgID, text, imgRefs)
	return nil
}

func (s *AgentConversationService) enqueueCoalescedWeChatBurst(userID int64, extID string, msgID string, text string, images []domain.AgentImageRef) {
	now := s.now().UTC()
	var flushNow *wechatInboundBurst

	s.wechatBurstMu.Lock()
	if s.wechatBursts == nil {
		s.wechatBursts = map[string]*wechatInboundBurst{}
	}
	burst, exists := s.wechatBursts[extID]
	if !exists {
		burst = &wechatInboundBurst{
			UserID:     userID,
			ExtID:      extID,
			FirstMsgID: msgID,
			StartedAt:  now,
		}
		s.wechatBursts[extID] = burst
	}
	burst.Parts = append(burst.Parts, text)
	for _, img := range images {
		if len(burst.Images) < domain.AgentMaxImagesPerMessage {
			burst.Images = append(burst.Images, img)
		}
	}
	burst.Count++
	if burst.Timer != nil {
		burst.Timer.Stop()
	}
	if burst.Count >= wechatCoalesceMaxCount || now.Sub(burst.StartedAt) >= wechatCoalesceMaxWindow {
		delete(s.wechatBursts, extID)
		flushNow = burst
	} else {
		delay := wechatCoalesceIdleWindow
		remainingMax := wechatCoalesceMaxWindow - now.Sub(burst.StartedAt)
		if remainingMax < delay {
			delay = remainingMax
		}
		if delay <= 0 {
			delete(s.wechatBursts, extID)
			flushNow = burst
		} else {
			current := burst
			current.Timer = time.AfterFunc(delay, func() {
				s.wechatBurstMu.Lock()
				active, ok := s.wechatBursts[extID]
				if !ok || active != current {
					s.wechatBurstMu.Unlock()
					return
				}
				delete(s.wechatBursts, extID)
				s.wechatBurstMu.Unlock()
				observability.SafeGo(nil, "service.agent.wechat_flush_burst", func() {
					s.flushWeChatInboundBurst(context.Background(), current)
				})
			})
		}
	}
	s.wechatBurstMu.Unlock()

	if flushNow != nil {
		s.flushWeChatInboundBurst(context.Background(), flushNow)
	}
}

func (s *AgentConversationService) flushWeChatInboundBurst(ctx context.Context, burst *wechatInboundBurst) {
	if burst == nil || len(burst.Parts) == 0 {
		return
	}
	startedAt := time.Now()
	mergedText := strings.Join(burst.Parts, "\n")
	msgType := "text"
	if len(burst.Images) > 0 {
		msgType = "image"
	}

	status := "succeeded"
	ctx, span := observability.StartSpan(ctx, "service.agent.receive_wechat_ilink",
		attribute.String("agent.provider", domain.AgentProviderWeChatILink),
		attribute.String("message.type", msgType),
		attribute.Int("message.text_chars", len([]rune(mergedText))),
	)
	var opErr error
	defer func() {
		span.SetAttributes(attribute.String("agent.turn.status", status))
		metrics.AgentTurnsTotal.WithLabelValues(domain.AgentProviderWeChatILink, status).Inc()
		metrics.AgentTurnDuration.WithLabelValues(domain.AgentProviderWeChatILink, status).Observe(time.Since(startedAt).Seconds())
		observability.EndSpan(span, opErr)
	}()

	account, err := s.repository.EnsureExternalAccount(ctx, domain.ExternalAccount{
		UserID:         burst.UserID,
		Provider:       domain.AgentProviderWeChatILink,
		ExternalUserID: burst.ExtID,
		DisplayName:    "WeChat:" + burst.ExtID,
		BindingStatus:  domain.ExternalAccountBindingStatusActive,
	})
	if err != nil {
		status = "failed"
		opErr = err
		return
	}

	admission := s.agentTaskAdmissionDecision(ctx, account.UserID, domain.AgentProviderWeChatILink, 0)
	if !admission.Allowed {
		status = "throttled"
		if s.wechatILinkSender != nil {
			_, _, _ = s.wechatILinkSender.SendText(ctx, burst.ExtID, "throttle:"+burst.FirstMsgID, "当前 Agent 任务达到用户级运行限制。\n原因："+admission.Reason)
			s.wechatILinkSender.SendTyping(ctx, burst.ExtID, false)
		}
		metrics.AgentInboundMessagesTotal.WithLabelValues(domain.AgentProviderWeChatILink, msgType, "throttled").Inc()
		return
	}

	store, ok := s.repository.(slackInboundStore)
	if !ok {
		status = "failed"
		opErr = fmt.Errorf("wechat inbound queue is unavailable")
		return
	}

	now := s.now().UTC()
	providerMsgID := "wechat_ilink:" + burst.FirstMsgID
	payload := domain.AgentJSON{"channel": domain.AgentProviderWeChatILink}
	if len(burst.Images) > 0 {
		payload["images"] = burst.Images
	}
	transcriptMeta := domain.AgentJSON{"provider_message_id": providerMsgID}
	if len(burst.Images) > 0 {
		transcriptMeta["images"] = burst.Images
	}

	inbound, session, turn, err := store.EnqueueSlackInbound(ctx, domain.AgentInboundMessage{
		UserID:            account.UserID,
		ExternalAccountID: account.ID,
		Provider:          domain.AgentProviderWeChatILink,
		ProviderMessageID: providerMsgID,
		ExternalUserID:    burst.ExtID,
		ChatID:            burst.ExtID,
		ChatType:          "direct",
		MsgType:           msgType,
		TextContent:       mergedText,
		Payload:           payload,
		Status:            domain.AgentInboundMessageStatusReceived,
	}, domain.AgentSession{
		UserID:            account.UserID,
		ExternalAccountID: account.ID,
		Provider:          domain.AgentProviderWeb,
		ChannelSessionKey: primaryAgentSessionKey(account.UserID),
		Status:            domain.AgentSessionStatusActive,
		Title:             "主会话",
		StartedAt:         now,
		LastActiveAt:      now,
	}, domain.AgentTurn{
		UserID:    account.UserID,
		Status:    domain.AgentTurnStatusQueued,
		InputText: mergedText,
		StartedAt: now,
	}, domain.AgentTranscriptEntry{
		UserID:    account.UserID,
		Role:      domain.AgentTranscriptRoleUser,
		Content:   mergedText,
		CreatedAt: now,
		Metadata:  transcriptMeta,
	})
	if err != nil {
		status = "failed"
		opErr = err
		metrics.AgentInboundMessagesTotal.WithLabelValues(domain.AgentProviderWeChatILink, msgType, "failed").Inc()
		return
	}
	if turn.ID == 0 {
		metrics.AgentInboundMessagesTotal.WithLabelValues(domain.AgentProviderWeChatILink, msgType, "duplicate").Inc()
		return
	}
	metrics.AgentInboundMessagesTotal.WithLabelValues(domain.AgentProviderWeChatILink, msgType, "received").Inc()
	span.SetAttributes(attribute.Int64("agent.session_id", session.ID))
	span.SetAttributes(attribute.Int64("agent.turn_id", turn.ID))

	if s.processInline || !s.persistentQueue {
		stopTyping := s.startWeChatTypingKeepalive(ctx, burst.ExtID)
		defer stopTyping()
		_, _ = s.processTurn(context.WithoutCancel(ctx), account, inbound, session, turn, ReceiveChannelMessageInput{
			Provider:          domain.AgentProviderWeChatILink,
			ProviderMessageID: providerMsgID,
			ExternalUserID:    burst.ExtID,
			ChatID:            burst.ExtID,
			ChatType:          "direct",
			MsgType:           msgType,
			TextContent:       mergedText,
		})
	}
}

func (s *AgentConversationService) startWeChatTypingKeepalive(ctx context.Context, extID string) func() {
	if s == nil || s.wechatILinkSender == nil {
		return func() {}
	}
	target := strings.TrimSpace(extID)
	if target == "" {
		return func() {}
	}
	sender := s.wechatILinkSender
	keepCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	interval := wechatTypingRenewInterval
	if interval <= 0 {
		interval = 8 * time.Second
	}

	observability.SafeGo(nil, "service.agent.wechat_typing_keepalive", func() {
		defer close(done)
		fire := func() {
			tCtx, tCancel := context.WithTimeout(keepCtx, wechatTypingCallTimeout)
			defer tCancel()
			sender.SendTyping(tCtx, target, true)
		}
		fire()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-keepCtx.Done():
				return
			case <-ticker.C:
				fire()
			}
		}
	})

	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func (s *AgentConversationService) sendWeChatILinkReply(ctx context.Context, toUserID string, turnID int64, reply string) (notifier.ChannelSendResult, int, error) {
	if s == nil || s.wechatILinkSender == nil {
		return notifier.ChannelSendResult{}, 0, ErrWeChatUnavailable
	}
	sendCtx, cancel := s.outboundNotificationContext(ctx)
	defer cancel()
	key := fmt.Sprintf("turn:%d", turnID)
	res, count, err := s.wechatILinkSender.SendText(sendCtx, strings.TrimSpace(toUserID), key, reply)
	s.wechatILinkSender.SendTyping(sendCtx, strings.TrimSpace(toUserID), false)
	return res, count, err
}
