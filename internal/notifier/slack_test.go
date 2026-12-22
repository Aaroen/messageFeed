package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestSlackClientPostMessageTopLevel(t *testing.T) {
	var gotAuth string
	var gotBody map[string]string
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
		Channel: "D12345",
		Text:    "hello",
	})
	if err != nil {
		t.Fatalf("PostMessage: %v", err)
	}
	if gotAuth != "Bearer xoxb-test-token" {
		t.Fatalf("unexpected auth header: %q", gotAuth)
	}
	if _, hasThread := gotBody["thread_ts"]; hasThread || gotBody["channel"] != "D12345" || gotBody["text"] != "hello" {
		t.Fatalf("unexpected request body: %+v", gotBody)
	}
	if !result.OK || result.TS != "1700000000.000100" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestSlackClientDownloadFileValidatesHostAuthAndSize(t *testing.T) {
	imageBytes := []byte("\x89PNG\r\n\x1a\nslack-image-test")
	var hits atomic.Int32
	var gotAuth string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/files/image.png" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png; charset=binary")
		_, _ = w.Write(imageBytes)
	}))
	defer server.Close()

	client, err := NewSlackClient(SlackConfig{
		BotToken:   "xoxb-download-token",
		AppToken:   "xapp-test-token",
		APIBaseURL: server.URL,
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("NewSlackClient: %v", err)
	}

	data, contentType, err := client.DownloadFile(context.Background(), server.URL+"/files/image.png", 1024)
	if err != nil || !bytes.Equal(data, imageBytes) || contentType != "image/png" {
		t.Fatalf("DownloadFile data=%q contentType=%q err=%v", data, contentType, err)
	}
	if gotAuth != "Bearer xoxb-download-token" {
		t.Fatalf("download Authorization = %q", gotAuth)
	}

	beforeHits := hits.Load()
	for _, rawURL := range []string{
		"http://files.slack.com/files/image.png",
		"https://evil.example.com/files/image.png",
	} {
		if _, _, err := client.DownloadFile(context.Background(), rawURL, 1024); err == nil {
			t.Fatalf("DownloadFile(%q) error = nil, want forbidden", rawURL)
		}
	}
	if hits.Load() != beforeHits {
		t.Fatalf("forbidden URLs reached server: hits=%d want=%d", hits.Load(), beforeHits)
	}

	if _, _, err := client.DownloadFile(context.Background(), server.URL+"/files/image.png", int64(len(imageBytes)-1)); err == nil {
		t.Fatal("DownloadFile oversize error = nil")
	}
}

func TestSlackClientDownloadFileBlocksCrossHostRedirectAuth(t *testing.T) {
	var targetHits atomic.Int32
	var targetAuth string
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		targetAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("redirected"))
	}))
	defer target.Close()

	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/files/image.png", http.StatusFound)
	}))
	defer origin.Close()

	client, err := NewSlackClient(SlackConfig{
		BotToken:   "xoxb-redirect-token",
		AppToken:   "xapp-test-token",
		APIBaseURL: origin.URL,
		HTTPClient: origin.Client(),
	})
	if err != nil {
		t.Fatalf("NewSlackClient: %v", err)
	}
	if _, _, err := client.DownloadFile(context.Background(), origin.URL+"/files/image.png", 1024); err == nil {
		t.Fatal("cross-host redirect error = nil")
	}
	if targetHits.Load() != 0 || targetAuth != "" {
		t.Fatalf("cross-host redirect reached target: hits=%d auth=%q", targetHits.Load(), targetAuth)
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
