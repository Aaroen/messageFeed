package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"messagefeed/internal/domain"
)

const (
	sourceRefreshSourceCooldown = 2 * time.Minute
	sourceRefreshBulkCooldown   = 5 * time.Minute
	sourceRefreshMaxTargets     = 10
)

var mcpServerNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

var mcpSecretKeyPattern = regexp.MustCompile(`(?i)(key|token|secret|password|authorization|cookie|credential)`)

// AgentSourceManager 汇总订阅源读取、抓取与 URL 试抓能力。
type AgentSourceManager interface {
	ListSources(ctx context.Context, userID int64) ([]domain.Source, error)
	TriggerFetch(ctx context.Context, input FetchSourceInput) (FetchSourceResult, error)
	FetchActiveSources(ctx context.Context, input FetchActiveSourcesInput) (FetchSourcesResult, error)
	TestSourceURL(ctx context.Context, input SourceURLTestInput) (SourceURLTestResult, error)
}

type sourceRefreshArgs struct {
	Scope      string `json:"scope"`
	SourceID   int64  `json:"source_id"`
	SourceName string `json:"source_name"`
	Category   string `json:"category"`
}

type mcpManageArgs struct {
	Action      string            `json:"action"`
	Name        string            `json:"name"`
	URL         string            `json:"url"`
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Env         map[string]string `json:"env"`
	Headers     map[string]string `json:"headers"`
	Exposure    string            `json:"exposure"`
	Description string            `json:"description"`
	Enabled     *bool             `json:"enabled"`
}

type McpServerPayload struct {
	Enabled     *bool             `json:"enabled,omitempty"`
	URL         string            `json:"url,omitempty"`
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Exposure    string            `json:"exposure,omitempty"`
	Description string            `json:"description,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
}

type McpApplyInput struct {
	Action  string            `json:"action"`
	Name    string            `json:"name"`
	Server  *McpServerPayload `json:"server,omitempty"`
	Enabled *bool             `json:"enabled,omitempty"`
}

type McpServerSummary struct {
	Name        string   `json:"name"`
	Enabled     bool     `json:"enabled"`
	Transport   string   `json:"transport"`
	Target      string   `json:"target"`
	Exposure    string   `json:"exposure"`
	Description string   `json:"description"`
	EnvKeys     []string `json:"env_keys"`
	HeaderKeys  []string `json:"header_keys"`
}

type McpConfigSummary struct {
	Enabled    bool               `json:"enabled"`
	ConfigPath string             `json:"config_path"`
	Exists     bool               `json:"exists"`
	Servers    []McpServerSummary `json:"servers"`
}

type McpApplyResult struct {
	Action     string   `json:"action"`
	Name       string   `json:"name"`
	ConfigPath string   `json:"config_path"`
	Servers    []string `json:"servers"`
	BackupPath string   `json:"backup_path,omitempty"`
}

func (s *AgentConversationService) sourceRefreshReady(key string, cooldown time.Duration) (bool, time.Duration) {
	s.sourceRefreshMu.Lock()
	defer s.sourceRefreshMu.Unlock()
	if s.sourceRefreshAt == nil {
		s.sourceRefreshAt = map[string]time.Time{}
	}
	now := s.now().UTC()
	if last, ok := s.sourceRefreshAt[key]; ok {
		if elapsed := now.Sub(last); elapsed < cooldown {
			return false, cooldown - elapsed
		}
	}
	if len(s.sourceRefreshAt) > 128 {
		cutoff := now.Add(-time.Hour)
		for k, ts := range s.sourceRefreshAt {
			if ts.Before(cutoff) {
				delete(s.sourceRefreshAt, k)
			}
		}
	}
	s.sourceRefreshAt[key] = now
	return true, 0
}

func resolveRefreshSources(sources []domain.Source, args sourceRefreshArgs) ([]domain.Source, error) {
	scope := strings.ToLower(strings.TrimSpace(args.Scope))
	if scope == "" {
		scope = "all"
	}
	switch scope {
	case "source":
		name := strings.ToLower(strings.TrimSpace(args.SourceName))
		if args.SourceID <= 0 && name == "" {
			return nil, fmt.Errorf("scope=source 时必须提供 source_id 或 source_name")
		}
		if args.SourceID > 0 {
			for _, source := range sources {
				if source.ID == args.SourceID {
					return []domain.Source{source}, nil
				}
			}
		}
		if name != "" {
			for _, source := range sources {
				if strings.EqualFold(strings.TrimSpace(source.Name), name) {
					return []domain.Source{source}, nil
				}
			}
			for _, source := range sources {
				candidate := strings.ToLower(strings.TrimSpace(source.Name))
				if candidate != "" && (strings.Contains(candidate, name) || strings.Contains(name, candidate)) {
					return []domain.Source{source}, nil
				}
			}
		}
		return nil, fmt.Errorf("没有匹配到订阅源")
	case "category":
		category := strings.ToLower(strings.TrimSpace(args.Category))
		if category == "" {
			return nil, fmt.Errorf("scope=category 时必须提供 category")
		}
		matched := make([]domain.Source, 0, len(sources))
		for _, source := range sources {
			if source.Status != domain.SourceStatusActive {
				continue
			}
			for _, tag := range source.Tags {
				if strings.EqualFold(strings.TrimSpace(tag), category) {
					matched = append(matched, source)
					break
				}
			}
		}
		if len(matched) == 0 {
			return nil, fmt.Errorf("没有订阅源带有分类「%s」", category)
		}
		return matched, nil
	case "all":
		active := make([]domain.Source, 0, len(sources))
		for _, source := range sources {
			if source.Status == domain.SourceStatusActive {
				active = append(active, source)
			}
		}
		return active, nil
	default:
		return nil, fmt.Errorf("不支持的 scope：%s，允许 source / category / all", scope)
	}
}

func (s *AgentConversationService) executeSourceRefresh(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	fail := func(message string, errText string) (ExecuteInternalToolResult, error) {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceRefresh, Capability: "source.refresh", Content: message, Error: errText}, nil
	}
	var args sourceRefreshArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return fail("参数解析失败: "+err.Error(), err.Error())
	}
	if s.sourceManager == nil {
		return fail("订阅抓取服务当前未启用。", "source manager unavailable")
	}
	scope := strings.ToLower(strings.TrimSpace(args.Scope))
	if scope == "" {
		scope = "all"
	}
	sources, err := s.sourceManager.ListSources(ctx, input.UserID)
	if err != nil {
		return fail("读取订阅源失败: "+err.Error(), err.Error())
	}
	targets, resolveErr := resolveRefreshSources(sources, args)
	if resolveErr != nil {
		return fail(resolveErr.Error(), resolveErr.Error())
	}
	if len(targets) == 0 {
		return fail("当前没有可抓取的启用订阅源。", "no active source")
	}

	if scope == "all" {
		ready, remaining := s.sourceRefreshReady("all", sourceRefreshBulkCooldown)
		if !ready {
			return ExecuteInternalToolResult{
				OK:         true,
				Tool:       PiToolSourceRefresh,
				Capability: "source.refresh",
				Content: fmt.Sprintf("全量抓取刚刚执行过，上游冷却中（剩余约 %d 秒），本次直接使用现有条目。",
					int(remaining.Seconds())+1),
				StructuredContent: map[string]any{"scope": "all", "cooling_down": true, "remaining_seconds": int(remaining.Seconds()) + 1},
			}, nil
		}
		result, fetchErr := s.sourceManager.FetchActiveSources(ctx, FetchActiveSourcesInput{UserID: input.UserID})
		if fetchErr != nil {
			return fail("全量抓取失败: "+fetchErr.Error(), fetchErr.Error())
		}
		var builder strings.Builder
		builder.WriteString("全量抓取已触发。")
		builder.WriteString(fmt.Sprintf("\n请求来源数：%d", result.RequestedCount))
		if result.Async {
			builder.WriteString(fmt.Sprintf("\n已入队异步任务：%d", result.QueuedCount))
		} else {
			builder.WriteString(fmt.Sprintf("\n成功：%d，失败：%d", result.SuccessCount, result.FailureCount))
		}
		for _, item := range result.Errors {
			builder.WriteString(fmt.Sprintf("\n- 失败来源 #%d「%s」：%s", item.SourceID, item.SourceName, item.Message))
		}
		return ExecuteInternalToolResult{
			OK:         true,
			Tool:       PiToolSourceRefresh,
			Capability: "source.refresh",
			Content:    builder.String(),
			StructuredContent: map[string]any{
				"scope":           "all",
				"requested_count": result.RequestedCount,
				"success_count":   result.SuccessCount,
				"failure_count":   result.FailureCount,
				"queued_count":    result.QueuedCount,
				"async":           result.Async,
			},
		}, nil
	}

	limited := targets
	if len(limited) > sourceRefreshMaxTargets {
		limited = limited[:sourceRefreshMaxTargets]
	}
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("按 %s 范围抓取 %d 个订阅源：", scope, len(limited)))
	totalCreated := 0
	totalUpdated := 0
	failures := 0
	skipped := 0
	for _, source := range limited {
		ready, remaining := s.sourceRefreshReady(fmt.Sprintf("source:%d", source.ID), sourceRefreshSourceCooldown)
		if !ready {
			skipped++
			builder.WriteString(fmt.Sprintf("\n- 「%s」冷却中（剩余约 %d 秒），跳过", source.Name, int(remaining.Seconds())+1))
			continue
		}
		result, fetchErr := s.sourceManager.TriggerFetch(ctx, FetchSourceInput{UserID: input.UserID, ID: source.ID})
		if fetchErr != nil {
			failures++
			builder.WriteString(fmt.Sprintf("\n- 「%s」抓取失败：%s", source.Name, fetchErr.Error()))
			continue
		}
		totalCreated += result.CreatedCount
		totalUpdated += result.UpdatedCount
		builder.WriteString(fmt.Sprintf("\n- 「%s」解析 %d 条，新增 %d 条，更新 %d 条",
			source.Name, result.ItemCount, result.CreatedCount, result.UpdatedCount))
	}
	builder.WriteString(fmt.Sprintf("\n合计新增 %d 条，更新 %d 条，失败 %d 个，冷却跳过 %d 个。",
		totalCreated, totalUpdated, failures, skipped))
	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolSourceRefresh,
		Capability: "source.refresh",
		Content:    builder.String(),
		StructuredContent: map[string]any{
			"scope":         scope,
			"target_count":  len(limited),
			"created_count": totalCreated,
			"updated_count": totalUpdated,
			"failure_count": failures,
			"skipped_count": skipped,
		},
	}, nil
}

func mcpServerPayloadFromMetadata(raw any) (*McpServerPayload, error) {
	if raw == nil {
		return nil, fmt.Errorf("审批元数据缺少 server 字段")
	}
	payload, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("序列化 server 字段失败：%w", err)
	}
	var server McpServerPayload
	if err := json.Unmarshal(payload, &server); err != nil {
		return nil, fmt.Errorf("解析 server 字段失败：%w", err)
	}
	if server.URL == "" && server.Command == "" {
		return nil, fmt.Errorf("server 字段缺少 url 与 command")
	}
	return &server, nil
}

func maskMcpSecrets(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	masked := make(map[string]string, len(values))
	for key, value := range values {
		if mcpSecretKeyPattern.MatchString(key) {
			masked[key] = "******"
			continue
		}
		masked[key] = value
	}
	return masked
}

func describeMcpServerPayload(server *McpServerPayload) string {
	if server == nil {
		return "(无)"
	}
	var parts []string
	if server.URL != "" {
		parts = append(parts, "http → "+server.URL)
	}
	if server.Command != "" {
		parts = append(parts, "stdio → "+strings.TrimSpace(server.Command+" "+strings.Join(server.Args, " ")))
	}
	if server.Exposure != "" {
		parts = append(parts, "exposure="+server.Exposure)
	}
	if server.Description != "" {
		parts = append(parts, "说明="+server.Description)
	}
	if len(server.Env) > 0 {
		keys := make([]string, 0, len(server.Env))
		for key := range server.Env {
			keys = append(keys, key)
		}
		parts = append(parts, "env="+strings.Join(keys, ","))
	}
	if len(server.Headers) > 0 {
		keys := make([]string, 0, len(server.Headers))
		for key := range server.Headers {
			keys = append(keys, key)
		}
		parts = append(parts, "headers="+strings.Join(keys, ","))
	}
	if len(parts) == 0 {
		return "(无有效字段)"
	}
	return strings.Join(parts, "，")
}

func mcpConfigSummaryText(summary McpConfigSummary) string {
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("MCP 总开关：%s；配置文件：%s（%s）",
		map[bool]string{true: "启用", false: "停用"}[summary.Enabled],
		summary.ConfigPath,
		map[bool]string{true: "存在", false: "不存在"}[summary.Exists]))
	if len(summary.Servers) == 0 {
		builder.WriteString("\n当前没有任何 MCP 服务器。")
		return builder.String()
	}
	for _, server := range summary.Servers {
		builder.WriteString(fmt.Sprintf("\n- %s［%s］%s → %s",
			server.Name,
			map[bool]string{true: "启用", false: "停用"}[server.Enabled],
			server.Transport,
			server.Target))
		if server.Exposure != "" {
			builder.WriteString("，exposure=" + server.Exposure)
		}
		if server.Description != "" {
			builder.WriteString("，" + server.Description)
		}
		if len(server.EnvKeys) > 0 {
			builder.WriteString("，env=" + strings.Join(server.EnvKeys, ","))
		}
		if len(server.HeaderKeys) > 0 {
			builder.WriteString("，headers=" + strings.Join(server.HeaderKeys, ","))
		}
	}
	return builder.String()
}

func (s *AgentConversationService) executeMCPManage(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	if !s.isOwner(ctx, input.UserID) {
		return ExecuteInternalToolResult{}, domain.NewAppError(domain.ErrorKindForbidden, "agent_mcp_owner_required", "MCP 配置仅限 owner 管理", "service.agent_pi_admin.mcp_manage", false, nil)
	}
	fail := func(message string, errText string) (ExecuteInternalToolResult, error) {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolMCPManage, Capability: "mcp.manage", Content: message, Error: errText}, nil
	}
	var args mcpManageArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return fail("参数解析失败: "+err.Error(), err.Error())
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	switch action {
	case "list", "status":
		if s.piClient == nil {
			return fail("Pi 引擎未启用，无法读取 MCP 配置。", "pi engine unavailable")
		}
		summary, err := s.piClient.DescribeMCP(ctx)
		if err != nil {
			return fail("读取 MCP 配置失败: "+err.Error(), err.Error())
		}
		return ExecuteInternalToolResult{
			OK:                true,
			Tool:              PiToolMCPManage,
			Capability:        "mcp.manage",
			Content:           mcpConfigSummaryText(summary),
			StructuredContent: map[string]any{"mcp": summary},
		}, nil
	case "add", "update", "toggle", "delete":
	default:
		return fail("action 必须为 list、status、add、update、toggle 或 delete。", "unsupported action")
	}

	name := strings.TrimSpace(args.Name)
	if !mcpServerNamePattern.MatchString(name) {
		return fail("name 只允许字母、数字、下划线与连字符，长度 1-64。", "invalid mcp server name")
	}

	metadata := domain.AgentJSON{
		"write_action": "mcp.manage",
		"action":       action,
		"name":         name,
	}
	var label string
	switch action {
	case "add", "update":
		server := &McpServerPayload{
			URL:         strings.TrimSpace(args.URL),
			Command:     strings.TrimSpace(args.Command),
			Args:        args.Args,
			Exposure:    strings.TrimSpace(args.Exposure),
			Description: strings.TrimSpace(args.Description),
			Env:         args.Env,
			Headers:     args.Headers,
			Enabled:     args.Enabled,
		}
		if server.URL == "" && server.Command == "" {
			return fail("必须提供 url（http 传输）或 command（stdio 传输）。", "mcp server target is required")
		}
		metadata["server"] = server
		masked := &McpServerPayload{
			URL:         server.URL,
			Command:     server.Command,
			Args:        server.Args,
			Exposure:    server.Exposure,
			Description: server.Description,
			Env:         maskMcpSecrets(server.Env),
			Headers:     maskMcpSecrets(server.Headers),
			Enabled:     server.Enabled,
		}
		metadata["server_preview"] = describeMcpServerPayload(masked)
		verb := "新增"
		if action == "update" {
			verb = "更新"
		}
		label = fmt.Sprintf("%s MCP 服务器「%s」：%s", verb, name, describeMcpServerPayload(masked))
	case "toggle":
		if args.Enabled == nil {
			return fail("toggle 操作必须提供 enabled。", "enabled is required")
		}
		metadata["enabled"] = *args.Enabled
		verb := "启用"
		if !*args.Enabled {
			verb = "停用"
		}
		label = fmt.Sprintf("%s MCP 服务器「%s」", verb, name)
	case "delete":
		label = fmt.Sprintf("删除 MCP 服务器「%s」", name)
	}
	metadata["操作"] = label

	if s.repository == nil {
		return fail("审批存储服务不可用。", "repository unavailable")
	}
	token, err := newURLToken()
	if err != nil {
		return fail("生成审批令牌失败。", err.Error())
	}
	now := s.now().UTC()
	channel := strings.TrimSpace(input.Provider)
	if channel == "" {
		channel = domain.AgentProviderWeb
	}
	created, err := s.repository.CreateAgentApproval(ctx, domain.AgentApproval{
		UserID:            input.UserID,
		Channel:           channel,
		ApprovalTokenHash: hashSecret(token),
		Status:            domain.AgentApprovalStatusPending,
		ExpiresAt:         now.Add(15 * time.Minute),
		RequestID:         strings.TrimSpace(input.RequestID),
		TraceID:           strings.TrimSpace(input.TraceID),
		Metadata:          metadata,
		CreatedAt:         now,
		UpdatedAt:         now,
	})
	if err != nil {
		return fail("创建审批记录失败: "+err.Error(), err.Error())
	}
	approvalURL := s.agentApprovalURL(token)
	msg := fmt.Sprintf("已为「%s」生成确认链接（15 分钟内有效，审批通过后才会写入 mcp.json 并热加载）：%s", label, approvalURL)
	if channel == domain.AgentProviderWeb || channel == "assistant" {
		msg += "（Web 端会自动在对话中渲染可点击的确认卡片，请勿在回复正文中粘贴审批链接，只需提示用户在下方卡片直接点击批准或拒绝即可）"
	}
	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolMCPManage,
		Capability: "mcp.manage",
		Content:    msg,
		StructuredContent: map[string]any{
			"approval_id":  created.ID,
			"approval_url": approvalURL,
			"status":       string(created.Status),
			"operation":    label,
		},
	}, nil
}
