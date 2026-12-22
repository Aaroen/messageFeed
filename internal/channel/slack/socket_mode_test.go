package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"messagefeed/internal/notifier"

	"golang.org/x/net/websocket"
)

type fakeSocketModeAPI struct {
	authInfo notifier.SlackAuthInfo
	wsURL    string
}

func (f fakeSocketModeAPI) AuthTest(context.Context) (notifier.SlackAuthInfo, error) {
	return f.authInfo, nil
}

func (f fakeSocketModeAPI) OpenSocketModeURL(context.Context) (string, error) {
	return f.wsURL, nil
}

func TestParseEventsAPIPayloadGroupMentionAndDM(t *testing.T) {
	auth := notifier.SlackAuthInfo{TeamID: "T123", UserID: "U_BOT"}

	mentionRaw := json.RawMessage(`{
		"team_id": "T123",
		"event_id": "Ev01",
		"event": {
			"type": "app_mention",
			"user": "U_HUMAN",
			"text": "<@U_BOT> 帮我总结今天的新闻",
			"channel": "C_GROUP",
			"ts": "1700000001.000100"
		}
	}`)
	ev, ok := ParseEventsAPIPayload(mentionRaw, auth)
	if !ok {
		t.Fatalf("expected app_mention to be parsed")
	}
	if ev.ChatType != "group" || ev.ChannelID != "C_GROUP" || ev.ThreadTS != "1700000001.000100" || ev.Text != "帮我总结今天的新闻" {
		t.Fatalf("unexpected mention event: %+v", ev)
	}

	dmRaw := json.RawMessage(`{
		"team_id": "T123",
		"event_id": "Ev02",
		"event": {
			"type": "message",
			"channel_type": "im",
			"user": "U_HUMAN",
			"text": "查一下状态",
			"channel": "D_DIRECT",
			"ts": "1700000002.000200",
			"thread_ts": "1700000002.000100"
		}
	}`)
	ev, ok = ParseEventsAPIPayload(dmRaw, auth)
	if !ok {
		t.Fatalf("expected im message to be parsed")
	}
	if ev.ChatType != "direct" || ev.ChannelID != "D_DIRECT" || ev.ThreadTS != "1700000002.000100" || ev.Text != "查一下状态" {
		t.Fatalf("unexpected dm event: %+v", ev)
	}

	// 忽略机器人自身回复与频道普通非 @ 消息
	botSelfRaw := json.RawMessage(`{
		"team_id": "T123",
		"event": {"type":"message","channel_type":"im","user":"U_BOT","bot_id":"B01","text":"hi","channel":"D_DIRECT","ts":"1700000003.000100"}
	}`)
	if _, ok := ParseEventsAPIPayload(botSelfRaw, auth); ok {
		t.Fatalf("expected bot message to be ignored")
	}
	groupNonMentionRaw := json.RawMessage(`{
		"team_id": "T123",
		"event": {"type":"message","channel_type":"channel","user":"U_HUMAN","text":"chatting","channel":"C_GROUP","ts":"1700000004.000100"}
	}`)
	if _, ok := ParseEventsAPIPayload(groupNonMentionRaw, auth); ok {
		t.Fatalf("expected non-mention group message to be ignored")
	}
}

func TestSocketModeRunnerReceivesAndAcksEvents(t *testing.T) {
	var mu sync.Mutex
	var acks []string
	receivedCh := make(chan InboundEvent, 2)

	wsServer := httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
		defer ws.Close()
		_ = websocket.JSON.Send(ws, map[string]any{"type": "hello"})
		payload := map[string]any{
			"team_id":  "T123",
			"event_id": "EvRetry",
			"event": map[string]any{
				"type":    "app_mention",
				"user":    "U_OWNER",
				"text":    "<@U_BOT> 执行日报",
				"channel": "C_HUB",
				"ts":      "1700000100.000100",
			},
		}
		envelope := map[string]any{
			"envelope_id": "env-retry",
			"type":        "events_api",
			"payload":     payload,
		}
		_ = websocket.JSON.Send(ws, envelope)
		envelope["envelope_id"] = "env-123"
		payload["event_id"] = "Ev99"
		_ = websocket.JSON.Send(ws, envelope)
		var ack socketAck
		if err := websocket.JSON.Receive(ws, &ack); err == nil {
			mu.Lock()
			acks = append(acks, ack.EnvelopeID)
			mu.Unlock()
		}
		time.Sleep(50 * time.Millisecond)
	}))
	defer wsServer.Close()

	wsURL := "ws" + strings.TrimPrefix(wsServer.URL, "http")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runner := NewSocketModeRunner(
		fakeSocketModeAPI{authInfo: notifier.SlackAuthInfo{TeamID: "T123", UserID: "U_BOT"}, wsURL: wsURL},
		func(_ context.Context, event InboundEvent) error {
			if event.EventID == "EvRetry" {
				return errors.New("persistence failed")
			}
			receivedCh <- event
			return nil
		},
		WithSocketModeBackoff(10*time.Millisecond, 50*time.Millisecond),
	)

	go func() { _ = runner.Run(ctx) }()

	select {
	case ev := <-receivedCh:
		if ev.ChannelID != "C_HUB" || ev.ThreadTS != "1700000100.000100" || ev.Text != "执行日报" {
			t.Fatalf("unexpected received event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for slack socket mode event")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(acks)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(acks) != 1 || acks[0] != "env-123" {
		t.Fatalf("expected ack env-123, got %v", acks)
	}
}

var _ = http.StatusOK

func TestSocketModeRunnerLogsFilteredEventMetadataAtDebugOnly(t *testing.T) {
	ackCh := make(chan string, 2)
	wsServer := httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
		defer ws.Close()
		_ = websocket.JSON.Send(ws, map[string]any{"type": "hello"})
		_ = websocket.JSON.Send(ws, map[string]any{
			"envelope_id": "env-filtered",
			"type":        "events_api",
			"payload": map[string]any{
				"team_id":  "T123",
				"event_id": "EvFiltered",
				"event": map[string]any{
					"type":         "message",
					"subtype":      "message_changed",
					"channel_type": "im",
					"user":         "U_HUMAN",
					"text":         "SECRET-PAYLOAD-CONTENT",
					"channel":      "D_DIRECT",
					"ts":           "1700000200.000100",
				},
			},
		})
		_ = websocket.JSON.Send(ws, map[string]any{
			"envelope_id": "env-null",
			"type":        "events_api",
			"payload":     nil,
		})
		for i := 0; i < 2; i++ {
			var ack socketAck
			if err := websocket.JSON.Receive(ws, &ack); err != nil {
				return
			}
			ackCh <- ack.EnvelopeID
		}
	}))
	defer wsServer.Close()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx, cancel := context.WithCancel(context.Background())
	runner := NewSocketModeRunner(
		fakeSocketModeAPI{authInfo: notifier.SlackAuthInfo{TeamID: "T123", UserID: "U_BOT"}, wsURL: "ws" + strings.TrimPrefix(wsServer.URL, "http")},
		func(context.Context, InboundEvent) error { return nil },
		WithSocketModeLogger(logger),
	)
	done := make(chan struct{})
	go func() {
		_ = runner.Run(ctx)
		close(done)
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-ackCh:
		case <-time.After(3 * time.Second):
			cancel()
			t.Fatal("timed out waiting for filtered event ack")
		}
	}
	cancel()
	<-done

	logs := logBuf.String()
	if got := strings.Count(logs, "slack inbound event filtered"); got != 1 {
		t.Fatalf("filtered log count = %d, want 1; logs=%s", got, logs)
	}
	for _, want := range []string{"event_type=message", "subtype=message_changed", "channel_type=im"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("filtered log missing %q: %s", want, logs)
		}
	}
	if strings.Contains(logs, "SECRET-PAYLOAD-CONTENT") {
		t.Fatalf("filtered log leaked message content: %s", logs)
	}
}

func TestParseEventsAPIPayloadFileShareImages(t *testing.T) {
	auth := notifier.SlackAuthInfo{TeamID: "T123", UserID: "U_BOT"}

	textImageRaw := json.RawMessage(`{
		"team_id": "T123",
		"event_id": "EvFile1",
		"event": {
			"type": "message",
			"subtype": "file_share",
			"channel_type": "im",
			"user": "U_HUMAN",
			"text": "看看这张图",
			"channel": "D_DIRECT",
			"ts": "1700000010.000100",
			"files": [
				{
					"id": "F01",
					"name": "screen.png",
					"mimetype": "image/png",
					"url_private_download": "https://files.slack.com/files-pri/T123-F01/download/screen.png",
					"url_private": "https://files.slack.com/files-pri/T123-F01/screen.png",
					"size": 2048
				},
				{"id": "F02"}
			]
		}
	}`)
	ev, ok := ParseEventsAPIPayload(textImageRaw, auth)
	if !ok {
		t.Fatal("expected file_share with text and image to be parsed")
	}
	if ev.ChatType != "direct" || ev.Text != "看看这张图" || len(ev.Files) != 1 {
		t.Fatalf("unexpected file_share event: %+v", ev)
	}
	file := ev.Files[0]
	if file.ID != "F01" || file.Name != "screen.png" || file.MimeType != "image/png" || file.Size != 2048 ||
		!strings.HasPrefix(file.URLPrivateDownload, "https://files.slack.com/") || !strings.HasPrefix(file.URLPrivate, "https://files.slack.com/") {
		t.Fatalf("unexpected inbound file: %+v", file)
	}

	pureImageRaw := json.RawMessage(`{
		"team_id": "T123",
		"event_id": "EvFile2",
		"event": {
			"type": "message",
			"subtype": "file_share",
			"channel_type": "im",
			"user": "U_HUMAN",
			"text": "",
			"channel": "D_DIRECT",
			"ts": "1700000011.000100",
			"files": [
				{
					"id": "F03",
					"name": "photo.jpg",
					"mimetype": "IMAGE/JPEG",
					"url_private_download": "https://files.slack.com/files-pri/T123-F03/download/photo.jpg",
					"size": 4096
				}
			]
		}
	}`)
	ev, ok = ParseEventsAPIPayload(pureImageRaw, auth)
	if !ok {
		t.Fatal("expected file_share pure image to be parsed")
	}
	if ev.Text != "" || len(ev.Files) != 1 || ev.Files[0].MimeType != "image/jpeg" {
		t.Fatalf("unexpected pure image event: %+v", ev)
	}

	invalidFilesRaw := json.RawMessage(`{
		"team_id": "T123",
		"event": {
			"type": "message",
			"subtype": "file_share",
			"channel_type": "im",
			"user": "U_HUMAN",
			"text": "",
			"channel": "D_DIRECT",
			"ts": "1700000012.000100",
			"files": [{"id": "F04", "mimetype": "image/png"}]
		}
	}`)
	if _, ok := ParseEventsAPIPayload(invalidFilesRaw, auth); ok {
		t.Fatal("expected file_share without valid downloadable file and empty text to be ignored")
	}

	for _, tc := range []struct {
		name    string
		payload string
	}{
		{
			name:    "message_changed",
			payload: `{"team_id":"T123","event":{"type":"message","subtype":"message_changed","channel_type":"im","user":"U_HUMAN","text":"edited","channel":"D_DIRECT","ts":"1700000013.000100","files":[{"id":"F05","mimetype":"image/png","url_private":"https://files.slack.com/files-pri/T123-F05/a.png"}]}}`,
		},
		{
			name:    "bot_message",
			payload: `{"team_id":"T123","event":{"type":"message","subtype":"bot_message","channel_type":"im","user":"U_HUMAN","bot_id":"B01","text":"bot","channel":"D_DIRECT","ts":"1700000014.000100","files":[{"id":"F06","mimetype":"image/png","url_private":"https://files.slack.com/files-pri/T123-F06/a.png"}]}}`,
		},
	} {
		if _, ok := ParseEventsAPIPayload(json.RawMessage(tc.payload), auth); ok {
			t.Fatalf("expected %s to be ignored", tc.name)
		}
	}
}
