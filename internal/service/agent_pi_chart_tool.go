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

type renderChartToolArgs struct {
	chart.RenderRequest
	Inspect *bool `json:"inspect,omitempty"`
}

func WithAgentConversationChartFontPath(path string) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.chartFontPath = strings.TrimSpace(path)
	}
}

func formatVisualAuditSummary(audit chart.ChartVisualAudit) string {
	var b strings.Builder
	schemeDesc := "cn(红涨绿跌)"
	if strings.EqualFold(audit.ColorScheme, "us") {
		schemeDesc = "us(绿涨红跌)"
	}
	fmt.Fprintf(&b, "visual_audit: scheme=%s, up=%d, flat=%d, down=%d",
		schemeDesc, audit.PositiveCount, audit.ZeroCount, audit.NegativeCount)
	if len(audit.Bars) > 0 {
		maxBars := min(len(audit.Bars), 30)
		parts := make([]string, 0, maxBars)
		for _, bar := range audit.Bars[:maxBars] {
			parts = append(parts, fmt.Sprintf("%s=%s(%s)", bar.Category, bar.ColorHex, bar.ColorName))
		}
		b.WriteString("; bars=[")
		b.WriteString(strings.Join(parts, ", "))
		if len(audit.Bars) > maxBars {
			fmt.Fprintf(&b, ", ...(+%d)", len(audit.Bars)-maxBars)
		}
		b.WriteString("]")
	}
	return b.String()
}

func (s *AgentConversationService) executeRenderChart(ctx context.Context, input ExecuteInternalToolInput, rawArgs string) (ExecuteInternalToolResult, error) {
	var args renderChartToolArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return ExecuteInternalToolResult{
			OK:         false,
			Tool:       PiToolRenderChart,
			Capability: renderChartCapabilityKey,
			Content:    "参数解析失败: " + err.Error(),
			Error:      err.Error(),
		}, nil
	}
	inspect := true
	if args.Inspect != nil {
		inspect = *args.Inspect
	}
	req := args.RenderRequest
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
	b64PNG := base64.StdEncoding.EncodeToString(rendered.PNG)
	stored, err := s.persistAgentImages(ctx, input.UserID, []domain.AgentImageInput{{
		Data:     b64PNG,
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
	auditSummary := formatVisualAuditSummary(rendered.VisualAudit)
	var content string
	var images []domain.AgentImageInput
	if inspect {
		images = []domain.AgentImageInput{{
			Data:     b64PNG,
			MimeType: "image/png",
			Name:     displayName,
		}}
		content = fmt.Sprintf(
			"图表已生成并保存：image_id=%s（%dx%d PNG，%d 字节，字体=%s）。\n%s\n图片已附带在本次工具结果中供你直接目视检查。调用 slack_manage(action=\"upload_image\", image_id=\"%s\", title=\"%s\") 上传前，请逐项核查：1) 标题/副标题/脚注简洁无重复、无遮挡或裁切；2) 中英数字字重统一协调、清晰无方块；3) 浅色纸感或纯黑终端留白干净无多余装饰；4) 红涨绿跌（或所选配色）与数值正负及 visual_audit 一致，0.00%% 为中性灰；5) 坐标轴、图例与直接标注无重叠。若发现瑕疵，请调整参数（如 horizontal_bar、sort、sub_labels、show_summary、theme、width/height）重新调用 render_chart 修正（最多 2 轮），确认无误后再上传。",
			imageID, rendered.Width, rendered.Height, len(rendered.PNG), rendered.FontSource, auditSummary, imageID, strings.TrimSpace(req.Title),
		)
	} else {
		content = fmt.Sprintf(
			"图表已生成并保存：image_id=%s（%dx%d PNG，%d 字节，字体=%s）。\n%s\n（inspect=false，未附带图片预览）。确认后可调用 slack_manage(action=\"upload_image\", image_id=\"%s\", title=\"%s\") 上传到 Slack 频道高清展示。",
			imageID, rendered.Width, rendered.Height, len(rendered.PNG), rendered.FontSource, auditSummary, imageID, strings.TrimSpace(req.Title),
		)
	}
	return ExecuteInternalToolResult{
		OK:         true,
		Tool:       PiToolRenderChart,
		Capability: renderChartCapabilityKey,
		Content:    content,
		Images:     images,
		StructuredContent: map[string]any{
			"image_id":         imageID,
			"filename":         displayName,
			"url":              stored[0].Ref.URL,
			"width":            rendered.Width,
			"height":           rendered.Height,
			"size_bytes":       len(rendered.PNG),
			"font_source":      rendered.FontSource,
			"visual_audit":     rendered.VisualAudit,
			"inspect_attached": inspect,
		},
	}, nil
}
