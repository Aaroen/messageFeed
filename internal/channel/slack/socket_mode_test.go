package slack

import (
	"context"
	"encoding/json"
	"errors"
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
