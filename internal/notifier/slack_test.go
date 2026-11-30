package notifier

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSlackClientPostMessageSuccess(t *testing.T) {
	var gotAuth string
	var gotBody slackPostMessageRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat.postMessage" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"channel":"C12345","ts":"1700000000.000100"}`))
	}))
	defer server.Close()

	client, err := NewSlackClient(SlackConfig{
		BotToken:   "xoxb-test-token",
		AppToken:   "xapp-test-token",
		APIBaseURL: server.URL,
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("NewSlackClient: %v", err)
	}

	result, err := client.PostMessage(context.Background(), SlackMessage{
		Channel:  "C12345",
		Text:     "hello thread",
		ThreadTS: "1700000000.000050",
	})
	if err != nil {
		t.Fatalf("PostMessage: %v", err)
	}
	if gotAuth != "Bearer xoxb-test-token" {
		t.Fatalf("unexpected auth header: %q", gotAuth)
	}
	if gotBody.Channel != "C12345" || gotBody.Text != "hello thread" || gotBody.ThreadTS != "1700000000.000050" {
		t.Fatalf("unexpected request body: %+v", gotBody)
	}
	if !result.OK || result.TS != "1700000000.000100" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestSlackClientAuthTestAndOpenSocketMode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth.test":
			if r.Header.Get("Authorization") != "Bearer xoxb-token" {
				t.Fatalf("expected bot token, got %q", r.Header.Get("Authorization"))
			}
			_, _ = w.Write([]byte(`{"ok":true,"team_id":"T001","user_id":"U_BOT","bot_id":"B001"}`))
		case "/apps.connections.open":
			if r.Header.Get("Authorization") != "Bearer xapp-token" {
				t.Fatalf("expected app token, got %q", r.Header.Get("Authorization"))
			}
			_, _ = w.Write([]byte(`{"ok":true,"url":"wss://wss-primary.slack.com/link/?ticket=abc"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := NewSlackClient(SlackConfig{
		BotToken:   "xoxb-token",
		AppToken:   "xapp-token",
		APIBaseURL: server.URL,
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("NewSlackClient: %v", err)
	}
	info, err := client.AuthTest(context.Background())
	if err != nil {
		t.Fatalf("AuthTest: %v", err)
	}
	if info.TeamID != "T001" || info.UserID != "U_BOT" || info.BotID != "B001" {
		t.Fatalf("unexpected auth info: %+v", info)
	}
	wsURL, err := client.OpenSocketModeURL(context.Background())
	if err != nil {
		t.Fatalf("OpenSocketModeURL: %v", err)
	}
	if wsURL != "wss://wss-primary.slack.com/link/?ticket=abc" {
		t.Fatalf("unexpected ws url: %q", wsURL)
	}
}
