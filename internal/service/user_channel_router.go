package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"messagefeed/internal/domain"
)

// externalAccountDirectory 提供用户外部账号绑定查询能力。
type externalAccountDirectory interface {
	ListExternalAccounts(ctx context.Context, userID int64) ([]domain.ExternalAccount, error)
}

// channelOwnerChecker 判定用户是否为部署 owner。
type channelOwnerChecker func(ctx context.Context, userID int64) (bool, error)

var errChannelBindingRequired = errors.New("current user has no active binding for this channel")

// isChannelOwner 在判定函数缺失或出错时返回 false，保证普通用户权限默认关闭。
func isChannelOwner(ctx context.Context, checker channelOwnerChecker, userID int64) bool {
	if checker == nil || userID < 1 {
		return false
	}
	ok, err := checker(ctx, userID)
	if err != nil {
		return false
	}
	return ok
}

// userHasActiveChannelBinding 校验用户是否存在指定渠道的活跃外部账号绑定。
// target 为空时只要求存在活跃绑定；target 非空时要求 ExternalUserID 精确匹配。
func userHasActiveChannelBinding(
	ctx context.Context,
	directory externalAccountDirectory,
	userID int64,
	providers []string,
	target string,
) (bool, error) {
	if directory == nil || userID < 1 {
		return false, nil
	}
	accounts, err := directory.ListExternalAccounts(ctx, userID)
	if err != nil {
		return false, err
	}
	trimmedTarget := strings.TrimSpace(target)
	for _, account := range accounts {
		if account.BindingStatus != domain.ExternalAccountBindingStatusActive {
			continue
		}
		providerMatched := false
		for _, provider := range providers {
			if strings.EqualFold(strings.TrimSpace(account.Provider), provider) {
				providerMatched = true
				break
			}
		}
		if !providerMatched {
			continue
		}
		externalID := strings.TrimSpace(account.ExternalUserID)
		if trimmedTarget == "" {
			if externalID != "" {
				return true, nil
			}
			continue
		}
		if strings.EqualFold(externalID, trimmedTarget) {
			return true, nil
		}
	}
	return false, nil
}

// userChannelPolicy 收口外发通知渠道的租户归属判定。
type userChannelPolicy struct {
	ownerChecker            channelOwnerChecker
	accounts                externalAccountDirectory
	slackChannelResolver    func(ctx context.Context, userID int64) (string, error)
	slackUserDefaultChannel func(ctx context.Context, userID int64) (string, error)
	slackUserOwnApp         func(ctx context.Context, userID int64) (bool, error)
	slackDefaultChannel     string
}

func (p userChannelPolicy) isOwner(ctx context.Context, userID int64) bool {
	return isChannelOwner(ctx, p.ownerChecker, userID)
}

// slackUserOwnAppChecker 从按用户存储的 Slack 服务检查用户是否启用了自己的独立 Slack App。
func slackUserOwnAppChecker(sender AgentSlackSender) func(ctx context.Context, userID int64) (bool, error) {
	if checker, ok := sender.(AgentSlackUserConfigChecker); ok {
		return checker.HasEnabledUserSlackConfig
	}
	return nil
}

func (p userChannelPolicy) hasOwnSlackApp(ctx context.Context, userID int64) bool {
	if p.slackUserOwnApp == nil || userID < 1 {
		return false
	}
	ok, err := p.slackUserOwnApp(ctx, userID)
	return err == nil && ok
}

// slackUserDefaultChannelResolver 从按用户存储的 Slack 设置中解析默认频道。
func slackUserDefaultChannelResolver(sender AgentSlackSender) func(ctx context.Context, userID int64) (string, error) {
	if defaults, ok := sender.(AgentSlackChannelDefaults); ok {
		return defaults.DefaultChannelForUser
	}
	return nil
}

// slackOwnerDefaultChannel 优先返回用户自己的默认频道，缺失时回退环境变量默认频道。
func slackOwnerDefaultChannel(ctx context.Context, sender AgentSlackSender, fallback string, userID int64) string {
	if defaults, ok := sender.(AgentSlackChannelDefaults); ok {
		if channel, err := defaults.DefaultChannelForUser(ctx, userID); err == nil && strings.TrimSpace(channel) != "" {
			return strings.TrimSpace(channel)
		}
	}
	return strings.TrimSpace(fallback)
}

// resolveMemberSlackChannel 解析普通用户自己的 Slack 频道。
// 若用户已启用自己的独立 Slack App（slack_user_settings），所有 API 请求严格使用该用户自己的 Bot Token，
// 允许指定其工作区内的任意频道或使用其个人默认频道；否则按旧共享 Bot 隔离策略强制校验单频道绑定。
func (p userChannelPolicy) resolveMemberSlackChannel(ctx context.Context, userID int64, explicit string) (string, error) {
	explicit = strings.TrimSpace(explicit)
	if p.hasOwnSlackApp(ctx, userID) {
		if explicit != "" {
			return explicit, nil
		}
		if p.slackUserDefaultChannel != nil {
			if channel, defaultErr := p.slackUserDefaultChannel(ctx, userID); defaultErr == nil && strings.TrimSpace(channel) != "" {
				return strings.TrimSpace(channel), nil
			}
		}
		if p.slackChannelResolver != nil {
			if channel, resolveErr := p.slackChannelResolver(ctx, userID); resolveErr == nil && strings.TrimSpace(channel) != "" {
				return strings.TrimSpace(channel), nil
			}
		}
		return "", fmt.Errorf("%w: 未找到可用的 Slack 目标频道，请传入频道 ID 或在设置中配置默认频道", errChannelBindingRequired)
	}
	bound, err := userHasActiveChannelBinding(ctx, p.accounts, userID, []string{domain.AgentProviderSlack}, "")
	if err != nil {
		return "", err
	}
	if !bound {
		return "", errChannelBindingRequired
	}
	if p.slackChannelResolver == nil && p.slackUserDefaultChannel == nil {
		return "", errChannelBindingRequired
	}
	resolved := ""
	if p.slackUserDefaultChannel != nil {
		if channel, defaultErr := p.slackUserDefaultChannel(ctx, userID); defaultErr == nil {
			resolved = strings.TrimSpace(channel)
		}
	}
	if resolved == "" && p.slackChannelResolver != nil {
		channel, resolveErr := p.slackChannelResolver(ctx, userID)
		if resolveErr != nil {
			return "", resolveErr
		}
		resolved = strings.TrimSpace(channel)
	}
	if resolved == "" {
		return "", errChannelBindingRequired
	}
	if explicit != "" && !strings.EqualFold(explicit, resolved) {
		return "", fmt.Errorf("%w: Slack 目标不属于当前用户绑定", domain.ErrInvalidInput)
	}
	return resolved, nil
}

// verifyWeChatTarget 校验微信渠道目标归属当前用户；owner 保留既有发送行为。
func (p userChannelPolicy) verifyWeChatTarget(ctx context.Context, userID int64, provider string, target string) error {
	if p.isOwner(ctx, userID) {
		return nil
	}
	providers := []string{provider}
	if strings.EqualFold(provider, string(domain.NotificationChannelWeChatWork)) || strings.EqualFold(provider, domain.AgentProviderWeChatWorkApp) {
		providers = []string{domain.AgentProviderWeChatWorkApp, string(domain.NotificationChannelWeChatWork)}
	}
	ok, err := userHasActiveChannelBinding(ctx, p.accounts, userID, providers, target)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: 微信目标不属于当前用户绑定", domain.ErrInvalidInput)
	}
	return nil
}
