package service

import (
	"context"
	"testing"

	"messagefeed/internal/config"
	"messagefeed/internal/domain"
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
