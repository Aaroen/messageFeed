package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"messagefeed/internal/channel/slack"
	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
	"messagefeed/internal/observability"
)

type SlackSettingsStore interface {
	SlackSettings(context.Context) (domain.SlackSettings, error)
	SaveSlackSettings(context.Context, domain.SlackSettings) error
}

type SlackSettingsService struct {
	store   SlackSettingsStore
	initial config.SlackConfig
	codec   agentLLMConfigCodec
	canSave bool
}

type SlackSettingsInput struct {
	BotToken string `json:"bot_token"`
	AppToken string `json:"app_token"`
}

type SlackSettingsStatus struct {
	CanSave    bool   `json:"can_save"`
	Configured bool   `json:"configured"`
	TeamID     string `json:"team_id,omitempty"`
	BotUserID  string `json:"bot_user_id,omitempty"`
}

func NewSlackSettingsService(store SlackSettingsStore, cfg config.Config) *SlackSettingsService {
	secret := strings.TrimSpace(cfg.Slack.ConfigSecret)
	return &SlackSettingsService{
		store: store, initial: cfg.Slack, canSave: secret != "",
		codec: newAgentLLMConfigCodec("slack:" + secret),
	}
}

func (s *SlackSettingsService) Status(ctx context.Context) (SlackSettingsStatus, error) {
	settings, err := s.store.SlackSettings(ctx)
	status := SlackSettingsStatus{CanSave: s.canSave}
	if err == nil {
		status.Configured, status.TeamID, status.BotUserID = true, settings.TeamID, settings.BotUserID
		return status, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return status, err
	}
	if s.initial.SocketModeEnabled() {
		client, err := notifier.NewSlackClient(notifier.SlackConfig{BotToken: s.initial.BotToken, AppToken: s.initial.AppToken, APIBaseURL: s.initial.APIBaseURL})
		if err != nil {
			return status, err
		}
		identity, err := client.AuthTest(ctx)
		if err != nil {
			return status, fmt.Errorf("无法确认 Slack 机器人身份")
		}
		status.Configured, status.TeamID, status.BotUserID = true, identity.TeamID, identity.UserID
	}
	return status, nil
}

func (s *SlackSettingsService) Save(ctx context.Context, input SlackSettingsInput) (SlackSettingsStatus, error) {
	if !s.canSave {
		return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindInvalidInput, "未配置服务端加密密钥")
	}
	botToken, appToken := strings.TrimSpace(input.BotToken), strings.TrimSpace(input.AppToken)
	if !strings.HasPrefix(botToken, "xoxb-") || !strings.HasPrefix(appToken, "xapp-") || len(botToken) > 512 || len(appToken) > 512 {
		return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindInvalidInput, "请填写有效的 Bot Token 和 App Token")
	}
	client, err := notifier.NewSlackClient(notifier.SlackConfig{BotToken: botToken, AppToken: appToken})
	if err != nil {
		return SlackSettingsStatus{}, err
	}
	identity, err := client.AuthTest(ctx)
	if err != nil || identity.TeamID == "" || identity.UserID == "" {
		return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindInvalidInput, "无法验证 Bot Token，请检查 Slack 应用是否已安装到工作区")
	}
	socketURL, err := client.OpenSocketModeURL(ctx)
	if err != nil || !validSlackSocketURL(socketURL) {
		return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindInvalidInput, "无法验证 App Token，请确认已开启 Socket Mode 并授予 connections:write")
	}
	botCipher, err := s.codec.Seal(botToken)
	if err != nil {
		return SlackSettingsStatus{}, err
	}
	appCipher, err := s.codec.Seal(appToken)
	if err != nil {
		return SlackSettingsStatus{}, err
	}
	if err := s.store.SaveSlackSettings(ctx, domain.SlackSettings{BotTokenCiphertext: botCipher, AppTokenCiphertext: appCipher, TeamID: identity.TeamID, BotUserID: identity.UserID}); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindConflict, "更新凭据时请使用同一工作区和机器人")
		}
		return SlackSettingsStatus{}, err
	}
	return SlackSettingsStatus{CanSave: true, Configured: true, TeamID: identity.TeamID, BotUserID: identity.UserID}, nil
}

func slackSettingsError(kind domain.ErrorKind, message string) error {
	return domain.NewAppError(kind, "slack_settings_invalid", message, "service.slack.settings.save", false, nil)
}

func validSlackSocketURL(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	return err == nil && parsed.Scheme == "wss" && strings.HasSuffix(parsed.Hostname(), ".slack.com")
}

func (s *SlackSettingsService) clientConfig(ctx context.Context) (notifier.SlackConfig, error) {
	settings, err := s.store.SlackSettings(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return notifier.SlackConfig{BotToken: s.initial.BotToken, AppToken: s.initial.AppToken, APIBaseURL: s.initial.APIBaseURL}, nil
	}
	if err != nil {
		return notifier.SlackConfig{}, err
	}
	if !s.canSave {
		return notifier.SlackConfig{}, fmt.Errorf("slack settings encryption key is unavailable")
	}
	botToken, err := s.codec.Open(settings.BotTokenCiphertext)
	if err != nil {
		return notifier.SlackConfig{}, err
	}
	appToken, err := s.codec.Open(settings.AppTokenCiphertext)
	return notifier.SlackConfig{BotToken: botToken, AppToken: appToken}, err
}

func (s *SlackSettingsService) resolveClient(ctx context.Context) (*notifier.SlackClient, error) {
	if s == nil {
		return nil, domain.NewAppError(domain.ErrorKindUnavailable, "slack_settings_unavailable", "slack settings service is unavailable", "service.slack.resolve_client", true, nil)
	}
	settings, err := s.clientConfig(ctx)
	if err != nil {
		return nil, err
	}
	return notifier.NewSlackClient(settings)
}

func (s *SlackSettingsService) DownloadFile(ctx context.Context, rawURL string, maxBytes int64) ([]byte, string, error) {
	client, err := s.resolveClient(ctx)
	if err != nil {
		return nil, "", err
	}
	return client.DownloadFile(ctx, rawURL, maxBytes)
}

func (s *SlackSettingsService) PostMessage(ctx context.Context, message notifier.SlackMessage) (notifier.SlackSendResult, error) {
	client, err := s.resolveClient(ctx)
	if err != nil {
		return notifier.SlackSendResult{}, err
	}
	return client.PostMessage(ctx, message)
}

func (s *SlackSettingsService) UpdateMessage(ctx context.Context, message notifier.SlackUpdateMessage) (notifier.SlackSendResult, error) {
	client, err := s.resolveClient(ctx)
	if err != nil {
		return notifier.SlackSendResult{}, err
	}
	return client.UpdateMessage(ctx, message)
}

func (s *SlackSettingsService) DeleteMessage(ctx context.Context, channel, ts string) error {
	client, err := s.resolveClient(ctx)
	if err != nil {
		return err
	}
	return client.DeleteMessage(ctx, channel, ts)
}

func (s *SlackSettingsService) AddReaction(ctx context.Context, channel, ts, name string) error {
	client, err := s.resolveClient(ctx)
	if err != nil {
		return err
	}
	return client.AddReaction(ctx, channel, ts, name)
}

func (s *SlackSettingsService) ListChannels(ctx context.Context, types string, limit int) ([]notifier.SlackChannelInfo, error) {
	client, err := s.resolveClient(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListChannels(ctx, types, limit)
}

func (s *SlackSettingsService) GetChannelHistory(ctx context.Context, channel string, limit int, oldest, latest string) ([]notifier.SlackHistoryMessage, error) {
	client, err := s.resolveClient(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetChannelHistory(ctx, channel, limit, oldest, latest)
}

func (s *SlackSettingsService) GetThreadReplies(ctx context.Context, channel, ts string, limit int) ([]notifier.SlackHistoryMessage, error) {
	client, err := s.resolveClient(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetThreadReplies(ctx, channel, ts, limit)
}

func (s *SlackSettingsService) UploadFile(ctx context.Context, upload notifier.SlackFileUpload) (notifier.SlackFileUploadResult, error) {
	client, err := s.resolveClient(ctx)
	if err != nil {
		return notifier.SlackFileUploadResult{}, err
	}
	return client.UploadFile(ctx, upload)
}

func (s *SlackSettingsService) RunSocket(ctx context.Context, handler slack.InboundEventHandler, logger *slog.Logger) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var active notifier.SlackConfig
	var stop func()
	stopSocket := func() {
		if stop != nil {
			stop()
			stop = nil
		}
	}
	defer stopSocket()
	for {
		loadCtx, cancelLoad := context.WithTimeout(ctx, 5*time.Second)
		settings, err := s.clientConfig(loadCtx)
		cancelLoad()
		if err != nil {
			if ctx.Err() == nil {
				logger.Warn("读取 Slack 配置失败", "error", err)
			}
		} else if settings.BotToken != active.BotToken || settings.AppToken != active.AppToken {
			stopSocket()
			if settings.BotToken != "" && settings.AppToken != "" {
				client, err := notifier.NewSlackClient(settings)
				if err != nil {
					logger.Warn("初始化 Slack 连接失败", "error", err)
				} else {
					socketCtx, cancelSocket := context.WithCancel(ctx)
					done := make(chan struct{})
					stop = func() {
						cancelSocket()
						<-done
					}
					runner := slack.NewSocketModeRunner(client, handler, slack.WithSocketModeLogger(logger))
					observability.SafeGo(logger, "service.slack.socket_mode", func() {
						defer close(done)
						_ = runner.Run(socketCtx)
					})
				}
			}
			active = settings
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
