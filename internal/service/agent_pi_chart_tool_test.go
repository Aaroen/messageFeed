package service

import (
	"context"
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
