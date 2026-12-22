package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

type AgentSearchBackendConfiguration struct {
	SearXNGConfigured   bool
	FirecrawlConfigured bool
	TavilyConfigured    bool
	JinaReaderEnabled   bool
}

type userSearchBackendStatus struct {
	WebSearchMode             string
	KeenableConfigured        bool
	KeenableEnabled           bool
	KeenableRegistered        bool
	KeenableRestricted        bool
	KeenableRestrictionReason string
	WebSearchBackend          string
	WebExtractBackend         string
	Context                   string
}

func (status userSearchBackendStatus) KeenablePreferred() bool {
	return status.KeenableRegistered && !status.KeenableRestricted && status.WebSearchMode != "off"
}

func resolveUserSearchBackendStatus(
	ctx context.Context,
	userID int64,
	webSearchMode string,
	keenableService AgentKeenableToolService,
	backend AgentSearchBackendConfiguration,
	now func() time.Time,
) userSearchBackendStatus {
	mode := normalizeWebSearchMode(webSearchMode)
	status := userSearchBackendStatus{
		WebSearchMode:     mode,
		WebSearchBackend:  agentWebSearchBackendLabel(backend),
		WebExtractBackend: agentWebExtractBackendLabel(backend),
	}
	if mode == "off" {
		status.Context = "当前联网模式：off（本次会话已关闭联网搜索与正文抓取工具）\n当前默认搜索后端：无（未注册 web_search / web_extract / keenable_search / keenable_fetch）\n当前默认正文提取后端：无"
		return status
	}
	if keenableService == nil || userID <= 0 {
		status.Context = formatDefaultSearchBackendStatus(status)
		return status
	}
	settings, err := keenableService.GetSettings(ctx, userID)
	if err != nil {
		slog.Warn("resolve keenable settings for search backend status failed", "user_id", userID, "error", err)
		status.Context = formatDefaultSearchBackendStatus(status)
		return status
	}
	status.KeenableConfigured = settings.Configured || settings.HasAPIKey
	status.KeenableEnabled = settings.Enabled
	if !status.KeenableConfigured || !status.KeenableEnabled {
		status.Context = formatDefaultSearchBackendStatus(status)
		return status
	}
	status.KeenableRegistered = true
	current := time.Now().UTC()
	if now != nil {
		current = now().UTC()
	}
	reasons := make([]string, 0, 3)
	if settings.DailyCallLimit > 0 && settings.TodayUsage.TotalCalls >= settings.DailyCallLimit {
		reasons = append(reasons, fmt.Sprintf("今日调用配额已满（%d/%d）", settings.TodayUsage.TotalCalls, settings.DailyCallLimit))
	}
	if settings.CreditsRemaining != nil && *settings.CreditsRemaining <= 0 {
		reasons = append(reasons, "余额或额度已用完")
	}
	if settings.BackoffUntil != nil && current.Before(settings.BackoffUntil.UTC()) {
		reasons = append(reasons, "退避中至 "+settings.BackoffUntil.UTC().Format(time.RFC3339))
	}
	if len(reasons) > 0 {
		status.KeenableRestricted = true
		status.KeenableRestrictionReason = strings.Join(reasons, "；")
	}
	status.Context = formatRegisteredSearchBackendStatus(status, settings)
	return status
}

func (s *AgentConversationService) resolveUserSearchBackendStatus(ctx context.Context, userID int64, webSearchMode string) userSearchBackendStatus {
	if s == nil {
		return resolveUserSearchBackendStatus(ctx, userID, webSearchMode, nil, AgentSearchBackendConfiguration{}, nil)
	}
	return resolveUserSearchBackendStatus(
		ctx,
		userID,
		webSearchMode,
		s.keenableService,
		AgentSearchBackendConfiguration{
			SearXNGConfigured:   s.searXNG != nil,
			FirecrawlConfigured: s.firecrawl != nil,
			TavilyConfigured:    s.tavily != nil,
			JinaReaderEnabled:   s.jinaReaderEnabled,
		},
		s.now,
	)
}

func (s *AgentEventWatchService) resolveUserSearchBackendStatus(ctx context.Context, userID int64, webSearchMode string) userSearchBackendStatus {
	if s == nil {
		return resolveUserSearchBackendStatus(ctx, userID, webSearchMode, nil, AgentSearchBackendConfiguration{}, nil)
	}
	return resolveUserSearchBackendStatus(ctx, userID, webSearchMode, s.keenableService, s.searchBackend, s.now)
}

func agentWebSearchBackendLabel(backend AgentSearchBackendConfiguration) string {
	providers := make([]string, 0, 4)
	if backend.SearXNGConfigured {
		providers = append(providers, "SearXNG")
	}
	if backend.FirecrawlConfigured {
		providers = append(providers, "Firecrawl")
	}
	if backend.TavilyConfigured {
		providers = append(providers, "Tavily")
	}
	if len(providers) == 0 {
		return "web_search（DuckDuckGo / Bing HTML）"
	}
	providers = append(providers, "DuckDuckGo / Bing HTML 回退")
	return "web_search（" + strings.Join(providers, " → ") + "）"
}

func agentWebExtractBackendLabel(backend AgentSearchBackendConfiguration) string {
	if backend.JinaReaderEnabled {
		return "web_extract（直接抓取 + Jina Reader）"
	}
	return "web_extract（直接抓取）"
}

func formatDefaultSearchBackendStatus(status userSearchBackendStatus) string {
	lines := []string{
		"当前联网模式：" + searchBackendModeLabel(status.WebSearchMode),
		"当前默认搜索后端：" + status.WebSearchBackend,
		"当前默认正文提取后端：" + status.WebExtractBackend,
	}
	switch {
	case status.KeenableConfigured && !status.KeenableEnabled:
		lines = append(lines, "Keenable 状态：已配置但总开关已关闭，未注册 keenable_search / keenable_fetch；当前使用 web_search / web_extract。")
	default:
		lines = append(lines, "Keenable 状态：未配置 API Key，未注册 keenable_search / keenable_fetch；当前使用 web_search / web_extract。")
	}
	lines = append(lines, "说明：内置搜索后端与 MCP 无关；MCP 是独立扩展，MCP 配置为空不影响上述搜索与正文提取后端。")
	return strings.Join(lines, "\n")
}

func formatRegisteredSearchBackendStatus(status userSearchBackendStatus, settings KeenableSettingsStatus) string {
	lines := []string{"当前联网模式：" + searchBackendModeLabel(status.WebSearchMode)}
	if status.KeenableRestricted {
		lines = append(lines,
			"当前默认搜索后端："+status.WebSearchBackend,
			"当前默认正文提取后端："+status.WebExtractBackend,
			"Keenable 状态：已配置但当前受限（"+status.KeenableRestrictionReason+"），自动回退 "+status.WebSearchBackend+"。",
			"Keenable 工具：仍注册 keenable_search / keenable_fetch 以返回可回退错误提示；请直接使用 web_search / web_extract。",
		)
	} else {
		lines = append(lines,
			"当前默认搜索后端：Keenable（已启用，"+keenableSearchUsageSummary(settings)+"）",
			"当前默认正文提取后端：Keenable（keenable_fetch）",
			"回退后端："+status.WebSearchBackend+"；"+status.WebExtractBackend,
			"Keenable 工具：已注册 keenable_search / keenable_fetch，优先于 web_search / web_extract。",
		)
	}
	lines = append(lines, "说明：内置搜索后端与 MCP 无关；MCP 是独立扩展，MCP 配置为空不影响上述搜索与正文提取后端。")
	return strings.Join(lines, "\n")
}

func searchBackendModeLabel(mode string) string {
	switch mode {
	case "on":
		return "on（强制联网搜索）"
	case "off":
		return "off（关闭联网搜索）"
	default:
		return "auto（自动联网）"
	}
}

func keenableSearchUsageSummary(settings KeenableSettingsStatus) string {
	parts := []string{fmt.Sprintf("今日已用 %d/%d", settings.TodayUsage.TotalCalls, settings.DailyCallLimit)}
	if settings.CreditsRemaining == nil {
		parts = append(parts, "剩余额度未知")
	} else {
		parts = append(parts, fmt.Sprintf("剩余额度 %.2f", *settings.CreditsRemaining))
	}
	return strings.Join(parts, "，")
}
