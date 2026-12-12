package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"messagefeed/internal/domain"
)

type sourceManageArgs struct {
	Action               string `json:"action"`
	URL                  string `json:"url"`
	SourceID             int64  `json:"source_id"`
	Name                 string `json:"name"`
	Category             string `json:"category"`
	FetchIntervalSeconds int    `json:"fetch_interval_seconds"`
	Enabled              *bool  `json:"enabled"`
	Limit                int    `json:"limit"`
	Offset               int    `json:"offset"`
}

type itemFavoriteArgs struct {
	Action   string `json:"action"`
	ItemID   int64  `json:"item_id"`
	Favorite *bool  `json:"favorite"`
	Title    string `json:"title"`
	Limit    int    `json:"limit"`
	Offset   int    `json:"offset"`
}

type noteSourceRef struct {
	Title      string `json:"title"`
	URL        string `json:"url"`
	SourceName string `json:"source_name"`
}

type noteExportMarkdownArgs struct {
	Action       string          `json:"action"`
	ArtifactID   int64           `json:"artifact_id"`
	Limit        int             `json:"limit"`
	Offset       int             `json:"offset"`
	Title        string          `json:"title"`
	BodyMarkdown string          `json:"body_markdown"`
	Summary      string          `json:"summary"`
	Tags         []string        `json:"tags"`
	Folder       string          `json:"folder"`
	Sources      []noteSourceRef `json:"sources"`
}

func (s *AgentConversationService) executeSourceManageApproval(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	var args sourceManageArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "参数解析失败: " + err.Error(), Error: err.Error()}, nil
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	if action == "list" {
		return s.executeSourceList(ctx, input, args)
	}
	if action == "test" {
		return s.executeSourceURLTest(ctx, input, args)
	}
	var label string
	metadata := domain.AgentJSON{
		"write_action": "source.manage_subscription",
		"action":       action,
	}
	switch action {
	case "add":
		parsed, err := url.Parse(strings.TrimSpace(args.URL))
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "请提供有效的 HTTP/HTTPS 订阅源 URL。", Error: "invalid source url"}, nil
		}
		sourceURL := parsed.String()
		name := strings.TrimSpace(args.Name)
		if name == "" {
			name = parsed.Host
		}
		metadata["url"] = sourceURL
		metadata["name"] = name
		if cat := strings.TrimSpace(args.Category); cat != "" {
			metadata["category"] = cat
		}
		label = fmt.Sprintf("新增订阅源「%s」(%s)", name, sourceURL)
	case "enable", "disable":
		if args.SourceID < 1 {
			return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "enable/disable 操作必须提供有效的 source_id。", Error: "source_id is required"}, nil
		}
		metadata["source_id"] = args.SourceID
		if name := strings.TrimSpace(args.Name); name != "" {
			metadata["name"] = name
		}
		verb := "启用"
		if action == "disable" {
			verb = "停用"
		}
		label = fmt.Sprintf("%s订阅源 #%d", verb, args.SourceID)
	case "update":
		if args.SourceID < 1 {
			return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "update 操作必须提供有效的 source_id。", Error: "source_id is required"}, nil
		}
		metadata["source_id"] = args.SourceID
		changes := make([]string, 0, 4)
		if name := strings.TrimSpace(args.Name); name != "" {
			metadata["name"] = name
			changes = append(changes, "名称="+name)
		}
		if cat := strings.TrimSpace(args.Category); cat != "" {
			metadata["category"] = cat
			changes = append(changes, "分类="+cat)
		}
		if args.FetchIntervalSeconds > 0 {
			metadata["fetch_interval_seconds"] = args.FetchIntervalSeconds
			changes = append(changes, fmt.Sprintf("抓取间隔=%d 秒", args.FetchIntervalSeconds))
		}
		if args.Enabled != nil {
			metadata["enabled"] = *args.Enabled
			verb := "停用"
			if *args.Enabled {
				verb = "启用"
			}
			changes = append(changes, "状态="+verb)
		}
		if len(changes) == 0 {
			return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "update 操作至少需要提供 name、category、fetch_interval_seconds 或 enabled 之一。", Error: "no update fields"}, nil
		}
		label = fmt.Sprintf("更新订阅源 #%d（%s）", args.SourceID, strings.Join(changes, "，"))
	case "delete":
		if args.SourceID < 1 {
			return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "delete 操作必须提供有效的 source_id。", Error: "source_id is required"}, nil
		}
		metadata["source_id"] = args.SourceID
		if name := strings.TrimSpace(args.Name); name != "" {
			metadata["name"] = name
		}
		label = fmt.Sprintf("删除订阅源 #%d", args.SourceID)
	default:
		return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "action 必须为 test、add、enable、disable、update 或 delete。", Error: "unsupported action"}, nil
	}
	metadata["操作"] = label

	if s.repository == nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "审批存储服务不可用。", Error: "repository unavailable"}, nil
	}
	token, err := newURLToken()
	if err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "生成审批令牌失败。", Error: err.Error()}, nil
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
		return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "创建审批记录失败: " + err.Error(), Error: err.Error()}, nil
	}
	approvalURL := s.agentApprovalURL(token)
	msg := fmt.Sprintf("已为「%s」生成确认链接（15 分钟内有效，审批通过后才会写入订阅）：%s", label, approvalURL)
	if channel == domain.AgentProviderWeb || channel == "assistant" {
		msg += "（Web 端会自动在对话中渲染可点击的确认卡片，请勿在回复正文中粘贴审批链接，只需提示用户在下方卡片直接点击批准或拒绝即可）"
	}
	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolSourceManage,
		Capability: "source.manage_subscription",
		Content:    msg,
		StructuredContent: map[string]any{
			"approval_id":  created.ID,
			"approval_url": approvalURL,
			"status":       string(created.Status),
			"operation":    label,
		},
	}, nil
}

func (s *AgentConversationService) executeSourceList(ctx context.Context, input ExecuteInternalToolInput, args sourceManageArgs) (ExecuteInternalToolResult, error) {
	if s.sourceManager == nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "订阅源服务当前未启用。", Error: "source manager unavailable"}, nil
	}
	sources, err := s.sourceManager.ListSources(ctx, input.UserID)
	if err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "读取订阅源列表失败: " + err.Error(), Error: err.Error()}, nil
	}
	filtered := make([]domain.Source, 0, len(sources))
	category := strings.ToLower(strings.TrimSpace(args.Category))
	for _, source := range sources {
		if category != "" && !sourceHasTag(source, category) {
			continue
		}
		filtered = append(filtered, source)
	}
	if len(filtered) == 0 {
		return ExecuteInternalToolResult{OK: true, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: "当前没有符合条件的订阅源。", StructuredContent: map[string]any{"sources": []any{}}}, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "当前共有 %d 个订阅源：\n", len(filtered))
	rows := make([]map[string]any, 0, len(filtered))
	for _, source := range filtered {
		enabled := source.Status == domain.SourceStatusActive
		state := "停用"
		if enabled {
			state = "启用"
		}
		fmt.Fprintf(&b, "- #%d 「%s」%s 间隔=%ds 分类=%s URL=%s\n",
			source.ID, source.Name, state, source.FetchIntervalSeconds, strings.Join(source.Tags, "/"), source.URL)
		rows = append(rows, map[string]any{
			"id":                     source.ID,
			"name":                   source.Name,
			"url":                    source.URL,
			"category":               strings.Join(source.Tags, "/"),
			"enabled":                enabled,
			"status":                 string(source.Status),
			"fetch_interval_seconds": source.FetchIntervalSeconds,
		})
	}
	return ExecuteInternalToolResult{OK: true, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: b.String(), StructuredContent: map[string]any{"sources": rows}}, nil
}

func sourceHasTag(source domain.Source, tag string) bool {
	for _, item := range source.Tags {
		if strings.ToLower(strings.TrimSpace(item)) == tag {
			return true
		}
	}
	return false
}

func (s *AgentConversationService) executeSourceURLTest(ctx context.Context, input ExecuteInternalToolInput, args sourceManageArgs) (ExecuteInternalToolResult, error) {
	fail := func(message string, errText string) (ExecuteInternalToolResult, error) {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolSourceManage, Capability: "source.manage_subscription", Content: message, Error: errText}, nil
	}
	if s.sourceManager == nil {
		return fail("订阅源试抓服务当前未启用。", "source manager unavailable")
	}
	result, err := s.sourceManager.TestSourceURL(ctx, SourceURLTestInput{
		UserID: input.UserID,
		URL:    strings.TrimSpace(args.URL),
	})
	if err != nil {
		return fail("试抓失败: "+err.Error(), err.Error())
	}
	verdict := "未识别为 RSS/Atom/JSON Feed"
	if result.FeedDetected {
		verdict = "已识别为可解析订阅源"
	}
	content := fmt.Sprintf("试抓结果：%s\n最终 URL：%s\nHTTP 状态：%d\nContent-Type：%s\n健康判定：%s（%s）\n订阅源识别：%s\n说明：该操作只做只读探测，未写入数据库；确认可用后再用 source_manage 的 add 发起审批。",
		verdict,
		result.URL,
		result.Status,
		result.ContentType,
		result.HealthStatus,
		result.HealthMessage,
		map[bool]string{true: "是", false: "否"}[result.FeedDetected],
	)
	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolSourceManage,
		Capability: "source.manage_subscription",
		Content:    content,
		StructuredContent: map[string]any{
			"url":            result.URL,
			"status":         result.Status,
			"content_type":   result.ContentType,
			"feed_detected":  result.FeedDetected,
			"health_status":  string(result.HealthStatus),
			"health_message": result.HealthMessage,
			"normalized_url": result.NormalizedURL,
		},
	}, nil
}

func (s *AgentConversationService) executeItemFavoriteApproval(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	var args itemFavoriteArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolItemFavorite, Capability: "item.set_favorite", Content: "参数解析失败: " + err.Error(), Error: err.Error()}, nil
	}
	if strings.ToLower(strings.TrimSpace(args.Action)) == "list" {
		return s.executeItemFavoriteList(ctx, input, args)
	}
	if args.ItemID < 1 {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolItemFavorite, Capability: "item.set_favorite", Content: "必须提供有效的文章 item_id。", Error: "item_id is required"}, nil
	}
	fav := true
	if args.Favorite != nil {
		fav = *args.Favorite
	}
	verb := "收藏"
	if !fav {
		verb = "取消收藏"
	}
	label := fmt.Sprintf("%s文章 #%d", verb, args.ItemID)
	if title := strings.TrimSpace(args.Title); title != "" {
		label = fmt.Sprintf("%s文章 #%d「%s」", verb, args.ItemID, safeSummary(title, 80))
	}
	if s.repository == nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolItemFavorite, Capability: "item.set_favorite", Content: "审批存储服务不可用。", Error: "repository unavailable"}, nil
	}
	token, err := newURLToken()
	if err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolItemFavorite, Capability: "item.set_favorite", Content: "生成审批令牌失败。", Error: err.Error()}, nil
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
		Metadata: domain.AgentJSON{
			"write_action": "item.set_favorite",
			"item_id":      args.ItemID,
			"favorite":     fav,
			"title":        strings.TrimSpace(args.Title),
			"操作":           label,
		},
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolItemFavorite, Capability: "item.set_favorite", Content: "创建审批记录失败: " + err.Error(), Error: err.Error()}, nil
	}
	approvalURL := s.agentApprovalURL(token)
	msg := fmt.Sprintf("已为「%s」生成确认链接（15 分钟内有效，审批通过后生效）：%s", label, approvalURL)
	if channel == domain.AgentProviderWeb || channel == "assistant" {
		msg += "（Web 端会自动在对话中渲染可点击的确认卡片，请勿在回复正文中粘贴审批链接，只需提示用户在下方卡片直接点击批准或拒绝即可）"
	}
	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolItemFavorite,
		Capability: "item.set_favorite",
		Content:    msg,
		StructuredContent: map[string]any{
			"approval_id":  created.ID,
			"approval_url": approvalURL,
			"status":       string(created.Status),
			"operation":    label,
		},
	}, nil
}

func (s *AgentConversationService) executeItemFavoriteList(ctx context.Context, input ExecuteInternalToolInput, args itemFavoriteArgs) (ExecuteInternalToolResult, error) {
	if s.recentItems == nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolItemFavorite, Capability: "item.set_favorite", Content: "条目服务当前未启用。", Error: "item provider unavailable"}, nil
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
	favorite := true
	result, err := s.recentItems.ListItems(ctx, ListItemsInput{
		UserID:     input.UserID,
		IsFavorite: &favorite,
		Limit:      limit,
		Offset:     offset,
		Order:      string(domain.ItemSortOrderDesc),
	})
	if err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolItemFavorite, Capability: "item.set_favorite", Content: "读取收藏列表失败: " + err.Error(), Error: err.Error()}, nil
	}
	if len(result.Items) == 0 {
		return ExecuteInternalToolResult{OK: true, Tool: PiToolItemFavorite, Capability: "item.set_favorite", Content: "当前没有收藏的条目。", StructuredContent: map[string]any{"items": []any{}, "total": result.Total}}, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "当前收藏共 %d 条（本次返回 %d 条）：\n", result.Total, len(result.Items))
	rows := make([]map[string]any, 0, len(result.Items))
	for _, item := range result.Items {
		fmt.Fprintf(&b, "- #%d %s（%s）\n", item.ID, item.Title, defaultString(item.SourceName, "未知来源"))
		if item.URL != "" {
			b.WriteString("  " + item.URL + "\n")
		}
		rows = append(rows, map[string]any{
			"item_id":     item.ID,
			"title":       item.Title,
			"url":         item.URL,
			"source_name": item.SourceName,
		})
	}
	return ExecuteInternalToolResult{OK: true, Tool: PiToolItemFavorite, Capability: "item.set_favorite", Content: b.String(), StructuredContent: map[string]any{"items": rows, "total": result.Total}}, nil
}

func (s *AgentConversationService) executeNoteExportMarkdown(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	var args noteExportMarkdownArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolNoteExport, Capability: "note.export_markdown", Content: "参数解析失败: " + err.Error(), Error: err.Error()}, nil
	}
	switch strings.ToLower(strings.TrimSpace(args.Action)) {
	case "list":
		return s.executeNoteList(ctx, input, args)
	case "get":
		return s.executeNoteGet(ctx, input, args)
	}
	title := strings.TrimSpace(args.Title)
	body := strings.TrimSpace(args.BodyMarkdown)
	if title == "" || body == "" {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolNoteExport, Capability: "note.export_markdown", Content: "title 和 body_markdown 均不能为空。", Error: "title and body_markdown are required"}, nil
	}

	now := s.now().UTC()
	folder := strings.TrimSpace(args.Folder)
	if folder == "" {
		folder = "messageFeed/Inbox"
	}
	tags := sanitizeProactiveKeywords(args.Tags)
	if len(tags) == 0 {
		tags = []string{"messagefeed"}
	}
	summary := strings.TrimSpace(args.Summary)

	var sourceURLs []string
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString(fmt.Sprintf("title: %q\n", title))
	b.WriteString(fmt.Sprintf("created: %s\n", now.Format(time.RFC3339)))
	b.WriteString(fmt.Sprintf("folder: %q\n", folder))
	b.WriteString("source: messageFeed\n")
	if summary != "" {
		b.WriteString(fmt.Sprintf("summary: %q\n", summary))
	}
	b.WriteString("tags:\n")
	for _, tag := range tags {
		b.WriteString(fmt.Sprintf("  - %s\n", strings.TrimPrefix(tag, "#")))
	}
	if len(args.Sources) > 0 {
		b.WriteString("sources:\n")
		for _, src := range args.Sources {
			u := strings.TrimSpace(src.URL)
			if u != "" {
				sourceURLs = append(sourceURLs, u)
				b.WriteString(fmt.Sprintf("  - %q\n", u))
			}
		}
	}
	b.WriteString("---\n\n")
	b.WriteString("# " + title + "\n\n")
	if summary != "" {
		b.WriteString("> " + summary + "\n\n")
	}
	b.WriteString(body + "\n")
	if len(args.Sources) > 0 {
		b.WriteString("\n## 参考来源\n")
		for _, src := range args.Sources {
			srcTitle := strings.TrimSpace(src.Title)
			srcName := strings.TrimSpace(src.SourceName)
			srcURL := strings.TrimSpace(src.URL)
			if srcTitle == "" {
				srcTitle = srcURL
			}
			if srcURL != "" {
				if srcName != "" {
					b.WriteString(fmt.Sprintf("- [%s](%s)（%s）\n", srcTitle, srcURL, srcName))
				} else {
					b.WriteString(fmt.Sprintf("- [%s](%s)\n", srcTitle, srcURL))
				}
			}
		}
	}

	markdown := b.String()
	filename := slugifyMarkdownFilename(now, title)
	sumBytes := sha256.Sum256([]byte(markdown))
	contentHash := hex.EncodeToString(sumBytes[:])

	var artifactID int64
	if input.ControllerRunID > 0 && s.repository != nil {
		created, err := s.repository.CreateAgentArtifact(ctx, domain.AgentArtifact{
			RunID:        input.ControllerRunID,
			ArtifactType: "obsidian_markdown",
			ContentRef:   folder + "/" + filename,
			Content:      markdown,
			Summary:      safeSummary(title+": "+summary, 300),
			SourceRefs:   sourceURLs,
			ContentHash:  contentHash,
			CreatedAt:    now,
		})
		if err == nil {
			artifactID = created.ID
		}
	}

	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolNoteExport,
		Capability: "note.export_markdown",
		Content:    markdown,
		StructuredContent: map[string]any{
			"filename":     filename,
			"folder":       folder,
			"markdown":     markdown,
			"content_hash": contentHash,
			"artifact_id":  artifactID,
			"webdav_ready": false,
		},
	}, nil
}

// noteArtifactStore 是 note_export_markdown 只读动作所需的产物查询能力。
type noteArtifactStore interface {
	ListAgentArtifactsByUser(ctx context.Context, userID int64, artifactType string, limit int, offset int) ([]domain.AgentArtifact, error)
	GetAgentArtifactForUser(ctx context.Context, userID int64, artifactID int64) (domain.AgentArtifact, error)
}

func (s *AgentConversationService) noteArtifactStore() (noteArtifactStore, bool) {
	if s == nil || s.repository == nil {
		return nil, false
	}
	store, ok := any(s.repository).(noteArtifactStore)
	return store, ok
}

func (s *AgentConversationService) executeNoteList(ctx context.Context, input ExecuteInternalToolInput, args noteExportMarkdownArgs) (ExecuteInternalToolResult, error) {
	store, ok := s.noteArtifactStore()
	if !ok {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolNoteExport, Capability: "note.export_markdown", Content: "笔记产物存储当前不可用。", Error: "note artifact store unavailable"}, nil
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
	artifacts, err := store.ListAgentArtifactsByUser(ctx, input.UserID, "obsidian_markdown", limit, offset)
	if err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolNoteExport, Capability: "note.export_markdown", Content: "读取笔记列表失败: " + err.Error(), Error: err.Error()}, nil
	}
	if len(artifacts) == 0 {
		return ExecuteInternalToolResult{OK: true, Tool: PiToolNoteExport, Capability: "note.export_markdown", Content: "当前还没有导出过的笔记。", StructuredContent: map[string]any{"notes": []any{}}}, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "最近导出的笔记共 %d 条：\n", len(artifacts))
	rows := make([]map[string]any, 0, len(artifacts))
	for _, artifact := range artifacts {
		fmt.Fprintf(&b, "- #%d %s（%s，%s）\n", artifact.ID, defaultString(artifact.ContentRef, "未命名"), artifact.ArtifactType, artifact.CreatedAt.UTC().Format(time.RFC3339))
		if artifact.Summary != "" {
			b.WriteString("  " + safeSummary(artifact.Summary, 160) + "\n")
		}
		rows = append(rows, map[string]any{
			"artifact_id": artifact.ID,
			"content_ref": artifact.ContentRef,
			"summary":     artifact.Summary,
			"created_at":  artifact.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	return ExecuteInternalToolResult{OK: true, Tool: PiToolNoteExport, Capability: "note.export_markdown", Content: b.String(), StructuredContent: map[string]any{"notes": rows}}, nil
}

func (s *AgentConversationService) executeNoteGet(ctx context.Context, input ExecuteInternalToolInput, args noteExportMarkdownArgs) (ExecuteInternalToolResult, error) {
	if args.ArtifactID < 1 {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolNoteExport, Capability: "note.export_markdown", Content: "get 动作必须提供有效的 artifact_id。", Error: "artifact_id is required"}, nil
	}
	store, ok := s.noteArtifactStore()
	if !ok {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolNoteExport, Capability: "note.export_markdown", Content: "笔记产物存储当前不可用。", Error: "note artifact store unavailable"}, nil
	}
	artifact, err := store.GetAgentArtifactForUser(ctx, input.UserID, args.ArtifactID)
	if err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolNoteExport, Capability: "note.export_markdown", Content: "读取笔记失败: " + err.Error(), Error: err.Error()}, nil
	}
	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolNoteExport,
		Capability: "note.export_markdown",
		Content:    artifact.Content,
		StructuredContent: map[string]any{
			"artifact_id": artifact.ID,
			"content_ref": artifact.ContentRef,
			"summary":     artifact.Summary,
			"created_at":  artifact.CreatedAt.UTC().Format(time.RFC3339),
		},
	}, nil
}

// itemFullTextProvider 是 item_get 需要的单条读取能力，由 TimelineService 提供。
type itemFullTextProvider interface {
	GetItem(ctx context.Context, input GetItemInput) (domain.Item, error)
}

func (s *AgentConversationService) executeItemGet(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	var args struct {
		ItemID   int64 `json:"item_id"`
		MaxChars int   `json:"max_chars"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolItemGet, Capability: "item.get_full_text", Content: "参数解析失败: " + err.Error(), Error: err.Error()}, nil
	}
	if args.ItemID < 1 {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolItemGet, Capability: "item.get_full_text", Content: "必须提供有效的 item_id。", Error: "item_id is required"}, nil
	}
	provider, ok := s.recentItems.(itemFullTextProvider)
	if !ok {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolItemGet, Capability: "item.get_full_text", Content: "条目详情服务当前不可用。", Error: "item detail provider unavailable"}, nil
	}
	item, err := provider.GetItem(ctx, GetItemInput{UserID: input.UserID, ItemID: args.ItemID})
	if err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolItemGet, Capability: "item.get_full_text", Content: "读取文章失败: " + err.Error(), Error: err.Error()}, nil
	}
	maxChars := args.MaxChars
	if maxChars <= 0 {
		maxChars = 8000
	}
	if maxChars > 20000 {
		maxChars = 20000
	}
	// 本地库只保存抓取时的摘要与正文片段，全文内容来自该条目的正文片段。
	body := strings.TrimSpace(item.ContentSnippet)
	if body == "" {
		body = strings.TrimSpace(item.Summary)
	}
	body = firstRunes(body, maxChars)
	var b strings.Builder
	b.WriteString("标题：" + item.Title + "\n")
	if item.SourceName != "" {
		b.WriteString("来源：" + item.SourceName + "\n")
	}
	if item.URL != "" {
		b.WriteString("链接：" + item.URL + "\n")
	}
	if item.PublishedAt != nil {
		b.WriteString("发布时间：" + item.PublishedAt.UTC().Format(time.RFC3339) + "\n")
	} else if !item.FetchedAt.IsZero() {
		b.WriteString("抓取时间：" + item.FetchedAt.UTC().Format(time.RFC3339) + "\n")
	}
	b.WriteString("\n正文：\n")
	if body == "" {
		b.WriteString("暂无正文内容。")
	} else {
		b.WriteString(body)
	}
	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolItemGet,
		Capability: "item.get_full_text",
		Content:    b.String(),
		StructuredContent: map[string]any{
			"item_id":     item.ID,
			"title":       item.Title,
			"url":         item.URL,
			"source_name": item.SourceName,
			"body":        body,
		},
	}, nil
}

func slugifyMarkdownFilename(now time.Time, title string) string {
	var clean strings.Builder
	for _, r := range strings.TrimSpace(title) {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			clean.WriteByte('-')
		case r == ' ' || r == '\t' || r == '\n':
			clean.WriteByte('-')
		default:
			clean.WriteRune(r)
		}
	}
	base := strings.Trim(clean.String(), "-")
	if base == "" {
		base = "note"
	}
	if len([]rune(base)) > 48 {
		base = string([]rune(base)[:48])
	}
	return now.Format("2006-01-02") + "-" + base + ".md"
}
