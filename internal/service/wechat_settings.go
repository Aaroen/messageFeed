package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	wechatchannel "messagefeed/internal/channel/wechat"
	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

const (
	wechatLoginSessionTTL    = 300 * time.Second
	wechatLoginPollTimeout   = 8 * time.Second
	wechatLoginWatchInterval = 1 * time.Second
	wechatLoginWatchSyncWait = 30 * time.Millisecond
	wechatLoginMaxRefreshes  = 3
	wechatBindWindowTTL      = 10 * time.Minute
	wechatTypingTicketTTL    = 9 * time.Minute
	wechatPollLockPrefix     = "wechat-ilink-poll:"
	wechatPollLockTTL        = 60 * time.Second
	wechatSeenRetainCount    = 2000
	wechatLedgerRetainWindow = 30 * 24 * time.Hour
	wechatQuoteRetainWindow  = 30 * 24 * time.Hour
	wechatPollerSyncInterval = 15 * time.Second
)

var ErrWeChatUnavailable = domain.NewAppError(domain.ErrorKindUnavailable, "wechat_ilink_unavailable", "个人微信渠道未启用或登录已失效", "service.wechat.send", false, nil)

var ErrWeChatNotBound = domain.NewAppError(domain.ErrorKindUnavailable, "wechat_not_bound", "当前账号尚未绑定个人微信", "service.wechat.send_proactive", false, ErrWeChatUnavailable)

var ErrWeChatUserInactive = domain.NewAppError(domain.ErrorKindForbidden, "wechat_user_inactive", "当前账号已停用，无法使用个人微信功能", "service.wechat.user", false, nil)

var ErrWeChatSendRejected = domain.NewAppError(domain.ErrorKindUnavailable, "wechat_send_rejected", "个人微信消息发送被通道拒绝", "service.wechat.send", true, nil)

func shouldFallbackWeChatToSlack(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrWeChatUnavailable) ||
		errors.Is(err, ErrWeChatNotBound) ||
		errors.Is(err, wechatchannel.ErrTokenExpired) ||
		errors.Is(err, ErrWeChatSendRejected) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "prepare failed") ||
		strings.Contains(lower, "ret=-2") ||
		strings.Contains(lower, "session timeout")
}

type wechatSendHealthStore interface {
	UpdateWeChatUserSendHealth(ctx context.Context, userID int64, lastErr string, errAt *time.Time, consecutiveFailures int, now time.Time) error
}

type WeChatSettingsStore interface {
	GetWeChatUserSettings(ctx context.Context, userID int64) (domain.WeChatUserSettings, error)
	ListActiveWeChatUserSettings(ctx context.Context) ([]domain.WeChatUserSettings, error)
	SaveWeChatUserSettings(ctx context.Context, settings domain.WeChatUserSettings) error
	UpdateWeChatUserPollState(ctx context.Context, userID int64, cursor string, status string, expiresAt *time.Time, pollAt *time.Time, pollErr string, now time.Time) error
	UpdateWeChatUserContextToken(ctx context.Context, userID int64, externalUserID string, ciphertext string, now time.Time) error
	ClearWeChatUserSettings(ctx context.Context, userID int64) error
	MarkWeChatMessageSeen(ctx context.Context, messageID string, now time.Time) (bool, error)
	UnmarkWeChatMessageSeen(ctx context.Context, messageID string) error
	PruneWeChatSeenMessages(ctx context.Context, keep int) error
	ReserveWeChatSendLedger(ctx context.Context, entry domain.WeChatSendLedgerEntry) (domain.WeChatSendLedgerEntry, bool, error)
	UpdateWeChatSendLedger(ctx context.Context, key, status, messageID string, now time.Time) error
	PruneWeChatSendLedger(ctx context.Context, cutoff time.Time) error
	UpsertWeChatQuote(ctx context.Context, entry domain.WeChatQuoteEntry) error
	FindWeChatQuote(ctx context.Context, messageID string, svrID string) (domain.WeChatQuoteEntry, error)
	PruneWeChatQuotes(ctx context.Context, cutoff time.Time) error
}

type WeChatAccountBinder interface {
	BindWeChatILinkAccount(ctx context.Context, userID int64, externalUserID string) (AuthBindingResponse, error)
	DisableWeChatILinkBinding(ctx context.Context, userID int64, externalUserID string) error
	IsUserActive(ctx context.Context, userID int64) (bool, error)
}

type AgentWeChatILinkSender interface {
	SendText(ctx context.Context, userID int64, toUserID string, idempotencyKey string, text string) (notifier.ChannelSendResult, int, error)
	SendProactive(ctx context.Context, userID int64, toUserID string, idempotencyKey string, text string) (notifier.ChannelSendResult, int, error)
	SendTyping(ctx context.Context, userID int64, toUserID string, start bool)
	DownloadInboundMedia(ctx context.Context, userID int64, item wechatchannel.RawMessageItem) ([]byte, string, error)
}

type WeChatInboundDispatch struct {
	UserID      int64
	Event       wechatchannel.InboundEvent
	QuotedText  string
	HasQuoteRef bool
}

type WeChatInboundHandler func(ctx context.Context, dispatch WeChatInboundDispatch) error

type wechatLoginSession struct {
	UserID     int64
	QRCode     string
	ImageURI   string
	VerifyURL  string
	NeedCode   bool
	Status     string
	Error      string
	Refreshes  int
	ExpiresAt  time.Time
	verifyCode string
	cancel     context.CancelFunc
	wake       chan struct{}
	stepDone   chan struct{}
	done       chan struct{}
}

type wechatBindWindowState struct {
	UserID    int64
	ExpiresAt time.Time
}

type wechatTypingCacheEntry struct {
	Ticket    string
	FetchedAt time.Time
}

type WeChatUserStatus struct {
	UserID                  int64  `json:"user_id,omitempty"`
	CanSave                 bool   `json:"can_save"`
	Configured              bool   `json:"configured"`
	Enabled                 bool   `json:"enabled"`
	Status                  string `json:"status"`
	OwnerUserID             int64  `json:"owner_user_id,omitempty"`
	OwnerExternalUserID     string `json:"owner_external_user_id,omitempty"`
	BotIDMasked             string `json:"bot_id_masked,omitempty"`
	ExternalUserID          string `json:"external_user_id,omitempty"`
	HasContextToken         bool   `json:"has_context_token"`
	LoginAt                 string `json:"login_at,omitempty"`
	TokenExpiresAt          string `json:"token_expires_at,omitempty"`
	LastPollAt              string `json:"last_poll_at,omitempty"`
	LastPollError           string `json:"last_poll_error,omitempty"`
	LastSendError           string `json:"last_send_error,omitempty"`
	LastSendErrorAt         string `json:"last_send_error_at,omitempty"`
	ConsecutiveSendFailures int    `json:"consecutive_send_failures"`
	SendHealthy             bool   `json:"send_healthy"`
	BindWindowOpen          bool   `json:"bind_window_open"`
	BindWindowExpiresAt     string `json:"bind_window_expires_at,omitempty"`
	Warning                 string `json:"warning,omitempty"`
}

type WeChatSettingsStatus = WeChatUserStatus

type WeChatLoginSessionResponse struct {
	State        string                `json:"state"`
	QRImageURI   string                `json:"qr_image_uri,omitempty"`
	VerifyURL    string                `json:"verify_url,omitempty"`
	NeedCode     bool                  `json:"need_code,omitempty"`
	ExpiresAt    string                `json:"expires_at,omitempty"`
	Error        string                `json:"error,omitempty"`
	StatusDetail *WeChatSettingsStatus `json:"status_detail,omitempty"`
}

type WeChatSettingsService struct {
	store        WeChatSettingsStore
	cfg          config.WeChatConfig
	codec        agentLLMConfigCodec
	canSave      bool
	client       *wechatchannel.Client
	slackSender  AgentSlackSender
	slackChannel string
	binder       WeChatAccountBinder
	locker       AgentSessionTaskLocker
	now          func() time.Time
	staleWindow  time.Duration

	reloadCh chan struct{}
	syncCh   chan struct{}

	loginMu       sync.Mutex
	loginSessions map[int64]*wechatLoginSession

	mu           sync.Mutex
	bindWindows  map[int64]*wechatBindWindowState
	typingCache  map[string]wechatTypingCacheEntry
	userWarnings map[int64]string
	lastAlertAt  map[int64]time.Time
	batchCount   int
}

type WeChatSettingsOption func(*WeChatSettingsService)

func WithWeChatClient(client *wechatchannel.Client) WeChatSettingsOption {
	return func(s *WeChatSettingsService) {
		if client != nil {
			s.client = client
		}
	}
}

func WithWeChatSlackAlerter(sender AgentSlackSender, defaultChannel string) WeChatSettingsOption {
	return func(s *WeChatSettingsService) {
		s.slackSender = sender
		s.slackChannel = strings.TrimSpace(defaultChannel)
	}
}

func WithWeChatAccountBinder(binder WeChatAccountBinder) WeChatSettingsOption {
	return func(s *WeChatSettingsService) {
		s.binder = binder
	}
}

func WithWeChatTaskLocker(locker AgentSessionTaskLocker) WeChatSettingsOption {
	return func(s *WeChatSettingsService) {
		s.locker = locker
	}
}

func WithWeChatNow(now func() time.Time) WeChatSettingsOption {
	return func(s *WeChatSettingsService) {
		if now != nil {
			s.now = now
		}
	}
}

func WithWeChatStaleWindow(window time.Duration) WeChatSettingsOption {
	return func(s *WeChatSettingsService) {
		if window > 0 {
			s.staleWindow = window
		}
	}
}

func NewWeChatSettingsService(store WeChatSettingsStore, cfg config.Config, opts ...WeChatSettingsOption) *WeChatSettingsService {
	secret := strings.TrimSpace(cfg.WeChat.ConfigSecret)
	var codec agentLLMConfigCodec
	if secret != "" {
		codec = newAgentLLMConfigCodec("wechat_ilink:" + secret)
	}
	mediaMax := cfg.WeChat.MediaMaxBytes
	if mediaMax <= 0 {
		mediaMax = wechatchannel.DefaultMediaMaxBytes
	}
	cfg.WeChat.MediaMaxBytes = mediaMax

	svc := &WeChatSettingsService{
		store:         store,
		cfg:           cfg.WeChat,
		codec:         codec,
		canSave:       secret != "",
		client:        wechatchannel.NewClient(wechatchannel.ClientOptions{BaseURL: cfg.WeChat.BaseURL, CDNBaseURL: cfg.WeChat.CDNBaseURL}),
		now:           time.Now,
		staleWindow:   wechatchannel.DefaultTokenStaleTime,
		reloadCh:      make(chan struct{}, 1),
		syncCh:        make(chan struct{}, 1),
		loginSessions: map[int64]*wechatLoginSession{},
		bindWindows:   map[int64]*wechatBindWindowState{},
		typingCache:   map[string]wechatTypingCacheEntry{},
		userWarnings:  map[int64]string{},
		lastAlertAt:   map[int64]time.Time{},
	}
	for _, opt := range opts {
		opt(svc)
	}
	return svc
}

func (s *WeChatSettingsService) notifyReload() {
	if s == nil {
		return
	}
	select {
	case s.reloadCh <- struct{}{}:
	default:
	}
	select {
	case s.syncCh <- struct{}{}:
	default:
	}
}

func (s *WeChatSettingsService) waitSignal(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-s.reloadCh:
	case <-time.After(30 * time.Second):
	}
}

func (s *WeChatSettingsService) ensureUserActive(ctx context.Context, userID int64) error {
	if s == nil || s.binder == nil || userID < 1 {
		return nil
	}
	active, err := s.binder.IsUserActive(ctx, userID)
	if err != nil {
		return err
	}
	if !active {
		return ErrWeChatUserInactive
	}
	return nil
}

func formatOptionalWeChatTime(value *time.Time) string {
	if value == nil || value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}

func weChatBindWindowExpiry(settings *domain.WeChatUserSettings, now time.Time) (time.Time, bool) {
	if settings == nil || settings.Status != domain.WeChatStatusWaitingBind || strings.TrimSpace(settings.ExternalUserID) != "" || settings.LoginAt == nil {
		return time.Time{}, false
	}
	expiresAt := settings.LoginAt.Add(wechatBindWindowTTL)
	if !now.Before(expiresAt) {
		return time.Time{}, false
	}
	return expiresAt, true
}

func (s *WeChatSettingsService) UserStatus(ctx context.Context, userID int64) (WeChatUserStatus, error) {
	status := WeChatUserStatus{UserID: userID, Status: domain.WeChatStatusUnconfigured}
	if s == nil || s.store == nil {
		return status, nil
	}
	status.CanSave = s.canSave
	if userID < 1 {
		return status, fmt.Errorf("%w: user_id required", domain.ErrInvalidInput)
	}
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return status, err
	}
	if err == nil {
		status.Configured = strings.TrimSpace(settings.BotTokenCiphertext) != ""
		status.Enabled = settings.Enabled
		if strings.TrimSpace(settings.Status) != "" {
			status.Status = settings.Status
		} else if !status.Configured {
			status.Status = domain.WeChatStatusUnconfigured
		}
		status.OwnerUserID = userID
		status.ExternalUserID = settings.ExternalUserID
		status.OwnerExternalUserID = settings.ExternalUserID
		status.HasContextToken = strings.TrimSpace(settings.ContextTokenCiphertext) != ""
		if settings.BotID != "" {
			status.BotIDMasked = maskBotID(settings.BotID)
		}
		status.LoginAt = formatOptionalWeChatTime(settings.LoginAt)
		status.TokenExpiresAt = formatOptionalWeChatTime(settings.TokenExpiresAt)
		status.LastPollAt = formatOptionalWeChatTime(settings.LastPollAt)
		status.LastPollError = settings.LastPollError
		status.LastSendError = settings.LastSendError
		status.LastSendErrorAt = formatOptionalWeChatTime(settings.LastSendErrorAt)
		status.ConsecutiveSendFailures = settings.ConsecutiveSendFailures
		status.SendHealthy = status.Configured && status.Enabled &&
			status.Status == domain.WeChatStatusActive &&
			strings.TrimSpace(settings.ExternalUserID) != "" &&
			settings.ConsecutiveSendFailures < 3
	}
	now := s.now().UTC()
	s.mu.Lock()
	if win := s.bindWindows[userID]; win != nil && now.Before(win.ExpiresAt) {
		status.BindWindowOpen = true
		status.BindWindowExpiresAt = win.ExpiresAt.UTC().Format(time.RFC3339)
	}
	status.Warning = s.userWarnings[userID]
	s.mu.Unlock()
	if !status.BindWindowOpen {
		if expiresAt, ok := weChatBindWindowExpiry(&settings, now); ok {
			status.BindWindowOpen = true
			status.BindWindowExpiresAt = expiresAt.UTC().Format(time.RFC3339)
		}
	}
	return status, nil
}

func (s *WeChatSettingsService) StartLogin(ctx context.Context, userID int64) (WeChatLoginSessionResponse, error) {
	if userID < 1 {
		return WeChatLoginSessionResponse{}, fmt.Errorf("%w: user_id required", domain.ErrInvalidInput)
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return WeChatLoginSessionResponse{}, err
	}
	if !s.canSave {
		return WeChatLoginSessionResponse{}, domain.NewAppError(domain.ErrorKindInvalidInput, "wechat_config_secret_required", "未配置 WECHAT_CONFIG_SECRET，无法加密保存微信登录凭证", "service.wechat.start_login", false, nil)
	}
	qr, err := s.client.GetBotQRCode(ctx)
	if err != nil {
		return WeChatLoginSessionResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "wechat_qr_failed", "获取微信登录二维码失败: "+err.Error(), "service.wechat.start_login", true, err)
	}
	now := s.now().UTC()
	deadline := now.Add(wechatLoginSessionTTL)
	watchCtx, cancel := context.WithTimeout(context.Background(), wechatLoginSessionTTL)
	session := &wechatLoginSession{
		UserID:    userID,
		QRCode:    qr.QRCode,
		ImageURI:  qr.ImageDataURI,
		Status:    "wait",
		Refreshes: 0,
		ExpiresAt: deadline,
		cancel:    cancel,
		wake:      make(chan struct{}, 1),
		stepDone:  make(chan struct{}),
		done:      make(chan struct{}),
	}

	s.loginMu.Lock()
	if old := s.loginSessions[userID]; old != nil && old.cancel != nil {
		old.cancel()
	}
	s.loginSessions[userID] = session
	s.loginMu.Unlock()
	s.mu.Lock()
	delete(s.userWarnings, userID)
	s.mu.Unlock()

	go func() {
		defer close(session.done)
		defer cancel()
		s.watchLoginSession(watchCtx, userID, session)
	}()

	return WeChatLoginSessionResponse{
		State:      "wait",
		QRImageURI: qr.ImageDataURI,
		ExpiresAt:  deadline.Format(time.RFC3339),
	}, nil
}

func isWeChatLoginTerminalStatus(status string) bool {
	switch status {
	case "confirmed", "expired", "canceled", "timeout", "error":
		return true
	default:
		return false
	}
}

func weChatLoginResponseLocked(session *wechatLoginSession) WeChatLoginSessionResponse {
	return WeChatLoginSessionResponse{
		State:      session.Status,
		QRImageURI: session.ImageURI,
		VerifyURL:  session.VerifyURL,
		NeedCode:   session.NeedCode,
		ExpiresAt:  session.ExpiresAt.Format(time.RFC3339),
		Error:      session.Error,
	}
}

func (s *WeChatSettingsService) PollLoginStatus(ctx context.Context, userID int64, verifyCode string) (WeChatLoginSessionResponse, error) {
	if userID < 1 {
		return WeChatLoginSessionResponse{}, fmt.Errorf("%w: user_id required", domain.ErrInvalidInput)
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return WeChatLoginSessionResponse{State: "error", Error: err.Error()}, err
	}
	now := s.now().UTC()
	s.loginMu.Lock()
	session := s.loginSessions[userID]
	if session == nil {
		s.loginMu.Unlock()
		return WeChatLoginSessionResponse{State: "idle"}, nil
	}
	if code := strings.TrimSpace(verifyCode); code != "" {
		session.verifyCode = code
	}
	if now.After(session.ExpiresAt) && !isWeChatLoginTerminalStatus(session.Status) {
		session.Status = "timeout"
		session.Error = "登录超时，请重新发起扫码登录"
		if session.cancel != nil {
			session.cancel()
		}
	}
	resp := weChatLoginResponseLocked(session)
	var waitCh <-chan struct{}
	if !isWeChatLoginTerminalStatus(resp.State) && session.stepDone != nil {
		waitCh = session.stepDone
		select {
		case session.wake <- struct{}{}:
		default:
		}
	}
	s.loginMu.Unlock()

	if waitCh != nil {
		timer := time.NewTimer(wechatLoginWatchSyncWait)
		select {
		case <-waitCh:
			timer.Stop()
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
		s.loginMu.Lock()
		if current := s.loginSessions[userID]; current != nil {
			resp = weChatLoginResponseLocked(current)
		} else {
			resp = WeChatLoginSessionResponse{State: "idle"}
		}
		s.loginMu.Unlock()
	}
	if resp.State == "confirmed" {
		detail, err := s.UserStatus(ctx, userID)
		if err == nil {
			resp.StatusDetail = &detail
		}
	}
	return resp, nil
}

func waitWeChatLoginWatch(ctx context.Context, wake <-chan struct{}, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-wake:
		return true
	case <-timer.C:
		return true
	}
}

func (s *WeChatSettingsService) markLoginWatcherStep(session *wechatLoginSession) {
	s.loginMu.Lock()
	if session.stepDone != nil {
		close(session.stepDone)
		session.stepDone = make(chan struct{})
	}
	s.loginMu.Unlock()
}

func (s *WeChatSettingsService) finishLoginWatcher(session *wechatLoginSession) {
	s.loginMu.Lock()
	if session.stepDone != nil {
		close(session.stepDone)
		session.stepDone = nil
	}
	s.loginMu.Unlock()
}

func (s *WeChatSettingsService) watchLoginSession(ctx context.Context, userID int64, session *wechatLoginSession) {
	defer s.finishLoginWatcher(session)
	for {
		if ctx.Err() != nil {
			return
		}
		if s.watchLoginSessionStep(ctx, userID, session) {
			return
		}
		s.markLoginWatcherStep(session)
		if !waitWeChatLoginWatch(ctx, session.wake, wechatLoginWatchInterval) {
			return
		}
	}
}

func (s *WeChatSettingsService) watchLoginSessionStep(ctx context.Context, userID int64, session *wechatLoginSession) bool {
	s.loginMu.Lock()
	if s.loginSessions[userID] != session || isWeChatLoginTerminalStatus(session.Status) {
		s.loginMu.Unlock()
		return true
	}
	if s.now().UTC().After(session.ExpiresAt) {
		session.Status = "timeout"
		session.Error = "登录超时，请重新发起扫码登录"
		if session.cancel != nil {
			session.cancel()
		}
		s.loginMu.Unlock()
		return true
	}
	qrCode := session.QRCode
	verifyCode := session.verifyCode
	s.loginMu.Unlock()

	pollCtx, pollCancel := context.WithTimeout(ctx, wechatLoginPollTimeout)
	st, err := s.client.GetQRCodeStatus(pollCtx, qrCode, verifyCode)
	pollCancel()
	if ctx.Err() != nil {
		return true
	}
	if err != nil || strings.TrimSpace(st.Status) == "" {
		return false
	}

	switch st.Status {
	case "expired":
		s.loginMu.Lock()
		if s.loginSessions[userID] != session || isWeChatLoginTerminalStatus(session.Status) {
			s.loginMu.Unlock()
			return true
		}
		if session.Refreshes >= wechatLoginMaxRefreshes {
			session.Status = "expired"
			session.Error = "二维码多次过期，请重新扫码"
			s.loginMu.Unlock()
			return true
		}
		s.loginMu.Unlock()

		refreshCtx, refreshCancel := context.WithTimeout(ctx, wechatLoginPollTimeout)
		qr, qrErr := s.client.GetBotQRCode(refreshCtx)
		refreshCancel()
		if ctx.Err() != nil {
			return true
		}
		s.loginMu.Lock()
		if s.loginSessions[userID] != session || isWeChatLoginTerminalStatus(session.Status) {
			s.loginMu.Unlock()
			return true
		}
		if qrErr != nil {
			session.Error = "刷新二维码失败: " + qrErr.Error()
			s.loginMu.Unlock()
			return false
		}
		session.QRCode = qr.QRCode
		session.ImageURI = qr.ImageDataURI
		session.Refreshes++
		session.Status = "wait"
		session.VerifyURL = ""
		session.NeedCode = false
		session.verifyCode = ""
		session.Error = ""
		s.loginMu.Unlock()
		return false

	case "canceled":
		s.loginMu.Lock()
		if s.loginSessions[userID] != session || isWeChatLoginTerminalStatus(session.Status) {
			s.loginMu.Unlock()
			return true
		}
		session.Status = "canceled"
		session.Error = "已取消微信登录"
		s.loginMu.Unlock()
		return true
	}

	isConfirmed := (st.Status == "confirmed" || st.Status == "binded" || strings.TrimSpace(st.BindedRedirect) != "") && strings.TrimSpace(st.BotToken) != ""
	if isConfirmed {
		s.loginMu.Lock()
		if s.loginSessions[userID] != session || isWeChatLoginTerminalStatus(session.Status) || ctx.Err() != nil {
			s.loginMu.Unlock()
			return true
		}
		s.loginMu.Unlock()
		if err := s.completeLogin(ctx, userID, st); err != nil {
			s.loginMu.Lock()
			if s.loginSessions[userID] == session && !isWeChatLoginTerminalStatus(session.Status) {
				session.Status = "error"
				session.Error = err.Error()
				if session.cancel != nil {
					session.cancel()
				}
			}
			s.loginMu.Unlock()
			return true
		}
		s.loginMu.Lock()
		if s.loginSessions[userID] == session && !isWeChatLoginTerminalStatus(session.Status) {
			session.Status = "confirmed"
			session.Error = ""
			session.VerifyURL = ""
			session.NeedCode = false
		}
		s.loginMu.Unlock()
		return true
	}

	s.loginMu.Lock()
	if s.loginSessions[userID] != session || isWeChatLoginTerminalStatus(session.Status) {
		s.loginMu.Unlock()
		return true
	}
	if strings.TrimSpace(st.Status) != "" {
		session.Status = st.Status
	}
	session.VerifyURL = st.VerifyURL
	session.NeedCode = st.NeedVerifyCode
	session.Error = ""
	s.loginMu.Unlock()
	return false
}

func (s *WeChatSettingsService) completeLogin(ctx context.Context, userID int64, st wechatchannel.QRStatusPayload) error {
	cipher, err := s.codec.Seal(strings.TrimSpace(st.BotToken))
	if err != nil {
		return err
	}
	now := s.now().UTC()
	existing, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	newBotID := strings.TrimSpace(st.BotID)
	if newBotID == "" {
		newBotID = strings.TrimSpace(st.UserID)
	}
	var warning string
	if existing.BotID != "" && newBotID != "" && existing.BotID != newBotID {
		warning = "此次扫码登录的机器人 ID 与历史记录不一致，如换号请确认微信绑定"
	}

	nextStatus := domain.WeChatStatusWaitingBind
	resolvedExt := strings.TrimSpace(existing.ExternalUserID)
	if resolvedExt != "" {
		nextStatus = domain.WeChatStatusActive
	}

	baseURL := strings.TrimRight(strings.TrimSpace(st.BaseURL), "/")
	if baseURL == "" {
		baseURL = strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
	}

	err = s.store.SaveWeChatUserSettings(ctx, domain.WeChatUserSettings{
		UserID:                 userID,
		Enabled:                true,
		BotTokenCiphertext:     cipher,
		BaseURL:                baseURL,
		BotID:                  firstNonEmptyString(newBotID, existing.BotID),
		Status:                 nextStatus,
		ExternalUserID:         resolvedExt,
		ContextTokenCiphertext: existing.ContextTokenCiphertext,
		PollCursor:             existing.PollCursor,
		LoginAt:                &now,
		TokenExpiresAt:         nil,
		LastPollAt:             existing.LastPollAt,
		LastPollError:          "",
		CreatedAt:              existing.CreatedAt,
		UpdatedAt:              now,
	})
	if err != nil {
		return err
	}
	if resolvedExt != "" && s.binder != nil {
		if _, bindErr := s.binder.BindWeChatILinkAccount(ctx, userID, resolvedExt); bindErr != nil {
			return bindErr
		}
	}

	s.mu.Lock()
	s.userWarnings[userID] = warning
	if resolvedExt == "" {
		s.bindWindows[userID] = &wechatBindWindowState{UserID: userID, ExpiresAt: now.Add(wechatBindWindowTTL)}
	} else {
		delete(s.bindWindows, userID)
	}
	s.mu.Unlock()
	s.notifyReload()
	return nil
}

func (s *WeChatSettingsService) OpenBindWindow(ctx context.Context, userID int64) (WeChatUserStatus, error) {
	if userID < 1 {
		return WeChatUserStatus{}, fmt.Errorf("%w: user_id required", domain.ErrInvalidInput)
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return WeChatUserStatus{}, err
	}
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return WeChatUserStatus{}, fmt.Errorf("%w: 请先扫码登录微信机器人", domain.ErrInvalidInput)
		}
		return WeChatUserStatus{}, err
	}
	if strings.TrimSpace(settings.BotTokenCiphertext) == "" {
		return WeChatUserStatus{}, fmt.Errorf("%w: 请先扫码登录微信机器人", domain.ErrInvalidInput)
	}
	if strings.TrimSpace(settings.ExternalUserID) != "" {
		return WeChatUserStatus{}, fmt.Errorf("%w: 已绑定微信号，请先解绑后再重新打开绑定窗口", domain.ErrConflict)
	}
	now := s.now().UTC()
	s.mu.Lock()
	s.bindWindows[userID] = &wechatBindWindowState{UserID: userID, ExpiresAt: now.Add(wechatBindWindowTTL)}
	s.mu.Unlock()
	return s.UserStatus(ctx, userID)
}

func (s *WeChatSettingsService) SetEnabled(ctx context.Context, userID int64, enabled bool) (WeChatUserStatus, error) {
	if userID < 1 {
		return WeChatUserStatus{}, fmt.Errorf("%w: user_id required", domain.ErrInvalidInput)
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return WeChatUserStatus{}, err
	}
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil {
		return WeChatUserStatus{}, err
	}
	now := s.now().UTC()
	settings.Enabled = enabled
	if !enabled {
		settings.Status = domain.WeChatStatusDisabled
	} else if strings.TrimSpace(settings.BotTokenCiphertext) == "" {
		settings.Status = domain.WeChatStatusUnconfigured
	} else if settings.TokenExpiresAt != nil {
		settings.Status = domain.WeChatStatusExpired
	} else if strings.TrimSpace(settings.ExternalUserID) == "" {
		settings.Status = domain.WeChatStatusWaitingBind
	} else {
		settings.Status = domain.WeChatStatusActive
	}
	settings.UpdatedAt = now
	if err := s.store.SaveWeChatUserSettings(ctx, settings); err != nil {
		return WeChatUserStatus{}, err
	}
	s.notifyReload()
	return s.UserStatus(ctx, userID)
}

func (s *WeChatSettingsService) UnbindUser(ctx context.Context, userID int64) (WeChatUserStatus, error) {
	if userID < 1 {
		return WeChatUserStatus{}, fmt.Errorf("%w: user_id required", domain.ErrInvalidInput)
	}
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return s.UserStatus(ctx, userID)
		}
		return WeChatUserStatus{}, err
	}
	prevExternal := strings.TrimSpace(settings.ExternalUserID)
	if prevExternal != "" {
		if s.binder != nil {
			_ = s.binder.DisableWeChatILinkBinding(ctx, userID, prevExternal)
		}
	}
	settings.ExternalUserID = ""
	settings.ContextTokenCiphertext = ""
	settings.LoginAt = nil
	if strings.TrimSpace(settings.BotTokenCiphertext) != "" && settings.Enabled && settings.TokenExpiresAt == nil {
		settings.Status = domain.WeChatStatusWaitingBind
	}
	settings.UpdatedAt = s.now().UTC()
	if err := s.store.SaveWeChatUserSettings(ctx, settings); err != nil {
		return WeChatUserStatus{}, err
	}
	s.mu.Lock()
	delete(s.bindWindows, userID)
	s.clearTypingCacheLocked(userID)
	s.mu.Unlock()
	return s.UserStatus(ctx, userID)
}

func (s *WeChatSettingsService) ClearLogin(ctx context.Context, userID int64) (WeChatUserStatus, error) {
	if userID < 1 {
		return WeChatUserStatus{}, fmt.Errorf("%w: user_id required", domain.ErrInvalidInput)
	}
	s.loginMu.Lock()
	if session := s.loginSessions[userID]; session != nil {
		if session.cancel != nil {
			session.cancel()
		}
		delete(s.loginSessions, userID)
	}
	s.loginMu.Unlock()
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return WeChatUserStatus{}, err
	}
	if err == nil {
		if prev := strings.TrimSpace(settings.ExternalUserID); prev != "" {
			if s.binder != nil {
				_ = s.binder.DisableWeChatILinkBinding(ctx, userID, prev)
			}
		}
	}
	if err := s.store.ClearWeChatUserSettings(ctx, userID); err != nil {
		return WeChatUserStatus{}, err
	}
	s.mu.Lock()
	delete(s.bindWindows, userID)
	delete(s.userWarnings, userID)
	s.clearTypingCacheLocked(userID)
	s.mu.Unlock()
	s.notifyReload()
	return s.UserStatus(ctx, userID)
}

func (s *WeChatSettingsService) clearTypingCacheLocked(userID int64) {
	prefix := fmt.Sprintf("%d|", userID)
	for key := range s.typingCache {
		if strings.HasPrefix(key, prefix) {
			delete(s.typingCache, key)
		}
	}
}

func (s *WeChatSettingsService) SendTestPush(ctx context.Context, userID int64, text string) error {
	msg := strings.TrimSpace(text)
	if msg == "" {
		msg = "messageFeed 微信 iLink 测试推送：通道连接正常。"
	}
	key := "wechat-test:" + randomLedgerNonce()
	_, _, err := s.SendProactive(ctx, userID, "", key, msg)
	return err
}

func (s *WeChatSettingsService) RunPoll(ctx context.Context, handler WeChatInboundHandler, logger *slog.Logger) {
	if s == nil || s.store == nil || s.client == nil {
		return
	}
	pollers := map[int64]userPollerEntry{}
	defer func() {
		for _, entry := range pollers {
			entry.cancel()
		}
	}()

	s.syncPollers(ctx, pollers, handler, logger)
	ticker := time.NewTicker(wechatPollerSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.syncCh:
			s.syncPollers(ctx, pollers, handler, logger)
		case <-ticker.C:
			s.syncPollers(ctx, pollers, handler, logger)
		}
	}
}

type userPollerEntry struct {
	cancel      context.CancelFunc
	fingerprint string
}

func wechatUserPollerFingerprint(settings domain.WeChatUserSettings) string {
	return settings.BotTokenCiphertext + "|" + settings.BaseURL
}

func (s *WeChatSettingsService) syncPollers(ctx context.Context, pollers map[int64]userPollerEntry, handler WeChatInboundHandler, logger *slog.Logger) {
	if ctx.Err() != nil {
		return
	}
	rows, err := s.store.ListActiveWeChatUserSettings(ctx)
	if err != nil {
		if logger != nil && ctx.Err() == nil {
			logger.Warn("wechat poll list active settings failed", "error", err)
		}
		return
	}
	desired := make(map[int64]domain.WeChatUserSettings, len(rows))
	for _, row := range rows {
		if row.UserID < 1 || !row.Enabled || strings.TrimSpace(row.BotTokenCiphertext) == "" {
			continue
		}
		if row.Status == domain.WeChatStatusExpired || row.Status == domain.WeChatStatusDisabled {
			continue
		}
		if s.binder != nil {
			active, activeErr := s.binder.IsUserActive(ctx, row.UserID)
			if activeErr != nil || !active {
				continue
			}
		}
		desired[row.UserID] = row
	}
	for userID, entry := range pollers {
		row, ok := desired[userID]
		if !ok || entry.fingerprint != wechatUserPollerFingerprint(row) {
			entry.cancel()
			delete(pollers, userID)
		}
	}
	for userID, row := range desired {
		if _, exists := pollers[userID]; exists {
			continue
		}
		pollCtx, cancel := context.WithCancel(ctx)
		pollers[userID] = userPollerEntry{cancel: cancel, fingerprint: wechatUserPollerFingerprint(row)}
		uid := userID
		go s.runUserPoller(pollCtx, uid, handler, logger)
	}
}

func (s *WeChatSettingsService) runUserPoller(ctx context.Context, userID int64, handler WeChatInboundHandler, logger *slog.Logger) {
	run := func(lockCtx context.Context) error {
		runner := wechatchannel.NewPollRunner(
			s.client,
			wechatchannel.WithPollStaleWindow(s.staleWindow),
			wechatchannel.WithPollNow(s.now),
		)
		runner.Run(lockCtx, wechatchannel.PollCallbacks{
			LoadCredentials: func(c context.Context) (wechatchannel.PollCredentials, bool, error) {
				return s.loadUserPollCredentials(c, userID)
			},
			WaitSignal: s.waitSignal,
			OnBatch: func(c context.Context, batch wechatchannel.PollBatch) error {
				return s.handlePollBatch(c, userID, batch, handler)
			},
			OnTokenStale: func(c context.Context, elapsed time.Duration) {
				s.recordUserPollError(c, userID, fmt.Sprintf("登录态疑似过期重试中（已持续 %ds）", int(elapsed.Seconds())))
			},
			OnTokenExpired: func(c context.Context) {
				s.handleUserTokenExpired(c, userID)
			},
			OnHealthy: func(c context.Context) {
				s.handleUserPollHealthy(c, userID)
			},
			OnPollError: func(c context.Context, pollErr error) {
				s.recordUserPollError(c, userID, safeSummary(pollErr.Error(), 240))
			},
		}, logger)
		return nil
	}

	if s.locker == nil {
		_ = run(ctx)
		return
	}
	lockName := fmt.Sprintf("%s%d", wechatPollLockPrefix, userID)
	for ctx.Err() == nil {
		err := s.locker.WithLock(ctx, lockName, wechatPollLockTTL, run)
		if err == nil || ctx.Err() != nil {
			return
		}
		if logger != nil {
			logger.Warn("wechat poll lock busy or error, backing off", "user_id", userID, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (s *WeChatSettingsService) loadUserPollCredentials(ctx context.Context, userID int64) (wechatchannel.PollCredentials, bool, error) {
	if !s.canSave {
		return wechatchannel.PollCredentials{}, false, nil
	}
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return wechatchannel.PollCredentials{}, false, nil
		}
		return wechatchannel.PollCredentials{}, false, err
	}
	if !settings.Enabled || strings.TrimSpace(settings.BotTokenCiphertext) == "" {
		return wechatchannel.PollCredentials{}, false, nil
	}
	if settings.Status == domain.WeChatStatusExpired || settings.Status == domain.WeChatStatusDisabled {
		return wechatchannel.PollCredentials{}, false, nil
	}
	if s.binder != nil {
		active, activeErr := s.binder.IsUserActive(ctx, userID)
		if activeErr != nil {
			return wechatchannel.PollCredentials{}, false, activeErr
		}
		if !active {
			return wechatchannel.PollCredentials{}, false, nil
		}
	}
	token, err := s.codec.Open(settings.BotTokenCiphertext)
	if err != nil {
		return wechatchannel.PollCredentials{}, false, err
	}
	return wechatchannel.PollCredentials{
		Token:   token,
		BaseURL: settings.BaseURL,
		Cursor:  settings.PollCursor,
	}, true, nil
}

func (s *WeChatSettingsService) handleUserPollHealthy(ctx context.Context, userID int64) {
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil {
		return
	}
	now := s.now().UTC()
	_ = s.store.UpdateWeChatUserPollState(ctx, userID, settings.PollCursor, settings.Status, settings.TokenExpiresAt, &now, "", now)
}

func (s *WeChatSettingsService) recordUserPollError(ctx context.Context, userID int64, message string) {
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil {
		return
	}
	now := s.now().UTC()
	_ = s.store.UpdateWeChatUserPollState(ctx, userID, settings.PollCursor, settings.Status, settings.TokenExpiresAt, nil, message, now)
}

func (s *WeChatSettingsService) handleUserTokenExpired(ctx context.Context, userID int64) {
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil {
		return
	}
	now := s.now().UTC()
	_ = s.store.UpdateWeChatUserPollState(ctx, userID, settings.PollCursor, domain.WeChatStatusExpired, &now, &now, "登录凭证已过期（code -14），请重新扫码登录", now)
	s.mu.Lock()
	lastAlert := s.lastAlertAt[userID]
	shouldAlert := lastAlert.IsZero() || now.Sub(lastAlert) >= time.Hour
	if shouldAlert {
		s.lastAlertAt[userID] = now
	}
	s.mu.Unlock()
	if shouldAlert {
		s.sendOpsAlert(ctx, fmt.Sprintf("【提醒】用户 #%d 的个人微信 iLink 登录态已过期，请该用户重新扫码登录。", userID))
	}
	s.notifyReload()
}

func (s *WeChatSettingsService) sendOpsAlert(ctx context.Context, text string) {
	if s.slackSender == nil || strings.TrimSpace(s.slackChannel) == "" {
		return
	}
	alertCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, _ = s.slackSender.PostMessage(alertCtx, 0, notifier.SlackMessage{
		Channel: s.slackChannel,
		Text:    text,
	})
}

func wechatUserScopedID(userID int64, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	return fmt.Sprintf("%d:%s", userID, trimmed)
}

func (s *WeChatSettingsService) handlePollBatch(ctx context.Context, userID int64, batch wechatchannel.PollBatch, handler WeChatInboundHandler) error {
	now := s.now().UTC()
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	if strings.TrimSpace(settings.BotTokenCiphertext) == "" {
		return nil
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return nil
	}

	for _, echo := range batch.Echoes {
		if echo.MessageID != "" && echo.Text != "" {
			_ = s.store.UpsertWeChatQuote(ctx, domain.WeChatQuoteEntry{
				MessageID:   wechatUserScopedID(userID, echo.MessageID),
				SvrID:       wechatUserScopedID(userID, echo.SvrID),
				FromRole:    "bot",
				Kind:        echo.Kind,
				TextContent: echo.Text,
				CreatedAt:   now,
			})
		}
	}

	batchFailed := false
	for _, event := range batch.Events {
		if err := s.ensureUserActive(ctx, userID); err != nil {
			return nil
		}
		seenID := ""
		if event.MessageID != "" {
			seenID = wechatUserScopedID(userID, event.MessageID)
			isNew, seenErr := s.store.MarkWeChatMessageSeen(ctx, seenID, now)
			if seenErr != nil {
				return seenErr
			}
			if !isNew {
				continue
			}
		}
		extID := strings.TrimSpace(event.ExternalUserID)
		if extID == "" {
			continue
		}
		if strings.TrimSpace(settings.ExternalUserID) == "" {
			s.tryClaimUserBindWindow(ctx, &settings, userID, event)
			continue
		}
		if strings.TrimSpace(settings.ExternalUserID) != extID {
			continue
		}
		if strings.TrimSpace(event.ContextToken) != "" {
			if ctxCipher, sealErr := s.codec.Seal(event.ContextToken); sealErr == nil {
				settings.ContextTokenCiphertext = ctxCipher
				_ = s.store.UpdateWeChatUserContextToken(ctx, userID, extID, ctxCipher, now)
			}
		}
		if event.MessageID != "" && (event.Text != "" || len(event.Media) > 0) {
			summary := event.Text
			kind := "text"
			if summary == "" && len(event.Media) > 0 {
				kind = "media"
				summary = "[媒体消息]"
			}
			_ = s.store.UpsertWeChatQuote(ctx, domain.WeChatQuoteEntry{
				MessageID:   wechatUserScopedID(userID, event.MessageID),
				SvrID:       wechatUserScopedID(userID, event.SvrID),
				FromRole:    "user",
				Kind:        kind,
				TextContent: summary,
				CreatedAt:   now,
			})
		}
		var quotedText string
		hasQuoteRef := len(event.Quotes) > 0
		if hasQuoteRef {
			q := event.Quotes[0]
			if found, qErr := s.store.FindWeChatQuote(ctx,
				wechatUserScopedID(userID, q.TargetMessageID),
				wechatUserScopedID(userID, q.TargetSvrID),
			); qErr == nil && strings.TrimSpace(found.TextContent) != "" {
				quotedText = safeSummary(found.TextContent, 600)
			} else if q.FragmentStart != "" || q.FragmentEnd != "" {
				quotedText = strings.TrimSpace(q.FragmentStart + " … " + q.FragmentEnd)
			}
		}
		if handler != nil && userID > 0 {
			if handlerErr := handler(ctx, WeChatInboundDispatch{
				UserID:      userID,
				Event:       event,
				QuotedText:  quotedText,
				HasQuoteRef: hasQuoteRef,
			}); handlerErr != nil {
				batchFailed = true
				slog.Warn("wechat inbound handler failed", "user_id", userID, "message_id", event.MessageID, "error", handlerErr)
				if seenID != "" {
					if unmarkErr := s.store.UnmarkWeChatMessageSeen(ctx, seenID); unmarkErr != nil {
						slog.Warn("wechat inbound seen rollback failed", "user_id", userID, "message_id", event.MessageID, "error", unmarkErr)
					}
				}
			}
		}
	}

	if !batchFailed && batch.NewCursor != "" && batch.NewCursor != settings.PollCursor {
		settings.PollCursor = batch.NewCursor
		if err := s.store.UpdateWeChatUserPollState(ctx, userID, settings.PollCursor, settings.Status, settings.TokenExpiresAt, &now, "", now); err != nil {
			return err
		}
	}

	s.mu.Lock()
	s.batchCount++
	doPrune := s.batchCount%200 == 0
	s.mu.Unlock()
	if doPrune {
		_ = s.store.PruneWeChatSeenMessages(ctx, wechatSeenRetainCount)
		_ = s.store.PruneWeChatSendLedger(ctx, now.Add(-wechatLedgerRetainWindow))
		_ = s.store.PruneWeChatQuotes(ctx, now.Add(-wechatQuoteRetainWindow))
	}
	return nil
}

func (s *WeChatSettingsService) tryClaimUserBindWindow(ctx context.Context, settings *domain.WeChatUserSettings, userID int64, event wechatchannel.InboundEvent) {
	now := s.now().UTC()
	s.mu.Lock()
	win := s.bindWindows[userID]
	valid := win != nil && now.Before(win.ExpiresAt)
	if valid {
		delete(s.bindWindows, userID)
	}
	s.mu.Unlock()
	if !valid {
		if _, ok := weChatBindWindowExpiry(settings, now); !ok {
			return
		}
	}
	extID := strings.TrimSpace(event.ExternalUserID)
	if extID == "" {
		return
	}
	var ctxCipher string
	if strings.TrimSpace(event.ContextToken) != "" {
		ctxCipher, _ = s.codec.Seal(event.ContextToken)
	}
	original := *settings
	settings.ExternalUserID = extID
	settings.ContextTokenCiphertext = ctxCipher
	settings.Status = domain.WeChatStatusActive
	settings.UpdatedAt = now
	if err := s.store.SaveWeChatUserSettings(ctx, *settings); err != nil {
		return
	}
	bindEvent := strings.TrimSpace(event.MessageID)
	if bindEvent == "" {
		bindEvent = randomLedgerNonce()
	}
	bindNonce := fmt.Sprintf("%d:%s", now.UnixNano(), bindEvent)
	if s.binder != nil {
		if _, bindErr := s.binder.BindWeChatILinkAccount(ctx, userID, extID); bindErr != nil {
			slog.Warn("wechat ilink bind failed", "user_id", userID, "error", bindErr)
			_, _, _ = s.SendText(ctx, userID, extID, fmt.Sprintf("bind-conflict:%d:%s:%s", userID, extID, bindNonce), "该微信账号已绑定其他用户，绑定失败")
			original.UpdatedAt = s.now().UTC()
			_ = s.store.SaveWeChatUserSettings(ctx, original)
			return
		}
	}
	_, _, _ = s.SendText(ctx, userID, extID, fmt.Sprintf("bind-welcome-1:%d:%s:%s", userID, extID, bindNonce), "已成功绑定 messageFeed 个人微信助理。")
	_, _, _ = s.SendText(ctx, userID, extID, fmt.Sprintf("bind-welcome-2:%d:%s:%s", userID, extID, bindNonce), "现在可以直接在这里发送消息或图片与主力会话对话，也可以在规则中把早报/晚报目标切换为微信推送。")
}

func (s *WeChatSettingsService) activeUserSettingsAndClient(ctx context.Context, userID int64) (domain.WeChatUserSettings, string, *wechatchannel.Client, error) {
	if s == nil || s.store == nil || !s.canSave || userID < 1 {
		return domain.WeChatUserSettings{}, "", nil, ErrWeChatUnavailable
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return domain.WeChatUserSettings{}, "", nil, err
	}
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.WeChatUserSettings{}, "", nil, ErrWeChatNotBound
		}
		return domain.WeChatUserSettings{}, "", nil, ErrWeChatUnavailable
	}
	if !settings.Enabled || settings.Status == domain.WeChatStatusExpired || settings.Status == domain.WeChatStatusDisabled || strings.TrimSpace(settings.BotTokenCiphertext) == "" {
		return domain.WeChatUserSettings{}, "", nil, ErrWeChatUnavailable
	}
	token, err := s.codec.Open(settings.BotTokenCiphertext)
	if err != nil || strings.TrimSpace(token) == "" {
		return domain.WeChatUserSettings{}, "", nil, ErrWeChatUnavailable
	}
	return settings, token, s.client.WithBaseURL(settings.BaseURL), nil
}

func (s *WeChatSettingsService) decryptUserContextToken(settings domain.WeChatUserSettings) string {
	if strings.TrimSpace(settings.ContextTokenCiphertext) == "" {
		return ""
	}
	plain, err := s.codec.Open(settings.ContextTokenCiphertext)
	if err != nil {
		return ""
	}
	return plain
}

func (s *WeChatSettingsService) SendText(ctx context.Context, userID int64, toUserID string, idempotencyKey string, text string) (notifier.ChannelSendResult, int, error) {
	settings, token, client, err := s.activeUserSettingsAndClient(ctx, userID)
	if err != nil {
		return notifier.ChannelSendResult{}, 0, err
	}
	settingsExternal := strings.TrimSpace(settings.ExternalUserID)
	if settingsExternal == "" {
		return notifier.ChannelSendResult{}, 0, ErrWeChatNotBound
	}
	target := strings.TrimSpace(toUserID)
	if target == "" {
		target = settingsExternal
	}
	if target != settingsExternal {
		return notifier.ChannelSendResult{}, 0, domain.NewAppError(domain.ErrorKindForbidden, "wechat_target_forbidden", "无权向该微信号发送消息", "service.wechat.send_text", false, nil)
	}
	contextToken := s.decryptUserContextToken(settings)
	return s.sendWithLedger(ctx, userID, client, token, target, contextToken, false, idempotencyKey, text)
}

func (s *WeChatSettingsService) SendProactive(ctx context.Context, userID int64, toUserID string, idempotencyKey string, text string) (notifier.ChannelSendResult, int, error) {
	settings, token, client, err := s.activeUserSettingsAndClient(ctx, userID)
	if err != nil {
		return notifier.ChannelSendResult{}, 0, err
	}
	settingsExternal := strings.TrimSpace(settings.ExternalUserID)
	if settingsExternal == "" {
		return notifier.ChannelSendResult{}, 0, ErrWeChatNotBound
	}
	target := strings.TrimSpace(toUserID)
	if target != "" && strings.Contains(target, "@") && !strings.EqualFold(target, settingsExternal) {
		return notifier.ChannelSendResult{}, 0, domain.NewAppError(domain.ErrorKindForbidden, "wechat_target_forbidden", "无权向该微信号推送消息", "service.wechat.send_proactive", false, nil)
	}
	contextToken := s.decryptUserContextToken(settings)
	return s.sendWithLedger(ctx, userID, client, token, settingsExternal, contextToken, true, idempotencyKey, text)
}

func (s *WeChatSettingsService) sendWithLedger(
	ctx context.Context,
	userID int64,
	client *wechatchannel.Client,
	token string,
	toUserID string,
	contextToken string,
	allowTokenlessFallback bool,
	idempotencyKey string,
	text string,
) (notifier.ChannelSendResult, int, error) {
	chunks := wechatchannel.SplitWeChatMarkdown(text, wechatchannel.MaxSplitMessageBytes)
	if len(chunks) == 0 {
		return notifier.ChannelSendResult{}, 0, nil
	}
	baseKey := strings.TrimSpace(idempotencyKey)
	if baseKey == "" {
		baseKey = "msg:" + randomLedgerNonce()
	}
	baseKey = fmt.Sprintf("u%d:%s", userID, baseKey)

	var lastResult notifier.ChannelSendResult
	sentCount := 0
	for idx, chunk := range chunks {
		partKey := fmt.Sprintf("%s:p%d", baseKey, idx)
		clientID := "mf-wechat-" + randomLedgerNonce()
		now := s.now().UTC()
		entry, _, lErr := s.store.ReserveWeChatSendLedger(ctx, domain.WeChatSendLedgerEntry{
			IdempotencyKey: partKey,
			ClientID:       clientID,
			ToUserID:       toUserID,
			CreatedAt:      now,
			UpdatedAt:      now,
		})
		if lErr == nil {
			if entry.Status == domain.WeChatSendStatusSent {
				sentCount++
				lastResult = notifier.ChannelSendResult{MessageID: entry.MessageID}
				continue
			}
			if strings.TrimSpace(entry.ClientID) != "" {
				clientID = entry.ClientID
			}
		}

		res, sendErr := client.SendText(ctx, token, toUserID, contextToken, clientID, chunk)
		if sendErr == nil && allowTokenlessFallback && contextToken != "" && wechatchannel.NeedsTokenlessRetry(res) {
			res, sendErr = client.SendText(ctx, token, toUserID, "", clientID, chunk)
		}
		if sendErr != nil {
			_ = s.store.UpdateWeChatSendLedger(ctx, partKey, domain.WeChatSendStatusUnknown, "", s.now().UTC())
			s.recordWeChatSendFailure(ctx, userID, sendErr)
			return lastResult, sentCount, sendErr
		}
		outcome := wechatchannel.ClassifySendResponse(res, true)
		if outcome == wechatchannel.SendOutcomeTokenExpired {
			_ = s.store.UpdateWeChatSendLedger(ctx, partKey, domain.WeChatSendStatusUnknown, "", s.now().UTC())
			s.recordWeChatSendFailure(ctx, userID, wechatchannel.ErrTokenExpired)
			s.handleUserTokenExpired(ctx, userID)
			return lastResult, sentCount, wechatchannel.ErrTokenExpired
		}
		if outcome != wechatchannel.SendOutcomeOK {
			_ = s.store.UpdateWeChatSendLedger(ctx, partKey, domain.WeChatSendStatusUnknown, res.MessageID.String(), s.now().UTC())
			var rejErr error
			if res.Ret == -2 || strings.Contains(strings.ToLower(res.ErrMsg), "prepare failed") || strings.Contains(strings.ToLower(res.ErrMsg), "session timeout") {
				rejErr = fmt.Errorf("%w: code=%d ret=%d msg=%s", ErrWeChatSendRejected, res.Code, res.Ret, res.ErrMsg)
				s.recordWeChatSendFailure(ctx, userID, rejErr)
			} else {
				rejErr = fmt.Errorf("wechat send rejected code=%d ret=%d msg=%s", res.Code, res.Ret, res.ErrMsg)
			}
			return lastResult, sentCount, rejErr
		}
		_ = s.store.UpdateWeChatSendLedger(ctx, partKey, domain.WeChatSendStatusSent, res.MessageID.String(), s.now().UTC())
		_ = s.store.UpsertWeChatQuote(ctx, domain.WeChatQuoteEntry{
			MessageID:   wechatUserScopedID(userID, res.MessageID.String()),
			FromRole:    "bot",
			Kind:        "text",
			TextContent: chunk,
			CreatedAt:   s.now().UTC(),
		})
		lastResult = notifier.ChannelSendResult{MessageID: res.MessageID.String()}
		sentCount++
	}
	s.recordWeChatSendSuccess(ctx, userID)
	return lastResult, sentCount, nil
}

func (s *WeChatSettingsService) recordWeChatSendSuccess(ctx context.Context, userID int64) {
	if s == nil || s.store == nil || userID < 1 {
		return
	}
	healthStore, ok := s.store.(wechatSendHealthStore)
	if !ok {
		return
	}
	settings, err := s.store.GetWeChatUserSettings(ctx, userID)
	if err != nil || (settings.ConsecutiveSendFailures == 0 && strings.TrimSpace(settings.LastSendError) == "") {
		return
	}
	_ = healthStore.UpdateWeChatUserSendHealth(ctx, userID, "", nil, 0, s.now().UTC())
}

func (s *WeChatSettingsService) recordWeChatSendFailure(ctx context.Context, userID int64, sendErr error) {
	if s == nil || s.store == nil || userID < 1 || sendErr == nil {
		return
	}
	healthStore, ok := s.store.(wechatSendHealthStore)
	if !ok {
		return
	}
	now := s.now().UTC()
	consecutive := 1
	if settings, err := s.store.GetWeChatUserSettings(ctx, userID); err == nil {
		consecutive = settings.ConsecutiveSendFailures + 1
	}
	errText := truncateError(sendErr.Error(), 500)
	_ = healthStore.UpdateWeChatUserSendHealth(ctx, userID, errText, &now, consecutive, now)
	if consecutive >= 3 {
		s.mu.Lock()
		if s.lastAlertAt == nil {
			s.lastAlertAt = map[int64]time.Time{}
		}
		lastAlert := s.lastAlertAt[userID]
		shouldAlert := lastAlert.IsZero() || now.Sub(lastAlert) >= 6*time.Hour
		if shouldAlert {
			s.lastAlertAt[userID] = now
		}
		s.mu.Unlock()
		if shouldAlert {
			s.sendOpsAlert(ctx, fmt.Sprintf("[messageFeed 微信通道发送异常] user_id=%d 连续发送失败 %d 次（轮询未失效但发送被拒）：%s。建议检查微信会话或切换默认推送渠道为 Slack。", userID, consecutive, errText))
		}
	}
}

func (s *WeChatSettingsService) SendTyping(ctx context.Context, userID int64, toUserID string, start bool) {
	settings, token, client, err := s.activeUserSettingsAndClient(ctx, userID)
	if err != nil {
		return
	}
	settingsExternal := strings.TrimSpace(settings.ExternalUserID)
	target := strings.TrimSpace(toUserID)
	if target == "" {
		target = settingsExternal
	}
	if target == "" || target != settingsExternal {
		return
	}
	now := s.now().UTC()
	ctxTok := strings.TrimSpace(s.decryptUserContextToken(settings))
	if ctxTok == "" {
		return
	}
	cacheKey := fmt.Sprintf("%d|%s", userID, target)

	fetchTicket := func() (string, error) {
		fetched, cfgErr := client.GetConfig(ctx, token, target, ctxTok)
		if cfgErr != nil {
			return "", cfgErr
		}
		if fetched == "" {
			return "", fmt.Errorf("empty typing ticket")
		}
		s.mu.Lock()
		s.typingCache[cacheKey] = wechatTypingCacheEntry{Ticket: fetched, FetchedAt: now}
		s.mu.Unlock()
		return fetched, nil
	}

	s.mu.Lock()
	cached, ok := s.typingCache[cacheKey]
	s.mu.Unlock()

	var (
		ticket    string
		fromCache bool
	)
	if ok && cached.Ticket != "" && now.Sub(cached.FetchedAt) < wechatTypingTicketTTL {
		ticket = cached.Ticket
		fromCache = true
	} else {
		var fErr error
		ticket, fErr = fetchTicket()
		if fErr != nil {
			slog.Warn("wechat ilink sendtyping failed", "stage", "getconfig", "user_id", userID, "start", start, "error", fErr)
			return
		}
	}

	status := wechatchannel.TypingStop
	if start {
		status = wechatchannel.TypingStart
	}
	if sendErr := client.SendTyping(ctx, token, target, ticket, status); sendErr != nil {
		if fromCache {
			s.mu.Lock()
			delete(s.typingCache, cacheKey)
			s.mu.Unlock()
			refreshed, fErr := fetchTicket()
			if fErr != nil {
				slog.Warn("wechat ilink sendtyping failed", "stage", "getconfig_retry", "user_id", userID, "start", start, "error", fErr)
				return
			}
			if retryErr := client.SendTyping(ctx, token, target, refreshed, status); retryErr != nil {
				slog.Warn("wechat ilink sendtyping failed", "stage", "send_retry", "user_id", userID, "start", start, "error", retryErr)
			}
			return
		}
		slog.Warn("wechat ilink sendtyping failed", "stage", "send", "user_id", userID, "start", start, "error", sendErr)
	}
}

func (s *WeChatSettingsService) DownloadInboundMedia(ctx context.Context, userID int64, item wechatchannel.RawMessageItem) ([]byte, string, error) {
	if s == nil || s.client == nil {
		return nil, "", ErrWeChatUnavailable
	}
	_, _, client, err := s.activeUserSettingsAndClient(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	return client.DownloadMediaItem(ctx, item, s.cfg.MediaMaxBytes)
}

func maskBotID(id string) string {
	trimmed := strings.TrimSpace(id)
	if len(trimmed) <= 6 {
		return trimmed
	}
	return trimmed[:3] + "***" + trimmed[len(trimmed)-3:]
}

func randomLedgerNonce() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(raw[:])
}
