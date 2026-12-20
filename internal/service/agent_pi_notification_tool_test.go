package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

func TestExecuteNotificationSend(t *testing.T) {
	t.Run("slack direct push resolves user channel and formats critical alert", func(t *testing.T) {
		slackSender := &fakeSlackSender{}
		svc := NewAgentConversationService(
			nil,
			WithAgentConversationOwnerChecker(ownerCheckerFor(7)),
			WithAgentConversationSlackSender(slackSender),
			WithAgentConversationSlackChannelResolver(func(ctx context.Context, userID int64) (string, error) {
				if userID == 7 {
					return "D_USER_7", nil
				}
				return "", nil
			}),
		)

		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:   7,
			Provider: domain.AgentProviderWeb,
			Tool:     PiToolNotificationSend,
			Arguments: json.RawMessage(`{
				"channel": "slack",
				"title": "重大安全通报",
				"message": "发现零日漏洞，请尽快升级。",
				"severity": "critical"
			}`),
		})
		if err != nil {
			t.Fatalf("ExecuteInternalTool error: %v", err)
		}
		if !res.OK {
			t.Fatalf("expected ok=true, got error=%s content=%s", res.Error, res.Content)
		}
		sent := slackSender.snapshot()
		if len(sent) != 1 {
			t.Fatalf("expected 1 slack message, got %d", len(sent))
		}
		if sent[0].Channel != "D_USER_7" {
			t.Fatalf("expected channel D_USER_7, got %q", sent[0].Channel)
		}
		if !strings.Contains(sent[0].Text, "🚨 *重大安全通报*") || !strings.Contains(sent[0].Text, "发现零日漏洞") {
			t.Fatalf("unexpected formatted slack text: %q", sent[0].Text)
		}
	})

	t.Run("slack direct push supports explicit target and thread_ts", func(t *testing.T) {
		slackSender := &fakeSlackSender{}
		svc := NewAgentConversationService(
			nil,
			WithAgentConversationOwnerChecker(ownerCheckerFor(1)),
			WithAgentConversationSlackSender(slackSender),
			WithAgentConversationSlackDefaultChannel("C_DEFAULT"),
		)

		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID: 1,
			Tool:   PiToolNotificationSend,
			Arguments: json.RawMessage(`{
				"message": "今日科技简报已整理完成。",
				"target": "C_ALERT_ROOM",
				"thread_ts": "1710000000.000100"
			}`),
		})
		if err != nil {
			t.Fatalf("ExecuteInternalTool error: %v", err)
		}
		if !res.OK {
			t.Fatalf("expected ok=true, got %+v", res)
		}
		sent := slackSender.snapshot()
		if len(sent) != 1 || sent[0].Channel != "C_ALERT_ROOM" || sent[0].ThreadTS != "1710000000.000100" {
			t.Fatalf("unexpected slack delivery: %+v", sent)
		}
	})

	t.Run("slack returns actionable error when no channel can be resolved", func(t *testing.T) {
		slackSender := &fakeSlackSender{}
		svc := NewAgentConversationService(nil, WithAgentConversationOwnerChecker(ownerCheckerFor(1)), WithAgentConversationSlackSender(slackSender))

		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolNotificationSend,
			Arguments: json.RawMessage(`{"channel":"slack","message":"hello"}`),
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.OK || res.Error != "slack channel not resolved" {
			t.Fatalf("expected slack channel not resolved, got %+v", res)
		}
	})

	t.Run("webhook direct push formats feishu payload and sends POST", func(t *testing.T) {
		var gotBody map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &gotBody)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0}`))
		}))
		defer server.Close()

		svc := NewAgentConversationService(
			nil,
			WithAgentConversationWebhookHTTPClient(server.Client()),
		)

		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID: 1,
			Tool:   PiToolNotificationSend,
			Arguments: json.RawMessage(`{
				"channel": "webhook",
				"webhook_url": "` + server.URL + `",
				"webhook_format": "feishu",
				"title": "大事件播报",
				"message": "OpenAI 发布新模型。",
				"severity": "warning"
			}`),
		})
		if err != nil {
			t.Fatalf("ExecuteInternalTool error: %v", err)
		}
		if !res.OK {
			t.Fatalf("expected ok=true, got %+v", res)
		}
		if gotBody["msg_type"] != "text" {
			t.Fatalf("expected feishu msg_type=text, got %+v", gotBody)
		}
		contentMap, _ := gotBody["content"].(map[string]any)
		text, _ := contentMap["text"].(string)
		if !strings.Contains(text, "⚠️ *大事件播报*") || !strings.Contains(text, "OpenAI 发布新模型") {
			t.Fatalf("unexpected feishu payload text: %q", text)
		}
	})

	t.Run("webhook default safe client blocks loopback SSRF", func(t *testing.T) {
		svc := NewAgentConversationService(nil)
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID: 1,
			Tool:   PiToolNotificationSend,
			Arguments: json.RawMessage(`{
				"channel": "webhook",
				"webhook_url": "http://127.0.0.1:18080/hook",
				"message": "ssrf test"
			}`),
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.OK {
			t.Fatalf("expected loopback webhook to be blocked, got ok=true")
		}
		if !strings.Contains(res.Content, "不允许指向内网或本机地址") {
			t.Fatalf("expected SSRF block message, got %q", res.Content)
		}
	})

	t.Run("detectWebhookFormat auto-detects known platforms", func(t *testing.T) {
		cases := map[string]string{
			"open.feishu.cn":     "feishu",
			"open.larksuite.com": "feishu",
			"oapi.dingtalk.com":  "dingtalk",
			"discord.com":        "discord",
			"hooks.slack.com":    "slack",
			"alerts.example.org": "generic",
		}
		for host, want := range cases {
			if got := detectWebhookFormat("auto", host); got != want {
				t.Errorf("detectWebhookFormat(auto, %q) = %q, want %q", host, got, want)
			}
		}
	})

	t.Run("wechat_work direct push uses configured sender", func(t *testing.T) {
		var sentMsgs []notifier.ChannelTextMessage
		fakeWeChat := fakeWeChatTextSender(func(ctx context.Context, msg notifier.ChannelTextMessage) (notifier.ChannelSendResult, error) {
			sentMsgs = append(sentMsgs, msg)
			return notifier.ChannelSendResult{MessageID: "wx-msg-1"}, nil
		})
		svc := NewAgentConversationService(nil, WithAgentConversationOwnerChecker(ownerCheckerFor(1)), WithAgentConversationSender(fakeWeChat))
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID: 1,
			Tool:   PiToolNotificationSend,
			Arguments: json.RawMessage(`{
				"channel": "wechat_work",
				"target": "zhangsan",
				"message": "系统监控告警测试"
			}`),
		})
		if err != nil {
			t.Fatalf("ExecuteInternalTool error: %v", err)
		}
		if !res.OK || len(sentMsgs) != 1 || sentMsgs[0].ToUser != "zhangsan" {
			t.Fatalf("unexpected wechat push result: res=%+v sent=%+v", res, sentMsgs)
		}
	})
}

type fakeWeChatTextSender func(ctx context.Context, message notifier.ChannelTextMessage) (notifier.ChannelSendResult, error)

func (f fakeWeChatTextSender) SendText(ctx context.Context, message notifier.ChannelTextMessage) (notifier.ChannelSendResult, error) {
	return f(ctx, message)
}
