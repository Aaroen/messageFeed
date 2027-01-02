package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	slackchannel "messagefeed/internal/channel/slack"
	"messagefeed/internal/domain"
	"messagefeed/internal/metrics"
	"messagefeed/internal/notifier"
	"messagefeed/internal/observability"

	"go.opentelemetry.io/otel/attribute"
)

// AgentSlackSender 抽象 Slack 出站消息能力，按用户解析各自的 Bot 凭据。
type AgentSlackSender interface {
	PostMessage(ctx context.Context, userID int64, message notifier.SlackMessage) (notifier.SlackSendResult, error)
}

// AgentSlackFileDownloader 抽象 Slack 私有文件下载能力，按用户解析各自的 Bot 凭据。
type AgentSlackFileDownloader interface {
	DownloadFile(ctx context.Context, userID int64, rawURL string, maxBytes int64) ([]byte, string, error)
}

// AgentSlackChannelDefaults 抽象按用户解析默认 Slack 推送频道的能力。
type AgentSlackChannelDefaults interface {
	DefaultChannelForUser(ctx context.Context, userID int64) (string, error)
}

// AgentSlackUserConfigChecker 抽象判断用户是否启用了个人独立 Slack App 配置的能力。
type AgentSlackUserConfigChecker interface {
	HasEnabledUserSlackConfig(ctx context.Context, userID int64) (bool, error)
}

// slackExternalAccountEnsurer 在 Slack 成员尚未绑定时创建归属连接用户的绑定记录。
type slackExternalAccountEnsurer interface {
	EnsureSlackOwnerAccount(ctx context.Context, account domain.ExternalAccount) (domain.ExternalAccount, error)
}

// slackDeliveryUserID 决定回复使用哪个用户的 Bot 凭据：优先接收消息的连接归属用户。
func slackDeliveryUserID(ownerUserID int64, fallback int64) int64 {
	if ownerUserID > 0 {
		return ownerUserID
	}
	return fallback
}

func WithAgentConversationSlackSender(sender AgentSlackSender) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.slackSender = sender
	}
}

func WithAgentConversationSlackDefaultChannel(channelID string) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.slackDefaultChannel = strings.TrimSpace(channelID)
	}
}

func WithAgentConversationSlackChannelResolver(resolver func(ctx context.Context, userID int64) (string, error)) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.slackChannelResolver = resolver
	}
}

func WithAgentConversationWebhookHTTPClient(client *http.Client) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.webhookHTTPClient = client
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
// ownerUserID 是该 Socket Mode 连接所属用户，用于入站归属与出站回复凭据解析。
func (s *AgentConversationService) ReceiveSlackEvent(ctx context.Context, ownerUserID int64, event slackchannel.InboundEvent) error {
	providerMsgID := strings.TrimSpace(event.EventID)
	if event.ChannelID != "" && event.MessageTS != "" {
		providerMsgID = fmt.Sprintf("slack:%s:%s:%s", event.TeamID, event.ChannelID, event.MessageTS)
	}
	result, err := s.ReceiveSlackMessage(ctx, ReceiveChannelMessageInput{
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
		SlackFiles:        event.Files,
		SlackOwnerUserID:  ownerUserID,
		EventType:         event.EventType,
		RequestID:         event.EventID,
	})
	if err == nil && result.Reply != "" && s.slackSender != nil {
		_, _, _ = s.sendSlackReply(ctx, slackDeliveryUserID(ownerUserID, result.ExternalAccount.UserID), event.ChannelID, result.Reply)
	}
	return err
}

type slackInboundStore interface {
	EnqueueSlackInbound(context.Context, domain.AgentInboundMessage, domain.AgentSession, domain.AgentTurn, domain.AgentTranscriptEntry) (domain.AgentInboundMessage, domain.AgentSession, domain.AgentTurn, error)
}

// ReceiveSlackMessage 接收 Slack 群聊 @ 与私聊消息，复用现有幂等入库、会话与 Agent 执行管线。
func (s *AgentConversationService) ReceiveSlackMessage(ctx context.Context, input ReceiveChannelMessageInput) (ReceiveChannelMessageResult, error) {
	startedAt := time.Now()
	if s == nil || s.repository == nil {
		metrics.AgentTurnsTotal.WithLabelValues(domain.AgentProviderSlack, "failed").Inc()
		metrics.AgentTurnDuration.WithLabelValues(domain.AgentProviderSlack, "failed").Observe(time.Since(startedAt).Seconds())
		return ReceiveChannelMessageResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_conversation_unavailable", "agent conversation service is unavailable", "service.agent.receive_slack", true, nil)
	}
	if strings.TrimSpace(input.ChatID) == "" || strings.TrimSpace(input.ThreadTS) == "" {
		return ReceiveChannelMessageResult{}, fmt.Errorf("%w: Slack channel and thread are required", domain.ErrInvalidInput)
	}
	input.Provider = domain.AgentProviderSlack
	input = normalizeReceiveChannelInput(input)
	imageFiles := slackImageFiles(input.SlackFiles)
	pureImage := strings.TrimSpace(input.TextContent) == "" && len(imageFiles) > 0
	if pureImage {
		input.MsgType = "image"
		input.TextContent = "请查看图片"
	} else if input.MsgType == "" {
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

	if err := validateReceiveChannelInput(input); err != nil {
		status = "failed"
		opErr = err
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "failed").Inc()
		return ReceiveChannelMessageResult{}, err
	}

	if !s.isSlackUserAllowed(input.ExternalUserID) {
		status = "unauthorized"
		reply := "当前 Slack 账号不在 messageFeed 允许名单中，无法触发 Agent。"
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "unauthorized").Inc()
		return ReceiveChannelMessageResult{Reply: reply, BindingRequired: true}, nil
	}

	now := s.now().UTC()
	if s.resolver == nil {
		status = "failed"
		opErr = fmt.Errorf("slack account resolver is unavailable")
		return ReceiveChannelMessageResult{}, opErr
	}
	account, err := s.resolver.ResolveExternalAccount(ctx, domain.AgentProviderSlack, input.CorpID, input.AgentID, input.ExternalUserID)
	if err == nil {
		if account.BindingStatus != domain.ExternalAccountBindingStatusActive {
			status = "unauthorized"
			metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "unauthorized").Inc()
			return ReceiveChannelMessageResult{Reply: "当前 Slack 账号绑定已禁用，无法触发 Agent。", BindingRequired: true}, nil
		}
		if input.SlackOwnerUserID > 0 && account.UserID != input.SlackOwnerUserID {
			status = "unauthorized"
			metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "unauthorized").Inc()
			return ReceiveChannelMessageResult{Reply: "当前 Slack 账号未绑定到此 Slack 应用所属的 messageFeed 用户，无法触发 Agent。", BindingRequired: true}, nil
		}
	} else if domain.ClassifyError(err) == domain.ErrorKindNotFound {
		account, err = domain.ExternalAccount{}, nil
		if input.SlackOwnerUserID > 0 && strings.EqualFold(strings.TrimSpace(input.ChatType), "im") {
			// 仅当该用户从未建立过任何 Slack 绑定且为私聊首条消息时，允许首次自助绑定其个人 Slack App；
			// 已有绑定或群聊消息一律拒绝，避免工作区其他成员接管会话。
			hasExistingSlackBinding, listErr := s.userHasAnySlackExternalAccount(ctx, input.SlackOwnerUserID)
			if listErr != nil {
				status = "failed"
				opErr = listErr
				metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "failed").Inc()
				return ReceiveChannelMessageResult{}, listErr
			}
			if !hasExistingSlackBinding {
				boundAccount, ensureErr := s.ensureSlackOwnerAccount(ctx, input, input.SlackOwnerUserID)
				if ensureErr != nil {
					if domain.ClassifyError(ensureErr) != domain.ErrorKindForbidden {
						err = ensureErr
					}
				} else if boundAccount.UserID == input.SlackOwnerUserID && boundAccount.BindingStatus == domain.ExternalAccountBindingStatusActive {
					account = boundAccount
					_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
						UserID:    account.UserID,
						EventType: "slack.owner_auto_bound",
						Status:    "succeeded",
						Message:   "first slack direct message bound to personal slack app owner",
						Metadata: domain.AgentJSON{
							"external_user_id": input.ExternalUserID,
							"corp_id":          input.CorpID,
							"agent_id":         input.AgentID,
							"channel_id":       input.ChatID,
						},
						RequestID: input.RequestID,
						TraceID:   input.TraceID,
						CreatedAt: now,
					})
				}
			}
		}
		if err == nil && (account.UserID < 1 || account.BindingStatus != domain.ExternalAccountBindingStatusActive || (input.SlackOwnerUserID > 0 && account.UserID != input.SlackOwnerUserID)) {
			status = "unauthorized"
			metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "unauthorized").Inc()
			return ReceiveChannelMessageResult{Reply: "当前 Slack 账号需要完成 messageFeed 账号绑定。", BindingRequired: true}, nil
		}
	}
	if err != nil {
		status = "failed"
		opErr = err
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "failed").Inc()
		return ReceiveChannelMessageResult{}, err
	}
	downloadUserID := slackDeliveryUserID(input.SlackOwnerUserID, account.UserID)
	imageRefs := s.downloadSlackImages(ctx, downloadUserID, imageFiles)
	if pureImage && len(imageRefs) == 0 {
		status = "failed"
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "failed").Inc()
		return ReceiveChannelMessageResult{
			ExternalAccount: account,
			Reply:           "未能读取这条 Slack 图片消息，请检查 Slack App 是否已授予 files:read 权限后重试。",
		}, nil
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
		return ReceiveChannelMessageResult{ExternalAccount: account, Reply: reply}, nil
	}

	store, ok := s.repository.(slackInboundStore)
	if !ok {
		status = "failed"
		opErr = fmt.Errorf("slack inbound queue is unavailable")
		return ReceiveChannelMessageResult{}, opErr
	}
	payload := domain.AgentJSON{
		"event_type": input.EventType,
		"event_key":  input.EventKey,
		"thread_ts":  input.ThreadTS,
	}
	if input.SlackOwnerUserID > 0 {
		payload["slack_owner_user_id"] = input.SlackOwnerUserID
	}
	transcriptMetadata := domain.AgentJSON{
		"provider_message_id": input.ProviderMessageID,
		"slack_channel_id":    input.ChatID,
		"slack_thread_ts":     input.ThreadTS,
	}
	if len(imageRefs) > 0 {
		payload["images"] = imageRefs
		transcriptMetadata["images"] = imageRefs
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
		Payload:           payload,
		RequestID:         input.RequestID,
		TraceID:           input.TraceID,
		Status:            domain.AgentInboundMessageStatusReceived,
	}, domain.AgentSession{
		UserID: account.UserID, ExternalAccountID: account.ID, Provider: domain.AgentProviderWeb,
		ChannelSessionKey: primaryAgentSessionKey(account.UserID),
		Status:            domain.AgentSessionStatusActive, Title: "主会话", StartedAt: now, LastActiveAt: now,
	}, domain.AgentTurn{
		UserID: account.UserID, Status: domain.AgentTurnStatusQueued, InputText: input.TextContent, StartedAt: now,
	}, domain.AgentTranscriptEntry{
		UserID: account.UserID, Role: domain.AgentTranscriptRoleUser, Content: input.TextContent, CreatedAt: now,
		Metadata: transcriptMetadata,
	})
	if err != nil {
		status = "failed"
		opErr = err
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "failed").Inc()
		return ReceiveChannelMessageResult{}, err
	}
	if turn.ID == 0 {
		status = "duplicate"
		metrics.AgentInboundMessagesTotal.WithLabelValues(input.Provider, input.MsgType, "duplicate").Inc()
		return ReceiveChannelMessageResult{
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

	return ReceiveChannelMessageResult{
		ExternalAccount: account,
		InboundMessage:  inbound,
		Session:         session,
		Turn:            turn,
		ProcessingAsync: true,
	}, nil
}

func slackImageFiles(files []slackchannel.InboundFile) []slackchannel.InboundFile {
	out := make([]slackchannel.InboundFile, 0, len(files))
	for _, file := range files {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(file.MimeType)), "image/") {
			continue
		}
		if len(out) >= domain.AgentMaxImagesPerMessage {
			break
		}
		out = append(out, file)
	}
	return out
}

func (s *AgentConversationService) userHasAnySlackExternalAccount(ctx context.Context, userID int64) (bool, error) {
	if s == nil || s.repository == nil || userID < 1 {
		return true, nil
	}
	accounts, err := s.repository.ListExternalAccounts(ctx, userID)
	if err != nil {
		return false, err
	}
	for _, account := range accounts {
		if strings.EqualFold(strings.TrimSpace(account.Provider), domain.AgentProviderSlack) {
			return true, nil
		}
	}
	return false, nil
}

func (s *AgentConversationService) ensureSlackOwnerAccount(ctx context.Context, input ReceiveChannelMessageInput, ownerUserID int64) (domain.ExternalAccount, error) {
	now := s.now().UTC()
	account := domain.ExternalAccount{
		UserID: ownerUserID, Provider: domain.AgentProviderSlack,
		CorpID: input.CorpID, AgentID: input.AgentID, ExternalUserID: input.ExternalUserID,
		DisplayName:   "Slack:" + input.ExternalUserID,
		BindingStatus: domain.ExternalAccountBindingStatusActive, VerifiedAt: &now,
	}
	if ensurer, ok := s.repository.(slackExternalAccountEnsurer); ok {
		return ensurer.EnsureSlackOwnerAccount(ctx, account)
	}
	return account, nil
}

func (s *AgentConversationService) downloadSlackImages(ctx context.Context, userID int64, files []slackchannel.InboundFile) []domain.AgentImageRef {
	if len(files) == 0 {
		return nil
	}
	downloader, ok := s.slackSender.(AgentSlackFileDownloader)
	if !ok {
		slog.Warn("slack file downloader unavailable", "user_id", userID, "image_count", len(files))
		return nil
	}
	inputs := make([]domain.AgentImageInput, 0, len(files))
	for index, file := range files {
		rawURL := strings.TrimSpace(file.URLPrivateDownload)
		if rawURL == "" {
			rawURL = strings.TrimSpace(file.URLPrivate)
		}
		if rawURL == "" {
			slog.Warn("slack image download failed", "user_id", userID, "file_id", strings.TrimSpace(file.ID), "error", "missing file url")
			continue
		}
		data, mimeType, err := downloader.DownloadFile(ctx, userID, rawURL, domain.AgentMaxImageBytes)
		if err != nil {
			slog.Warn("slack image download failed", "user_id", userID, "file_id", strings.TrimSpace(file.ID), "error", err)
			continue
		}
		mimeType = strings.ToLower(strings.TrimSpace(mimeType))
		if !strings.HasPrefix(mimeType, "image/") {
			slog.Warn("slack image download failed", "user_id", userID, "file_id", strings.TrimSpace(file.ID), "error", "non-image mime type "+mimeType)
			continue
		}
		name := strings.TrimSpace(file.Name)
		if name == "" {
			name = fmt.Sprintf("slack-%d", index+1)
		}
		inputs = append(inputs, domain.AgentImageInput{
			Data:     base64.StdEncoding.EncodeToString(data),
			MimeType: mimeType,
			Name:     name,
		})
	}
	if len(inputs) == 0 {
		return nil
	}
	stored, err := s.persistAgentImages(ctx, userID, inputs)
	if err != nil {
		slog.Warn("slack image persist failed", "user_id", userID, "error", err)
		return nil
	}
	return agentImageRefs(stored)
}

func (s *AgentConversationService) isSlackUserAllowed(externalUserID string) bool {
	if len(s.slackAllowedUsers) == 0 {
		return true
	}
	_, ok := s.slackAllowedUsers[strings.TrimSpace(externalUserID)]
	return ok
}

func (s *AgentConversationService) sendSlackReply(ctx context.Context, userID int64, channelID string, reply string) (notifier.ChannelSendResult, int, error) {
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

	var lastResult notifier.ChannelSendResult
	for i, chunk := range chunks {
		res, err := s.slackSender.PostMessage(sendCtx, userID, notifier.SlackMessage{
			Channel: strings.TrimSpace(channelID),
			Text:    chunk,
		})
		lastResult = notifier.ChannelSendResult{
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

func (s *AgentConversationService) sendSlackFinalReportDelivery(ctx context.Context, userID int64, input ReceiveChannelMessageInput, reply string) (agentFinalReportDeliveryResult, error) {
	text := strings.TrimSpace(reply)
	chunks := splitUTF8Bytes(text, notifier.SlackTextByteLimit)
	result := agentFinalReportDeliveryResult{
		DeliveryMode:   "slack_top_level",
		TemplateStatus: "unsupported",
		TextStatus:     "not_attempted",
		ReplyBytes:     len([]byte(text)),
		TextChunkCount: len(chunks),
		TextChunkBytes: utf8ByteLengths(chunks),
	}
	sendResult, sendCount, err := s.sendSlackReply(ctx, userID, input.ChatID, text)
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
