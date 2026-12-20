package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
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
	wechatCoalesceMaxCount  = 10
	wechatMaxSteersPerCycle = 5
	wechatTypingCallTimeout = 15 * time.Second
)

var (
	wechatCoalesceIdleWindow  = 1500 * time.Millisecond
	wechatCoalesceMaxWindow   = 4000 * time.Millisecond
	wechatSteerDebounceWindow = 800 * time.Millisecond
	wechatTypingRenewInterval = 8 * time.Second
)

type wechatPendingConversation struct {
	UserID          int64
	ExtID           string
	Generation      uint64
	FirstMsgID      string
	LastMsgID       string
	Parts           []string
	Images          []domain.AgentImageRef
	StartedAt       time.Time
	WindowStart     time.Time
	WindowCount     int
	ActiveTurnID    int64
	SteerCount      int
	SteerFirstMsgID string
	SteerLastMsgID  string
	SteerParts      []string
	SteerImages     []domain.AgentImageRef
	SteerTimer      *time.Timer
	Flushed         bool
	Timer           *time.Timer
}

type wechatBurstSnapshot struct {
	UserID     int64
	ExtID      string
	Generation uint64
	FirstMsgID string
	LastMsgID  string
	Parts      []string
	Images     []domain.AgentImageRef
	Steered    bool
}

type wechatTurnCanceler interface {
	RequestAgentTurnCancel(ctx context.Context, userID int64, turnID int64, reason string, now time.Time) (domain.AgentTurn, error)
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
			sender.SendTyping(tCtx, dispatch.UserID, extID, true)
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
			rawBytes, mimeType, dlErr := s.wechatILinkSender.DownloadInboundMedia(ctx, dispatch.UserID, media.Raw)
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

func wechatPendingKey(userID int64, extID string) string {
	return fmt.Sprintf("%d:%s", userID, strings.TrimSpace(extID))
}

func (s *AgentConversationService) enqueueCoalescedWeChatBurst(userID int64, extID string, msgID string, text string, images []domain.AgentImageRef) {
	now := time.Now().UTC()
	if s.now != nil {
		now = s.now().UTC()
	}
	key := wechatPendingKey(userID, extID)
	var (
		flushNow         *wechatBurstSnapshot
		supersededTurnID int64
		supersededUserID int64
	)
	useLivePiSteer := strings.EqualFold(strings.TrimSpace(s.agentEngine), "pi") && s.piClient != nil

	s.wechatBurstMu.Lock()
	if s.wechatPending == nil {
		s.wechatPending = map[string]*wechatPendingConversation{}
	}
	if s.wechatSuperseded == nil {
		s.wechatSuperseded = map[int64]bool{}
	}

	pending := s.wechatPending[key]
	if pending != nil && pending.Flushed && pending.SteerCount >= wechatMaxSteersPerCycle {
		pending = nil
	}

	if pending == nil {
		pending = &wechatPendingConversation{
			UserID:      userID,
			ExtID:       extID,
			Generation:  1,
			FirstMsgID:  msgID,
			LastMsgID:   msgID,
			StartedAt:   now,
			WindowStart: now,
		}
		s.wechatPending[key] = pending
	} else if pending.Flushed && pending.ActiveTurnID > 0 && useLivePiSteer {
		// Pi 引擎支持原生运行中引导（session.steer）：不取消当前轮、不丢弃已查工具结果，短防抖合并连发追问后注入。
		pending.SteerCount++
		if pending.SteerFirstMsgID == "" {
			pending.SteerFirstMsgID = msgID
		}
		pending.SteerLastMsgID = msgID
		pending.SteerParts = append(pending.SteerParts, text)
		for _, img := range images {
			if len(pending.SteerImages) < domain.AgentMaxImagesPerMessage {
				pending.SteerImages = append(pending.SteerImages, img)
			}
		}
		if pending.SteerTimer != nil {
			pending.SteerTimer.Stop()
		}
		current := pending
		delay := wechatSteerDebounceWindow
		if delay <= 0 {
			delay = 50 * time.Millisecond
		}
		current.SteerTimer = time.AfterFunc(delay, func() {
			s.wechatBurstMu.Lock()
			if len(current.SteerParts) == 0 && len(current.SteerImages) == 0 {
				s.wechatBurstMu.Unlock()
				return
			}
			parts := append([]string(nil), current.SteerParts...)
			imgs := append([]domain.AgentImageRef(nil), current.SteerImages...)
			firstID := current.SteerFirstMsgID
			lastID := current.SteerLastMsgID
			activeTurn := current.ActiveTurnID
			uID := current.UserID
			eID := current.ExtID
			current.SteerParts = nil
			current.SteerImages = nil
			current.SteerFirstMsgID = ""
			current.SteerLastMsgID = ""
			current.SteerTimer = nil
			s.wechatBurstMu.Unlock()
			observability.SafeGo(nil, "service.agent.wechat_live_steer", func() {
				s.dispatchWeChatLiveSteer(uID, eID, activeTurn, firstID, lastID, parts, imgs)
			})
		})
		s.wechatBurstMu.Unlock()
		return
	} else {
		if pending.Flushed {
			pending.SteerCount++
			pending.Generation++
			pending.Flushed = false
			pending.WindowStart = now
			pending.WindowCount = 0
			if pending.ActiveTurnID > 0 {
				supersededTurnID = pending.ActiveTurnID
				supersededUserID = pending.UserID
				s.wechatSuperseded[supersededTurnID] = true
				pending.ActiveTurnID = 0
			}
		} else {
			pending.Generation++
		}
		pending.LastMsgID = msgID
	}

	pending.Parts = append(pending.Parts, text)
	for _, img := range images {
		if len(pending.Images) < domain.AgentMaxImagesPerMessage {
			pending.Images = append(pending.Images, img)
		}
	}
	pending.WindowCount++
	if pending.Timer != nil {
		pending.Timer.Stop()
	}

	gen := pending.Generation
	if pending.WindowCount >= wechatCoalesceMaxCount || now.Sub(pending.WindowStart) >= wechatCoalesceMaxWindow {
		pending.Flushed = true
		flushNow = snapshotWeChatBurst(pending)
	} else {
		delay := wechatCoalesceIdleWindow
		remainingMax := wechatCoalesceMaxWindow - now.Sub(pending.WindowStart)
		if remainingMax < delay {
			delay = remainingMax
		}
		if delay <= 0 {
			pending.Flushed = true
			flushNow = snapshotWeChatBurst(pending)
		} else {
			current := pending
			current.Timer = time.AfterFunc(delay, func() {
				s.wechatBurstMu.Lock()
				active, ok := s.wechatPending[key]
				if !ok || active != current || active.Generation != gen || active.Flushed {
					s.wechatBurstMu.Unlock()
					return
				}
				active.Flushed = true
				snap := snapshotWeChatBurst(active)
				s.wechatBurstMu.Unlock()
				observability.SafeGo(nil, "service.agent.wechat_flush_burst", func() {
					s.flushWeChatInboundBurst(context.Background(), snap)
				})
			})
		}
	}
	s.wechatBurstMu.Unlock()

	if supersededTurnID > 0 {
		s.cancelSupersededWeChatTurn(supersededUserID, supersededTurnID)
	}
	if flushNow != nil {
		s.flushWeChatInboundBurst(context.Background(), flushNow)
	}
}

func snapshotWeChatBurst(p *wechatPendingConversation) *wechatBurstSnapshot {
	parts := append([]string(nil), p.Parts...)
	images := append([]domain.AgentImageRef(nil), p.Images...)
	return &wechatBurstSnapshot{
		UserID:     p.UserID,
		ExtID:      p.ExtID,
		Generation: p.Generation,
		FirstMsgID: p.FirstMsgID,
		LastMsgID:  p.LastMsgID,
		Parts:      parts,
		Images:     images,
		Steered:    p.SteerCount > 0,
	}
}

func buildWeChatMergedPrompt(parts []string, steered bool) string {
	if len(parts) == 0 {
		return ""
	}
	if len(parts) == 1 {
		return parts[0]
	}
	var b strings.Builder
	if steered {
		b.WriteString("（用户在你回复前又补充了引导消息，请结合以下全部内容一次性综合回复，不要分段重复作答：）\n")
	}
	b.WriteString(parts[0])
	for _, part := range parts[1:] {
		b.WriteString("\n[补充] ")
		b.WriteString(part)
	}
	return b.String()
}

func (s *AgentConversationService) dispatchWeChatLiveSteer(
	userID int64,
	extID string,
	activeTurnID int64,
	firstMsgID string,
	lastMsgID string,
	parts []string,
	images []domain.AgentImageRef,
) {
	if s == nil || (len(parts) == 0 && len(images) == 0) {
		return
	}
	mergedText := buildWeChatMergedPrompt(parts, false)
	var piImages []AgentPiImageInput
	if len(images) > 0 {
		piImages = s.loadAgentImagesForPi(context.Background(), userID, domain.AgentJSON{"images": images})
	}
	if s.piClient != nil {
		steerCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		res, err := s.piClient.SteerSession(steerCtx, AgentPiSteerRequest{
			SessionKey: primaryAgentSessionKey(userID),
			Message:    mergedText,
			Images:     piImages,
			Mode:       "steer",
		})
		cancel()
		if err == nil && res.Status == "steered" {
			slog.Info("wechat ilink steered live pi turn", "user_id", userID, "turn_id", activeTurnID, "pi_turn_id", res.TurnID, "parts", len(parts))
			if s.wechatILinkSender != nil {
				tCtx, tCancel := context.WithTimeout(context.Background(), wechatTypingCallTimeout)
				s.wechatILinkSender.SendTyping(tCtx, userID, extID, true)
				tCancel()
			}
			s.appendWeChatSteerTranscript(userID, activeTurnID, mergedText, images)
			return
		}
		slog.Info("wechat ilink live steer fallback to new burst", "user_id", userID, "turn_id", activeTurnID, "status", res.Status, "reason", res.Reason, "error", err)
	}

	// 当前轮刚结束或尚未进入 Pi 流式执行：无损转成新一轮普通对话，绝不丢弃用户追问。
	now := time.Now().UTC()
	if s.now != nil {
		now = s.now().UTC()
	}
	if firstMsgID == "" {
		firstMsgID = fmt.Sprintf("steer-%d", now.UnixNano())
	}
	if lastMsgID == "" {
		lastMsgID = firstMsgID
	}
	s.wechatBurstMu.Lock()
	if s.wechatPending == nil {
		s.wechatPending = map[string]*wechatPendingConversation{}
	}
	key := wechatPendingKey(userID, extID)
	next := &wechatPendingConversation{
		UserID:      userID,
		ExtID:       extID,
		Generation:  1,
		FirstMsgID:  firstMsgID,
		LastMsgID:   lastMsgID,
		Parts:       append([]string(nil), parts...),
		Images:      append([]domain.AgentImageRef(nil), images...),
		StartedAt:   now,
		WindowStart: now,
		WindowCount: len(parts),
		Flushed:     true,
	}
	if prev := s.wechatPending[key]; prev != nil && prev.ActiveTurnID == activeTurnID {
		next.Generation = prev.Generation + 1
	}
	s.wechatPending[key] = next
	snap := snapshotWeChatBurst(next)
	s.wechatBurstMu.Unlock()
	s.flushWeChatInboundBurst(context.Background(), snap)
}

func (s *AgentConversationService) appendWeChatSteerTranscript(userID int64, turnID int64, text string, images []domain.AgentImageRef) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	now := s.now().UTC()
	externalUserID := fmt.Sprintf("web:%d", userID)
	account, err := s.repository.EnsureExternalAccount(context.Background(), domain.ExternalAccount{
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
		return
	}
	session, err := s.resolveWebConversationSession(context.Background(), account, 0, "assistant", now)
	if err != nil {
		return
	}
	meta := domain.AgentJSON{"steered": true, "provider": domain.AgentProviderWeChatILink}
	if len(images) > 0 {
		meta["images"] = images
	}
	if _, err := s.repository.AppendTranscriptEntry(context.Background(), domain.AgentTranscriptEntry{
		SessionID: session.ID,
		TurnID:    turnID,
		UserID:    userID,
		Role:      domain.AgentTranscriptRoleUser,
		Content:   text,
		Metadata:  meta,
		CreatedAt: now,
	}); err != nil {
		slog.Warn("append wechat steer transcript failed", "user_id", userID, "turn_id", turnID, "error", err)
	}
}

func (s *AgentConversationService) cancelSupersededWeChatTurn(userID int64, turnID int64) {
	if s == nil || turnID < 1 {
		return
	}
	slog.Info("wechat ilink canceling superseded turn", "turn_id", turnID)
	if proc := s.lookupAgentProcess(domain.AgentPlan{TurnID: turnID}); proc != nil {
		proc.requestStop()
	}
	if canceler, ok := s.repository.(wechatTurnCanceler); ok && userID > 0 {
		cCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = canceler.RequestAgentTurnCancel(cCtx, userID, turnID, "已被后续微信消息引导合并", s.now().UTC())
	}
}

func (s *AgentConversationService) isWeChatTurnSuperseded(turnID int64) bool {
	if s == nil || turnID < 1 {
		return false
	}
	s.wechatBurstMu.Lock()
	defer s.wechatBurstMu.Unlock()
	return s.wechatSuperseded[turnID]
}

func (s *AgentConversationService) isWeChatTurnStaleOrSuperseded(userID int64, extID string, turnID int64) bool {
	if s == nil || turnID < 1 {
		return false
	}
	target := wechatPendingKey(userID, extID)
	s.wechatBurstMu.Lock()
	defer s.wechatBurstMu.Unlock()
	if s.wechatSuperseded[turnID] {
		return true
	}
	if strings.TrimSpace(extID) != "" && s.wechatPending != nil {
		if cur, ok := s.wechatPending[target]; ok && cur != nil {
			if cur.ActiveTurnID != turnID {
				return true
			}
		}
	}
	return false
}

func (s *AgentConversationService) clearWeChatPendingGeneration(userID int64, extID string, gen uint64) {
	if s == nil {
		return
	}
	target := wechatPendingKey(userID, extID)
	s.wechatBurstMu.Lock()
	defer s.wechatBurstMu.Unlock()
	if cur, ok := s.wechatPending[target]; ok && cur != nil && cur.Generation == gen {
		if cur.Timer != nil {
			cur.Timer.Stop()
		}
		delete(s.wechatPending, target)
	}
}

func (s *AgentConversationService) completeWeChatTurnDelivery(userID int64, extID string, turnID int64) {
	if s == nil || turnID < 1 {
		return
	}
	target := wechatPendingKey(userID, extID)
	s.wechatBurstMu.Lock()
	defer s.wechatBurstMu.Unlock()
	if strings.TrimSpace(extID) != "" && s.wechatPending != nil {
		if cur, ok := s.wechatPending[target]; ok && cur != nil && cur.ActiveTurnID == turnID && cur.Flushed {
			if cur.Timer != nil {
				cur.Timer.Stop()
			}
			delete(s.wechatPending, target)
		}
	}
	delete(s.wechatSuperseded, turnID)
	if len(s.wechatSuperseded) > 256 {
		s.wechatSuperseded = map[int64]bool{}
	}
}

func (s *AgentConversationService) claimWeChatTurnDelivery(userID int64, extID string, turnID int64) bool {
	if s == nil || turnID < 1 {
		return false
	}
	target := wechatPendingKey(userID, extID)
	s.wechatBurstMu.Lock()
	defer s.wechatBurstMu.Unlock()
	if s.wechatSuperseded[turnID] {
		delete(s.wechatSuperseded, turnID)
		return false
	}
	if strings.TrimSpace(extID) != "" && s.wechatPending != nil {
		if cur, ok := s.wechatPending[target]; ok && cur != nil {
			if cur.ActiveTurnID != turnID || !cur.Flushed {
				return false
			}
			// 若已有尚未触发防抖的 Steer 追问，保留 SteerTimer 让它在稍后检测到 not_active 时无损开启新轮次。
			if cur.Timer != nil {
				cur.Timer.Stop()
			}
			delete(s.wechatPending, target)
		}
	}
	if len(s.wechatSuperseded) > 256 {
		s.wechatSuperseded = map[int64]bool{}
	}
	return true
}

func (s *AgentConversationService) hasActiveWeChatPending(userID int64, extID string) bool {
	if s == nil {
		return false
	}
	if strings.TrimSpace(extID) == "" {
		return false
	}
	target := wechatPendingKey(userID, extID)
	s.wechatBurstMu.Lock()
	defer s.wechatBurstMu.Unlock()
	return s.wechatPending[target] != nil
}

func (s *AgentConversationService) isWeChatGenerationCurrent(userID int64, extID string, gen uint64) bool {
	s.wechatBurstMu.Lock()
	defer s.wechatBurstMu.Unlock()
	cur, ok := s.wechatPending[wechatPendingKey(userID, extID)]
	return !ok || cur.Generation == gen
}

func (s *AgentConversationService) flushWeChatInboundBurst(ctx context.Context, snap *wechatBurstSnapshot) {
	if snap == nil || len(snap.Parts) == 0 {
		return
	}
	if !s.isWeChatGenerationCurrent(snap.UserID, snap.ExtID, snap.Generation) {
		return
	}

	startedAt := time.Now()
	mergedText := buildWeChatMergedPrompt(snap.Parts, snap.Steered)
	msgType := "text"
	if len(snap.Images) > 0 {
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
		UserID:         snap.UserID,
		Provider:       domain.AgentProviderWeChatILink,
		ExternalUserID: snap.ExtID,
		DisplayName:    "WeChat:" + snap.ExtID,
		BindingStatus:  domain.ExternalAccountBindingStatusActive,
	})
	if err != nil {
		status = "failed"
		opErr = err
		s.clearWeChatPendingGeneration(snap.UserID, snap.ExtID, snap.Generation)
		return
	}

	admission := s.agentTaskAdmissionDecision(ctx, account.UserID, domain.AgentProviderWeChatILink, 0)
	if !admission.Allowed {
		status = "throttled"
		s.clearWeChatPendingGeneration(snap.UserID, snap.ExtID, snap.Generation)
		if s.wechatILinkSender != nil {
			_, _, _ = s.wechatILinkSender.SendText(ctx, snap.UserID, snap.ExtID, "throttle:"+snap.LastMsgID, "当前 Agent 任务达到用户级运行限制。\n原因："+admission.Reason)
			s.wechatILinkSender.SendTyping(ctx, snap.UserID, snap.ExtID, false)
		}
		metrics.AgentInboundMessagesTotal.WithLabelValues(domain.AgentProviderWeChatILink, msgType, "throttled").Inc()
		return
	}

	store, ok := s.repository.(slackInboundStore)
	if !ok {
		status = "failed"
		opErr = fmt.Errorf("wechat inbound queue is unavailable")
		s.clearWeChatPendingGeneration(snap.UserID, snap.ExtID, snap.Generation)
		return
	}

	now := time.Now().UTC()
	if s.now != nil {
		now = s.now().UTC()
	}
	providerMsgID := fmt.Sprintf("wechat_ilink:%s:g%d", snap.FirstMsgID, snap.Generation)
	payload := domain.AgentJSON{"channel": domain.AgentProviderWeChatILink}
	if len(snap.Images) > 0 {
		payload["images"] = snap.Images
	}
	transcriptMeta := domain.AgentJSON{"provider_message_id": providerMsgID}
	if len(snap.Images) > 0 {
		transcriptMeta["images"] = snap.Images
	}

	inbound, session, turn, err := store.EnqueueSlackInbound(ctx, domain.AgentInboundMessage{
		UserID:            account.UserID,
		ExternalAccountID: account.ID,
		Provider:          domain.AgentProviderWeChatILink,
		ProviderMessageID: providerMsgID,
		ExternalUserID:    snap.ExtID,
		ChatID:            snap.ExtID,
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
		s.clearWeChatPendingGeneration(snap.UserID, snap.ExtID, snap.Generation)
		metrics.AgentInboundMessagesTotal.WithLabelValues(domain.AgentProviderWeChatILink, msgType, "failed").Inc()
		return
	}
	if turn.ID == 0 {
		s.clearWeChatPendingGeneration(snap.UserID, snap.ExtID, snap.Generation)
		metrics.AgentInboundMessagesTotal.WithLabelValues(domain.AgentProviderWeChatILink, msgType, "duplicate").Inc()
		return
	}

	s.wechatBurstMu.Lock()
	cur := s.wechatPending[wechatPendingKey(account.UserID, snap.ExtID)]
	supersededBeforeEnqueue := cur != nil && cur.Generation != snap.Generation
	if supersededBeforeEnqueue {
		if s.wechatSuperseded == nil {
			s.wechatSuperseded = map[int64]bool{}
		}
		s.wechatSuperseded[turn.ID] = true
	} else if cur != nil {
		cur.ActiveTurnID = turn.ID
	}
	s.wechatBurstMu.Unlock()

	if supersededBeforeEnqueue {
		s.cancelSupersededWeChatTurn(account.UserID, turn.ID)
		return
	}

	metrics.AgentInboundMessagesTotal.WithLabelValues(domain.AgentProviderWeChatILink, msgType, "received").Inc()
	span.SetAttributes(attribute.Int64("agent.session_id", session.ID))
	span.SetAttributes(attribute.Int64("agent.turn_id", turn.ID))

	if s.processInline || !s.persistentQueue {
		stopTyping := s.startWeChatTypingKeepalive(ctx, snap.UserID, snap.ExtID)
		defer stopTyping()
		_, _ = s.processTurn(context.WithoutCancel(ctx), account, inbound, session, turn, ReceiveChannelMessageInput{
			Provider:          domain.AgentProviderWeChatILink,
			ProviderMessageID: providerMsgID,
			ExternalUserID:    snap.ExtID,
			ChatID:            snap.ExtID,
			ChatType:          "direct",
			MsgType:           msgType,
			TextContent:       mergedText,
		})
	}
}

func (s *AgentConversationService) startWeChatTypingKeepalive(ctx context.Context, userID int64, extID string) func() {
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
			sender.SendTyping(tCtx, userID, target, true)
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

func (s *AgentConversationService) sendWeChatILinkReply(ctx context.Context, userID int64, toUserID string, turnID int64, reply string) (notifier.ChannelSendResult, int, error) {
	if s == nil || s.wechatILinkSender == nil {
		return notifier.ChannelSendResult{}, 0, ErrWeChatUnavailable
	}
	target := strings.TrimSpace(toUserID)
	if !s.claimWeChatTurnDelivery(userID, target, turnID) {
		return notifier.ChannelSendResult{}, 0, nil
	}
	sendCtx, cancel := s.outboundNotificationContext(ctx)
	defer cancel()
	key := fmt.Sprintf("turn:%d", turnID)
	res, count, err := s.wechatILinkSender.SendText(sendCtx, userID, target, key, reply)
	if !s.hasActiveWeChatPending(userID, target) {
		s.wechatILinkSender.SendTyping(sendCtx, userID, target, false)
	}
	return res, count, err
}
