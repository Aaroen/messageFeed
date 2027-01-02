package service

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

func slackStringPtr(v string) *string { return &v }
func slackBoolPtr(v bool) *bool       { return &v }

type fakeSlackSettingsStore struct {
	mu      sync.Mutex
	users   map[int64]domain.SlackUserSettings
	ownerID int64
	err     error
}

func newFakeSlackSettingsStore(ownerID int64) *fakeSlackSettingsStore {
	return &fakeSlackSettingsStore{users: map[int64]domain.SlackUserSettings{}, ownerID: ownerID}
}

func (f *fakeSlackSettingsStore) SlackSettings(context.Context) (domain.SlackSettings, error) {
	return domain.SlackSettings{}, domain.ErrNotFound
}

func (f *fakeSlackSettingsStore) SaveSlackSettings(context.Context, domain.SlackSettings) error {
	return nil
}

func (f *fakeSlackSettingsStore) GetSlackUserSettings(_ context.Context, userID int64) (domain.SlackUserSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return domain.SlackUserSettings{}, f.err
	}
	row, ok := f.users[userID]
	if !ok {
		return domain.SlackUserSettings{}, domain.ErrNotFound
	}
	return row, nil
}

func (f *fakeSlackSettingsStore) ListActiveSlackUserSettings(context.Context) ([]domain.SlackUserSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	out := make([]domain.SlackUserSettings, 0, len(f.users))
	for _, row := range f.users {
		if row.Enabled && strings.TrimSpace(row.BotTokenCiphertext) != "" && strings.TrimSpace(row.AppTokenCiphertext) != "" {
			out = append(out, row)
		}
	}
	return out, nil
}

func (f *fakeSlackSettingsStore) SaveSlackUserSettings(_ context.Context, settings domain.SlackUserSettings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.users[settings.UserID] = settings
	return nil
}

func (f *fakeSlackSettingsStore) DeleteSlackUserSettings(_ context.Context, userID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	delete(f.users, userID)
	return nil
}

func (f *fakeSlackSettingsStore) SlackOwnerUserID(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return 0, f.err
	}
	if f.ownerID < 1 {
		return 0, domain.ErrNotFound
	}
	return f.ownerID, nil
}

func newSlackAPITestServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth.test":
			_, _ = w.Write([]byte("{\"ok\":true,\"team_id\":\"T1\",\"user_id\":\"UBOT\"}"))
		case "/apps.connections.open":
			_, _ = w.Write([]byte("{\"ok\":true,\"url\":\"wss://wss-primary.slack.com/link/?ticket=1\"}"))
		case "/chat.update":
			_, _ = w.Write([]byte("{\"ok\":true,\"channel\":\"C1\",\"ts\":\"170.2\"}"))
		case "/chat.delete", "/reactions.add":
			_, _ = w.Write([]byte("{\"ok\":true}"))
		case "/conversations.list":
			_, _ = w.Write([]byte("{\"ok\":true,\"channels\":[{\"id\":\"C1\",\"name\":\"general\"}]}"))
		case "/conversations.history", "/conversations.replies":
			_, _ = w.Write([]byte("{\"ok\":true,\"messages\":[{\"type\":\"message\",\"user\":\"U1\",\"text\":\"hello\",\"ts\":\"170.1\"}]}"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestSlackSettingsServiceDownloadFileDelegatesWithHostGuard(t *testing.T) {
	store := newFakeSlackSettingsStore(0)
	svc := NewSlackSettingsService(store, config.Config{Slack: config.SlackConfig{
		BotToken:   "xoxb-test-token",
		AppToken:   "xapp-test-token",
		APIBaseURL: "http://127.0.0.1:1",
	}})
	botCipher, err := svc.codec.Seal("xoxb-user-token")
	if err != nil {
		t.Fatalf("Seal bot token: %v", err)
	}
	appCipher, err := svc.codec.Seal("xapp-user-token")
	if err != nil {
		t.Fatalf("Seal app token: %v", err)
	}
	store.users[2] = domain.SlackUserSettings{
		UserID:             2,
		Enabled:            true,
		BotTokenCiphertext: botCipher,
		AppTokenCiphertext: appCipher,
	}
	for _, rawURL := range []string{
		"http://files.slack.com/files/image.png",
		"https://evil.example.com/files/image.png",
	} {
		if _, _, err := svc.DownloadFile(context.Background(), 2, rawURL, 1024); err == nil {
			t.Fatalf("DownloadFile(%q) error = nil, want forbidden url error", rawURL)
		}
	}

	store.err = domain.ErrConflict
	if _, _, err := svc.DownloadFile(context.Background(), 2, "https://files.slack.com/files/image.png", 1024); err == nil {
		t.Fatal("DownloadFile store error = nil")
	}

	var nilService *SlackSettingsService
	if _, _, err := nilService.DownloadFile(context.Background(), 2, "https://files.slack.com/files/image.png", 1024); err == nil {
		t.Fatal("nil SlackSettingsService DownloadFile error = nil")
	}
}

func TestSlackSettingsServiceDelegatesSlackOperatorMethods(t *testing.T) {
	server := newSlackAPITestServer(t)
	store := newFakeSlackSettingsStore(0)
	svc := NewSlackSettingsService(store, config.Config{Slack: config.SlackConfig{
		BotToken:     "xoxb-test-token",
		AppToken:     "xapp-test-token",
		ConfigSecret: "test-slack-secret",
		APIBaseURL:   server.URL,
	}})
	botCipher, err := svc.codec.Seal("xoxb-user-token")
	if err != nil {
		t.Fatalf("Seal bot token: %v", err)
	}
	appCipher, err := svc.codec.Seal("xapp-user-token")
	if err != nil {
		t.Fatalf("Seal app token: %v", err)
	}
	store.users[2] = domain.SlackUserSettings{
		UserID:             2,
		Enabled:            true,
		BotTokenCiphertext: botCipher,
		AppTokenCiphertext: appCipher,
	}
	ctx := context.Background()
	if res, err := svc.UpdateMessage(ctx, 2, notifier.SlackUpdateMessage{Channel: "C1", TS: "170.1", Text: "updated"}); err != nil || res.TS != "170.2" {
		t.Fatalf("UpdateMessage res=%+v err=%v", res, err)
	}
	if err := svc.DeleteMessage(ctx, 2, "C1", "170.1"); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}
	if err := svc.AddReaction(ctx, 2, "C1", "170.1", "thumbsup"); err != nil {
		t.Fatalf("AddReaction: %v", err)
	}
	channels, err := svc.ListChannels(ctx, 2, "", 0)
	if err != nil || len(channels) != 1 || channels[0].ID != "C1" {
		t.Fatalf("ListChannels=%+v err=%v", channels, err)
	}
	if messages, err := svc.GetChannelHistory(ctx, 2, "C1", 10, "", ""); err != nil || len(messages) != 1 {
		t.Fatalf("GetChannelHistory=%+v err=%v", messages, err)
	}
	if messages, err := svc.GetThreadReplies(ctx, 2, "C1", "170.1", 10); err != nil || len(messages) != 1 {
		t.Fatalf("GetThreadReplies=%+v err=%v", messages, err)
	}
}

func TestSlackSettingsServicePerUserIsolationAndMasking(t *testing.T) {
	server := newSlackAPITestServer(t)
	store := newFakeSlackSettingsStore(1)
	svc := NewSlackSettingsService(store, config.Config{Slack: config.SlackConfig{
		BotToken:         "xoxb-env-owner-token",
		AppToken:         "xapp-env-owner-token",
		ConfigSecret:     "test-slack-secret",
		DefaultChannelID: "CENV",
		APIBaseURL:       server.URL,
	}})
	ctx := context.Background()
	if _, err := svc.SaveForUser(ctx, 2, SlackSettingsInput{
		BotToken:         "xoxb-member-two-token",
		AppToken:         "xapp-member-two-token",
		DefaultChannelID: slackStringPtr("C2"),
	}); err != nil {
		t.Fatalf("SaveForUser(2): %v", err)
	}
	if _, err := svc.SaveForUser(ctx, 3, SlackSettingsInput{
		BotToken:         "xoxb-member-three-token",
		AppToken:         "xapp-member-three-token",
		DefaultChannelID: slackStringPtr("C3"),
	}); err != nil {
		t.Fatalf("SaveForUser(3): %v", err)
	}

	row2, err := store.GetSlackUserSettings(ctx, 2)
	if err != nil {
		t.Fatalf("GetSlackUserSettings(2): %v", err)
	}
	if row2.BotTokenCiphertext == "xoxb-member-two-token" || row2.AppTokenCiphertext == "xapp-member-two-token" {
		t.Fatal("tokens stored in plaintext")
	}
	if plain, err := svc.codec.Open(row2.BotTokenCiphertext); err != nil || plain != "xoxb-member-two-token" {
		t.Fatalf("decrypt bot token = %q err=%v", plain, err)
	}
	if plain, err := svc.codec.Open(row2.AppTokenCiphertext); err != nil || plain != "xapp-member-two-token" {
		t.Fatalf("decrypt app token = %q err=%v", plain, err)
	}

	status2, err := svc.StatusForUser(ctx, 2)
	if err != nil {
		t.Fatalf("StatusForUser(2): %v", err)
	}
	if !status2.Configured || !status2.Enabled || status2.Source != "user" || status2.DefaultChannelID != "C2" {
		t.Fatalf("status2 = %+v", status2)
	}
	if status2.BotTokenMasked == "" || !strings.HasPrefix(status2.BotTokenMasked, "xoxb-") || !strings.Contains(status2.BotTokenMasked, "••••") || strings.Contains(status2.BotTokenMasked, "member-two-token") {
		t.Fatalf("status2 bot token mask = %q", status2.BotTokenMasked)
	}
	if status2.AppTokenMasked == "" || !strings.HasPrefix(status2.AppTokenMasked, "xapp-") || !strings.Contains(status2.AppTokenMasked, "••••") || strings.Contains(status2.AppTokenMasked, "member-two-token") {
		t.Fatalf("status2 app token mask = %q", status2.AppTokenMasked)
	}

	status3, err := svc.StatusForUser(ctx, 3)
	if err != nil {
		t.Fatalf("StatusForUser(3): %v", err)
	}
	if !status3.Configured || status3.DefaultChannelID != "C3" {
		t.Fatalf("status3 = %+v", status3)
	}
	if status3.BotTokenMasked == "" || !strings.HasPrefix(status3.BotTokenMasked, "xoxb-") || !strings.Contains(status3.BotTokenMasked, "••••") || strings.Contains(status3.BotTokenMasked, "member-three-token") {
		t.Fatalf("status3 bot token mask = %q", status3.BotTokenMasked)
	}
	cfg2, err := svc.configForUser(ctx, 2)
	if err != nil || cfg2.BotToken != "xoxb-member-two-token" {
		t.Fatalf("configForUser(2) = %+v err=%v", cfg2, err)
	}
	cfg3, err := svc.configForUser(ctx, 3)
	if err != nil || cfg3.BotToken != "xoxb-member-three-token" {
		t.Fatalf("configForUser(3) = %+v err=%v", cfg3, err)
	}

	if err := svc.DeleteForUser(ctx, 2); err != nil {
		t.Fatalf("DeleteForUser(2): %v", err)
	}
	if _, err := store.GetSlackUserSettings(ctx, 2); err == nil {
		t.Fatal("user 2 settings still present after delete")
	}
	if _, err := store.GetSlackUserSettings(ctx, 3); err != nil {
		t.Fatalf("user 3 settings removed by user 2 delete: %v", err)
	}
}

func TestSlackSettingsServiceNonOwnerDoesNotFallbackToEnv(t *testing.T) {
	server := newSlackAPITestServer(t)
	store := newFakeSlackSettingsStore(1)
	svc := NewSlackSettingsService(store, config.Config{Slack: config.SlackConfig{
		BotToken:         "xoxb-env-owner-token",
		AppToken:         "xapp-env-owner-token",
		ConfigSecret:     "test-slack-secret",
		DefaultChannelID: "CENV",
		APIBaseURL:       server.URL,
	}})
	ctx := context.Background()

	status, err := svc.StatusForUser(ctx, 2)
	if err != nil {
		t.Fatalf("StatusForUser(2): %v", err)
	}
	if status.Configured || status.Enabled || status.Source != "" {
		t.Fatalf("non-owner status leaked env config: %+v", status)
	}
	if _, err := svc.configForUser(ctx, 2); err == nil {
		t.Fatal("configForUser(2) fell back to env config")
	}
	channel, err := svc.DefaultChannelForUser(ctx, 2)
	if err != nil || channel != "" {
		t.Fatalf("DefaultChannelForUser(2) = %q err=%v", channel, err)
	}
}

func TestSlackSettingsServiceOwnerFallsBackToEnvWithoutDBRecord(t *testing.T) {
	server := newSlackAPITestServer(t)
	store := newFakeSlackSettingsStore(1)
	svc := NewSlackSettingsService(store, config.Config{Slack: config.SlackConfig{
		BotToken:         "xoxb-env-owner-token",
		AppToken:         "xapp-env-owner-token",
		ConfigSecret:     "test-slack-secret",
		DefaultChannelID: "CENV",
		APIBaseURL:       server.URL,
	}})
	ctx := context.Background()

	status, err := svc.StatusForUser(ctx, 1)
	if err != nil {
		t.Fatalf("StatusForUser(1): %v", err)
	}
	if !status.Configured || !status.Enabled || status.Source != "environment" || status.DefaultChannelID != "CENV" {
		t.Fatalf("owner status = %+v", status)
	}
	if status.TeamID != "T1" || status.BotUserID != "UBOT" {
		t.Fatalf("owner identity = %q/%q", status.TeamID, status.BotUserID)
	}
	if status.BotTokenMasked == "" || strings.Contains(status.BotTokenMasked, "env-owner-token") {
		t.Fatalf("owner bot mask = %q", status.BotTokenMasked)
	}
	cfg, err := svc.configForUser(ctx, 1)
	if err != nil || cfg.BotToken != "xoxb-env-owner-token" || cfg.AppToken != "xapp-env-owner-token" {
		t.Fatalf("configForUser(1) = %+v err=%v", cfg, err)
	}
	channel, err := svc.DefaultChannelForUser(ctx, 1)
	if err != nil || channel != "CENV" {
		t.Fatalf("DefaultChannelForUser(1) = %q err=%v", channel, err)
	}
}

func TestSlackSettingsServicePartialTokenUpdateKeepsStoredToken(t *testing.T) {
	server := newSlackAPITestServer(t)
	store := newFakeSlackSettingsStore(1)
	svc := NewSlackSettingsService(store, config.Config{Slack: config.SlackConfig{
		ConfigSecret: "test-slack-secret",
		APIBaseURL:   server.URL,
	}})
	ctx := context.Background()
	if _, err := svc.SaveForUser(ctx, 2, SlackSettingsInput{
		BotToken:         "xoxb-initial-bot-token",
		AppToken:         "xapp-initial-app-token",
		DefaultChannelID: slackStringPtr("C2"),
	}); err != nil {
		t.Fatalf("SaveForUser initial: %v", err)
	}
	initial, err := store.GetSlackUserSettings(ctx, 2)
	if err != nil {
		t.Fatalf("GetSlackUserSettings initial: %v", err)
	}

	// 不传 DefaultChannelID 时保留已有默认频道
	if _, err := svc.SaveForUser(ctx, 2, SlackSettingsInput{
		AppToken: "xapp-rotated-app-token",
	}); err != nil {
		t.Fatalf("SaveForUser rotate app token: %v", err)
	}
	rotatedApp, err := store.GetSlackUserSettings(ctx, 2)
	if err != nil {
		t.Fatalf("GetSlackUserSettings rotated app: %v", err)
	}
	if rotatedApp.DefaultChannelID != "C2" {
		t.Fatalf("omitting DefaultChannelID cleared stored channel: got %q", rotatedApp.DefaultChannelID)
	}
	if rotatedApp.BotTokenCiphertext != initial.BotTokenCiphertext {
		t.Fatal("rotating app token overwrote stored bot token")
	}
	if plain, err := svc.codec.Open(rotatedApp.AppTokenCiphertext); err != nil || plain != "xapp-rotated-app-token" {
		t.Fatalf("decrypt rotated app token = %q err=%v", plain, err)
	}

	// 仅改 enabled 时保留默认频道与凭据不变
	if _, err := svc.SaveForUser(ctx, 2, SlackSettingsInput{
		Enabled: slackBoolPtr(false),
	}); err != nil {
		t.Fatalf("SaveForUser toggle enabled: %v", err)
	}
	disabledRow, err := store.GetSlackUserSettings(ctx, 2)
	if err != nil {
		t.Fatalf("GetSlackUserSettings disabled: %v", err)
	}
	if disabledRow.Enabled || disabledRow.DefaultChannelID != "C2" || disabledRow.BotTokenCiphertext != initial.BotTokenCiphertext {
		t.Fatalf("toggle enabled mutated unrelated fields: %+v", disabledRow)
	}

	// 显式传空字符串时允许清空默认频道，且未传 enabled 时保持当前启停状态
	if _, err := svc.SaveForUser(ctx, 2, SlackSettingsInput{
		BotToken:         "xoxb-rotated-bot-token",
		DefaultChannelID: slackStringPtr(""),
	}); err != nil {
		t.Fatalf("SaveForUser rotate bot token: %v", err)
	}
	rotatedBot, err := store.GetSlackUserSettings(ctx, 2)
	if err != nil {
		t.Fatalf("GetSlackUserSettings rotated bot: %v", err)
	}
	if rotatedBot.Enabled || rotatedBot.DefaultChannelID != "" {
		t.Fatalf("explicit empty DefaultChannelID must clear channel and preserve disabled state, got %+v", rotatedBot)
	}
	if rotatedBot.AppTokenCiphertext != rotatedApp.AppTokenCiphertext {
		t.Fatal("rotating bot token overwrote stored app token")
	}
	if plain, err := svc.codec.Open(rotatedBot.BotTokenCiphertext); err != nil || plain != "xoxb-rotated-bot-token" {
		t.Fatalf("decrypt rotated bot token = %q err=%v", plain, err)
	}
}

func TestSlackSettingsServiceSocketSyncRecoversExitedRunner(t *testing.T) {
	store := newFakeSlackSettingsStore(0)
	svc := NewSlackSettingsService(store, config.Config{Slack: config.SlackConfig{
		ConfigSecret: "test-slack-secret",
	}})
	botCipher, _ := svc.codec.Seal("xoxb-user-token")
	appCipher, _ := svc.codec.Seal("xapp-user-token")
	store.users[2] = domain.SlackUserSettings{
		UserID:             2,
		Enabled:            true,
		BotTokenCiphertext: botCipher,
		AppTokenCiphertext: appCipher,
	}

	var launches atomic.Int32
	firstExit := make(chan struct{})
	secondStarted := make(chan struct{})
	svc.socketRunner = func(ctx context.Context, userID int64, cfg notifier.SlackConfig, _ SlackInboundHandler, _ *slog.Logger) {
		n := launches.Add(1)
		if n == 1 {
			// 第一次 runner 异常提前退出
			close(firstExit)
			return
		}
		if n == 2 {
			close(secondStarted)
		}
		<-ctx.Done()
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runners := map[int64]slackSocketEntry{}
	svc.syncSocketRunners(ctx, runners, nil, nil)
	select {
	case <-firstExit:
	case <-time.After(time.Second):
		t.Fatal("first runner did not start/exit")
	}
	// 等待 done 通道关闭
	select {
	case <-runners[2].done:
	case <-time.After(time.Second):
		t.Fatal("runner done channel not closed on exit")
	}

	// 下一次 sync 应自动拉起新的 runner
	svc.syncSocketRunners(ctx, runners, nil, nil)
	select {
	case <-secondStarted:
	case <-time.After(time.Second):
		t.Fatal("exited runner was not respawned on next sync")
	}
	// 稳态下再次 sync 不应重复拉起
	svc.syncSocketRunners(ctx, runners, nil, nil)
	if got := launches.Load(); got != 2 {
		t.Fatalf("steady-state sync launched unexpected runner count=%d, want 2", got)
	}
	for _, entry := range runners {
		entry.cancel()
	}
}
