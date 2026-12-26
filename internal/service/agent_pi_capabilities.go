package service

import (
	"context"
	"strings"
)

// AgentPiSkillCapability 控制侧车技能写入能力。
type AgentPiSkillCapability struct {
	AllowWrite bool `json:"allow_write"`
}

// AgentPiMCPCapability 控制侧车可加载的 MCP 服务器白名单。
type AgentPiMCPCapability struct {
	AllowedServers []string `json:"allowed_servers"`
}

// AgentPiTurnCapabilities 由 Go 侧按用户角色下发的侧车能力契约。
type AgentPiTurnCapabilities struct {
	Skills AgentPiSkillCapability `json:"skills"`
	MCP    AgentPiMCPCapability   `json:"mcp"`
}

// buildAgentPiCapabilities 按 owner 身份构造能力契约：仅 owner 允许写入技能与使用全部 MCP。
func buildAgentPiCapabilities(isOwner bool) *AgentPiTurnCapabilities {
	allowedServers := make([]string, 0, 1)
	if isOwner {
		allowedServers = append(allowedServers, "*")
	}
	return &AgentPiTurnCapabilities{
		Skills: AgentPiSkillCapability{AllowWrite: isOwner},
		MCP:    AgentPiMCPCapability{AllowedServers: allowedServers},
	}
}

// agentLLMUsesSharedOwnerProvider 判断给定解析结果是否来自 owner 共享 Provider。
func agentLLMUsesSharedOwnerProvider(configUserID int64, userID int64) bool {
	return configUserID > 0 && userID > 0 && configUserID != userID
}

// ownerSharedModelAllowed 判断非 owner 使用 owner 共享 Provider 时是否允许指定该模型。
// 默认仅允许 owner 默认模型；显式配置共享白名单时可额外放行白名单模型。
func (r *AgentLLMRuntime) ownerSharedModelAllowed(ctx context.Context, model string) bool {
	trimmed := strings.TrimSpace(model)
	if r == nil || trimmed == "" {
		return false
	}
	for _, allowed := range r.sharedAllowedModels {
		if strings.EqualFold(strings.TrimSpace(allowed), trimmed) {
			return true
		}
	}
	if r.store == nil {
		return false
	}
	if fallback, ok := r.store.(ownerAgentLLMFallbackStore); ok {
		if cfg, err := fallback.GetOwnerDefaultAgentLLMProviderConfig(ctx); err == nil {
			if strings.EqualFold(strings.TrimSpace(cfg.Model), trimmed) {
				return true
			}
		}
	}
	return false
}

// agentEventWatchSharedLimits 返回共享 owner Key 场景下生效的研究配额上限。
const (
	eventWatchSharedDailyResearchLimit = 5
	eventWatchSharedHardToolCalls      = 15
)

// applySharedOwnerEventWatchLimits 在共享 owner Key 时收紧每日研究次数与硬工具调用上限。
func applySharedOwnerEventWatchLimits(dailyResearchLimit, softToolCalls, hardToolCalls int, shared bool) (int, int, int) {
	if !shared {
		return dailyResearchLimit, softToolCalls, hardToolCalls
	}
	if dailyResearchLimit > eventWatchSharedDailyResearchLimit {
		dailyResearchLimit = eventWatchSharedDailyResearchLimit
	}
	if hardToolCalls > eventWatchSharedHardToolCalls {
		hardToolCalls = eventWatchSharedHardToolCalls
	}
	if softToolCalls > hardToolCalls {
		softToolCalls = hardToolCalls
	}
	return dailyResearchLimit, softToolCalls, hardToolCalls
}

// agentEventWatchOwnerChecker 判定用户是否为部署 owner。
func (s *AgentEventWatchService) isOwner(ctx context.Context, userID int64) bool {
	if s == nil || s.ownerChecker == nil || userID < 1 {
		return false
	}
	ok, err := s.ownerChecker(ctx, userID)
	if err != nil {
		return false
	}
	return ok
}

// usesSharedOwnerLLM 判断用户是否走 owner 共享 Key（非 owner 且没有自有 Provider 配置）。
func (s *AgentEventWatchService) usesSharedOwnerLLM(ctx context.Context, userID int64) bool {
	if s.isOwner(ctx, userID) {
		return false
	}
	if s.llmRuntime == nil {
		return true
	}
	return !s.llmRuntime.userHasOwnProviderConfig(ctx, userID)
}

// userHasOwnProviderConfig 判断用户是否存在可用的自有 LLM 供应商配置。
func (r *AgentLLMRuntime) userHasOwnProviderConfig(ctx context.Context, userID int64) bool {
	if r == nil || r.store == nil || userID < 1 {
		return false
	}
	configs, err := r.store.ListAgentLLMProviderConfigs(ctx, userID)
	if err != nil {
		return false
	}
	for _, cfg := range configs {
		if cfg.Enabled && cfg.UserID == userID {
			return true
		}
	}
	if configuration, defErr := r.store.GetDefaultAgentLLMProviderConfig(ctx, userID); defErr == nil {
		if configuration.Enabled && configuration.UserID == userID {
			return true
		}
	}
	return false
}

// memberChannelPolicy 为 AgentConversationService 构造渠道路由策略。
func (s *AgentConversationService) memberChannelPolicy() userChannelPolicy {
	var accounts externalAccountDirectory
	if s.repository != nil {
		accounts, _ = s.repository.(externalAccountDirectory)
	}
	return userChannelPolicy{
		ownerChecker:            s.ownerChecker,
		accounts:                accounts,
		slackChannelResolver:    s.slackChannelResolver,
		slackUserDefaultChannel: slackUserDefaultChannelResolver(s.slackSender),
		slackUserOwnApp:         slackUserOwnAppChecker(s.slackSender),
		slackDefaultChannel:     s.slackDefaultChannel,
	}
}

// channelPolicy 为 AgentProactiveService 构造渠道路由策略。
func (s *AgentProactiveService) channelPolicy() userChannelPolicy {
	return userChannelPolicy{
		ownerChecker:            s.ownerChecker,
		accounts:                s.accountDirectory,
		slackChannelResolver:    s.slackChannelResolver,
		slackUserDefaultChannel: slackUserDefaultChannelResolver(s.slackSender),
		slackUserOwnApp:         slackUserOwnAppChecker(s.slackSender),
		slackDefaultChannel:     s.slackDefaultChannel,
	}
}

// channelPolicy 为 NotificationWorkerService 构造渠道路由策略。
func (s *NotificationWorkerService) channelPolicy() userChannelPolicy {
	return userChannelPolicy{
		ownerChecker:            s.ownerChecker,
		accounts:                s.accountDirectory,
		slackChannelResolver:    s.slackChannelResolver,
		slackUserDefaultChannel: slackUserDefaultChannelResolver(s.slackSender),
		slackUserOwnApp:         slackUserOwnAppChecker(s.slackSender),
		slackDefaultChannel:     s.slackDefaultChannel,
	}
}

// channelPolicy 为 AgentScheduledTaskWorkerService 构造渠道路由策略。
func (s *AgentScheduledTaskWorkerService) channelPolicy() userChannelPolicy {
	return userChannelPolicy{
		ownerChecker:            s.ownerChecker,
		accounts:                s.accountDirectory,
		slackChannelResolver:    s.slackChannelResolver,
		slackUserDefaultChannel: slackUserDefaultChannelResolver(s.slackSender),
		slackUserOwnApp:         slackUserOwnAppChecker(s.slackSender),
		slackDefaultChannel:     s.slackDefaultChannel,
	}
}
