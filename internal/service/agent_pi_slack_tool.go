package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

const (
	slackManageCapabilityKey    = "slack.manage"
	slackUploadTextMaxBytes     = 2 * 1024 * 1024
	slackUploadImageMaxBytes    = 10 * 1024 * 1024
	slackUploadImageRoutePrefix = "/api/v1/agent/uploads/"
)

type slackManageArgs struct {
	Action         string           `json:"action"`
	Channel        string           `json:"channel"`
	ThreadTS       string           `json:"thread_ts"`
	Text           string           `json:"text"`
	TS             string           `json:"ts"`
	Emoji          string           `json:"emoji"`
	Name           string           `json:"name"`
	Types          string           `json:"types"`
	Limit          int              `json:"limit"`
	Oldest         string           `json:"oldest"`
	Latest         string           `json:"latest"`
	Filename       string           `json:"filename"`
	ImageID        string           `json:"image_id"`
	FilePath       string           `json:"file_path"`
	Title          string           `json:"title"`
	Content        string           `json:"content"`
	InitialComment string           `json:"initial_comment"`
	Blocks         []map[string]any `json:"blocks"`
}

func (s *AgentConversationService) executeSlackManage(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	var args slackManageArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return slackManageFailure("", "Slack 管理参数解析失败", err.Error()), nil
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	if action == "" {
		return slackManageFailure("", "缺少 action 参数，支持 post/update/delete/react/channels/history/thread/upload_text/upload_image", "action is required"), nil
	}
	if s == nil || s.slackSender == nil {
		return slackManageFailure(action, "Slack 推送服务尚未配置，请先在设置中完成 Slack Bot Token / App Token 绑定", "slack sender not configured"), nil
	}
	operator, ok := s.slackSender.(AgentSlackOperator)
	if !ok {
		return slackManageFailure(action, "当前 Slack 配置未提供完整 Web API 管理能力，请升级并重新绑定 Slack 配置", "slack operator is unavailable"), nil
	}

	channel := strings.TrimSpace(args.Channel)
	if action != "channels" {
		if action == "post" || action == "upload_image" || action == "upload_text" {
			resolved, err := s.resolveSlackManageChannel(ctx, input, channel)
			if err != nil {
				return slackManageFailure(action, "无法解析 Slack 目标频道", err.Error()), nil
			}
			channel = resolved
		} else {
			if channel == "" {
				return slackManageFailure(action, "缺少 channel 参数", "channel is required"), nil
			}
			resolved, err := s.resolveSlackManageChannel(ctx, input, channel)
			if err != nil {
				return slackManageFailure(action, "无法校验 Slack 目标频道", err.Error()), nil
			}
			channel = resolved
		}
	}

	switch action {
	case "post":
		if strings.TrimSpace(args.Text) == "" && len(args.Blocks) == 0 {
			return slackManageFailure(action, "发送消息需要提供 text 或 blocks", "text or blocks is required"), nil
		}
		threadTS := strings.TrimSpace(args.ThreadTS)
		tableRows, removedDupRows := sanitizeAndCountSlackTableBlocks(args.Blocks)
		sendRes, err := operator.PostMessage(ctx, input.UserID, notifier.SlackMessage{
			Channel:  channel,
			ThreadTS: threadTS,
			Text:     args.Text,
			Blocks:   args.Blocks,
		})
		if err != nil {
			return slackManageFailure(action, fmt.Sprintf("发送 Slack 消息失败（频道 %s）", channel), err.Error()), nil
		}
		resultChannel := strings.TrimSpace(sendRes.Channel)
		if resultChannel == "" {
			resultChannel = channel
		}
		contentMsg := fmt.Sprintf("已发送 Slack 消息到频道 `%s`，时间戳 `%s`%s。", resultChannel, sendRes.TS, formatSlackTableSummary(tableRows, removedDupRows))
		structured := map[string]any{
			"channel":   resultChannel,
			"ts":        sendRes.TS,
			"thread_ts": threadTS,
			"blocks":    len(args.Blocks),
		}
		if len(tableRows) > 0 {
			structured["table_rows"] = tableRows
		}
		if removedDupRows > 0 {
			structured["deduped_table_rows"] = removedDupRows
		}
		return ExecuteInternalToolResult{
			OK:                true,
			Tool:              PiToolSlackManage,
			Capability:        slackManageCapabilityKey,
			Content:           contentMsg,
			StructuredContent: structured,
		}, nil
	case "update":
		ts := strings.TrimSpace(args.TS)
		if ts == "" {
			return slackManageFailure(action, "更新消息缺少 ts 参数", "ts is required"), nil
		}
		if strings.TrimSpace(args.Text) == "" && len(args.Blocks) == 0 {
			return slackManageFailure(action, "更新消息需要提供 text 或 blocks", "text or blocks is required"), nil
		}
		tableRows, removedDupRows := sanitizeAndCountSlackTableBlocks(args.Blocks)
		updateRes, err := operator.UpdateMessage(ctx, input.UserID, notifier.SlackUpdateMessage{
			Channel: channel,
			TS:      ts,
			Text:    args.Text,
			Blocks:  args.Blocks,
		})
		if err != nil {
			return slackManageFailure(action, fmt.Sprintf("更新 Slack 消息失败（频道 %s，ts %s）", channel, ts), err.Error()), nil
		}
		resultChannel := strings.TrimSpace(updateRes.Channel)
		if resultChannel == "" {
			resultChannel = channel
		}
		resultTS := strings.TrimSpace(updateRes.TS)
		if resultTS == "" {
			resultTS = ts
		}
		contentMsg := fmt.Sprintf("已更新 Slack 消息（频道 `%s`，ts `%s`）%s。", resultChannel, resultTS, formatSlackTableSummary(tableRows, removedDupRows))
		structured := map[string]any{
			"channel": resultChannel,
			"ts":      resultTS,
			"blocks":  len(args.Blocks),
		}
		if len(tableRows) > 0 {
			structured["table_rows"] = tableRows
		}
		if removedDupRows > 0 {
			structured["deduped_table_rows"] = removedDupRows
		}
		return ExecuteInternalToolResult{
			OK:                true,
			Tool:              PiToolSlackManage,
			Capability:        slackManageCapabilityKey,
			Content:           contentMsg,
			StructuredContent: structured,
		}, nil
	case "delete":
		ts := strings.TrimSpace(args.TS)
		if ts == "" {
			return slackManageFailure(action, "删除消息缺少 ts 参数", "ts is required"), nil
		}
		if err := operator.DeleteMessage(ctx, input.UserID, channel, ts); err != nil {
			return slackManageFailure(action, fmt.Sprintf("删除 Slack 消息失败（频道 %s，ts %s）", channel, ts), err.Error()), nil
		}
		return ExecuteInternalToolResult{
			OK:         true,
			Tool:       PiToolSlackManage,
			Capability: slackManageCapabilityKey,
			Content:    fmt.Sprintf("已删除 Slack 消息（频道 `%s`，ts `%s`）。", channel, ts),
			StructuredContent: map[string]any{
				"channel": channel,
				"ts":      ts,
				"deleted": true,
			},
		}, nil
	case "react":
		ts := strings.TrimSpace(args.TS)
		if ts == "" {
			return slackManageFailure(action, "添加表情回应缺少 ts 参数", "ts is required"), nil
		}
		emoji := strings.TrimSpace(args.Emoji)
		if emoji == "" {
			emoji = strings.TrimSpace(args.Name)
		}
		emoji = strings.Trim(strings.TrimSpace(emoji), ":")
		if emoji == "" {
			return slackManageFailure(action, "添加表情回应需要提供 emoji 或 name 参数", "emoji is required"), nil
		}
		if err := operator.AddReaction(ctx, input.UserID, channel, ts, emoji); err != nil {
			return slackManageFailure(action, fmt.Sprintf("添加 Slack 表情回应失败（频道 %s，ts %s）", channel, ts), err.Error()), nil
		}
		return ExecuteInternalToolResult{
			OK:         true,
			Tool:       PiToolSlackManage,
			Capability: slackManageCapabilityKey,
			Content:    fmt.Sprintf("已给 Slack 消息（频道 `%s`，ts `%s`）添加表情回应 `:%s:`。", channel, ts, emoji),
			StructuredContent: map[string]any{
				"channel": channel,
				"ts":      ts,
				"emoji":   emoji,
			},
		}, nil
	case "channels":
		channels, err := operator.ListChannels(ctx, input.UserID, strings.TrimSpace(args.Types), args.Limit)
		if err != nil {
			return slackManageFailure(action, "读取 Slack 频道列表失败", err.Error()), nil
		}
		var b strings.Builder
		if len(channels) == 0 {
			b.WriteString("当前没有可见的 Slack 频道或私信。")
		} else {
			fmt.Fprintf(&b, "当前可见 %d 个 Slack 频道/私信：\n", len(channels))
			for _, item := range channels {
				label := strings.TrimSpace(item.Name)
				if label == "" && item.IsIM && item.User != "" {
					label = "DM:" + item.User
				}
				if label == "" {
					label = "(无名称)"
				}
				kind := "channel"
				if item.IsIM {
					kind = "im"
				} else if item.IsPrivate {
					kind = "private"
				}
				fmt.Fprintf(&b, "- id=%s name=%s type=%s member=%v user=%s members=%d\n",
					item.ID, label, kind, item.IsMember, item.User, item.NumMembers)
			}
		}
		return ExecuteInternalToolResult{
			OK:                true,
			Tool:              PiToolSlackManage,
			Capability:        slackManageCapabilityKey,
			Content:           strings.TrimSpace(b.String()),
			StructuredContent: map[string]any{"channels": channels},
		}, nil
	case "history":
		messages, err := operator.GetChannelHistory(ctx, input.UserID, channel, args.Limit, strings.TrimSpace(args.Oldest), strings.TrimSpace(args.Latest))
		if err != nil {
			return slackManageFailure(action, fmt.Sprintf("读取 Slack 频道历史失败（频道 %s）", channel), err.Error()), nil
		}
		return ExecuteInternalToolResult{
			OK:                true,
			Tool:              PiToolSlackManage,
			Capability:        slackManageCapabilityKey,
			Content:           formatSlackHistoryMessages(fmt.Sprintf("频道 `%s` 的历史消息", channel), messages),
			StructuredContent: map[string]any{"channel": channel, "messages": messages},
		}, nil
	case "thread":
		ts := strings.TrimSpace(args.TS)
		if ts == "" {
			return slackManageFailure(action, "读取线程回复缺少 ts 参数", "ts is required"), nil
		}
		messages, err := operator.GetThreadReplies(ctx, input.UserID, channel, ts, args.Limit)
		if err != nil {
			return slackManageFailure(action, fmt.Sprintf("读取 Slack 线程回复失败（频道 %s，ts %s）", channel, ts), err.Error()), nil
		}
		return ExecuteInternalToolResult{
			OK:                true,
			Tool:              PiToolSlackManage,
			Capability:        slackManageCapabilityKey,
			Content:           formatSlackHistoryMessages(fmt.Sprintf("线程 `%s`（频道 `%s`）的回复", ts, channel), messages),
			StructuredContent: map[string]any{"channel": channel, "ts": ts, "messages": messages},
		}, nil
	case "upload_text":
		filename := strings.TrimSpace(args.Filename)
		if filename == "" {
			return slackManageFailure(action, "上传文本文件缺少 filename 参数", "filename is required"), nil
		}
		if args.Content == "" {
			return slackManageFailure(action, "上传文本文件缺少 content 参数", "content is required"), nil
		}
		if len([]byte(args.Content)) > slackUploadTextMaxBytes {
			return slackManageFailure(action, "上传文本文件超过 2MB 上限，请拆分后再上传", "content exceeds 2MB"), nil
		}
		uploadRes, err := operator.UploadFile(ctx, input.UserID, notifier.SlackFileUpload{
			Filename:       filename,
			Title:          strings.TrimSpace(args.Title),
			Content:        []byte(args.Content),
			Channel:        channel,
			ThreadTS:       strings.TrimSpace(args.ThreadTS),
			InitialComment: strings.TrimSpace(args.InitialComment),
		})
		if err != nil {
			return slackManageFailure(action, fmt.Sprintf("上传 Slack 文本文件失败（频道 %s）", channel), err.Error()), nil
		}
		return ExecuteInternalToolResult{
			OK:         true,
			Tool:       PiToolSlackManage,
			Capability: slackManageCapabilityKey,
			Content: fmt.Sprintf("已上传 Slack 文件 `%s`（file_id=%s，频道 `%s`）。",
				uploadRes.Filename, uploadRes.FileID, uploadRes.Channel),
			StructuredContent: map[string]any{
				"file_id":   uploadRes.FileID,
				"title":     uploadRes.Title,
				"filename":  uploadRes.Filename,
				"channel":   uploadRes.Channel,
				"thread_ts": uploadRes.ThreadTS,
				"ts":        uploadRes.TS,
			},
		}, nil
	case "upload_image":
		payload, resolvedName, mimeType, err := s.resolveSlackUploadImage(input.UserID, args.ImageID, args.FilePath)
		if err != nil {
			return slackManageFailure(action, "Slack 图片校验失败", err.Error()), nil
		}
		filename := strings.TrimSpace(args.Filename)
		if filename == "" {
			filename = resolvedName
		}
		uploadRes, err := operator.UploadFile(ctx, input.UserID, notifier.SlackFileUpload{
			Filename:       slackImageFilename(filename, mimeType),
			Title:          strings.TrimSpace(args.Title),
			Content:        payload,
			Channel:        channel,
			ThreadTS:       strings.TrimSpace(args.ThreadTS),
			InitialComment: strings.TrimSpace(args.InitialComment),
		})
		if err != nil {
			return slackManageFailure(action, fmt.Sprintf("上传 Slack 图片失败（频道 %s）：Slack 发图需要在 Slack App 添加 files:write 权限", channel), err.Error()), nil
		}
		return ExecuteInternalToolResult{
			OK:         true,
			Tool:       PiToolSlackManage,
			Capability: slackManageCapabilityKey,
			Content: fmt.Sprintf("已上传 Slack 图片 `%s`（file_id=%s，频道 `%s`）。",
				uploadRes.Filename, uploadRes.FileID, uploadRes.Channel),
			StructuredContent: map[string]any{
				"file_id":   uploadRes.FileID,
				"title":     uploadRes.Title,
				"filename":  uploadRes.Filename,
				"channel":   uploadRes.Channel,
				"thread_ts": uploadRes.ThreadTS,
				"ts":        uploadRes.TS,
			},
		}, nil
	default:
		return slackManageFailure(action, fmt.Sprintf("不支持的 Slack 操作 action `%s`", action), "unsupported slack action"), nil
	}
}

// resolveSlackUploadImage 解析待发送的图片：image_id 复用上传服务的用户归属校验，file_path 限定在当前用户上传目录内。
func (s *AgentConversationService) resolveSlackUploadImage(userID int64, imageID, filePath string) ([]byte, string, string, error) {
	imageID = strings.TrimSpace(imageID)
	filePath = strings.TrimSpace(filePath)
	if imageID != "" && filePath != "" {
		return nil, "", "", fmt.Errorf("image_id 与 file_path 只能提供一个")
	}
	if imageID == "" && filePath == "" {
		return nil, "", "", fmt.Errorf("上传图片需要提供 image_id 或 file_path")
	}
	if imageID != "" {
		if strings.Contains(imageID, "://") {
			return nil, "", "", fmt.Errorf("不支持远程 URL，请使用 image_id 或当前用户上传目录内的 file_path")
		}
		name := strings.TrimPrefix(imageID, slackUploadImageRoutePrefix)
		name = strings.TrimPrefix(name, "/")
		if strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
			return nil, "", "", fmt.Errorf("image_id 不合法")
		}
		payload, mimeType, err := s.openAgentUploadFile(userID, name)
		if err != nil {
			return nil, "", "", fmt.Errorf("image_id %s 无法读取: %w", name, err)
		}
		return validateSlackUploadImage(payload, name, mimeType)
	}
	if strings.Contains(filePath, "://") {
		return nil, "", "", fmt.Errorf("不支持远程 URL，请使用 image_id 或当前用户上传目录内的 file_path")
	}
	if strings.Contains(filePath, "..") {
		return nil, "", "", fmt.Errorf("file_path 不允许包含 .. 路径穿越")
	}
	if filepath.IsAbs(filePath) || strings.HasPrefix(filePath, "/") || strings.HasPrefix(filePath, `\`) {
		return nil, "", "", fmt.Errorf("file_path 只允许当前用户上传目录内的相对路径")
	}
	baseDir := s.agentUploadUserDir(userID)
	target := filepath.Join(baseDir, filepath.Clean(filePath))
	if !strings.HasPrefix(target, baseDir+string(os.PathSeparator)) {
		return nil, "", "", fmt.Errorf("file_path 超出当前用户上传目录")
	}
	file, err := os.Open(target)
	if err != nil {
		return nil, "", "", fmt.Errorf("file_path %s 无法读取: %w", filePath, err)
	}
	defer file.Close()
	payload, err := io.ReadAll(io.LimitReader(file, slackUploadImageMaxBytes+1))
	if err != nil {
		return nil, "", "", fmt.Errorf("读取 file_path %s 失败: %w", filePath, err)
	}
	return validateSlackUploadImage(payload, filepath.Base(target), "")
}

// validateSlackUploadImage 校验图片大小与内容类型，嗅探失败时回退到扩展名判定。
func validateSlackUploadImage(payload []byte, name, mimeType string) ([]byte, string, string, error) {
	if len(payload) == 0 {
		return nil, "", "", fmt.Errorf("图片内容为空")
	}
	if len(payload) > slackUploadImageMaxBytes {
		return nil, "", "", fmt.Errorf("图片超过 10MB 上限，请压缩后再上传")
	}
	if mimeType == "" {
		sniffed := http.DetectContentType(payload)
		if strings.HasPrefix(sniffed, "image/") {
			mimeType = sniffed
		} else if ext := strings.ToLower(filepath.Ext(name)); slackImageExtensionAllowed(ext) {
			mimeType = slackImageMimeFromExtension(ext)
		} else {
			return nil, "", "", fmt.Errorf("文件内容类型 %s 不是图片", sniffed)
		}
	}
	return payload, name, mimeType, nil
}

func slackImageExtensionAllowed(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return true
	default:
		return false
	}
}

func slackImageMimeFromExtension(ext string) string {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	default:
		return ""
	}
}

func slackImageFilename(name, mimeType string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == string(os.PathSeparator) {
		base = "image"
	}
	if slackImageExtensionAllowed(filepath.Ext(base)) {
		return base
	}
	if extension, ok := domain.AgentImageExtension(mimeType); ok {
		return base + "." + extension
	}
	return base
}

func (s *AgentConversationService) resolveSlackManageChannel(ctx context.Context, input ExecuteInternalToolInput, explicit string) (string, error) {
	explicit = strings.TrimSpace(explicit)
	policy := s.memberChannelPolicy()
	if policy.isOwner(ctx, input.UserID) {
		channelID := explicit
		if channelID == "" && isProactiveProvider(input.Provider) {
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
		if channelID == "" {
			return "", fmt.Errorf("未找到可用的 Slack 目标频道，请传入 channel")
		}
		return channelID, nil
	}
	candidate := explicit
	if candidate == "" && isProactiveProvider(input.Provider) {
		candidate = s.proactiveChannelFor(input.SessionID)
	}
	if candidate == "" && strings.EqualFold(strings.TrimSpace(input.Provider), domain.AgentProviderSlack) {
		candidate = strings.TrimSpace(input.ChatID)
	}
	return policy.resolveMemberSlackChannel(ctx, input.UserID, candidate)
}

func formatSlackHistoryMessages(title string, messages []notifier.SlackHistoryMessage) string {
	if len(messages) == 0 {
		return title + "为空。"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s（共 %d 条）：\n", title, len(messages))
	for _, message := range messages {
		author := strings.TrimSpace(message.User)
		if author == "" {
			author = strings.TrimSpace(message.BotID)
		}
		if author == "" {
			author = "unknown"
		}
		text := strings.TrimSpace(message.Text)
		if text == "" {
			text = "(无文本内容)"
		}
		fmt.Fprintf(&b, "- ts=%s user=%s", message.TS, author)
		if strings.TrimSpace(message.ThreadTS) != "" {
			fmt.Fprintf(&b, " thread_ts=%s", strings.TrimSpace(message.ThreadTS))
		}
		if message.ReplyCount > 0 {
			fmt.Fprintf(&b, " replies=%d", message.ReplyCount)
		}
		fmt.Fprintf(&b, " text=%s\n", safeSummary(text, 1000))
	}
	return strings.TrimSpace(b.String())
}

func slackManageFailure(action, content, errText string) ExecuteInternalToolResult {
	if strings.Contains(strings.ToLower(errText), "missing_scope") {
		content = slackToolErrorMessage(action, content, fmt.Errorf("%s", errText))
	} else if strings.TrimSpace(errText) != "" && !strings.Contains(content, errText) {
		content = content + ": " + errText
	}
	return ExecuteInternalToolResult{
		OK:         false,
		Tool:       PiToolSlackManage,
		Capability: slackManageCapabilityKey,
		Content:    content,
		Error:      errText,
	}
}

func slackToolErrorMessage(action, prefix string, err error) string {
	if err == nil {
		return prefix
	}
	if strings.Contains(strings.ToLower(err.Error()), "missing_scope") {
		if strings.TrimSpace(action) != "" {
			return fmt.Sprintf("%s（Slack 操作 %s）：Slack API 返回 missing_scope。请到 Slack App 后台的 OAuth & Permissions 为 Bot Token 补全对应 Scope（例如 chat:write、reactions:write、files:write、channels:read、channels:history、im:history），然后重新安装应用到工作区（Reinstall to Workspace）后重试。详情：%s", prefix, action, err.Error())
		}
		return fmt.Sprintf("%s：Slack API 返回 missing_scope。请到 Slack App 后台的 OAuth & Permissions 为 Bot Token 补全对应 Scope（例如 chat:write、reactions:write、files:write、channels:read、channels:history、im:history），然后重新安装应用到工作区（Reinstall to Workspace）后重试。详情：%s", prefix, err.Error())
	}
	return fmt.Sprintf("%s: %s", prefix, err.Error())
}

func sanitizeAndCountSlackTableBlocks(blocks []map[string]any) ([]int, int) {
	var tableRows []int
	removedDup := 0
	for _, block := range blocks {
		typeName, _ := block["type"].(string)
		if !strings.EqualFold(strings.TrimSpace(typeName), "table") {
			continue
		}
		rows, ok := block["rows"].([]any)
		if !ok || len(rows) == 0 {
			tableRows = append(tableRows, 0)
			continue
		}
		deduped := make([]any, 0, len(rows))
		var prevDataSig string
		for i, row := range rows {
			if i == 0 {
				deduped = append(deduped, row)
				continue
			}
			rawSig, err := json.Marshal(row)
			sig := ""
			if err == nil {
				sig = string(rawSig)
			}
			if i >= 2 && sig != "" && sig == prevDataSig {
				removedDup++
				continue
			}
			deduped = append(deduped, row)
			prevDataSig = sig
		}
		if len(deduped) != len(rows) {
			block["rows"] = deduped
		}
		tableRows = append(tableRows, len(deduped))
	}
	return tableRows, removedDup
}

func formatSlackTableSummary(tableRows []int, removedDup int) string {
	if len(tableRows) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tableRows))
	for _, n := range tableRows {
		parts = append(parts, fmt.Sprintf("%d 行", n))
	}
	msg := fmt.Sprintf("，含 %d 个表格（%s", len(tableRows), strings.Join(parts, "、"))
	if removedDup > 0 {
		msg += fmt.Sprintf("，已自动去除 %d 条连续重复行", removedDup)
	}
	return msg + "）"
}
