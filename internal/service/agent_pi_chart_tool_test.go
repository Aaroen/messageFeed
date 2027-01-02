package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"messagefeed/internal/notifier"
)

func TestExecuteRenderChartAndUploadImageEndToEnd(t *testing.T) {
	dir := t.TempDir()
	op := &fakeSlackOperator{
		uploadResult: notifier.SlackFileUploadResult{
			FileID:   "F_CHART_1",
			Filename: "chart.png",
			Channel:  "D_OWNER",
			TS:       "1798.1",
		},
	}
	svc := NewAgentConversationService(nil,
		WithAgentConversationOwnerChecker(ownerCheckerFor(1)),
		WithAgentConversationSlackSender(op),
		WithAgentConversationSlackDefaultChannel("D_OWNER"),
		WithAgentConversationUploadDir(dir),
	)
	res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1,
		Tool:   PiToolRenderChart,
		Arguments: json.RawMessage(`{
			"chart_type":"bar",
			"title":"Sector Change",
			"unit":"%",
			"auto_sign_color":true,
			"color_scheme":"cn",
			"sort":"desc",
			"sub_labels":["512480","512010","512800"],
			"categories":["Semi","Med","Bank"],
			"series":[{"name":"Pct","values":[1.25,0.0,-0.88]}]
		}`),
	})
	if err != nil || !res.OK {
		t.Fatalf("render_chart failed: err=%v res=%+v", err, res)
	}
	imageID, _ := res.StructuredContent["image_id"].(string)
	if imageID == "" || !strings.HasSuffix(imageID, ".png") {
		t.Fatalf("unexpected image_id: %q", imageID)
	}
	if len(res.Images) != 1 || res.Images[0].MimeType != "image/png" {
		t.Fatalf("expected 1 PNG image attached by default for visual inspection, got %d", len(res.Images))
	}
	decoded, decErr := base64.StdEncoding.DecodeString(res.Images[0].Data)
	if decErr != nil || !bytes.HasPrefix(decoded, []byte{0x89, 0x50, 0x4e, 0x47}) {
		t.Fatalf("attached image is not valid PNG: err=%v len=%d", decErr, len(decoded))
	}
	if attached, _ := res.StructuredContent["inspect_attached"].(bool); !attached {
		t.Fatalf("expected inspect_attached=true, got %+v", res.StructuredContent)
	}
	if res.StructuredContent["visual_audit"] == nil || !strings.Contains(res.Content, "visual_audit:") || !strings.Contains(res.Content, "neutral_gray") {
		t.Fatalf("expected visual_audit in StructuredContent and Content, got content=%q sc=%+v", res.Content, res.StructuredContent)
	}

	// inspect=false skips attaching base64 PNG while preserving visual_audit
	noInspectRes, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID: 1,
		Tool:   PiToolRenderChart,
		Arguments: json.RawMessage(`{
			"chart_type":"bar",
			"title":"No Inspect",
			"unit":"%",
			"auto_sign_color":true,
			"inspect":false,
			"categories":["Semi","Bank"],
			"series":[{"name":"Pct","values":[1.0,-1.0]}]
		}`),
	})
	if err != nil || !noInspectRes.OK {
		t.Fatalf("render_chart inspect=false failed: err=%v res=%+v", err, noInspectRes)
	}
	if len(noInspectRes.Images) != 0 {
		t.Fatalf("expected 0 attached images when inspect=false, got %d", len(noInspectRes.Images))
	}
	if attached, _ := noInspectRes.StructuredContent["inspect_attached"].(bool); attached {
		t.Fatalf("expected inspect_attached=false")
	}
	if noInspectRes.StructuredContent["visual_audit"] == nil {
		t.Fatalf("expected visual_audit even when inspect=false")
	}

	uploadArgs, _ := json.Marshal(map[string]any{
		"action":   "upload_image",
		"channel":  "D_OWNER",
		"image_id": imageID,
		"title":    "Sector Change",
	})
	upRes, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    1,
		Tool:      PiToolSlackManage,
		Arguments: uploadArgs,
	})
	if err != nil || !upRes.OK || len(op.uploads) != 1 || op.uploads[0].Content == nil {
		t.Fatalf("upload_image failed: err=%v res=%+v uploads=%d", err, upRes, len(op.uploads))
	}

	uploadDefaultArgs, _ := json.Marshal(map[string]any{
		"action":   "upload_image",
		"image_id": imageID,
		"title":    "Sector Change Default Channel",
	})
	upDefRes, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    1,
		Tool:      PiToolSlackManage,
		Arguments: uploadDefaultArgs,
	})
	if err != nil || !upDefRes.OK || len(op.uploads) != 2 || op.uploads[1].Channel != "D_OWNER" {
		t.Fatalf("upload_image default channel fallback failed: err=%v res=%+v uploads=%+v", err, upDefRes, op.uploads)
	}
}
