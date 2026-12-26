package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"messagefeed/internal/channel/slack"
	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

const slackSocketSyncInterval = 30 * time.Second

// SlackInboundHandler 是带连接归属用户的 Slack 入站回调。
type SlackInboundHandler func(ctx context.Context, ownerUserID int64, event slack.InboundEvent) error

// slackSocketRunner 运行单个用户的 Socket Mode 长连接，测试可替换。
type slackSocketRunner func(ctx context.Context, userID int64, cfg notifier.SlackConfig, handler SlackInboundHandler, logger *slog.Logger)

type SlackSettingsStore interface {
	SlackSettings(context.Context) (domain.SlackSettings, error)
	SaveSlackSettings(context.Context, domain.SlackSettings) error
	GetSlackUserSettings(context.Context, int64) (domain.SlackUserSettings, error)
	ListActiveSlackUserSettings(context.Context) ([]domain.SlackUserSettings, error)
	SaveSlackUserSettings(context.Context, domain.SlackUserSettings) error
	DeleteSlackUserSettings(context.Context, int64) error
	SlackOwnerUserID(context.Context) (int64, error)
}

type SlackSettingsService struct {
	store        SlackSettingsStore
	initial      config.SlackConfig
	codec        agentLLMConfigCodec
	canSave      bool
	syncCh       chan struct{}
	socketRunner slackSocketRunner
}

type SlackSettingsInput struct {
	BotToken         string  `json:"bot_token"`
	AppToken         string  `json:"app_token"`
	DefaultChannelID *string `json:"default_channel_id"`
	Enabled          *bool   `json:"enabled"`
}

type SlackSettingsStatus struct {
	CanSave          bool   `json:"can_save"`
	Configured       bool   `json:"configured"`
	Enabled          bool   `json:"enabled"`
	TeamID           string `json:"team_id,omitempty"`
	BotUserID        string `json:"bot_user_id,omitempty"`
	DefaultChannelID string `json:"default_channel_id,omitempty"`
	BotTokenMasked   string `json:"bot_token_masked,omitempty"`
	AppTokenMasked   string `json:"app_token_masked,omitempty"`
	Source           string `json:"source,omitempty"`
}

func NewSlackSettingsService(store SlackSettingsStore, cfg config.Config) *SlackSettingsService {
	secret := strings.TrimSpace(cfg.Slack.ConfigSecret)
	svc := &SlackSettingsService{
		store:   store,
		initial: cfg.Slack,
		canSave: secret != "",
		codec:   newAgentLLMConfigCodec("slack:" + secret),
		syncCh:  make(chan struct{}, 1),
	}
	svc.socketRunner = svc.runUserSocket
	return svc
}

func (s *SlackSettingsService) notifyReload() {
	if s == nil || s.syncCh == nil {
		return
	}
	select {
	case s.syncCh <- struct{}{}:
	default:
	}
}

func slackSettingsError(kind domain.ErrorKind, message string) error {
	return domain.NewAppError(kind, "slack_settings_invalid", message, "service.slack.settings.save", false, nil)
}

func slackUserNotConfiguredError() error {
	return domain.NewAppError(domain.ErrorKindInvalidInput, "slack_user_not_configured", "当前用户尚未配置 Slack 通道，请在设置中填写自己的 Bot Token 与 App Token", "service.slack.client_for_user", false, nil)
}

func slackUserDisabledError() error {
	return domain.NewAppError(domain.ErrorKindInvalidInput, "slack_user_disabled", "当前用户的 Slack 通道已停用，请先在设置中启用", "service.slack.client_for_user", false, nil)
}

func validSlackSocketURL(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	return err == nil && parsed.Scheme == "wss" && strings.HasSuffix(parsed.Hostname(), ".slack.com")
}

func maskSlackSecret(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) <= 8 {
		return "••••"
	}
	return string(runes[:5]) + "••••" + string(runes[len(runes)-4:])
}

func (s *SlackSettingsService) maskCipher(ciphertext string) string {
	if s == nil || !s.canSave || strings.TrimSpace(ciphertext) == "" {
		return ""
	}
	plaintext, err := s.codec.Open(ciphertext)
	if err != nil {
		return ""
	}
	return maskSlackSecret(plaintext)
}

func (s *SlackSettingsService) isOwnerUser(ctx context.Context, userID int64) bool {
	if s == nil || s.store == nil || userID < 1 {
		return false
	}
	ownerID, err := s.store.SlackOwnerUserID(ctx)
	if err != nil {
		return false
	}
	return ownerID > 0 && ownerID == userID
}

func (s *SlackSettingsService) StatusForUser(ctx context.Context, userID int64) (SlackSettingsStatus, error) {
	status := SlackSettingsStatus{}
	if s == nil || s.store == nil || userID < 1 {
		return status, domain.NewAppError(domain.ErrorKindUnavailable, "slack_settings_unavailable", "slack settings service is unavailable", "service.slack.status_for_user", true, nil)
	}
	status.CanSave = s.canSave
	settings, err := s.store.GetSlackUserSettings(ctx, userID)
	if err == nil {
		status.Configured, status.Enabled = true, settings.Enabled
		status.TeamID, status.BotUserID = settings.TeamID, settings.BotUserID
		status.DefaultChannelID = settings.DefaultChannelID
		status.BotTokenMasked = s.maskCipher(settings.BotTokenCiphertext)
		status.AppTokenMasked = s.maskCipher(settings.AppTokenCiphertext)
		status.Source = "user"
		return status, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return status, err
	}
	if s.isOwnerUser(ctx, userID) && s.initial.SocketModeEnabled() {
		client, clientErr := notifier.NewSlackClient(notifier.SlackConfig{BotToken: s.initial.BotToken, AppToken: s.initial.AppToken, APIBaseURL: s.initial.APIBaseURL})
		if clientErr != nil {
			return status, clientErr
		}
		identity, authErr := client.AuthTest(ctx)
		if authErr != nil {
			return status, errors.New("无法确认 Slack 机器人身份")
		}
		status.Configured, status.Enabled = true, true
		status.TeamID, status.BotUserID = identity.TeamID, identity.UserID
		status.DefaultChannelID = strings.TrimSpace(s.initial.DefaultChannelID)
		status.BotTokenMasked = maskSlackSecret(s.initial.BotToken)
		status.AppTokenMasked = maskSlackSecret(s.initial.AppToken)
		status.Source = "environment"
	}
	return status, nil
}

func (s *SlackSettingsService) SaveForUser(ctx context.Context, userID int64, input SlackSettingsInput) (SlackSettingsStatus, error) {
	if s == nil || s.store == nil || userID < 1 {
		return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindInvalidInput, "无效的用户 ID")
	}
	if !s.canSave {
		return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindInvalidInput, "未配置服务端加密密钥")
	}
	existing, existingErr := s.store.GetSlackUserSettings(ctx, userID)
	if existingErr != nil && !errors.Is(existingErr, domain.ErrNotFound) {
		return SlackSettingsStatus{}, existingErr
	}
	hasExisting := existingErr == nil
	botToken, appToken := strings.TrimSpace(input.BotToken), strings.TrimSpace(input.AppToken)
	defaultChannel := ""
	if hasExisting {
		defaultChannel = strings.TrimSpace(existing.DefaultChannelID)
	}
	if input.DefaultChannelID != nil {
		defaultChannel = strings.TrimSpace(*input.DefaultChannelID)
	}
	enabled := true
	if hasExisting {
		enabled = existing.Enabled
	}
	if input.Enabled != nil {
		enabled = *input.Enabled
	}

	settings := domain.SlackUserSettings{UserID: userID, Enabled: enabled, DefaultChannelID: defaultChannel}
	if botToken == "" && appToken == "" {
		// 仅更新启用状态与默认频道，凭据保持原值。
		if !hasExisting || strings.TrimSpace(existing.BotTokenCiphertext) == "" || strings.TrimSpace(existing.AppTokenCiphertext) == "" {
			return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindInvalidInput, "请填写有效的 Bot Token 和 App Token")
		}
		settings.BotTokenCiphertext = existing.BotTokenCiphertext
		settings.AppTokenCiphertext = existing.AppTokenCiphertext
		settings.TeamID, settings.BotUserID = existing.TeamID, existing.BotUserID
		if err := s.store.SaveSlackUserSettings(ctx, settings); err != nil {
			return SlackSettingsStatus{}, err
		}
		s.notifyReload()
		return s.StatusForUser(ctx, userID)
	}

	effectiveBotToken := botToken
	botCipher := ""
	if botToken == "" {
		if !hasExisting || strings.TrimSpace(existing.BotTokenCiphertext) == "" {
			return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindInvalidInput, "请填写有效的 Bot Token 和 App Token")
		}
		decoded, openErr := s.codec.Open(existing.BotTokenCiphertext)
		if openErr != nil {
			return SlackSettingsStatus{}, openErr
		}
		effectiveBotToken = decoded
		botCipher = existing.BotTokenCiphertext
	} else if !strings.HasPrefix(botToken, "xoxb-") || len(botToken) > 512 {
		return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindInvalidInput, "请填写有效的 Bot Token 和 App Token")
	}
	effectiveAppToken := appToken
	appCipher := ""
	if appToken == "" {
		if !hasExisting || strings.TrimSpace(existing.AppTokenCiphertext) == "" {
			return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindInvalidInput, "请填写有效的 Bot Token 和 App Token")
		}
		decoded, openErr := s.codec.Open(existing.AppTokenCiphertext)
		if openErr != nil {
			return SlackSettingsStatus{}, openErr
		}
		effectiveAppToken = decoded
		appCipher = existing.AppTokenCiphertext
	} else if !strings.HasPrefix(appToken, "xapp-") || len(appToken) > 512 {
		return SlackSettingsStatus{}, slackSettingsError(domain.ErrorKindInvalidInput, "请填写有效的 Bot Token 和 App Token")
	}

	client, err := notifier.NewSlackClient(notifier.SlackConfig{BotToken: effectiveBotToken, AppToken: effectiveAppToken, APIBaseURL: s.initial.APIBaseURL})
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
	if botToken != "" {
		botCipher, err = s.codec.Seal(botToken)
		if err != nil {
			return SlackSettingsStatus{}, err
		}
	}
	if appToken != "" {
		appCipher, err = s.codec.Seal(appToken)
		if err != nil {
			return SlackSettingsStatus{}, err
		}
	}
	settings.BotTokenCiphertext = botCipher
	settings.AppTokenCiphertext = appCipher
	settings.TeamID, settings.BotUserID = identity.TeamID, identity.UserID
	if err := s.store.SaveSlackUserSettings(ctx, settings); err != nil {
		return SlackSettingsStatus{}, err
	}
	s.notifyReload()
	return s.StatusForUser(ctx, userID)
}

func (s *SlackSettingsService) DeleteForUser(ctx context.Context, userID int64) error {
	if s == nil || s.store == nil || userID < 1 {
		return slackSettingsError(domain.ErrorKindInvalidInput, "无效的用户 ID")
	}
	if err := s.store.DeleteSlackUserSettings(ctx, userID); err != nil {
		return err
	}
	s.notifyReload()
	return nil
}

func (s *SlackSettingsService) TestForUser(ctx context.Context, userID int64) (SlackSettingsStatus, error) {
	client, err := s.ClientForUser(ctx, userID)
	if err != nil {
		return SlackSettingsStatus{}, err
	}
	identity, err := client.AuthTest(ctx)
	if err != nil {
		return SlackSettingsStatus{}, err
	}
	status, statusErr := s.StatusForUser(ctx, userID)
	if statusErr != nil {
		return SlackSettingsStatus{}, statusErr
	}
	status.Configured = true
	if identity.TeamID != "" {
		status.TeamID = identity.TeamID
	}
	if identity.UserID != "" {
		status.BotUserID = identity.UserID
	}
	return status, nil
}

// configForUser 按用户解析 Slack 凭据：优先该用户自己的加密配置，仅 owner 允许环境变量兜底。
func (s *SlackSettingsService) configForUser(ctx context.Context, userID int64) (notifier.SlackConfig, error) {
	if s == nil || s.store == nil {
		return notifier.SlackConfig{}, domain.NewAppError(domain.ErrorKindUnavailable, "slack_settings_unavailable", "slack settings service is unavailable", "service.slack.config_for_user", true, nil)
	}
	if userID <= 0 {
		ownerID, err := s.store.SlackOwnerUserID(ctx)
		if err != nil {
			// 系统告警等内部场景无法解析 owner 时回退环境变量。
			if strings.TrimSpace(s.initial.BotToken) != "" {
				return notifier.SlackConfig{BotToken: s.initial.BotToken, AppToken: s.initial.AppToken, APIBaseURL: s.initial.APIBaseURL}, nil
			}
			return notifier.SlackConfig{}, slackUserNotConfiguredError()
		}
		userID = ownerID
	}
	settings, err := s.store.GetSlackUserSettings(ctx, userID)
	if err == nil {
		if !settings.Enabled {
			return notifier.SlackConfig{}, slackUserDisabledError()
		}
		if strings.TrimSpace(settings.BotTokenCiphertext) == "" {
			return notifier.SlackConfig{}, slackUserNotConfiguredError()
		}
		if !s.canSave {
			return notifier.SlackConfig{}, errors.New("slack settings encryption key is unavailable")
		}
		botToken, openErr := s.codec.Open(settings.BotTokenCiphertext)
		if openErr != nil {
			return notifier.SlackConfig{}, openErr
		}
		var appToken string
		if strings.TrimSpace(settings.AppTokenCiphertext) != "" {
			appToken, openErr = s.codec.Open(settings.AppTokenCiphertext)
			if openErr != nil {
				return notifier.SlackConfig{}, openErr
			}
		}
		return notifier.SlackConfig{BotToken: botToken, AppToken: appToken, APIBaseURL: s.initial.APIBaseURL}, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return notifier.SlackConfig{}, err
	}
	// 数据库无记录时仅 owner 可使用环境变量兜底，普通用户不得借用。
	if s.isOwnerUser(ctx, userID) && strings.TrimSpace(s.initial.BotToken) != "" {
		return notifier.SlackConfig{BotToken: s.initial.BotToken, AppToken: s.initial.AppToken, APIBaseURL: s.initial.APIBaseURL}, nil
	}
	return notifier.SlackConfig{}, slackUserNotConfiguredError()
}

func (s *SlackSettingsService) ClientForUser(ctx context.Context, userID int64) (*notifier.SlackClient, error) {
	cfg, err := s.configForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	return notifier.NewSlackClient(cfg)
}

// HasEnabledUserSlackConfig 返回用户是否在 slack_user_settings 中启用了个人独立 Slack App 凭据。
func (s *SlackSettingsService) HasEnabledUserSlackConfig(ctx context.Context, userID int64) (bool, error) {
	if s == nil || s.store == nil || userID < 1 {
		return false, nil
	}
	settings, err := s.store.GetSlackUserSettings(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return settings.Enabled && strings.TrimSpace(settings.BotTokenCiphertext) != "", nil
}

// DefaultChannelForUser 返回用户自己的默认 Slack 频道；owner 可回退环境变量默认频道。
func (s *SlackSettingsService) DefaultChannelForUser(ctx context.Context, userID int64) (string, error) {
	if s == nil || s.store == nil {
		return "", nil
	}
	if userID <= 0 {
		ownerID, err := s.store.SlackOwnerUserID(ctx)
		if err != nil {
			return strings.TrimSpace(s.initial.DefaultChannelID), nil
		}
		userID = ownerID
	}
	settings, err := s.store.GetSlackUserSettings(ctx, userID)
	if err == nil {
		if !settings.Enabled {
			return "", nil
		}
		if channel := strings.TrimSpace(settings.DefaultChannelID); channel != "" {
			return channel, nil
		}
		if s.isOwnerUser(ctx, userID) {
			return strings.TrimSpace(s.initial.DefaultChannelID), nil
		}
		return "", nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return "", err
	}
	if s.isOwnerUser(ctx, userID) {
		return strings.TrimSpace(s.initial.DefaultChannelID), nil
	}
	return "", nil
}

func (s *SlackSettingsService) DownloadFile(ctx context.Context, userID int64, rawURL string, maxBytes int64) ([]byte, string, error) {
	client, err := s.ClientForUser(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	return client.DownloadFile(ctx, rawURL, maxBytes)
}

func (s *SlackSettingsService) PostMessage(ctx context.Context, userID int64, message notifier.SlackMessage) (notifier.SlackSendResult, error) {
	client, err := s.ClientForUser(ctx, userID)
	if err != nil {
		return notifier.SlackSendResult{}, err
	}
	return client.PostMessage(ctx, message)
}

func (s *SlackSettingsService) UpdateMessage(ctx context.Context, userID int64, message notifier.SlackUpdateMessage) (notifier.SlackSendResult, error) {
	client, err := s.ClientForUser(ctx, userID)
	if err != nil {
		return notifier.SlackSendResult{}, err
	}
	return client.UpdateMessage(ctx, message)
}

func (s *SlackSettingsService) DeleteMessage(ctx context.Context, userID int64, channel, ts string) error {
	client, err := s.ClientForUser(ctx, userID)
	if err != nil {
		return err
	}
	return client.DeleteMessage(ctx, channel, ts)
}

func (s *SlackSettingsService) AddReaction(ctx context.Context, userID int64, channel, ts, name string) error {
	client, err := s.ClientForUser(ctx, userID)
	if err != nil {
		return err
	}
	return client.AddReaction(ctx, channel, ts, name)
}

func (s *SlackSettingsService) ListChannels(ctx context.Context, userID int64, types string, limit int) ([]notifier.SlackChannelInfo, error) {
	client, err := s.ClientForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	return client.ListChannels(ctx, types, limit)
}

func (s *SlackSettingsService) GetChannelHistory(ctx context.Context, userID int64, channel string, limit int, oldest, latest string) ([]notifier.SlackHistoryMessage, error) {
	client, err := s.ClientForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	return client.GetChannelHistory(ctx, channel, limit, oldest, latest)
}

func (s *SlackSettingsService) GetThreadReplies(ctx context.Context, userID int64, channel, ts string, limit int) ([]notifier.SlackHistoryMessage, error) {
	client, err := s.ClientForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	return client.GetThreadReplies(ctx, channel, ts, limit)
}

func (s *SlackSettingsService) UploadFile(ctx context.Context, userID int64, upload notifier.SlackFileUpload) (notifier.SlackFileUploadResult, error) {
	client, err := s.ClientForUser(ctx, userID)
	if err != nil {
		return notifier.SlackFileUploadResult{}, err
	}
	return client.UploadFile(ctx, upload)
}

// RunSocket 维护所有已启用用户的 Slack Socket Mode 长连接，配置变化后动态启停。
func (s *SlackSettingsService) RunSocket(ctx context.Context, handler SlackInboundHandler, logger *slog.Logger) {
	if s == nil || s.store == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	runners := map[int64]slackSocketEntry{}
	defer func() {
		for _, entry := range runners {
			entry.cancel()
		}
	}()

	s.syncSocketRunners(ctx, runners, handler, logger)
	ticker := time.NewTicker(slackSocketSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.syncCh:
			s.syncSocketRunners(ctx, runners, handler, logger)
		case <-ticker.C:
			s.syncSocketRunners(ctx, runners, handler, logger)
		}
	}
}

type slackSocketEntry struct {
	cancel      context.CancelFunc
	done        chan struct{}
	fingerprint string
}

func (e slackSocketEntry) exited() bool {
	if e.done == nil {
		return false
	}
	select {
	case <-e.done:
		return true
	default:
		return false
	}
}

type slackSocketTarget struct {
	fingerprint string
	loadConfig  func() (notifier.SlackConfig, error)
}

func slackSocketFingerprint(prefix, partA, partB string) string {
	sum := sha256.Sum256([]byte(prefix + "|" + strings.TrimSpace(partA) + "|" + strings.TrimSpace(partB)))
	return hex.EncodeToString(sum[:])
}

func (s *SlackSettingsService) desiredSocketTargets(ctx context.Context) (map[int64]slackSocketTarget, error) {
	rows, err := s.store.ListActiveSlackUserSettings(ctx)
	if err != nil {
		return nil, err
	}
	targets := make(map[int64]slackSocketTarget, len(rows))
	for _, row := range rows {
		if row.UserID < 1 || !row.Enabled || strings.TrimSpace(row.BotTokenCiphertext) == "" || strings.TrimSpace(row.AppTokenCiphertext) == "" {
			continue
		}
		if !s.canSave {
			continue
		}
		botCipher := strings.TrimSpace(row.BotTokenCiphertext)
		appCipher := strings.TrimSpace(row.AppTokenCiphertext)
		targets[row.UserID] = slackSocketTarget{
			// 仅用密文计算指纹，配置未变更的巡检周期零解密开销；轮换 Token 时 AES-GCM 随机 nonce 会改变密文指纹。
			fingerprint: slackSocketFingerprint("cipher", botCipher, appCipher),
			loadConfig: func() (notifier.SlackConfig, error) {
				botToken, openErr := s.codec.Open(botCipher)
				if openErr != nil {
					return notifier.SlackConfig{}, openErr
				}
				appToken, openErr := s.codec.Open(appCipher)
				if openErr != nil {
					return notifier.SlackConfig{}, openErr
				}
				return notifier.SlackConfig{BotToken: botToken, AppToken: appToken, APIBaseURL: s.initial.APIBaseURL}, nil
			},
		}
	}
	// owner 在数据库中没有记录时保留环境变量配置的 Socket Mode 连接。
	if s.initial.SocketModeEnabled() {
		ownerID, ownerErr := s.store.SlackOwnerUserID(ctx)
		if ownerErr == nil && ownerID > 0 {
			if _, exists := targets[ownerID]; !exists {
				if _, getErr := s.store.GetSlackUserSettings(ctx, ownerID); errors.Is(getErr, domain.ErrNotFound) {
					envCfg := notifier.SlackConfig{BotToken: s.initial.BotToken, AppToken: s.initial.AppToken, APIBaseURL: s.initial.APIBaseURL}
					targets[ownerID] = slackSocketTarget{
						fingerprint: slackSocketFingerprint("env", envCfg.BotToken, envCfg.AppToken),
						loadConfig: func() (notifier.SlackConfig, error) {
							return envCfg, nil
						},
					}
				}
			}
		}
	}
	return targets, nil
}

func (s *SlackSettingsService) syncSocketRunners(ctx context.Context, runners map[int64]slackSocketEntry, handler SlackInboundHandler, logger *slog.Logger) {
	if ctx.Err() != nil {
		return
	}
	desired, err := s.desiredSocketTargets(ctx)
	if err != nil {
		if logger != nil && ctx.Err() == nil {
			logger.Warn("slack socket list active settings failed", "error", err)
		}
		return
	}
	for userID, entry := range runners {
		target, ok := desired[userID]
		if !ok || entry.fingerprint != target.fingerprint || entry.exited() {
			entry.cancel()
			delete(runners, userID)
		}
	}
	for userID, target := range desired {
		if _, exists := runners[userID]; exists {
			continue
		}
		cfg, loadErr := target.loadConfig()
		if loadErr != nil {
			if logger != nil {
				logger.Warn("slack user token decrypt failed", "user_id", userID, "error", loadErr)
			}
			continue
		}
		socketCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		runners[userID] = slackSocketEntry{cancel: cancel, done: done, fingerprint: target.fingerprint}
		uid := userID
		runner := s.socketRunner
		if runner == nil {
			runner = s.runUserSocket
		}
		go func() {
			defer close(done)
			runner(socketCtx, uid, cfg, handler, logger)
		}()
	}
}

func (s *SlackSettingsService) runUserSocket(ctx context.Context, userID int64, cfg notifier.SlackConfig, handler SlackInboundHandler, logger *slog.Logger) {
	client, err := notifier.NewSlackClient(cfg)
	if err != nil {
		if logger != nil {
			logger.Warn("slack socket client init failed", "user_id", userID, "error", err)
		}
		return
	}
	runner := slack.NewSocketModeRunner(client, func(c context.Context, event slack.InboundEvent) error {
		if handler == nil {
			return nil
		}
		return handler(c, userID, event)
	}, slack.WithSocketModeLogger(logger))
	if runErr := runner.Run(ctx); runErr != nil && ctx.Err() == nil && logger != nil {
		logger.Warn("slack socket runner stopped", "user_id", userID, "error", runErr)
	}
}
