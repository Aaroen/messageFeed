package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"messagefeed/internal/agent"
	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
)

const (
	guestToolPublicFeed = "public_feed_recent"
	guestToolWebSearch  = "web_search"
	guestToolWebExtract = "web_extract"

	guestMaxToolRounds = 3
	guestMaxToolCalls  = 4
	guestToolTimeout   = 12 * time.Second
)

type guestToolBudget struct {
	total  int
	counts map[string]int
}

func newGuestToolBudget() *guestToolBudget {
	return &guestToolBudget{counts: map[string]int{}}
}

func (b *guestToolBudget) tryConsume(toolName string) (bool, string) {
	if b.total >= guestMaxToolCalls {
		return false, fmt.Sprintf("游客单轮工具调用已达上限（%d 次），请直接基于已获取信息作答。", guestMaxToolCalls)
	}
	limit := 2
	if toolName == guestToolWebExtract {
		limit = 1
	}
	if b.counts[toolName] >= limit {
		return false, fmt.Sprintf("工具 %s 本轮调用已达上限（%d 次），请直接整理当前已获取信息作答。", toolName, limit)
	}
	b.total++
	b.counts[toolName]++
	return true, ""
}

func (s *AgentLLMConfigService) buildGuestSystemPrompt(hasFeed bool, hasWeb bool, now time.Time) string {
	today := now.In(agentTimeLocation()).Format("2006-01-02")
	var b strings.Builder
	b.WriteString("你是 messageFeed 网页公共助理（游客模式）。遵守用户指定的语言和输出格式；用户未指定语言时使用简体中文。\n")
	b.WriteString(fmt.Sprintf("当前日期：%s。\n", today))
	if hasFeed || hasWeb {
		b.WriteString("你可以调用以下只读公共工具获取实时资料，并在需要最新资讯、新闻或外部事实时主动调用，不得臆测或说自己无法联网：\n")
		if hasFeed {
			b.WriteString("- `public_feed_recent`：查询站内公开推荐新闻与最新文章列表（只读公共池）。\n")
		}
		if hasWeb {
			b.WriteString("- `web_search`：联网搜索互联网最新新闻、事件与公开事实。\n")
			b.WriteString("- `web_extract`：提取指定公网 URL 网页的正文以便核对细节。\n")
		}
		b.WriteString("回答时请标明关键信息来源与链接；如用户询问个人订阅、历史聊天记忆或要求新增订阅/收藏，请提示其登录后可使用完整 Pi Agent 能力。")
	} else {
		b.WriteString("如果用户需要基于个人订阅、长期记忆或执行操作，请提示其登录后使用完整助理功能。")
	}
	return b.String()
}

func (s *AgentLLMConfigService) guestChatTools() []llm.ToolDefinition {
	if s == nil {
		return nil
	}
	var tools []llm.ToolDefinition
	if s.recommendations != nil {
		tools = append(tools, llm.ToolDefinition{
			Name:        guestToolPublicFeed,
			Title:       "查询站内公共资讯",
			Description: "读取站内公开推荐池的最新新闻和热门资讯条目，支持按关键词、回溯小时数、来源名称和返回条数筛选（不含任何个人隐私订阅）。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":       map[string]any{"type": "string", "description": "可选关键词，多个词用空格分隔。"},
					"hours":       map[string]any{"type": "integer", "description": "可选回溯小时数，默认 48，范围 1-168。"},
					"source_name": map[string]any{"type": "string", "description": "可选按来源名称过滤。"},
					"limit":       map[string]any{"type": "integer", "description": "返回条数，默认 10，最大 15。"},
				},
			},
		})
	}
	if s.guestWebExec != nil {
		tools = append(tools,
			llm.ToolDefinition{
				Name:        guestToolWebSearch,
				Title:       "联网搜索",
				Description: "使用搜索引擎检索互联网上的最新新闻、动态和公开资料。",
				InputSchema: map[string]any{
					"type":     "object",
					"required": []string{"query"},
					"properties": map[string]any{
						"query": map[string]any{"type": "string", "description": "搜索引擎查询关键词。"},
						"limit": map[string]any{"type": "integer", "description": "返回结果数量，默认 5，最大 5。"},
					},
				},
			},
			llm.ToolDefinition{
				Name:        guestToolWebExtract,
				Title:       "提取网页正文",
				Description: "抓取并提取指定公网 HTTP/HTTPS 网页的正文摘要用于深入阅读。",
				InputSchema: map[string]any{
					"type":     "object",
					"required": []string{"url"},
					"properties": map[string]any{
						"url":       map[string]any{"type": "string", "description": "目标公网网页 URL。"},
						"max_chars": map[string]any{"type": "integer", "description": "正文最大字符数，默认 2500，最大 4000。"},
					},
				},
			},
		)
	}
	return tools
}

func guestToolStatusLabel(name string) string {
	switch strings.TrimSpace(name) {
	case guestToolPublicFeed:
		return "正在查询站内公共资讯…"
	case guestToolWebSearch:
		return "正在联网搜索…"
	case guestToolWebExtract:
		return "正在提取网页正文…"
	default:
		return "正在执行工具…"
	}
}

func (s *AgentLLMConfigService) executeGuestToolCall(ctx context.Context, userMessage string, budget *guestToolBudget, call llm.ToolCall) string {
	name := strings.TrimSpace(call.Name)
	switch name {
	case guestToolPublicFeed:
		if s.recommendations == nil {
			return "站内公共资讯服务暂未启用。"
		}
	case guestToolWebSearch, guestToolWebExtract:
		if s.guestWebExec == nil {
			return "联网搜索服务暂未启用。"
		}
	default:
		return "工具未对游客模式开放。"
	}

	if ok, reason := budget.tryConsume(name); !ok {
		return reason
	}

	toolCtx, cancel := context.WithTimeout(ctx, guestToolTimeout)
	defer cancel()

	switch name {
	case guestToolPublicFeed:
		return s.executeGuestPublicFeedRecent(toolCtx, call.Arguments)
	case guestToolWebSearch:
		return s.executeGuestWebSearch(toolCtx, userMessage, call.Arguments)
	case guestToolWebExtract:
		return s.executeGuestWebExtract(toolCtx, userMessage, call.Arguments)
	default:
		return "工具未对游客模式开放。"
	}
}

func (s *AgentLLMConfigService) executeGuestPublicFeedRecent(ctx context.Context, rawArgs string) string {
	var args struct {
		Query      string `json:"query"`
		Hours      int    `json:"hours"`
		SourceName string `json:"source_name"`
		Limit      int    `json:"limit"`
	}
	if strings.TrimSpace(rawArgs) != "" {
		_ = json.Unmarshal([]byte(rawArgs), &args)
	}
	hours := args.Hours
	if hours <= 0 {
		hours = 48
	}
	if hours > 168 {
		hours = 168
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 15 {
		limit = 15
	}

	res, err := s.recommendations.ListRecommendations(ctx, ListRecommendationsInput{
		UserID: 0,
		Limit:  50,
		Order:  "desc",
	})
	if err != nil {
		return "读取站内公共资讯失败：" + safeSummary(err.Error(), 200)
	}
	if len(res.Items) == 0 {
		return "站内公共推荐池暂无最新资讯条目。"
	}

	now := s.now().UTC()
	cutoff := now.Add(-time.Duration(hours) * time.Hour)
	filteredByTime := make([]domain.Item, 0, len(res.Items))
	for _, item := range res.Items {
		ts := guestItemTimestamp(item)
		if ts.IsZero() || !ts.Before(cutoff) {
			filteredByTime = append(filteredByTime, item)
		}
	}
	candidates := filteredByTime
	if len(candidates) == 0 {
		candidates = res.Items
	}

	sourceFilter := strings.ToLower(strings.TrimSpace(args.SourceName))
	queryTokens := strings.Fields(strings.ToLower(strings.TrimSpace(args.Query)))
	matched := make([]domain.Item, 0, limit)
	for _, item := range candidates {
		if sourceFilter != "" && !strings.Contains(strings.ToLower(item.SourceName), sourceFilter) {
			continue
		}
		if len(queryTokens) > 0 {
			haystack := strings.ToLower(strings.Join([]string{item.Title, item.Summary, item.ContentSnippet, item.SourceName}, " "))
			ok := true
			for _, token := range queryTokens {
				if !strings.Contains(haystack, token) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
		}
		matched = append(matched, item)
		if len(matched) >= limit {
			break
		}
	}
	if len(matched) == 0 && (sourceFilter != "" || len(queryTokens) > 0) {
		return "在当前站内公共推荐池中未匹配到符合条件的新闻条目。"
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("共找到 %d 条站内公共推荐资讯（按最新排序）：\n", len(matched)))
	loc := agentTimeLocation()
	for i, item := range matched {
		ts := guestItemTimestamp(item)
		timeText := "未知时间"
		if !ts.IsZero() {
			timeText = ts.In(loc).Format("2006-01-02 15:04 MST")
		}
		snippet := safeSummary(firstNonEmptyString(item.Summary, item.ContentSnippet), 180)
		b.WriteString(fmt.Sprintf("%d. [%s] %s (%s)\n   链接: %s\n", i+1, safeSummary(item.SourceName, 60), safeSummary(item.Title, 180), timeText, item.URL))
		if snippet != "" {
			b.WriteString(fmt.Sprintf("   摘要: %s\n", snippet))
		}
	}
	return strings.TrimSpace(b.String())
}

func guestItemTimestamp(item domain.Item) time.Time {
	if item.PublishedAt != nil && !item.PublishedAt.IsZero() {
		return *item.PublishedAt
	}
	if !item.FetchedAt.IsZero() {
		return item.FetchedAt
	}
	return item.CreatedAt
}

func (s *AgentLLMConfigService) executeGuestWebSearch(ctx context.Context, userMessage string, rawArgs string) string {
	var args struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if strings.TrimSpace(rawArgs) != "" {
		_ = json.Unmarshal([]byte(rawArgs), &args)
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		query = strings.TrimSpace(userMessage)
	}
	if query == "" {
		return "web_search 需要提供非空查询词 query。"
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 5
	}
	if limit > 5 {
		limit = 5
	}
	encoded, _ := json.Marshal(map[string]any{"query": query, "limit": limit})
	res, err := s.guestWebExec.webSearch(ctx, agent.MCPCallToolInput{
		Capability:   agent.Capability{Key: "web.search"},
		Name:         guestToolWebSearch,
		Message:      userMessage,
		RawArguments: string(encoded),
	})
	if err != nil {
		return "联网搜索失败：" + safeSummary(err.Error(), 200)
	}
	return res.TextContent()
}

func (s *AgentLLMConfigService) executeGuestWebExtract(ctx context.Context, userMessage string, rawArgs string) string {
	var args struct {
		URL      string `json:"url"`
		MaxChars int    `json:"max_chars"`
	}
	if strings.TrimSpace(rawArgs) != "" {
		_ = json.Unmarshal([]byte(rawArgs), &args)
	}
	parsed, err := validateAgentWebURL(args.URL)
	if err != nil {
		return "无效或不安全的目标网址：" + safeSummary(err.Error(), 200)
	}
	maxChars := args.MaxChars
	if maxChars <= 0 {
		maxChars = 2500
	}
	if maxChars < 500 {
		maxChars = 500
	}
	if maxChars > 4000 {
		maxChars = 4000
	}
	encoded, _ := json.Marshal(map[string]any{"url": parsed.String()})
	res, err := s.guestWebExec.webExtractPage(ctx, agent.MCPCallToolInput{
		Capability:   agent.Capability{Key: "web.extract_page"},
		Name:         guestToolWebExtract,
		Message:      userMessage,
		RawArguments: string(encoded),
	})
	if err != nil {
		return "提取网页正文失败：" + safeSummary(err.Error(), 200)
	}
	text := res.TextContent()
	if utf8.RuneCountInString(text) > maxChars {
		runes := []rune(text)
		text = string(runes[:maxChars]) + "\n…（已截断）"
	}
	return text
}
