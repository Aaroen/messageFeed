package service

import (
	"context"
	"fmt"
	"strings"

	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

// ProactivePreferenceReader 读取用户的通知与推送偏好。
type ProactivePreferenceReader interface {
	GetAgentNotificationPreference(ctx context.Context, userID int64) (domain.AgentNotificationPreference, error)
}

// ProactiveDeliveryRouterOptions 装配全站统一主动推送路由器所需依赖。
type ProactiveDeliveryRouterOptions struct {
	PreferenceReader     ProactivePreferenceReader
	SlackSender          AgentSlackSender
	SlackDefaultChannel  string
	SlackChannelResolver func(ctx context.Context, userID int64) (string, error)
	WeChatSender         AgentWeChatILinkSender
	OwnerChecker         func(ctx context.Context, userID int64) (bool, error)
	AccountDirectory     externalAccountDirectory
}

// ProactiveDeliveryRouter 是全站主动推送（事件边缘、行情异动、Webhook、定时规则、Agent 工具）的统一投递路由器。
type ProactiveDeliveryRouter struct {
	prefReader           ProactivePreferenceReader
	slackSender          AgentSlackSender
	slackDefaultChannel  string
	slackChannelResolver func(ctx context.Context, userID int64) (string, error)
	wechatSender         AgentWeChatILinkSender
	ownerChecker         channelOwnerChecker
	accountDirectory     externalAccountDirectory
}

func NewProactiveDeliveryRouter(options ProactiveDeliveryRouterOptions) *ProactiveDeliveryRouter {
	return &ProactiveDeliveryRouter{
		prefReader:           options.PreferenceReader,
		slackSender:          options.SlackSender,
		slackDefaultChannel:  strings.TrimSpace(options.SlackDefaultChannel),
		slackChannelResolver: options.SlackChannelResolver,
		wechatSender:         options.WeChatSender,
		ownerChecker:         options.OwnerChecker,
		accountDirectory:     options.AccountDirectory,
	}
}

type ProactiveDeliveryRoute struct {
	PrimaryChannel  string
	PrimaryTarget   string
	FallbackChannel string
}

type ProactiveDeliveryRequest struct {
	UserID           int64
	ExplicitChannel  string // "", "auto", "slack", "wechat_ilink", or Slack channel ID like "D0CN..."
	ExplicitTarget   string // optional explicit target channel/user ID
	FallbackOverride string // "", "none", "slack", "wechat_ilink" ("" inherits user preference)
	IdempotencyKey   string
	Text             string
	SlackBlocks      []map[string]any
}

type ProactiveDeliveryResult struct {
	Channel      string
	Target       string
	MessageID    string
	Chunks       int
	UsedFallback bool
	PrimaryError string
}

// NormalizePushChannel 标准化默认推送主渠道取值。
func NormalizePushChannel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case domain.AgentPushChannelSlack:
		return domain.AgentPushChannelSlack
	case domain.AgentPushChannelWeChatILink, "wechat":
		return domain.AgentPushChannelWeChatILink
	case domain.AgentPushChannelAuto:
		return domain.AgentPushChannelAuto
	default:
		return ""
	}
}

// NormalizePushFallback 标准化兜底推送渠道取值。
func NormalizePushFallback(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case domain.AgentPushChannelSlack:
		return domain.AgentPushChannelSlack
	case domain.AgentPushChannelWeChatILink, "wechat":
		return domain.AgentPushChannelWeChatILink
	case domain.AgentPushFallbackNone:
		return domain.AgentPushFallbackNone
	default:
		return ""
	}
}

// IsLikelySlackChannelID 判断字符串是否为 Slack 频道/DM ID（如 Cxxx / Dxxx / Gxxx）。
func IsLikelySlackChannelID(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 8 || strings.Contains(trimmed, "@") || strings.Contains(trimmed, ":") {
		return false
	}
	lower := strings.ToLower(trimmed)
	if lower == domain.AgentPushChannelSlack || lower == domain.AgentPushChannelWeChatILink || lower == domain.AgentPushChannelAuto || lower == domain.AgentPushFallbackNone {
		return false
	}
	first := trimmed[0]
	if first != 'C' && first != 'D' && first != 'G' {
		return false
	}
	for i := 1; i < len(trimmed); i++ {
		ch := trimmed[i]
		if !((ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')) {
			return false
		}
	}
	return true
}

func (r *ProactiveDeliveryRouter) channelPolicy() userChannelPolicy {
	if r == nil {
		return userChannelPolicy{}
	}
	return userChannelPolicy{
		ownerChecker:            r.ownerChecker,
		accounts:                r.accountDirectory,
		slackChannelResolver:    r.slackChannelResolver,
		slackUserDefaultChannel: slackUserDefaultChannelResolver(r.slackSender),
		slackUserOwnApp:         slackUserOwnAppChecker(r.slackSender),
		slackDefaultChannel:     r.slackDefaultChannel,
	}
}

func (r *ProactiveDeliveryRouter) loadUserPreference(ctx context.Context, userID int64) domain.AgentNotificationPreference {
	if r == nil || r.prefReader == nil || userID < 1 {
		return domain.AgentNotificationPreference{
			UserID:              userID,
			DefaultPushChannel:  domain.AgentPushChannelAuto,
			FallbackPushChannel: domain.AgentPushFallbackNone,
		}
	}
	pref, err := r.prefReader.GetAgentNotificationPreference(ctx, userID)
	if err != nil {
		return domain.AgentNotificationPreference{
			UserID:              userID,
			DefaultPushChannel:  domain.AgentPushChannelAuto,
			FallbackPushChannel: domain.AgentPushFallbackNone,
		}
	}
	if NormalizePushChannel(pref.DefaultPushChannel) == "" {
		pref.DefaultPushChannel = domain.AgentPushChannelAuto
	}
	if NormalizePushFallback(pref.FallbackPushChannel) == "" {
		pref.FallbackPushChannel = domain.AgentPushFallbackNone
	}
	return pref
}

// ResolveSlackChannel 统一解析用户的 Slack 推送目标频道。
func (r *ProactiveDeliveryRouter) ResolveSlackChannel(ctx context.Context, userID int64, explicitTarget string) (string, error) {
	if r == nil || r.slackSender == nil {
		return "", domain.NewAppError(domain.ErrorKindUnavailable, "slack_unavailable", "Slack 推送服务未配置", "service.proactive_router.slack", false, nil)
	}
	target := strings.TrimSpace(explicitTarget)
	if strings.Contains(target, "@") {
		target = ""
	}
	policy := r.channelPolicy()
	if policy.isOwner(ctx, userID) {
		if target != "" {
			return target, nil
		}
		if resolved := strings.TrimSpace(slackOwnerDefaultChannel(ctx, r.slackSender, r.slackDefaultChannel, userID)); resolved != "" {
			return resolved, nil
		}
		if r.slackChannelResolver != nil {
			if resolved, err := r.slackChannelResolver(ctx, userID); err == nil && strings.TrimSpace(resolved) != "" {
				return strings.TrimSpace(resolved), nil
			}
		}
		return "", domain.NewAppError(domain.ErrorKindUnavailable, "slack_channel_missing", "未配置 Slack 默认推送频道", "service.proactive_router.slack", false, nil)
	}
	return policy.resolveMemberSlackChannel(ctx, userID, target)
}

// ResolveRoute 根据显式参数 + 用户全局默认推送策略解析主渠道与兜底渠道。
func (r *ProactiveDeliveryRouter) ResolveRoute(ctx context.Context, userID int64, explicitChannel string, explicitTarget string, fallbackOverride string) ProactiveDeliveryRoute {
	pref := r.loadUserPreference(ctx, userID)

	rawChannel := strings.TrimSpace(explicitChannel)
	target := strings.TrimSpace(explicitTarget)
	primary := ""

	switch {
	case IsLikelySlackChannelID(rawChannel):
		primary = domain.AgentPushChannelSlack
		if target == "" {
			target = rawChannel
		}
	case NormalizePushChannel(rawChannel) == domain.AgentPushChannelSlack:
		primary = domain.AgentPushChannelSlack
	case NormalizePushChannel(rawChannel) == domain.AgentPushChannelWeChatILink:
		primary = domain.AgentPushChannelWeChatILink
	default:
		primary = NormalizePushChannel(pref.DefaultPushChannel)
	}

	if primary == "" || primary == domain.AgentPushChannelAuto {
		primary = r.resolveAutoPrimary(ctx, userID, target)
	}

	fallback := NormalizePushFallback(fallbackOverride)
	if fallback == "" {
		fallback = NormalizePushFallback(pref.FallbackPushChannel)
	}
	if fallback == "" || fallback == primary {
		fallback = domain.AgentPushFallbackNone
	}

	return ProactiveDeliveryRoute{
		PrimaryChannel:  primary,
		PrimaryTarget:   target,
		FallbackChannel: fallback,
	}
}

func (r *ProactiveDeliveryRouter) resolveAutoPrimary(ctx context.Context, userID int64, explicitTarget string) string {
	if r == nil {
		return domain.AgentPushChannelSlack
	}
	hasSlack := r.slackSender != nil
	hasWeChat := r.wechatSender != nil
	if hasSlack && !hasWeChat {
		return domain.AgentPushChannelSlack
	}
	if !hasSlack && hasWeChat {
		return domain.AgentPushChannelWeChatILink
	}
	if hasSlack {
		if ch, err := r.ResolveSlackChannel(ctx, userID, explicitTarget); err == nil && strings.TrimSpace(ch) != "" {
			return domain.AgentPushChannelSlack
		}
	}
	if hasWeChat {
		return domain.AgentPushChannelWeChatILink
	}
	return domain.AgentPushChannelSlack
}

// Deliver 按统一路由策略发送主动推送，并在显式允许时执行可控兜底。
func (r *ProactiveDeliveryRouter) Deliver(ctx context.Context, req ProactiveDeliveryRequest) (ProactiveDeliveryResult, error) {
	if r == nil {
		return ProactiveDeliveryResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "proactive_router_unavailable", "主动推送路由器未配置", "service.proactive_router.deliver", false, nil)
	}
	if req.UserID < 1 {
		return ProactiveDeliveryResult{}, fmt.Errorf("%w: user_id required", domain.ErrInvalidInput)
	}
	route := r.ResolveRoute(ctx, req.UserID, req.ExplicitChannel, req.ExplicitTarget, req.FallbackOverride)

	res, primaryErr := r.deliverOnChannel(ctx, req.UserID, route.PrimaryChannel, route.PrimaryTarget, req)
	if primaryErr == nil {
		return res, nil
	}

	if route.FallbackChannel == domain.AgentPushFallbackNone || route.FallbackChannel == "" || route.FallbackChannel == route.PrimaryChannel {
		return ProactiveDeliveryResult{
			Channel:      route.PrimaryChannel,
			Target:       route.PrimaryTarget,
			PrimaryError: primaryErr.Error(),
		}, primaryErr
	}

	if !shouldFallbackProactiveChannel(route.PrimaryChannel, primaryErr) {
		return ProactiveDeliveryResult{
			Channel:      route.PrimaryChannel,
			Target:       route.PrimaryTarget,
			PrimaryError: primaryErr.Error(),
		}, primaryErr
	}

	fbRes, fbErr := r.deliverOnChannel(ctx, req.UserID, route.FallbackChannel, "", req)
	if fbErr != nil {
		return ProactiveDeliveryResult{
			Channel:      route.PrimaryChannel,
			Target:       route.PrimaryTarget,
			PrimaryError: primaryErr.Error(),
		}, fmt.Errorf("%s 推送失败（%v），且兜底渠道 %s 也失败（%w）", route.PrimaryChannel, primaryErr, route.FallbackChannel, fbErr)
	}
	fbRes.UsedFallback = true
	fbRes.PrimaryError = primaryErr.Error()
	return fbRes, nil
}

func shouldFallbackProactiveChannel(primaryChannel string, err error) bool {
	if err == nil {
		return false
	}
	switch primaryChannel {
	case domain.AgentPushChannelWeChatILink:
		return shouldFallbackWeChatToSlack(err)
	case domain.AgentPushChannelSlack:
		return true
	default:
		return false
	}
}

func (r *ProactiveDeliveryRouter) deliverOnChannel(
	ctx context.Context,
	userID int64,
	channel string,
	explicitTarget string,
	req ProactiveDeliveryRequest,
) (ProactiveDeliveryResult, error) {
	switch channel {
	case domain.AgentPushChannelSlack:
		return r.deliverSlack(ctx, userID, explicitTarget, req)
	case domain.AgentPushChannelWeChatILink:
		return r.deliverWeChat(ctx, userID, explicitTarget, req)
	default:
		return ProactiveDeliveryResult{}, fmt.Errorf("%w: unsupported proactive channel %q", domain.ErrInvalidInput, channel)
	}
}

func (r *ProactiveDeliveryRouter) deliverSlack(ctx context.Context, userID int64, explicitTarget string, req ProactiveDeliveryRequest) (ProactiveDeliveryResult, error) {
	channelID, err := r.ResolveSlackChannel(ctx, userID, explicitTarget)
	if err != nil {
		return ProactiveDeliveryResult{Channel: domain.AgentPushChannelSlack}, err
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return ProactiveDeliveryResult{Channel: domain.AgentPushChannelSlack, Target: channelID}, fmt.Errorf("%w: empty message", domain.ErrInvalidInput)
	}
	if len(req.SlackBlocks) > 0 {
		sendRes, sendErr := r.slackSender.PostMessage(ctx, userID, notifier.SlackMessage{
			Channel: channelID,
			Text:    text,
			Blocks:  req.SlackBlocks,
		})
		if sendErr == nil {
			return ProactiveDeliveryResult{
				Channel:   domain.AgentPushChannelSlack,
				Target:    channelID,
				MessageID: sendRes.TS,
				Chunks:    1,
			}, nil
		}
		// 若 Block Kit 结构被 Slack 拒绝（invalid_blocks），自动降级为纯文本块重发，不丢消息。
		if !strings.Contains(strings.ToLower(sendErr.Error()), "invalid_blocks") {
			return ProactiveDeliveryResult{Channel: domain.AgentPushChannelSlack, Target: channelID}, sendErr
		}
	}

	chunks := splitUTF8Bytes(text, notifier.SlackTextByteLimit)
	var lastTS string
	for _, chunk := range chunks {
		sendRes, sendErr := r.slackSender.PostMessage(ctx, userID, notifier.SlackMessage{
			Channel: channelID,
			Text:    chunk,
		})
		if sendErr != nil {
			return ProactiveDeliveryResult{Channel: domain.AgentPushChannelSlack, Target: channelID}, sendErr
		}
		lastTS = sendRes.TS
	}
	return ProactiveDeliveryResult{
		Channel:   domain.AgentPushChannelSlack,
		Target:    channelID,
		MessageID: lastTS,
		Chunks:    len(chunks),
	}, nil
}

func (r *ProactiveDeliveryRouter) deliverWeChat(ctx context.Context, userID int64, explicitTarget string, req ProactiveDeliveryRequest) (ProactiveDeliveryResult, error) {
	if r.wechatSender == nil {
		return ProactiveDeliveryResult{Channel: domain.AgentPushChannelWeChatILink}, ErrWeChatUnavailable
	}
	target := strings.TrimSpace(explicitTarget)
	if !strings.Contains(target, "@") {
		target = ""
	}
	sendRes, chunks, err := r.wechatSender.SendProactive(ctx, userID, target, req.IdempotencyKey, req.Text)
	if err != nil {
		return ProactiveDeliveryResult{Channel: domain.AgentPushChannelWeChatILink, Target: target}, err
	}
	return ProactiveDeliveryResult{
		Channel:   domain.AgentPushChannelWeChatILink,
		Target:    target,
		MessageID: sendRes.MessageID,
		Chunks:    chunks,
	}, nil
}

// BuildEventWatchSlackBlocks 将事件边缘快报渲染为符合 Slack 原生排版的 Block Kit 卡片。
func BuildEventWatchSlackBlocks(title string, badge string, metaLine string, bodyMarkdown string, evidenceURLs []string) []map[string]any {
	cleanTitle := safeSummary(strings.TrimSpace(title), 140)
	if cleanTitle == "" {
		cleanTitle = "突发事件快报"
	}
	blocks := []map[string]any{
		map[string]any{
			"type": "header",
			"text": map[string]any{
				"type":  "plain_text",
				"text":  cleanTitle,
				"emoji": true,
			},
		},
	}

	metaParts := make([]string, 0, 2)
	if trimmed := strings.TrimSpace(badge); trimmed != "" {
		metaParts = append(metaParts, trimmed)
	}
	if trimmed := strings.TrimSpace(metaLine); trimmed != "" {
		metaParts = append(metaParts, trimmed)
	}
	if len(metaParts) > 0 {
		blocks = append(blocks, map[string]any{
			"type": "context",
			"elements": []any{
				map[string]any{
					"type": "mrkdwn",
					"text": strings.Join(metaParts, " · "),
				},
			},
		})
	}

	body := strings.TrimSpace(bodyMarkdown)
	if body != "" {
		body = safeSummary(body, 2800)
		blocks = append(blocks, map[string]any{
			"type": "section",
			"text": map[string]any{
				"type": "mrkdwn",
				"text": convertStandardMarkdownToSlackMrkdwn(body),
			},
		})
	}

	if len(evidenceURLs) > 0 {
		links := make([]string, 0, min(len(evidenceURLs), 3))
		for i, u := range evidenceURLs {
			if i >= 3 {
				break
			}
			u = strings.TrimSpace(u)
			if u != "" {
				links = append(links, fmt.Sprintf("<%s|来源 %d>", u, i+1))
			}
		}
		if len(links) > 0 {
			blocks = append(blocks,
				map[string]any{"type": "divider"},
				map[string]any{
					"type": "context",
					"elements": []any{
						map[string]any{
							"type": "mrkdwn",
							"text": "证据链接：" + strings.Join(links, "  ·  "),
						},
					},
				},
			)
		}
	}
	return blocks
}

// convertStandardMarkdownToSlackMrkdwn 将通用 Markdown 粗体/标题轻度转为 Slack mrkdwn，保持可读性。
func convertStandardMarkdownToSlackMrkdwn(md string) string {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		for strings.HasPrefix(trimmed, "#") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "#"))
		}
		if strings.HasPrefix(strings.TrimSpace(line), "#") && trimmed != "" {
			line = "*" + trimmed + "*"
		}
		// Slack mrkdwn 使用单星号加粗
		line = strings.ReplaceAll(line, "**", "*")
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
