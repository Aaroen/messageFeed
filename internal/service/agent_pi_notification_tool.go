package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

const (
	notificationSendMaxChars       = 12000
	notificationWebhookMaxRespRead = 2048
)

var notificationNonPublicNetworks = [...]netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

type notificationSendArgs struct {
	Action        string           `json:"action"`
	Limit         int              `json:"limit"`
	Offset        int              `json:"offset"`
	Channel       string           `json:"channel"`
	Title         string           `json:"title"`
	Message       string           `json:"message"`
	Target        string           `json:"target"`
	WebhookURL    string           `json:"webhook_url"`
	WebhookFormat string           `json:"webhook_format"`
	Severity      string           `json:"severity"`
	ThreadTS      string           `json:"thread_ts"`
	Blocks        []map[string]any `json:"blocks"`
}

func (s *AgentConversationService) executeNotificationSend(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	var args notificationSendArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "参数解析失败: " + err.Error(),
			Error:      err.Error(),
		}, nil
	}

	message := strings.TrimSpace(args.Message)
	if strings.ToLower(strings.TrimSpace(args.Action)) == "history" {
		return s.executeNotificationHistory(ctx, input, args), nil
	}
	channel := strings.ToLower(strings.TrimSpace(args.Channel))
	if channel == "" {
		if strings.TrimSpace(args.WebhookURL) != "" || looksLikeHTTPURL(args.Target) {
			channel = "webhook"
		} else if s.deliveryRouter != nil {
			explicitHint := ""
			if isProactiveProvider(input.Provider) {
				explicitHint = s.proactiveChannelFor(input.SessionID)
			}
			route := s.deliveryRouter.ResolveRoute(ctx, input.UserID, explicitHint, strings.TrimSpace(args.Target), "")
			channel = firstNonEmptyString(route.PrimaryChannel, "slack")
		} else {
			channel = "slack"
		}
	}
	if message == "" && !(channel == "slack" && len(args.Blocks) > 0) {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "推送消息内容 message 不能为空。",
			Error:      "message is required",
		}, nil
	}
	if len([]rune(message)) > notificationSendMaxChars {
		message = string([]rune(message)[:notificationSendMaxChars])
	}

	severity := normalizeNotificationSeverity(args.Severity)
	title := strings.TrimSpace(args.Title)
	formatted := formatDirectNotificationMessage(title, message, severity)

	timeout := s.notificationTimeout
	if timeout <= 0 {
		timeout = defaultAgentNotificationTimeout
	}
	sendCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var result ExecuteInternalToolResult
	switch channel {
	case "slack":
		result = s.sendDirectSlackNotification(sendCtx, input, args, formatted, severity)
	case "wechat_ilink":
		result = s.sendDirectWeChatILinkNotification(sendCtx, input, args, formatted, severity)
	case "wechat_work":
		result = s.sendDirectWeChatNotification(sendCtx, input, args, formatted, severity)
	case "webhook":
		result = s.sendDirectWebhookNotification(sendCtx, args, title, formatted, severity)
	default:
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "不支持的推送渠道 channel，目前支持 slack、wechat_ilink、wechat_work、webhook。",
			Error:      "unsupported notification channel",
		}, nil
	}

	s.recordNotificationSendAudit(ctx, input, channel, severity, result)
	if result.OK && isProactiveProvider(input.Provider) {
		notifyChannel, notifyTS := notificationResultTarget(result)
		s.recordProactiveNotification(input.SessionID, notifyChannel, notifyTS, s.now().UTC())
	}
	return result, nil
}

func (s *AgentConversationService) sendDirectSlackNotification(
	ctx context.Context,
	input ExecuteInternalToolInput,
	args notificationSendArgs,
	formatted string,
	severity string,
) ExecuteInternalToolResult {
	if isInteractiveSlackSameChannel(input, args) {
		return ExecuteInternalToolResult{
			OK:         true,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "当前对话本身就在 Slack 中，系统会自动把你的本轮最终回复发到当前 Slack 对话，无需再调用 notification_send 重复推送；请直接将完整结果作为最终回复输出。如需发送原生图表或自定义 Block Kit，请传入 blocks 或使用 slack_manage。",
			StructuredContent: map[string]any{
				"channel":              "slack",
				"skipped_same_channel": true,
			},
		}
	}
	if s.slackSender == nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "Slack 推送服务尚未配置，请先在设置中完成 Slack Bot Token / App Token 绑定。",
			Error:      "slack sender not configured",
		}
	}

	policy := s.memberChannelPolicy()
	var channelID string
	if policy.isOwner(ctx, input.UserID) {
		channelID = strings.TrimSpace(args.Target)
		if channelID == "" && isProactiveProvider(input.Provider) {
			// 主动轮次未显式传频道时继承当前规则的 target_channel。
			channelID = s.proactiveChannelFor(input.SessionID)
		}
		if channelID == "" {
			channelID = slackOwnerDefaultChannel(ctx, s.slackSender, s.slackDefaultChannel, input.UserID)
		}
		if channelID == "" && s.slackChannelResolver != nil {
			if resolved, err := s.slackChannelResolver(ctx, input.UserID); err == nil {
				channelID = strings.TrimSpace(resolved)
			}
		}
		if channelID == "" && strings.EqualFold(strings.TrimSpace(input.Provider), domain.AgentProviderSlack) {
			channelID = strings.TrimSpace(input.ChatID)
		}
	} else {
		explicit := strings.TrimSpace(args.Target)
		if explicit == "" && isProactiveProvider(input.Provider) {
			explicit = s.proactiveChannelFor(input.SessionID)
		}
		if explicit == "" && strings.EqualFold(strings.TrimSpace(input.Provider), domain.AgentProviderSlack) {
			explicit = strings.TrimSpace(input.ChatID)
		}
		resolved, err := policy.resolveMemberSlackChannel(ctx, input.UserID, explicit)
		if err != nil {
			content := "未找到当前用户的 Slack 绑定，无法推送消息。请先在设置中绑定 Slack 账号。"
			if policy.hasOwnSlackApp(ctx, input.UserID) {
				content = "未找到可用的 Slack 目标频道：请传入 target（频道 ID），或在 Slack 设置中配置默认频道。"
			}
			return ExecuteInternalToolResult{
				OK:         false,
				Tool:       PiToolNotificationSend,
				Capability: "notification.send_message",
				Content:    content,
				Error:      err.Error(),
			}
		}
		channelID = resolved
	}
	if channelID == "" {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "未找到可用的 Slack 目标频道：请传入 target（频道 ID），或在服务端配置 SLACK_DEFAULT_CHANNEL_ID，或先在 Slack 中向机器人发一条消息以自动绑定默认频道。",
			Error:      "slack channel not resolved",
		}
	}

	threadTS := strings.TrimSpace(args.ThreadTS)
	if len(args.Blocks) > 0 {
		sendRes, err := s.slackSender.PostMessage(ctx, input.UserID, notifier.SlackMessage{
			Channel:  channelID,
			ThreadTS: threadTS,
			Text:     formatted,
			Blocks:   args.Blocks,
		})
		if err != nil {
			return ExecuteInternalToolResult{
				OK:         false,
				Tool:       PiToolNotificationSend,
				Capability: "notification.send_message",
				Content:    slackToolErrorMessage("post", fmt.Sprintf("Slack 消息推送失败（频道 %s）", channelID), err),
				Error:      err.Error(),
			}
		}
		return ExecuteInternalToolResult{
			OK:         true,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    fmt.Sprintf("已成功推送自定义 Block Kit 消息到 Slack 频道 `%s`。", channelID),
			StructuredContent: map[string]any{
				"channel":      "slack",
				"target":       channelID,
				"thread_ts":    threadTS,
				"message_ts":   sendRes.TS,
				"chunks":       1,
				"severity":     severity,
				"block_kit":    true,
				"blocks_count": len(args.Blocks),
			},
		}
	}
	chunks := splitUTF8Bytes(formatted, notifier.SlackTextByteLimit)
	var lastTS string
	for _, chunk := range chunks {
		sendRes, err := s.slackSender.PostMessage(ctx, input.UserID, notifier.SlackMessage{
			Channel:  channelID,
			ThreadTS: threadTS,
			Text:     chunk,
		})
		if err != nil {
			return ExecuteInternalToolResult{
				OK:         false,
				Tool:       PiToolNotificationSend,
				Capability: "notification.send_message",
				Content:    slackToolErrorMessage("post", fmt.Sprintf("Slack 消息推送失败（频道 %s）", channelID), err),
				Error:      err.Error(),
			}
		}
		lastTS = sendRes.TS
	}

	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolNotificationSend,
		Capability: "notification.send_message",
		Content:    fmt.Sprintf("已成功推送消息到 Slack 频道 `%s`（共 %d 段）。", channelID, len(chunks)),
		StructuredContent: map[string]any{
			"channel":    "slack",
			"target":     channelID,
			"thread_ts":  threadTS,
			"message_ts": lastTS,
			"chunks":     len(chunks),
			"severity":   severity,
		},
	}
}

func isInteractiveSlackSameChannel(input ExecuteInternalToolInput, args notificationSendArgs) bool {
	if !strings.EqualFold(strings.TrimSpace(input.Provider), domain.AgentProviderSlack) || isProactiveProvider(input.Provider) {
		return false
	}
	if len(args.Blocks) > 0 || strings.TrimSpace(args.ThreadTS) != "" {
		return false
	}
	target := strings.TrimSpace(args.Target)
	return target == "" || strings.EqualFold(target, strings.TrimSpace(input.ChatID))
}

func (s *AgentConversationService) sendDirectWeChatILinkNotification(
	ctx context.Context,
	input ExecuteInternalToolInput,
	args notificationSendArgs,
	formatted string,
	severity string,
) ExecuteInternalToolResult {
	if strings.EqualFold(strings.TrimSpace(input.Provider), domain.AgentProviderWeChatILink) {
		reqTarget := strings.TrimSpace(args.Target)
		if reqTarget == "" || !strings.Contains(reqTarget, "@") || strings.EqualFold(reqTarget, strings.TrimSpace(input.ExternalUserID)) {
			return ExecuteInternalToolResult{
				OK:         true,
				Tool:       PiToolNotificationSend,
				Capability: "notification.send_message",
				Content:    "当前对话本身就在个人微信中，系统会自动把你的本轮最终回复发到当前微信聊天，无需再调用 notification_send 重复推送；请直接将完整结果作为最终回复输出即可。",
				StructuredContent: map[string]any{
					"channel":              "wechat_ilink",
					"skipped_same_channel": true,
				},
			}
		}
	}
	policy := s.memberChannelPolicy()
	if err := policy.verifyWeChatTarget(ctx, input.UserID, domain.AgentProviderWeChatILink, strings.TrimSpace(args.Target)); err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "个人微信目标未绑定当前账号，无法推送消息。",
			Error:      err.Error(),
		}
	}
	var err error
	var res notifier.ChannelSendResult
	var chunks int
	key := fmt.Sprintf("pi-notify:%d:%d:%d", input.UserID, input.TurnID, s.now().UnixNano())
	if s.wechatILinkSender == nil {
		err = ErrWeChatUnavailable
	} else {
		res, chunks, err = s.wechatILinkSender.SendProactive(ctx, input.UserID, strings.TrimSpace(args.Target), key, formatted)
	}
	if err == nil {
		return ExecuteInternalToolResult{
			OK:         true,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    fmt.Sprintf("已成功推送消息到个人微信（共 %d 段）。", chunks),
			StructuredContent: map[string]any{
				"channel":    "wechat_ilink",
				"message_id": res.MessageID,
				"chunks":     chunks,
				"severity":   severity,
			},
		}
	}
	allowSlackFallback := policy.isOwner(ctx, input.UserID)
	if s.deliveryRouter != nil {
		route := s.deliveryRouter.ResolveRoute(ctx, input.UserID, domain.AgentPushChannelWeChatILink, "", "")
		allowSlackFallback = route.FallbackChannel == domain.AgentPushChannelSlack
	}
	if allowSlackFallback && shouldFallbackWeChatToSlack(err) && s.slackSender != nil {
		fbArgs := args
		if strings.Contains(fbArgs.Target, "@") {
			fbArgs.Target = ""
		}
		fbRes := s.sendDirectSlackNotification(ctx, input, fbArgs, formatted, severity)
		if fbRes.OK {
			if fbRes.StructuredContent == nil {
				fbRes.StructuredContent = map[string]any{}
			}
			fbRes.StructuredContent["fallback_channel"] = "slack"
			fbRes.StructuredContent["fallback_reason"] = safeSummary(err.Error(), 200)
			fbRes.Content += "（个人微信通道不可用，已自动回落到 Slack 发送）"
			return fbRes
		}
	}
	return ExecuteInternalToolResult{
		OK:         false,
		Tool:       PiToolNotificationSend,
		Capability: "notification.send_message",
		Content:    "个人微信消息推送失败: " + err.Error(),
		Error:      err.Error(),
	}
}

func (s *AgentConversationService) sendDirectWeChatNotification(
	ctx context.Context,
	input ExecuteInternalToolInput,
	args notificationSendArgs,
	formatted string,
	severity string,
) ExecuteInternalToolResult {
	if s.sender == nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "企业微信推送服务当前未启用。",
			Error:      "wechat_work sender not configured",
		}
	}

	toUser := strings.TrimSpace(args.Target)
	if toUser == "" && s.repository != nil {
		if accounts, err := s.repository.ListExternalAccounts(ctx, input.UserID); err == nil {
			for _, acct := range accounts {
				provider := strings.TrimSpace(acct.Provider)
				if (strings.EqualFold(provider, domain.AgentProviderWeChatWorkApp) || strings.EqualFold(provider, string(domain.NotificationChannelWeChatWork))) &&
					strings.TrimSpace(acct.ExternalUserID) != "" {
					toUser = strings.TrimSpace(acct.ExternalUserID)
					break
				}
			}
		}
	}
	if toUser == "" {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "未找到可用的企业微信接收人：请传入 target（企微成员 ID）或先绑定企业微信账号。",
			Error:      "wechat_work target not resolved",
		}
	}
	if err := s.memberChannelPolicy().verifyWeChatTarget(ctx, input.UserID, string(domain.NotificationChannelWeChatWork), toUser); err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "企业微信接收人未绑定当前账号，无法推送消息。",
			Error:      err.Error(),
		}
	}

	chunks := splitUTF8Bytes(formatted, notifier.ChannelTextByteLimit)
	var lastMsgID string
	for _, chunk := range chunks {
		sendRes, err := s.sender.SendText(ctx, notifier.ChannelTextMessage{
			ToUser:  toUser,
			Content: chunk,
		})
		if err != nil {
			return ExecuteInternalToolResult{
				OK:         false,
				Tool:       PiToolNotificationSend,
				Capability: "notification.send_message",
				Content:    fmt.Sprintf("企业微信推送失败（接收人 %s）: %s", toUser, err.Error()),
				Error:      err.Error(),
			}
		}
		lastMsgID = sendRes.MessageID
	}

	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolNotificationSend,
		Capability: "notification.send_message",
		Content:    fmt.Sprintf("已成功推送消息到企业微信（接收人 `%s`，共 %d 段）。", toUser, len(chunks)),
		StructuredContent: map[string]any{
			"channel":    "wechat_work",
			"target":     toUser,
			"message_id": lastMsgID,
			"chunks":     len(chunks),
			"severity":   severity,
		},
	}
}

func (s *AgentConversationService) sendDirectWebhookNotification(
	ctx context.Context,
	args notificationSendArgs,
	title string,
	formatted string,
	severity string,
) ExecuteInternalToolResult {
	rawURL := strings.TrimSpace(args.WebhookURL)
	if rawURL == "" {
		rawURL = strings.TrimSpace(args.Target)
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "请提供有效的 HTTP/HTTPS Webhook URL（通过 webhook_url 或 target 参数）。",
			Error:      "invalid webhook url",
		}
	}

	format := detectWebhookFormat(args.WebhookFormat, parsed.Hostname())
	payloadBytes, err := buildWebhookPayload(format, title, formatted, severity)
	if err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "构造 Webhook 消息体失败: " + err.Error(),
			Error:      err.Error(),
		}
	}

	client := s.webhookHTTPClient
	if client == nil {
		client = newSafeWebhookHTTPClient()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, parsed.String(), bytes.NewReader(payloadBytes))
	if err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    "创建 Webhook 请求失败: " + err.Error(),
			Error:      err.Error(),
		}
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "messageFeed-notifier/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    fmt.Sprintf("Webhook 推送失败（%s）: %s", parsed.Host, err.Error()),
			Error:      err.Error(),
		}
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, notificationWebhookMaxRespRead))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(respBody))
		if snippet == "" {
			snippet = resp.Status
		}
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolNotificationSend,
			Capability: "notification.send_message",
			Content:    fmt.Sprintf("Webhook 返回异常状态码 %d（%s）: %s", resp.StatusCode, parsed.Host, snippet),
			Error:      fmt.Sprintf("webhook http %d", resp.StatusCode),
		}
	}

	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolNotificationSend,
		Capability: "notification.send_message",
		Content:    fmt.Sprintf("已成功通过 Webhook（%s，格式：%s）发送实时消息。", parsed.Host, format),
		StructuredContent: map[string]any{
			"channel":        "webhook",
			"target_host":    parsed.Host,
			"webhook_format": format,
			"status_code":    resp.StatusCode,
			"severity":       severity,
		},
	}
}

// notificationAuditStore 是 notification_send 的 history 动作所需的审计日志查询能力。
type notificationAuditStore interface {
	ListAgentCapabilityAuditLogs(ctx context.Context, userID int64, capabilityKey string, limit int, offset int) ([]domain.AgentCapabilityAuditLog, error)
}

func (s *AgentConversationService) executeNotificationHistory(ctx context.Context, input ExecuteInternalToolInput, args notificationSendArgs) ExecuteInternalToolResult {
	if s == nil || s.repository == nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolNotificationSend, Capability: "notification.send_message", Content: "推送历史存储当前不可用。", Error: "notification store unavailable"}
	}
	store, ok := any(s.repository).(notificationAuditStore)
	if !ok {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolNotificationSend, Capability: "notification.send_message", Content: "推送历史查询当前不可用。", Error: "notification history unsupported"}
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	offset := args.Offset
	if offset < 0 {
		offset = 0
	}
	logs, err := store.ListAgentCapabilityAuditLogs(ctx, input.UserID, "notification.send_message", limit, offset)
	if err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolNotificationSend, Capability: "notification.send_message", Content: "读取推送历史失败: " + err.Error(), Error: err.Error()}
	}
	if len(logs) == 0 {
		return ExecuteInternalToolResult{OK: true, Tool: PiToolNotificationSend, Capability: "notification.send_message", Content: "当前没有推送发送记录。", StructuredContent: map[string]any{"records": []any{}}}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "最近 %d 条推送记录：\n", len(logs))
	rows := make([]map[string]any, 0, len(logs))
	for _, log := range logs {
		fmt.Fprintf(&b, "- %s [%s] %s → %s\n", log.CreatedAt.UTC().Format(time.RFC3339), log.Status, log.InputSummary, safeSummary(log.OutputSummary, 160))
		if log.ErrorMessage != "" {
			b.WriteString("  失败原因: " + safeSummary(log.ErrorMessage, 200) + "\n")
		}
		rows = append(rows, map[string]any{
			"id":             log.ID,
			"created_at":     log.CreatedAt.UTC().Format(time.RFC3339),
			"status":         log.Status,
			"input_summary":  log.InputSummary,
			"output_summary": log.OutputSummary,
			"error_message":  log.ErrorMessage,
		})
	}
	return ExecuteInternalToolResult{OK: true, Tool: PiToolNotificationSend, Capability: "notification.send_message", Content: b.String(), StructuredContent: map[string]any{"records": rows}}
}

func (s *AgentConversationService) recordNotificationSendAudit(ctx context.Context,
	input ExecuteInternalToolInput,
	channel string,
	severity string,
	result ExecuteInternalToolResult,
) {
	if s.repository == nil || input.UserID < 1 {
		return
	}
	status := "succeeded"
	if !result.OK {
		status = "failed"
	}
	_, _ = s.repository.CreateAgentCapabilityAuditLog(ctx, domain.AgentCapabilityAuditLog{
		UserID:        input.UserID,
		SessionID:     input.SessionID,
		TurnID:        input.TurnID,
		CapabilityKey: "notification.send_message",
		Decision:      "allow",
		InputSummary:  fmt.Sprintf("channel=%s severity=%s", channel, severity),
		OutputSummary: safeSummary(result.Content, 200),
		Status:        status,
		ErrorMessage:  result.Error,
		Metadata: domain.AgentJSON{
			"channel":    channel,
			"severity":   severity,
			"ok":         result.OK,
			"request_id": strings.TrimSpace(input.RequestID),
			"trace_id":   strings.TrimSpace(input.TraceID),
		},
		CreatedAt: s.now().UTC(),
	})
}

// isProactiveProvider 判断本次工具调用是否来自主动引擎轮次。
func isProactiveProvider(provider string) bool {
	return strings.EqualFold(strings.TrimSpace(provider), "proactive")
}

// notificationResultTarget 从推送结果中提取频道标识与消息时间戳。
func notificationResultTarget(result ExecuteInternalToolResult) (string, string) {
	channel := ""
	ts := ""
	if result.StructuredContent != nil {
		if value, ok := result.StructuredContent["channel"].(string); ok {
			channel = strings.TrimSpace(value)
		}
		for _, key := range []string{"message_ts", "message_id"} {
			if value, ok := result.StructuredContent[key].(string); ok && strings.TrimSpace(value) != "" {
				ts = strings.TrimSpace(value)
				break
			}
		}
		if ts == "" {
			if value, ok := result.StructuredContent["target"].(string); ok {
				ts = strings.TrimSpace(value)
			}
		}
	}
	return channel, ts
}

func normalizeNotificationSeverity(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "critical", "urgent", "high", "error":
		return "critical"
	case "warning", "warn":
		return "warning"
	default:
		return "info"
	}
}

func formatDirectNotificationMessage(title, message, severity string) string {
	var badge string
	switch severity {
	case "critical":
		badge = "🚨 "
	case "warning":
		badge = "⚠️ "
	default:
		if title != "" {
			badge = "📌 "
		}
	}
	if title != "" {
		return fmt.Sprintf("%s*%s*\n\n%s", badge, title, message)
	}
	if badge != "" {
		return badge + message
	}
	return message
}

func looksLikeHTTPURL(raw string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://")
}

func detectWebhookFormat(explicit, hostname string) string {
	normalized := strings.ToLower(strings.TrimSpace(explicit))
	switch normalized {
	case "slack", "feishu", "dingtalk", "discord", "generic":
		return normalized
	}
	host := strings.ToLower(strings.TrimSpace(hostname))
	switch {
	case strings.Contains(host, "feishu.cn"), strings.Contains(host, "larksuite.com"):
		return "feishu"
	case strings.Contains(host, "dingtalk.com"):
		return "dingtalk"
	case strings.Contains(host, "discord.com"), strings.Contains(host, "discordapp.com"):
		return "discord"
	case strings.Contains(host, "hooks.slack.com"):
		return "slack"
	default:
		return "generic"
	}
}

func buildWebhookPayload(format, title, formatted, severity string) ([]byte, error) {
	switch format {
	case "feishu":
		return json.Marshal(map[string]any{
			"msg_type": "text",
			"content": map[string]string{
				"text": formatted,
			},
		})
	case "dingtalk":
		return json.Marshal(map[string]any{
			"msgtype": "text",
			"text": map[string]string{
				"content": formatted,
			},
		})
	case "discord":
		return json.Marshal(map[string]any{
			"content": formatted,
		})
	case "slack":
		return json.Marshal(map[string]any{
			"text": formatted,
		})
	default:
		body := map[string]any{
			"text":     formatted,
			"severity": severity,
			"source":   "messageFeed",
		}
		if title != "" {
			body["title"] = title
		}
		return json.Marshal(body)
	}
}

func isPublicWebhookAddress(address netip.Addr) bool {
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() {
		return false
	}
	for _, network := range notificationNonPublicNetworks {
		if network.Contains(address) {
			return false
		}
	}
	return true
}

func newSafeWebhookHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	dialer := net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	transport.DialContext = func(ctx context.Context, network, target string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return nil, err
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(addresses) == 0 {
			return nil, fmt.Errorf("Webhook 目标没有可用的公网地址")
		}
		for _, address := range addresses {
			if !isPublicWebhookAddress(address) {
				return nil, fmt.Errorf("Webhook 地址不允许指向内网或本机地址")
			}
		}
		var dialErr error
		for _, address := range addresses {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(address.String(), port))
			if err == nil {
				return conn, nil
			}
			dialErr = err
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		return nil, dialErr
	}
	return &http.Client{
		Transport: transport,
		Timeout:   15 * time.Second,
	}
}
