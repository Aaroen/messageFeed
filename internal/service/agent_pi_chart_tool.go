package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"messagefeed/internal/chart"
	"messagefeed/internal/domain"
)

const renderChartCapabilityKey = "chart.render"

func WithAgentConversationChartFontPath(path string) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.chartFontPath = strings.TrimSpace(path)
	}
}

func (s *AgentConversationService) executeRenderChart(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	var req chart.RenderRequest
	if err := json.Unmarshal([]byte(rawArgs), &req); err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolRenderChart,
			Capability: renderChartCapabilityKey,
			Content:    "参数解析失败: " + err.Error(),
			Error:      err.Error(),
		}, nil
	}
	req.FontPath = s.chartFontPath
	rendered, err := chart.RenderPNG(req)
	if err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolRenderChart,
			Capability: renderChartCapabilityKey,
			Content:    "图表渲染失败: " + err.Error(),
			Error:      err.Error(),
		}, nil
	}
	displayName := "chart.png"
	if title := strings.TrimSpace(req.Title); title != "" {
		safe := strings.Map(func(r rune) rune {
			switch r {
			case '/', '\\', ':', '*', '?', '"', '<', '>', '|', ' ', '\t', '\n':
				return '_'
			default:
				return r
			}
		}, title)
		if runes := []rune(safe); len(runes) > 32 {
			safe = string(runes[:32])
		}
		if safe != "" {
			displayName = safe + ".png"
		}
	}
	stored, err := s.persistAgentImages(ctx, input.UserID, []domain.AgentImageInput{{
		Data:     base64.StdEncoding.EncodeToString(rendered.PNG),
		MimeType: "image/png",
		Name:     displayName,
	}})
	if err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolRenderChart,
			Capability: renderChartCapabilityKey,
			Content:    "图表保存失败: " + err.Error(),
			Error:      err.Error(),
		}, nil
	}
	imageID := filepath.Base(stored[0].Path)
	content := fmt.Sprintf("图表已生成并保存：image_id=%s（%dx%d PNG，%d 字节，字体=%s）。下一步请调用 slack_manage(action=\"upload_image\", image_id=\"%s\", title=\"%s\") 直接上传到 Slack 频道高清展示。",
		imageID, rendered.Width, rendered.Height, len(rendered.PNG), rendered.FontSource, imageID, strings.TrimSpace(req.Title))
	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolRenderChart,
		Capability: renderChartCapabilityKey,
		Content:    content,
		StructuredContent: map[string]any{
			"image_id":    imageID,
			"filename":    displayName,
			"url":         stored[0].Ref.URL,
			"width":       rendered.Width,
			"height":      rendered.Height,
			"size_bytes":  len(rendered.PNG),
			"font_source": rendered.FontSource,
		},
	}, nil
}
