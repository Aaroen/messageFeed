package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/keenable"
)

const (
	keenableSearchCapabilityKey = "keenable.search"
	keenableFetchCapabilityKey  = "keenable.fetch"
)

type AgentKeenableToolService interface {
	GetSettings(ctx context.Context, userID int64) (KeenableSettingsStatus, error)
	SearchForUser(ctx context.Context, userID int64, source domain.KeenableCallSource, request keenable.SearchRequest) (keenable.SearchResponse, error)
	FetchForUser(ctx context.Context, userID int64, source domain.KeenableCallSource, request keenable.FetchRequest) (keenable.FetchResponse, error)
}

func WithAgentConversationKeenableService(service AgentKeenableToolService) AgentConversationServiceOption {
	return func(conversation *AgentConversationService) {
		conversation.keenableService = service
	}
}

type keenableSearchArgs struct {
	Query            string `json:"query"`
	Mode             string `json:"mode"`
	MaxResults       int    `json:"max_results"`
	PublishedAfter   string `json:"published_after"`
	SnippetMaxLength int    `json:"snippet_max_length"`
}

type keenableFetchArgs struct {
	URLs     []string `json:"urls"`
	MaxChars int      `json:"max_chars"`
	Prompt   string   `json:"prompt"`
}

func (s *AgentConversationService) executeKeenableSearch(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	const tool = PiToolKeenableSearch
	const capability = keenableSearchCapabilityKey
	var args keenableSearchArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return keenableToolFailure(tool, capability, "参数解析失败: "+err.Error(), "invalid_arguments"), nil
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return keenableToolFailure(tool, capability, "query 不能为空，请提供搜索关键词。", "query_required"), nil
	}
	mode := strings.ToLower(strings.TrimSpace(args.Mode))
	if mode != "" && mode != "realtime" && mode != "pro" {
		return keenableToolFailure(tool, capability, "mode 仅支持 realtime 或 pro。", "invalid_mode"), nil
	}
	if args.MaxResults < 0 || args.MaxResults > 50 {
		return keenableToolFailure(tool, capability, "max_results 必须在 1 到 50 之间。", "invalid_max_results"), nil
	}
	if args.SnippetMaxLength != 0 && (args.SnippetMaxLength < 180 || args.SnippetMaxLength > 10000) {
		return keenableToolFailure(tool, capability, "snippet_max_length 必须在 180 到 10000 之间。", "invalid_snippet_max_length"), nil
	}
	if s == nil || s.keenableService == nil {
		return keenableToolFailure(tool, capability, keenableToolUnavailableMessage(), "keenable_unavailable"), nil
	}
	pool := keenablePoolForInternalTool(input)
	response, err := s.keenableService.SearchForUser(WithKeenablePool(ctx, pool), input.UserID, domain.KeenableCallSourceAgent, keenable.SearchRequest{
		Query:            query,
		Mode:             mode,
		MaxResults:       args.MaxResults,
		PublishedAfter:   strings.TrimSpace(args.PublishedAfter),
		SnippetMaxLength: args.SnippetMaxLength,
	})
	if err != nil {
		return keenableToolErrorResult(tool, capability, err), nil
	}
	return keenableSearchToolResult(query, response), nil
}

func (s *AgentConversationService) executeKeenableFetch(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	const tool = PiToolKeenableFetch
	const capability = keenableFetchCapabilityKey
	var args keenableFetchArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return keenableToolFailure(tool, capability, "参数解析失败: "+err.Error(), "invalid_arguments"), nil
	}
	if len(args.URLs) == 0 {
		return keenableToolFailure(tool, capability, "urls 不能为空，请提供至少一个 http/https URL。", "urls_required"), nil
	}
	if len(args.URLs) > 20 {
		return keenableToolFailure(tool, capability, "urls 最多支持 20 个 URL。", "too_many_urls"), nil
	}
	if args.MaxChars < 0 {
		return keenableToolFailure(tool, capability, "max_chars 不能为负数。", "invalid_max_chars"), nil
	}
	if s == nil || s.keenableService == nil {
		return keenableToolFailure(tool, capability, keenableToolUnavailableMessage(), "keenable_unavailable"), nil
	}
	request := keenable.FetchRequest{
		URLs:   append([]string(nil), args.URLs...),
		Prompt: strings.TrimSpace(args.Prompt),
	}
	if args.MaxChars > 0 {
		request.Content = &keenable.FetchContent{MaxChars: args.MaxChars}
	}
	pool := keenablePoolForInternalTool(input)
	response, err := s.keenableService.FetchForUser(WithKeenablePool(ctx, pool), input.UserID, domain.KeenableCallSourceAgent, request)
	if err != nil {
		return keenableToolErrorResult(tool, capability, err), nil
	}
	return keenableFetchToolResult(response), nil
}

func keenableSearchToolResult(query string, response keenable.SearchResponse) ExecuteInternalToolResult {
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("Keenable 搜索完成，共 %d 条结果", len(response.Results)))
	if response.Usage.CreditsRemaining != nil {
		builder.WriteString(fmt.Sprintf("（剩余额度 %.2f）", *response.Usage.CreditsRemaining))
	}
	builder.WriteString("：\n")
	results := make([]map[string]any, 0, len(response.Results))
	for index, result := range response.Results {
		title := strings.TrimSpace(result.Title)
		if title == "" {
			title = result.URL
		}
		builder.WriteString(fmt.Sprintf("%d. %s\n   URL: %s\n", index+1, title, result.URL))
		if strings.TrimSpace(result.PublishedAt) != "" {
			builder.WriteString("   发布时间: " + result.PublishedAt + "\n")
		}
		if strings.TrimSpace(result.Snippet) != "" {
			builder.WriteString("   摘要: " + result.Snippet + "\n")
		}
		results = append(results, map[string]any{
			"title":        result.Title,
			"url":          result.URL,
			"snippet":      result.Snippet,
			"published_at": result.PublishedAt,
			"acquired_at":  result.AcquiredAt,
		})
	}
	if len(response.Results) == 0 {
		builder.WriteString("未找到相关结果。")
	}
	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolKeenableSearch,
		Capability: keenableSearchCapabilityKey,
		Content:    strings.TrimSpace(builder.String()),
		StructuredContent: map[string]any{
			"query":             query,
			"results":           results,
			"credits_remaining": keenableCreditsRemainingValue(response.Usage.CreditsRemaining),
		},
	}
}

func keenableFetchToolResult(response keenable.FetchResponse) ExecuteInternalToolResult {
	creditsRemaining := response.EffectiveCreditsRemaining()
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("Keenable 抓取完成，共 %d 条结果", len(response.Results)))
	if creditsRemaining != nil {
		builder.WriteString(fmt.Sprintf("（剩余额度 %.2f）", *creditsRemaining))
	}
	builder.WriteString("：\n")
	results := make([]map[string]any, 0, len(response.Results))
	for index, result := range response.Results {
		title := strings.TrimSpace(result.Title)
		if title == "" {
			title = result.URL
		}
		builder.WriteString(fmt.Sprintf("%d. %s\n   URL: %s\n", index+1, title, result.URL))
		if strings.TrimSpace(result.Status) != "" {
			builder.WriteString("   状态: " + result.Status + "\n")
		}
		if strings.TrimSpace(result.Error) != "" {
			builder.WriteString("   错误: " + result.Error + "\n")
		}
		if result.Truncated {
			builder.WriteString("   正文已截断（truncated=true）\n")
		}
		if result.TotalChars > 0 {
			builder.WriteString(fmt.Sprintf("   总字符数: %d\n", result.TotalChars))
		}
		if strings.TrimSpace(result.Content) != "" {
			builder.WriteString("   正文:\n" + result.Content + "\n")
		}
		resultMap := map[string]any{
			"url":               result.URL,
			"title":             result.Title,
			"content":           result.Content,
			"status":            result.Status,
			"error":             result.Error,
			"truncated":         result.Truncated,
			"total_chars":       result.TotalChars,
			"credits_remaining": keenableCreditsRemainingValue(result.Usage.CreditsRemaining),
		}
		results = append(results, resultMap)
	}
	if len(response.Results) == 0 {
		builder.WriteString("未返回抓取结果。")
	}
	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolKeenableFetch,
		Capability: keenableFetchCapabilityKey,
		Content:    strings.TrimSpace(builder.String()),
		StructuredContent: map[string]any{
			"results":           results,
			"credits_remaining": keenableCreditsRemainingValue(creditsRemaining),
		},
	}
}

func keenableCreditsRemainingValue(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

func (s *AgentConversationService) executeKeenableCapability(ctx context.Context, userID int64, capabilityKey string, rawArgs string) ExecuteInternalToolResult {
	input := ExecuteInternalToolInput{UserID: userID, Tool: capabilityKey, Arguments: json.RawMessage(rawArgs)}
	switch capabilityKey {
	case keenableSearchCapabilityKey, PiToolKeenableSearch:
		result, _ := s.executeKeenableSearch(ctx, input, rawArgs)
		return result
	case keenableFetchCapabilityKey, PiToolKeenableFetch:
		result, _ := s.executeKeenableFetch(ctx, input, rawArgs)
		return result
	default:
		return keenableToolFailure(capabilityKey, capabilityKey, "Keenable 工具能力无效，请改用 web_search / web_extract。", "invalid_capability")
	}
}

func keenableToolUnavailableMessage() string {
	return "Keenable 工具尚未初始化或当前用户未配置 Keenable。请到设置页（Keenable 设置）填写并启用 API Key，或改用 web_search / web_extract。"
}

func keenableToolFailure(tool, capability, content, errCode string) ExecuteInternalToolResult {
	return ExecuteInternalToolResult{
		OK:         false,
		Tool:       tool,
		Capability: capability,
		Content:    content,
		Error:      errCode,
	}
}

func keenableCreditsChargedLabel(code string) any {
	switch code {
	case "keenable_secret_required", "keenable_disabled", "keenable_auth_error", "keenable_auth_failed",
		"keenable_backoff_active", "keenable_insufficient_credits", "keenable_daily_limit_exceeded",
		"keenable_rate_limited", "keenable_target_blocked", "keenable_invalid_request",
		"keenable_invalid_user", "keenable_invalid_call_kind", "keenable_invalid_daily_limit",
		"keenable_invalid_rps_limit", "keenable_invalid_enrichment_limit", "keenable_invalid_discovery_interval",
		"keenable_invalid_discovery_results", "keenable_too_many_keywords":
		return false
	default:
		return "unknown"
	}
}

func keenableToolErrorResult(tool, capability string, err error) ExecuteInternalToolResult {
	content, code := keenableToolErrorMessage(err)
	res := keenableToolFailure(tool, capability, content, code)
	structured := map[string]any{
		"error_code":      code,
		"credits_charged": keenableCreditsChargedLabel(code),
	}
	var backoffErr *keenableBackoffError
	if errors.As(err, &backoffErr) && backoffErr.RetryAfterSec > 0 {
		untilRFC3339 := backoffErr.BackoffUntil.UTC().Format(time.RFC3339)
		if code == "keenable_backoff_active" {
			res.Content = fmt.Sprintf("当前用户 Keenable 调用处于退避期，剩余 %d 秒（预计至 %s 恢复）；请直接改用 web_search / web_extract。", backoffErr.RetryAfterSec, untilRFC3339)
		} else if code == "keenable_insufficient_credits" {
			res.Content = fmt.Sprintf("当前用户 Keenable 余额或额度已用完（冷却剩余 %d 秒，预计至 %s 自动探活）；请直接改用 web_search / web_extract。", backoffErr.RetryAfterSec, untilRFC3339)
		}
		structured["retry_after_seconds"] = backoffErr.RetryAfterSec
		structured["backoff_until"] = untilRFC3339
	}
	metaParts := []string{fmt.Sprintf("error_code=%s", code)}
	var apiErr *keenable.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode > 0 {
		structured["http_status"] = apiErr.StatusCode
		metaParts = append(metaParts, fmt.Sprintf("http_status=%d", apiErr.StatusCode))
	}
	metaParts = append(metaParts, fmt.Sprintf("credits_charged=%v", structured["credits_charged"]))
	res.Content = strings.TrimSpace(res.Content) + " [" + strings.Join(metaParts, ", ") + "]"
	res.StructuredContent = structured
	return res
}

func keenableToolErrorMessage(err error) (string, string) {
	const fallback = "，或改用 web_search / web_extract。"
	if err == nil {
		return "Keenable 调用失败，请稍后重试" + fallback, "keenable_error"
	}
	var appErr *domain.AppError
	if errors.As(err, &appErr) {
		switch appErr.Code {
		case "keenable_secret_required":
			return "服务端尚未配置 Keenable 加密密钥，Keenable 工具当前不可用；请改用 web_search / web_extract。", appErr.Code
		case "keenable_disabled":
			return "当前用户尚未配置或启用 Keenable，请到设置页（Keenable 设置）填写并启用 API Key" + fallback, appErr.Code
		case "keenable_auth_error":
			return "Keenable API Key 处于鉴权失败熔断状态，请在设置页更新 Key 后自动恢复" + fallback, appErr.Code
		case "keenable_insufficient_credits":
			return "当前用户 Keenable 余额或额度已用完，请到设置页（Keenable 设置）检查余额或充值" + fallback, appErr.Code
		case "keenable_daily_limit_exceeded":
			return "当前用户已达到 Keenable 今日调用上限，请明天再试或在设置页调高每日上限" + fallback, appErr.Code
		case "keenable_backoff_active":
			return "当前用户 Keenable 调用处于退避期，请稍后再试" + fallback, appErr.Code
		case "keenable_rate_limited":
			return "当前用户 Keenable 请求过于频繁，请稍后再试" + fallback, appErr.Code
		case "keenable_invalid_user", "keenable_invalid_call_kind", "keenable_invalid_daily_limit", "keenable_invalid_rps_limit", "keenable_invalid_enrichment_limit", "keenable_invalid_discovery_interval", "keenable_invalid_discovery_results", "keenable_too_many_keywords":
			return "Keenable 请求参数或设置无效，请检查设置页配置" + fallback, appErr.Code
		}
	}
	if keenable.IsTargetBlocked(err) {
		return "目标网站拒绝了 Keenable 抓取访问（并非 API Key 失效，也不会触发账号熔断）；请改用 web_search 搜索公开转载报道。", "keenable_target_blocked"
	}
	if keenable.IsInsufficientCredits(err) {
		return "当前用户 Keenable 余额或额度已用完，请到设置页（Keenable 设置）检查余额或充值" + fallback, "keenable_insufficient_credits"
	}
	if keenable.IsRateLimited(err) {
		return "当前用户 Keenable 请求过于频繁或处于限流中，请稍后再试" + fallback, "keenable_rate_limited"
	}
	if keenable.IsUnauthorized(err) || keenable.IsForbidden(err) {
		return "Keenable API Key 鉴权失败或无权限，请到设置页（Keenable 设置）检查或更新 API Key" + fallback, "keenable_auth_failed"
	}
	if keenable.IsServerError(err) || keenable.IsNetworkError(err) {
		return "Keenable 服务暂时不可用或网络请求失败，请稍后重试" + fallback, "keenable_unavailable"
	}
	var apiErr *keenable.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Kind {
		case keenable.ErrorKindInvalidRequest:
			return "Keenable 请求参数或 URL 无效（仅支持公网 http/https 地址），请检查后重试" + fallback, "keenable_invalid_request"
		case keenable.ErrorKindInvalidResponse:
			return fmt.Sprintf("Keenable 上游返回了无法解析的响应（HTTP %d）%s", apiErr.StatusCode, fallback), "keenable_invalid_response"
		}
	}
	return "Keenable 调用失败，请稍后重试" + fallback, "keenable_error"
}

func keenablePoolForInternalTool(input ExecuteInternalToolInput) domain.KeenablePool {
	switch strings.ToLower(strings.TrimSpace(input.Provider)) {
	case "event_research", "proactive", "scheduled_task", "background":
		return domain.KeenablePoolBackground
	default:
		return domain.KeenablePoolInteractive
	}
}
