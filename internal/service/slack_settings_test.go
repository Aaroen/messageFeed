package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

type fakeSlackSettingsStore struct {
	settings domain.SlackSettings
	err      error
}

func (f *fakeSlackSettingsStore) SlackSettings(context.Context) (domain.SlackSettings, error) {
	return f.settings, f.err
}

func (f *fakeSlackSettingsStore) SaveSlackSettings(context.Context, domain.SlackSettings) error {
	return nil
}

func TestSlackSettingsServiceDownloadFileDelegatesWithHostGuard(t *testing.T) {
	store := &fakeSlackSettingsStore{err: domain.ErrNotFound}
	svc := NewSlackSettingsService(store, config.Config{Slack: config.SlackConfig{
		BotToken: "xoxb-test-token",
		AppToken: "xapp-test-token",
	}})
	for _, rawURL := range []string{
		"http://files.slack.com/files/image.png",
		"https://evil.example.com/files/image.png",
	} {
		if _, _, err := svc.DownloadFile(context.Background(), rawURL, 1024); err == nil {
			t.Fatalf("DownloadFile(%q) error = nil, want forbidden url error", rawURL)
		}
	}

	store.err = domain.ErrConflict
	if _, _, err := svc.DownloadFile(context.Background(), "https://files.slack.com/files/image.png", 1024); err == nil {
		t.Fatal("DownloadFile store error = nil")
	}

	var nilService *SlackSettingsService
	if _, _, err := nilService.DownloadFile(context.Background(), "https://files.slack.com/files/image.png", 1024); err == nil {
		t.Fatal("nil SlackSettingsService DownloadFile error = nil")
	}
}

func TestSlackSettingsServiceDelegatesSlackOperatorMethods(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat.update":
			_, _ = w.Write([]byte(`{"ok":true,"channel":"C1","ts":"170.2"}`))
		case "/chat.delete", "/reactions.add":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/conversations.list":
			_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C1","name":"general"}]}`))
		case "/conversations.history", "/conversations.replies":
			_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U1","text":"hello","ts":"170.1"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	store := &fakeSlackSettingsStore{err: domain.ErrNotFound}
	svc := NewSlackSettingsService(store, config.Config{Slack: config.SlackConfig{
		BotToken:   "xoxb-test-token",
		AppToken:   "xapp-test-token",
		APIBaseURL: server.URL,
	}})
	ctx := context.Background()
	if res, err := svc.UpdateMessage(ctx, notifier.SlackUpdateMessage{Channel: "C1", TS: "170.1", Text: "updated"}); err != nil || res.TS != "170.2" {
		t.Fatalf("UpdateMessage res=%+v err=%v", res, err)
	}
	if err := svc.DeleteMessage(ctx, "C1", "170.1"); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}
	if err := svc.AddReaction(ctx, "C1", "170.1", "thumbsup"); err != nil {
		t.Fatalf("AddReaction: %v", err)
	}
	channels, err := svc.ListChannels(ctx, "", 0)
	if err != nil || len(channels) != 1 || channels[0].ID != "C1" {
		t.Fatalf("ListChannels=%+v err=%v", channels, err)
	}
	if messages, err := svc.GetChannelHistory(ctx, "C1", 10, "", ""); err != nil || len(messages) != 1 {
		t.Fatalf("GetChannelHistory=%+v err=%v", messages, err)
	}
	if messages, err := svc.GetThreadReplies(ctx, "C1", "170.1", 10); err != nil || len(messages) != 1 {
		t.Fatalf("GetThreadReplies=%+v err=%v", messages, err)
	}
}
