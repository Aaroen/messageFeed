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
}

type itemFavoriteArgs struct {
	ItemID   int64  `json:"item_id"`
	Favorite *bool  `json:"favorite"`
	Title    string `json:"title"`
}

type noteSourceRef struct {
	Title      string `json:"title"`
	URL        string `json:"url"`
	SourceName string `json:"source_name"`
}

type noteExportMarkdownArgs struct {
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

func (s *AgentConversationService) executeNoteExportMarkdown(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	var args noteExportMarkdownArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return ExecuteInternalToolResult{OK: false, Tool: PiToolNoteExport, Capability: "note.export_markdown", Content: "参数解析失败: " + err.Error(), Error: err.Error()}, nil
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
