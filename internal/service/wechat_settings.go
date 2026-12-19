package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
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
	wechatLoginMaxRefreshes  = 3
	wechatBindWindowTTL      = 10 * time.Minute
	wechatUserBindCodeTTL    = 10 * time.Minute
	wechatTypingTicketTTL    = 9 * time.Minute
	wechatPollLockName       = "wechat-ilink-poll"
	wechatPollLockTTL        = 60 * time.Second
	wechatSeenRetainCount    = 2000
	wechatLedgerRetainWindow = 30 * 24 * time.Hour
	wechatQuoteRetainWindow  = 30 * 24 * time.Hour
)

var ErrWeChatUnavailable = domain.NewAppError(domain.ErrorKindUnavailable, "wechat_ilink_unavailable", "个人微信渠道未启用或登录已失效", "service.wechat.send", false, nil)

var ErrWeChatNotBound = domain.NewAppError(domain.ErrorKindUnavailable, "wechat_not_bound", "当前账号尚未绑定个人微信", "service.wechat.send_proactive", false, ErrWeChatUnavailable)

var ErrWeChatUserInactive = domain.NewAppError(domain.ErrorKindForbidden, "wechat_user_inactive", "当前账号已停用，无法使用个人微信功能", "service.wechat.user", false, nil)

var wechatUserBindCodePattern = regexp.MustCompile(`(?i)^\s*(?:(?:绑定|bind)\s*)?(MF-[A-Z0-9]{6})\s*$`)

func shouldFallbackWeChatToSlack(err error) bool {
	return errors.Is(err, ErrWeChatUnavailable) || errors.Is(err, wechatchannel.ErrTokenExpired)
}

type WeChatSettingsStore interface {
	WeChatSettings(ctx context.Context) (domain.WeChatSettings, error)
	SaveWeChatSettings(ctx context.Context, settings domain.WeChatSettings) error
	UpdateWeChatPollState(ctx context.Context, cursor string, status string, expiresAt *time.Time, pollAt *time.Time, pollErr string, now time.Time) error
	ListWeChatContacts(ctx context.Context) ([]domain.WeChatContact, error)
	GetWeChatContact(ctx context.Context, externalUserID string) (domain.WeChatContact, error)
	GetOwnerWeChatContact(ctx context.Context, userID int64) (domain.WeChatContact, error)
	GetWeChatContactByUserID(ctx context.Context, userID int64) (domain.WeChatContact, error)
	UpsertWeChatContact(ctx context.Context, contact domain.WeChatContact) error
	NoteUnknownWeChatSender(ctx context.Context, externalUserID string, now time.Time) error
	DeleteWeChatContact(ctx context.Context, externalUserID string) error
	MarkWeChatMessageSeen(ctx context.Context, messageID string, now time.Time) (bool, error)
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
	SendText(ctx context.Context, toUserID string, idempotencyKey string, text string) (notifier.ChannelSendResult, int, error)
	SendProactive(ctx context.Context, userID int64, toUserID string, idempotencyKey string, text string) (notifier.ChannelSendResult, int, error)
	SendTyping(ctx context.Context, toUserID string, start bool)
	DownloadInboundMedia(ctx context.Context, item wechatchannel.RawMessageItem) ([]byte, string, error)
}

type WeChatInboundDispatch struct {
	UserID      int64
	Event       wechatchannel.InboundEvent
	QuotedText  string
	HasQuoteRef bool
}

type WeChatInboundHandler func(ctx context.Context, dispatch WeChatInboundDispatch) error

type wechatLoginSessionState struct {
	OwnerUserID int64
	QRCode      string
	ImageURI    string
	VerifyURL   string
	NeedCode    bool
	Status      string
	Refreshes   int
	ExpiresAt   time.Time
}

type wechatBindWindowState struct {
	OwnerUserID int64
	ExpiresAt   time.Time
}

type wechatUserBindCode struct {
	Code      string
	UserID    int64
	ExpiresAt time.Time
}

type WeChatUserStatus struct {
	ChannelConfigured bool   `json:"channel_configured"`
	ChannelEnabled    bool   `json:"channel_enabled"`
	ChannelStatus     string `json:"channel_status"`
	Bound             bool   `json:"bound"`
	ExternalUserID    string `json:"external_user_id,omitempty"`
	Role              string `json:"role,omitempty"`
	HasContextToken   bool   `json:"has_context_token"`
	LastSeenAt        string `json:"last_seen_at,omitempty"`
	BindCode          string `json:"bind_code,omitempty"`
	BindCodeExpiresAt string `json:"bind_code_expires_at,omitempty"`
}

type wechatTypingCacheEntry struct {
	Ticket    string
	FetchedAt time.Time
}

type WeChatSettingsStatus struct {
	CanSave             bool                `json:"can_save"`
	Configured          bool                `json:"configured"`
	Enabled             bool                `json:"enabled"`
	Status              string              `json:"status"`
	OwnerUserID         int64               `json:"owner_user_id,omitempty"`
	OwnerExternalUserID string              `json:"owner_external_user_id,omitempty"`
	BotIDMasked         string              `json:"bot_id_masked,omitempty"`
	LoginAt             string              `json:"login_at,omitempty"`
	TokenExpiresAt      string              `json:"token_expires_at,omitempty"`
	LastPollAt          string              `json:"last_poll_at,omitempty"`
	LastPollError       string              `json:"last_poll_error,omitempty"`
	BindWindowOpen      bool                `json:"bind_window_open"`
	BindWindowExpiresAt string              `json:"bind_window_expires_at,omitempty"`
	Warning             string              `json:"warning,omitempty"`
	Contacts            []WeChatContactView `json:"contacts"`
}

type WeChatContactView struct {
	ExternalUserID  string `json:"external_user_id"`
	UserID          int64  `json:"user_id"`
	Role            string `json:"role"`
	HasContextToken bool   `json:"has_context_token"`
	FirstSeenAt     string `json:"first_seen_at"`
	LastSeenAt      string `json:"last_seen_at"`
	SeenCount       int64  `json:"seen_count"`
}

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

	mu             sync.Mutex
	login          *wechatLoginSessionState
	bindWindow     *wechatBindWindowState
	userBindCodes  map[string]wechatUserBindCode
	typingCache    map[string]wechatTypingCacheEntry
	lastPollAtMem  *time.Time
	lastPollErrMem string
	lastAlertAt    *time.Time
	alertedExpired bool
	batchCount     int
	rebindWarning  string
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
		typingCache:   map[string]wechatTypingCacheEntry{},
		userBindCodes: map[string]wechatUserBindCode{},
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
}

func (s *WeChatSettingsService) waitSignal(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-s.reloadCh:
	case <-time.After(30 * time.Second):
	}
}

func (s *WeChatSettingsService) Status(ctx context.Context) (WeChatSettingsStatus, error) {
	status := WeChatSettingsStatus{
		Status:   domain.WeChatStatusUnconfigured,
		Contacts: []WeChatContactView{},
	}
	if s == nil {
		return status, nil
	}
	status.CanSave = s.canSave
	if s.store == nil {
		return status, nil
	}
	settings, err := s.store.WeChatSettings(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return status, err
	}
	if err == nil {
		status.Configured = strings.TrimSpace(settings.BotTokenCiphertext) != ""
		status.Enabled = settings.Enabled
		if strings.TrimSpace(settings.Status) != "" {
			status.Status = settings.Status
		}
		status.OwnerUserID = settings.OwnerUserID
		status.OwnerExternalUserID = settings.OwnerExternalUserID
		if settings.BotID != "" {
			status.BotIDMasked = maskBotID(settings.BotID)
		}
		status.LoginAt = formatOptionalTime(settings.LoginAt)
		status.TokenExpiresAt = formatOptionalTime(settings.TokenExpiresAt)
		status.LastPollAt = formatOptionalTime(settings.LastPollAt)
		status.LastPollError = settings.LastPollError
	}

	now := s.now().UTC()
	s.mu.Lock()
	if s.bindWindow != nil && now.Before(s.bindWindow.ExpiresAt) {
		status.BindWindowOpen = true
		status.BindWindowExpiresAt = s.bindWindow.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if s.lastPollAtMem != nil {
		status.LastPollAt = s.lastPollAtMem.UTC().Format(time.RFC3339)
	}
	if s.lastPollErrMem != "" {
		status.LastPollError = s.lastPollErrMem
	}
	status.Warning = s.rebindWarning
	s.mu.Unlock()

	contacts, err := s.store.ListWeChatContacts(ctx)
	if err == nil {
		for _, c := range contacts {
			status.Contacts = append(status.Contacts, WeChatContactView{
				ExternalUserID:  c.ExternalUserID,
				UserID:          c.UserID,
				Role:            c.Role,
				HasContextToken: strings.TrimSpace(c.ContextTokenCiphertext) != "",
				FirstSeenAt:     c.FirstSeenAt.UTC().Format(time.RFC3339),
				LastSeenAt:      c.LastSeenAt.UTC().Format(time.RFC3339),
				SeenCount:       c.SeenCount,
			})
		}
	}
	return status, nil
}

func (s *WeChatSettingsService) StartLogin(ctx context.Context, ownerUserID int64) (WeChatLoginSessionResponse, error) {
	if !s.canSave {
		return WeChatLoginSessionResponse{}, domain.NewAppError(domain.ErrorKindInvalidInput, "wechat_config_secret_required", "未配置 WECHAT_CONFIG_SECRET，无法加密保存微信登录凭证", "service.wechat.start_login", false, nil)
	}
	qr, err := s.client.GetBotQRCode(ctx)
	if err != nil {
		return WeChatLoginSessionResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "wechat_qr_failed", "获取微信登录二维码失败: "+err.Error(), "service.wechat.start_login", true, err)
	}
	now := s.now().UTC()
	deadline := now.Add(wechatLoginSessionTTL)

	s.mu.Lock()
	s.login = &wechatLoginSessionState{
		OwnerUserID: ownerUserID,
		QRCode:      qr.QRCode,
		ImageURI:    qr.ImageDataURI,
		Status:      "wait",
		Refreshes:   0,
		ExpiresAt:   deadline,
	}
	s.rebindWarning = ""
	s.mu.Unlock()

	return WeChatLoginSessionResponse{
		State:      "wait",
		QRImageURI: qr.ImageDataURI,
		ExpiresAt:  deadline.Format(time.RFC3339),
	}, nil
}

func (s *WeChatSettingsService) PollLoginStatus(ctx context.Context, ownerUserID int64, verifyCode string) (WeChatLoginSessionResponse, error) {
	s.mu.Lock()
	session := s.login
	s.mu.Unlock()
	if session == nil {
		return WeChatLoginSessionResponse{State: "idle"}, nil
	}
	now := s.now().UTC()
	if now.After(session.ExpiresAt) {
		s.mu.Lock()
		if s.login == session {
			s.login = nil
		}
		s.mu.Unlock()
		return WeChatLoginSessionResponse{State: "timeout", Error: "登录超时，请重新发起扫码登录"}, nil
	}

	st, err := s.client.GetQRCodeStatus(ctx, session.QRCode, verifyCode)
	if err != nil {
		return WeChatLoginSessionResponse{
			State:      session.Status,
			QRImageURI: session.ImageURI,
			ExpiresAt:  session.ExpiresAt.Format(time.RFC3339),
			Error:      err.Error(),
		}, nil
	}

	if st.Status == "expired" {
		if session.Refreshes >= wechatLoginMaxRefreshes {
			s.mu.Lock()
			if s.login == session {
				s.login = nil
			}
			s.mu.Unlock()
			return WeChatLoginSessionResponse{State: "expired", Error: "二维码多次过期，请重新扫码"}, nil
		}
		qr, qrErr := s.client.GetBotQRCode(ctx)
		if qrErr != nil {
			return WeChatLoginSessionResponse{State: "expired", Error: "刷新二维码失败: " + qrErr.Error()}, nil
		}
		s.mu.Lock()
		session.QRCode = qr.QRCode
		session.ImageURI = qr.ImageDataURI
		session.Refreshes++
		session.Status = "wait"
		s.mu.Unlock()
		return WeChatLoginSessionResponse{
			State:      "wait",
			QRImageURI: qr.ImageDataURI,
			ExpiresAt:  session.ExpiresAt.Format(time.RFC3339),
		}, nil
	}

	if st.Status == "canceled" {
		s.mu.Lock()
		if s.login == session {
			s.login = nil
		}
		s.mu.Unlock()
		return WeChatLoginSessionResponse{State: "canceled", Error: "已取消微信登录"}, nil
	}

	isConfirmed := (st.Status == "confirmed" || st.Status == "binded" || strings.TrimSpace(st.BindedRedirect) != "") && strings.TrimSpace(st.BotToken) != ""
	if isConfirmed {
		if err := s.completeLogin(ctx, ownerUserID, st); err != nil {
			return WeChatLoginSessionResponse{State: "error", Error: err.Error()}, err
		}
		s.mu.Lock()
		if s.login == session {
			s.login = nil
		}
		s.mu.Unlock()
		detail, _ := s.Status(ctx)
		return WeChatLoginSessionResponse{
			State:        "confirmed",
			StatusDetail: &detail,
		}, nil
	}

	s.mu.Lock()
	session.Status = st.Status
	session.VerifyURL = st.VerifyURL
	session.NeedCode = st.NeedVerifyCode
	s.mu.Unlock()
	return WeChatLoginSessionResponse{
		State:      st.Status,
		QRImageURI: session.ImageURI,
		VerifyURL:  st.VerifyURL,
		NeedCode:   st.NeedVerifyCode,
		ExpiresAt:  session.ExpiresAt.Format(time.RFC3339),
	}, nil
}

func (s *WeChatSettingsService) completeLogin(ctx context.Context, ownerUserID int64, st wechatchannel.QRStatusPayload) error {
	cipher, err := s.codec.Seal(strings.TrimSpace(st.BotToken))
	if err != nil {
		return err
	}
	now := s.now().UTC()
	existing, err := s.store.WeChatSettings(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	newBotID := strings.TrimSpace(st.BotID)
	if newBotID == "" {
		newBotID = strings.TrimSpace(st.UserID)
	}
	var warning string
	if existing.BotID != "" && newBotID != "" && existing.BotID != newBotID {
		warning = "此次扫码登录的机器人 ID 与历史记录不一致，如换号请确认主人绑定"
	}

	nextStatus := domain.WeChatStatusWaitingBind
	resolvedOwnerExt := strings.TrimSpace(existing.OwnerExternalUserID)
	resolvedOwnerUID := existing.OwnerUserID
	if resolvedOwnerUID < 1 {
		resolvedOwnerUID = ownerUserID
	}
	if resolvedOwnerExt != "" {
		nextStatus = domain.WeChatStatusActive
	}

	baseURL := strings.TrimRight(strings.TrimSpace(st.BaseURL), "/")
	if baseURL == "" {
		baseURL = strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
	}

	err = s.store.SaveWeChatSettings(ctx, domain.WeChatSettings{
		ID:                  1,
		Enabled:             true,
		BotTokenCiphertext:  cipher,
		BaseURL:             baseURL,
		BotID:               firstNonEmptyString(newBotID, existing.BotID),
		Status:              nextStatus,
		OwnerUserID:         resolvedOwnerUID,
		OwnerExternalUserID: resolvedOwnerExt,
		PollCursor:          existing.PollCursor,
		LoginAt:             &now,
		TokenExpiresAt:      nil,
		LastPollAt:          existing.LastPollAt,
		LastPollError:       "",
		CreatedAt:           existing.CreatedAt,
		UpdatedAt:           now,
	})
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.rebindWarning = warning
	s.lastPollErrMem = ""
	s.alertedExpired = false
	if resolvedOwnerExt == "" {
		s.bindWindow = &wechatBindWindowState{
			OwnerUserID: resolvedOwnerUID,
			ExpiresAt:   now.Add(wechatBindWindowTTL),
		}
	} else {
		s.bindWindow = nil
	}
	s.mu.Unlock()
	s.notifyReload()
	return nil
}

func (s *WeChatSettingsService) OpenBindWindow(ctx context.Context, ownerUserID int64) (WeChatSettingsStatus, error) {
	settings, err := s.store.WeChatSettings(ctx)
	if err != nil {
		return WeChatSettingsStatus{}, err
	}
	if strings.TrimSpace(settings.BotTokenCiphertext) == "" {
		return WeChatSettingsStatus{}, fmt.Errorf("%w: 请先扫码登录微信机器人", domain.ErrInvalidInput)
	}
	if strings.TrimSpace(settings.OwnerExternalUserID) != "" {
		return WeChatSettingsStatus{}, fmt.Errorf("%w: 已有绑定主人，请先解绑后再重开绑定窗", domain.ErrConflict)
	}
	now := s.now().UTC()
	s.mu.Lock()
	s.bindWindow = &wechatBindWindowState{
		OwnerUserID: ownerUserID,
		ExpiresAt:   now.Add(wechatBindWindowTTL),
	}
	s.mu.Unlock()
	return s.Status(ctx)
}

func (s *WeChatSettingsService) SetEnabled(ctx context.Context, enabled bool) (WeChatSettingsStatus, error) {
	settings, err := s.store.WeChatSettings(ctx)
	if err != nil {
		return WeChatSettingsStatus{}, err
	}
	now := s.now().UTC()
	settings.Enabled = enabled
	if !enabled {
		settings.Status = domain.WeChatStatusDisabled
	} else if strings.TrimSpace(settings.BotTokenCiphertext) == "" {
		settings.Status = domain.WeChatStatusUnconfigured
	} else if settings.TokenExpiresAt != nil {
		settings.Status = domain.WeChatStatusExpired
	} else if strings.TrimSpace(settings.OwnerExternalUserID) == "" {
		settings.Status = domain.WeChatStatusWaitingBind
	} else {
		settings.Status = domain.WeChatStatusActive
	}
	settings.UpdatedAt = now
	if err := s.store.SaveWeChatSettings(ctx, settings); err != nil {
		return WeChatSettingsStatus{}, err
	}
	s.notifyReload()
	return s.Status(ctx)
}

func (s *WeChatSettingsService) ApproveContact(ctx context.Context, externalUserID string, userID int64) (WeChatSettingsStatus, error) {
	extID := strings.TrimSpace(externalUserID)
	if extID == "" || userID < 1 {
		return WeChatSettingsStatus{}, fmt.Errorf("%w: external_user_id and user_id required", domain.ErrInvalidInput)
	}
	if s.binder != nil {
		active, err := s.binder.IsUserActive(ctx, userID)
		if err != nil {
			return WeChatSettingsStatus{}, err
		}
		if !active {
			return WeChatSettingsStatus{}, fmt.Errorf("%w: target user is not active", domain.ErrInvalidInput)
		}
	}
	contact, err := s.store.GetWeChatContact(ctx, extID)
	if err != nil {
		return WeChatSettingsStatus{}, err
	}
	if contact.Role == domain.WeChatContactRoleOwner {
		return s.Status(ctx)
	}
	if previous, prevErr := s.store.GetWeChatContactByUserID(ctx, userID); prevErr == nil && previous.Role == domain.WeChatContactRoleAllowed && previous.ExternalUserID != "" && previous.ExternalUserID != extID {
		if delErr := s.store.DeleteWeChatContact(ctx, previous.ExternalUserID); delErr != nil {
			return WeChatSettingsStatus{}, delErr
		}
		if s.binder != nil {
			_ = s.binder.DisableWeChatILinkBinding(ctx, userID, previous.ExternalUserID)
		}
	}
	contact.Role = domain.WeChatContactRoleAllowed
	contact.UserID = userID
	contact.UpdatedAt = s.now().UTC()
	if err := s.store.UpsertWeChatContact(ctx, contact); err != nil {
		return WeChatSettingsStatus{}, err
	}
	if s.binder != nil {
		_, _ = s.binder.BindWeChatILinkAccount(ctx, userID, extID)
	}
	return s.Status(ctx)
}

func (s *WeChatSettingsService) RevokeContact(ctx context.Context, externalUserID string) (WeChatSettingsStatus, error) {
	extID := strings.TrimSpace(externalUserID)
	if extID == "" {
		return WeChatSettingsStatus{}, fmt.Errorf("%w: external_user_id required", domain.ErrInvalidInput)
	}
	contact, err := s.store.GetWeChatContact(ctx, extID)
	if err == nil && contact.Role == domain.WeChatContactRoleOwner {
		return WeChatSettingsStatus{}, fmt.Errorf("%w: 请使用解绑主人操作移除主人账号", domain.ErrInvalidInput)
	}
	if err := s.store.DeleteWeChatContact(ctx, extID); err != nil {
		return WeChatSettingsStatus{}, err
	}
	if err == nil && contact.UserID > 0 && s.binder != nil {
		_ = s.binder.DisableWeChatILinkBinding(ctx, contact.UserID, extID)
	}
	return s.Status(ctx)
}

func (s *WeChatSettingsService) UnbindOwner(ctx context.Context, ownerUserID int64) (WeChatSettingsStatus, error) {
	s.clearUserBindCodes(ownerUserID)
	settings, err := s.store.WeChatSettings(ctx)
	if err != nil {
		return WeChatSettingsStatus{}, err
	}
	prevOwner := strings.TrimSpace(settings.OwnerExternalUserID)
	if prevOwner != "" {
		_ = s.store.DeleteWeChatContact(ctx, prevOwner)
		if s.binder != nil {
			_ = s.binder.DisableWeChatILinkBinding(ctx, ownerUserID, prevOwner)
		}
	}
	settings.OwnerExternalUserID = ""
	if strings.TrimSpace(settings.BotTokenCiphertext) != "" && settings.Enabled && settings.TokenExpiresAt == nil {
		settings.Status = domain.WeChatStatusWaitingBind
	}
	settings.UpdatedAt = s.now().UTC()
	if err := s.store.SaveWeChatSettings(ctx, settings); err != nil {
		return WeChatSettingsStatus{}, err
	}
	s.mu.Lock()
	s.bindWindow = nil
	s.typingCache = map[string]wechatTypingCacheEntry{}
	s.mu.Unlock()
	s.notifyReload()
	return s.Status(ctx)
}

func (s *WeChatSettingsService) ClearLogin(ctx context.Context, ownerUserID int64) (WeChatSettingsStatus, error) {
	settings, err := s.store.WeChatSettings(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return WeChatSettingsStatus{}, err
	}
	if prev := strings.TrimSpace(settings.OwnerExternalUserID); prev != "" && s.binder != nil {
		_ = s.binder.DisableWeChatILinkBinding(ctx, ownerUserID, prev)
	}
	now := s.now().UTC()
	if err := s.store.SaveWeChatSettings(ctx, domain.WeChatSettings{
		ID:        1,
		Enabled:   false,
		Status:    domain.WeChatStatusUnconfigured,
		CreatedAt: settings.CreatedAt,
		UpdatedAt: now,
	}); err != nil {
		return WeChatSettingsStatus{}, err
	}
	s.mu.Lock()
	s.login = nil
	s.bindWindow = nil
	s.typingCache = map[string]wechatTypingCacheEntry{}
	s.lastPollErrMem = ""
	s.alertedExpired = false
	s.mu.Unlock()
	s.notifyReload()
	return s.Status(ctx)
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

func (s *WeChatSettingsService) ensureUserActive(ctx context.Context, userID int64) error {
	if s.binder == nil || userID < 1 {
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

func (s *WeChatSettingsService) clearUserBindCodes(userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for code, bind := range s.userBindCodes {
		if bind.UserID == userID {
			delete(s.userBindCodes, code)
		}
	}
}

func generateWeChatUserBindCode() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	buf := make([]byte, 0, 9)
	buf = append(buf, 'M', 'F', '-')
	for _, b := range raw {
		buf = append(buf, alphabet[int(b)%len(alphabet)])
	}
	return string(buf), nil
}

func (s *WeChatSettingsService) UserStatus(ctx context.Context, userID int64) (WeChatUserStatus, error) {
	status := WeChatUserStatus{ChannelStatus: domain.WeChatStatusUnconfigured}
	if s == nil || s.store == nil {
		return status, nil
	}
	settings, err := s.store.WeChatSettings(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return status, err
	}
	if err == nil {
		configured := strings.TrimSpace(settings.BotTokenCiphertext) != ""
		status.ChannelConfigured = configured
		status.ChannelEnabled = settings.Enabled
		if st := strings.TrimSpace(settings.Status); st != "" {
			status.ChannelStatus = st
		} else if !configured {
			status.ChannelStatus = domain.WeChatStatusUnconfigured
		}
	}
	if userID > 0 {
		contact, cErr := s.store.GetWeChatContactByUserID(ctx, userID)
		if cErr == nil && (contact.Role == domain.WeChatContactRoleOwner || contact.Role == domain.WeChatContactRoleAllowed) {
			status.Bound = true
			status.ExternalUserID = contact.ExternalUserID
			status.Role = contact.Role
			status.HasContextToken = strings.TrimSpace(contact.ContextTokenCiphertext) != ""
			if !contact.LastSeenAt.IsZero() {
				status.LastSeenAt = contact.LastSeenAt.UTC().Format(time.RFC3339)
			}
		} else if cErr != nil && !errors.Is(cErr, domain.ErrNotFound) {
			return status, cErr
		}
	}
	now := s.now().UTC()
	s.mu.Lock()
	for code, bind := range s.userBindCodes {
		if !now.Before(bind.ExpiresAt) {
			delete(s.userBindCodes, code)
		}
	}
	if !status.Bound {
		for _, bind := range s.userBindCodes {
			if bind.UserID == userID {
				status.BindCode = bind.Code
				status.BindCodeExpiresAt = bind.ExpiresAt.UTC().Format(time.RFC3339)
				break
			}
		}
	}
	s.mu.Unlock()
	return status, nil
}

func (s *WeChatSettingsService) StartUserBindCode(ctx context.Context, userID int64) (WeChatUserStatus, error) {
	if userID < 1 {
		return WeChatUserStatus{}, fmt.Errorf("%w: user_id required", domain.ErrInvalidInput)
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return WeChatUserStatus{}, err
	}
	settings, err := s.store.WeChatSettings(ctx)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return WeChatUserStatus{}, domain.NewAppError(domain.ErrorKindUnavailable, "wechat_channel_unavailable", "站点个人微信渠道尚未启用或登录已过期", "service.wechat.user_bind", false, ErrWeChatUnavailable)
		}
		return WeChatUserStatus{}, err
	}
	configured := strings.TrimSpace(settings.BotTokenCiphertext) != ""
	usable := configured && settings.Enabled && settings.Status != domain.WeChatStatusExpired && settings.Status != domain.WeChatStatusDisabled
	if !usable {
		return WeChatUserStatus{}, domain.NewAppError(domain.ErrorKindUnavailable, "wechat_channel_unavailable", "站点个人微信渠道尚未启用或登录已过期", "service.wechat.user_bind", false, ErrWeChatUnavailable)
	}
	now := s.now().UTC()
	s.mu.Lock()
	for code, bind := range s.userBindCodes {
		if !now.Before(bind.ExpiresAt) {
			delete(s.userBindCodes, code)
		}
	}
	for code, bind := range s.userBindCodes {
		if bind.UserID == userID {
			delete(s.userBindCodes, code)
		}
	}
	var code string
	for i := 0; i < 8; i++ {
		candidate, genErr := generateWeChatUserBindCode()
		if genErr != nil {
			s.mu.Unlock()
			return WeChatUserStatus{}, genErr
		}
		if _, exists := s.userBindCodes[candidate]; !exists {
			code = candidate
			break
		}
	}
	if code == "" {
		s.mu.Unlock()
		return WeChatUserStatus{}, domain.NewAppError(domain.ErrorKindUnavailable, "wechat_bind_code_failed", "生成微信绑定码失败，请稍后重试", "service.wechat.user_bind", true, nil)
	}
	s.userBindCodes[code] = wechatUserBindCode{Code: code, UserID: userID, ExpiresAt: now.Add(wechatUserBindCodeTTL)}
	s.mu.Unlock()
	return s.UserStatus(ctx, userID)
}

func (s *WeChatSettingsService) UnbindUser(ctx context.Context, userID int64) (WeChatUserStatus, error) {
	if userID < 1 {
		return WeChatUserStatus{}, fmt.Errorf("%w: user_id required", domain.ErrInvalidInput)
	}
	s.clearUserBindCodes(userID)
	contact, err := s.store.GetWeChatContactByUserID(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return s.UserStatus(ctx, userID)
		}
		return WeChatUserStatus{}, err
	}
	if contact.Role == domain.WeChatContactRoleOwner {
		if _, err := s.UnbindOwner(ctx, userID); err != nil {
			return WeChatUserStatus{}, err
		}
		return s.UserStatus(ctx, userID)
	}
	if err := s.store.DeleteWeChatContact(ctx, contact.ExternalUserID); err != nil {
		return WeChatUserStatus{}, err
	}
	if s.binder != nil {
		_ = s.binder.DisableWeChatILinkBinding(ctx, userID, contact.ExternalUserID)
	}
	return s.UserStatus(ctx, userID)
}

func (s *WeChatSettingsService) SendUserTestPush(ctx context.Context, userID int64, text string) error {
	if userID < 1 {
		return fmt.Errorf("%w: user_id required", domain.ErrInvalidInput)
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return err
	}
	contact, err := s.store.GetWeChatContactByUserID(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ErrWeChatNotBound
		}
		return err
	}
	msg := strings.TrimSpace(text)
	if msg == "" {
		msg = "messageFeed 微信绑定测试推送：通道连接正常。"
	}
	key := "wechat-user-test:" + randomLedgerNonce()
	_, _, err = s.SendProactive(ctx, userID, contact.ExternalUserID, key, msg)
	return err
}

func (s *WeChatSettingsService) RunPoll(ctx context.Context, handler WeChatInboundHandler, logger *slog.Logger) {
	if s == nil || s.store == nil || s.client == nil {
		return
	}
	for {
		if ctx.Err() != nil {
			return
		}
		_, active, err := s.loadPollCredentials(ctx)
		if err != nil || !active {
			s.waitSignal(ctx)
			continue
		}

		runPoll := func(pollCtx context.Context) error {
			runner := wechatchannel.NewPollRunner(
				s.client,
				wechatchannel.WithPollStaleWindow(s.staleWindow),
				wechatchannel.WithPollNow(s.now),
			)
			runner.Run(pollCtx, wechatchannel.PollCallbacks{
				LoadCredentials: s.loadPollCredentials,
				WaitSignal:      s.waitSignal,
				OnBatch: func(c context.Context, batch wechatchannel.PollBatch) error {
					return s.handlePollBatch(c, batch, handler)
				},
				OnTokenStale: func(c context.Context, elapsed time.Duration) {
					s.mu.Lock()
					s.lastPollErrMem = fmt.Sprintf("登录态疑似过期重试中（已持续 %ds）", int(elapsed.Seconds()))
					s.mu.Unlock()
				},
				OnTokenExpired: func(c context.Context) {
					s.handleTokenExpired(c)
				},
				OnHealthy: func(c context.Context) {
					s.handlePollHealthy(c)
				},
				OnPollError: func(c context.Context, pollErr error) {
					s.mu.Lock()
					s.lastPollErrMem = safeSummary(pollErr.Error(), 240)
					s.mu.Unlock()
				},
			}, logger)
			return nil
		}

		if s.locker != nil {
			err := s.locker.WithLock(ctx, wechatPollLockName, wechatPollLockTTL, runPoll)
			if err != nil && ctx.Err() == nil {
				if logger != nil {
					logger.Warn("wechat poll lock busy or error, backing off", "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(15 * time.Second):
				}
			}
		} else {
			_ = runPoll(ctx)
		}
	}
}

func (s *WeChatSettingsService) loadPollCredentials(ctx context.Context) (wechatchannel.PollCredentials, bool, error) {
	settings, err := s.store.WeChatSettings(ctx)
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

func (s *WeChatSettingsService) handlePollHealthy(ctx context.Context) {
	now := s.now().UTC()
	s.mu.Lock()
	s.lastPollAtMem = &now
	s.lastPollErrMem = ""
	wasAlerted := s.alertedExpired
	s.alertedExpired = false
	s.mu.Unlock()

	if wasAlerted {
		s.sendOpsAlert(ctx, "messageFeed 个人微信 iLink 登录态已恢复正常。")
	}
}

func (s *WeChatSettingsService) handleTokenExpired(ctx context.Context) {
	now := s.now().UTC()
	settings, err := s.store.WeChatSettings(ctx)
	if err == nil {
		_ = s.store.UpdateWeChatPollState(ctx, settings.PollCursor, domain.WeChatStatusExpired, &now, &now, "登录凭证已过期（code -14），请重新扫码登录", now)
	}
	s.mu.Lock()
	s.lastPollErrMem = "登录凭证已过期（code -14），请重新扫码登录"
	shouldAlert := s.shouldEmitExpiryAlertLocked(now)
	if shouldAlert {
		s.lastAlertAt = &now
		s.alertedExpired = true
	}
	s.mu.Unlock()

	if shouldAlert {
		s.sendOpsAlert(ctx, "【提醒】messageFeed 个人微信 iLink 登录态已过期，过期期间推送已自动降级为 Slack，且过期期间微信侧入站消息会丢失，请尽快打开设置页重新扫码登录。")
	}
}

func (s *WeChatSettingsService) shouldEmitExpiryAlertLocked(now time.Time) bool {
	if s.lastAlertAt != nil && now.Sub(*s.lastAlertAt) < time.Hour {
		return false
	}
	// 台北 08:00-24:00 发送窗口（00:00-07:59 攒到 08:00 再报）
	localHour := now.In(agentTimeLocation()).Hour()
	return localHour >= 8
}

func (s *WeChatSettingsService) sendOpsAlert(ctx context.Context, text string) {
	if s.slackSender == nil || strings.TrimSpace(s.slackChannel) == "" {
		return
	}
	alertCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, _ = s.slackSender.PostMessage(alertCtx, notifier.SlackMessage{
		Channel: s.slackChannel,
		Text:    text,
	})
}

func (s *WeChatSettingsService) handlePollBatch(ctx context.Context, batch wechatchannel.PollBatch, handler WeChatInboundHandler) error {
	now := s.now().UTC()
	for _, echo := range batch.Echoes {
		if echo.MessageID != "" && echo.Text != "" {
			_ = s.store.UpsertWeChatQuote(ctx, domain.WeChatQuoteEntry{
				MessageID:   echo.MessageID,
				SvrID:       echo.SvrID,
				FromRole:    "bot",
				Kind:        echo.Kind,
				TextContent: echo.Text,
				CreatedAt:   now,
			})
		}
	}

	settings, err := s.store.WeChatSettings(ctx)
	if err != nil {
		return err
	}

	for _, event := range batch.Events {
		if event.MessageID != "" {
			isNew, seenErr := s.store.MarkWeChatMessageSeen(ctx, event.MessageID, now)
			if seenErr != nil {
				return seenErr
			}
			if !isNew {
				continue
			}
		}

		// 检查 10 分钟主人绑定窗口
		if strings.TrimSpace(settings.OwnerExternalUserID) == "" {
			if boundOwner, consumed := s.tryClaimBindWindow(ctx, &settings, event); consumed {
				if boundOwner {
					settings.OwnerExternalUserID = event.ExternalUserID
					settings.Status = domain.WeChatStatusActive
				}
				continue
			}
		}

		if s.tryClaimUserBindCode(ctx, &settings, event) {
			continue
		}

		contact, cErr := s.store.GetWeChatContact(ctx, event.ExternalUserID)
		if cErr != nil || (contact.Role != domain.WeChatContactRoleOwner && contact.Role != domain.WeChatContactRoleAllowed) {
			_ = s.store.NoteUnknownWeChatSender(ctx, event.ExternalUserID, now)
			continue
		}

		if err := s.ensureUserActive(ctx, contact.UserID); err != nil {
			continue
		}

		if strings.TrimSpace(event.ContextToken) != "" {
			if ctxCipher, sealErr := s.codec.Seal(event.ContextToken); sealErr == nil {
				contact.ContextTokenCiphertext = ctxCipher
				contact.LastSeenAt = now
				contact.UpdatedAt = now
				_ = s.store.UpsertWeChatContact(ctx, contact)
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
				MessageID:   event.MessageID,
				SvrID:       event.SvrID,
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
			if found, qErr := s.store.FindWeChatQuote(ctx, q.TargetMessageID, q.TargetSvrID); qErr == nil && strings.TrimSpace(found.TextContent) != "" {
				quotedText = safeSummary(found.TextContent, 600)
			} else if q.FragmentStart != "" || q.FragmentEnd != "" {
				quotedText = strings.TrimSpace(q.FragmentStart + " … " + q.FragmentEnd)
			}
		}

		if handler != nil && contact.UserID > 0 {
			_ = handler(ctx, WeChatInboundDispatch{
				UserID:      contact.UserID,
				Event:       event,
				QuotedText:  quotedText,
				HasQuoteRef: hasQuoteRef,
			})
		}
	}

	if batch.NewCursor != "" && batch.NewCursor != settings.PollCursor {
		if err := s.store.UpdateWeChatPollState(ctx, batch.NewCursor, settings.Status, settings.TokenExpiresAt, &now, "", now); err != nil {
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

func (s *WeChatSettingsService) tryClaimBindWindow(ctx context.Context, settings *domain.WeChatSettings, event wechatchannel.InboundEvent) (bool, bool) {
	now := s.now().UTC()
	s.mu.Lock()
	win := s.bindWindow
	valid := win != nil && now.Before(win.ExpiresAt)
	if valid {
		s.bindWindow = nil
	}
	s.mu.Unlock()
	if !valid {
		return false, false
	}

	extID := strings.TrimSpace(event.ExternalUserID)
	var ctxCipher string
	if strings.TrimSpace(event.ContextToken) != "" {
		ctxCipher, _ = s.codec.Seal(event.ContextToken)
	}
	if err := s.store.UpsertWeChatContact(ctx, domain.WeChatContact{
		ExternalUserID:         extID,
		UserID:                 win.OwnerUserID,
		Role:                   domain.WeChatContactRoleOwner,
		ContextTokenCiphertext: ctxCipher,
		FirstSeenAt:            now,
		LastSeenAt:             now,
		SeenCount:              1,
		CreatedAt:              now,
		UpdatedAt:              now,
	}); err != nil {
		return false, false
	}
	if s.binder != nil {
		_, _ = s.binder.BindWeChatILinkAccount(ctx, win.OwnerUserID, extID)
	}

	settings.OwnerUserID = win.OwnerUserID
	settings.OwnerExternalUserID = extID
	settings.Status = domain.WeChatStatusActive
	settings.UpdatedAt = now
	_ = s.store.SaveWeChatSettings(ctx, *settings)

	_, _, _ = s.SendText(ctx, extID, "bind-welcome-1:"+extID, "已成功绑定 messageFeed 个人微信助理。")
	_, _, _ = s.SendText(ctx, extID, "bind-welcome-2:"+extID, "现在可以直接在这里发送消息或图片与主力会话对话，也可以在规则中把早报/晚报目标切换为微信推送。")
	return true, true
}

func (s *WeChatSettingsService) tryClaimUserBindCode(ctx context.Context, settings *domain.WeChatSettings, event wechatchannel.InboundEvent) bool {
	text := strings.TrimSpace(event.Text)
	if text == "" {
		return false
	}
	matches := wechatUserBindCodePattern.FindStringSubmatch(text)
	if len(matches) != 2 {
		return false
	}
	code := strings.ToUpper(strings.TrimSpace(matches[1]))
	now := s.now().UTC()
	s.mu.Lock()
	bind, ok := s.userBindCodes[code]
	if ok && !now.Before(bind.ExpiresAt) {
		delete(s.userBindCodes, code)
		ok = false
	}
	s.mu.Unlock()
	if !ok {
		return false
	}
	if s.binder != nil {
		active, err := s.binder.IsUserActive(ctx, bind.UserID)
		if err != nil || !active {
			s.mu.Lock()
			if current, exists := s.userBindCodes[code]; exists && current.UserID == bind.UserID {
				delete(s.userBindCodes, code)
			}
			s.mu.Unlock()
			return true
		}
	}
	extID := strings.TrimSpace(event.ExternalUserID)
	if extID == "" {
		return false
	}
	if existing, err := s.store.GetWeChatContact(ctx, extID); err == nil {
		if existing.UserID > 0 && existing.UserID != bind.UserID && (existing.Role == domain.WeChatContactRoleOwner || existing.Role == domain.WeChatContactRoleAllowed) {
			key := "wechat-bind-conflict:" + firstNonEmptyString(event.MessageID, randomLedgerNonce())
			_, _, _ = s.SendText(ctx, extID, key, "该微信号已绑定其他 messageFeed 账号，请先在原账号解绑后再试。")
			return true
		}
	}
	if previous, err := s.store.GetWeChatContactByUserID(ctx, bind.UserID); err == nil && previous.Role == domain.WeChatContactRoleAllowed && previous.ExternalUserID != "" && previous.ExternalUserID != extID {
		if delErr := s.store.DeleteWeChatContact(ctx, previous.ExternalUserID); delErr == nil {
			if s.binder != nil {
				_ = s.binder.DisableWeChatILinkBinding(ctx, bind.UserID, previous.ExternalUserID)
			}
		}
	}
	role := domain.WeChatContactRoleAllowed
	ownerUpdated := false
	if bind.UserID == settings.OwnerUserID && strings.TrimSpace(settings.OwnerExternalUserID) == "" {
		role = domain.WeChatContactRoleOwner
		settings.OwnerExternalUserID = extID
		settings.Status = domain.WeChatStatusActive
		ownerUpdated = true
	}
	var ctxCipher string
	if strings.TrimSpace(event.ContextToken) != "" {
		ctxCipher, _ = s.codec.Seal(event.ContextToken)
	}
	if err := s.store.UpsertWeChatContact(ctx, domain.WeChatContact{
		ExternalUserID:         extID,
		UserID:                 bind.UserID,
		Role:                   role,
		ContextTokenCiphertext: ctxCipher,
		FirstSeenAt:            now,
		LastSeenAt:             now,
		SeenCount:              1,
		CreatedAt:              now,
		UpdatedAt:              now,
	}); err != nil {
		return true
	}
	if s.binder != nil {
		_, _ = s.binder.BindWeChatILinkAccount(ctx, bind.UserID, extID)
	}
	if ownerUpdated {
		settings.UpdatedAt = now
		if err := s.store.SaveWeChatSettings(ctx, *settings); err == nil {
			s.notifyReload()
		}
	}
	s.mu.Lock()
	if current, exists := s.userBindCodes[code]; exists && current.UserID == bind.UserID {
		delete(s.userBindCodes, code)
	}
	s.mu.Unlock()
	confirmKey := fmt.Sprintf("wechat-bind-confirm:%d:%s:%s", bind.UserID, extID, code)
	_, _, _ = s.SendText(ctx, extID, confirmKey, "已成功绑定 messageFeed 个人微信。现在可以直接在这里发送消息与个人助理对话，也可以在规则中将早报/晚报目标切换为微信推送。")
	return true
}

func (s *WeChatSettingsService) activeTokenAndBase(ctx context.Context) (domain.WeChatSettings, string, *wechatchannel.Client, error) {
	if s == nil || s.store == nil || !s.canSave {
		return domain.WeChatSettings{}, "", nil, ErrWeChatUnavailable
	}
	settings, err := s.store.WeChatSettings(ctx)
	if err != nil {
		return domain.WeChatSettings{}, "", nil, ErrWeChatUnavailable
	}
	if !settings.Enabled || settings.Status == domain.WeChatStatusExpired || settings.Status == domain.WeChatStatusDisabled || strings.TrimSpace(settings.BotTokenCiphertext) == "" {
		return domain.WeChatSettings{}, "", nil, ErrWeChatUnavailable
	}
	token, err := s.codec.Open(settings.BotTokenCiphertext)
	if err != nil || strings.TrimSpace(token) == "" {
		return domain.WeChatSettings{}, "", nil, ErrWeChatUnavailable
	}
	return settings, token, s.client.WithBaseURL(settings.BaseURL), nil
}

func (s *WeChatSettingsService) SendText(ctx context.Context, toUserID string, idempotencyKey string, text string) (notifier.ChannelSendResult, int, error) {
	settings, token, client, err := s.activeTokenAndBase(ctx)
	if err != nil {
		return notifier.ChannelSendResult{}, 0, err
	}
	target := strings.TrimSpace(toUserID)
	if target == "" {
		target = strings.TrimSpace(settings.OwnerExternalUserID)
	}
	if target == "" {
		return notifier.ChannelSendResult{}, 0, ErrWeChatUnavailable
	}
	contact, cErr := s.store.GetWeChatContact(ctx, target)
	var contextToken string
	if cErr == nil && strings.TrimSpace(contact.ContextTokenCiphertext) != "" {
		if plain, decErr := s.codec.Open(contact.ContextTokenCiphertext); decErr == nil {
			contextToken = plain
		}
	}
	return s.sendWithLedger(ctx, client, token, target, contextToken, false, idempotencyKey, text)
}

func (s *WeChatSettingsService) SendProactive(ctx context.Context, userID int64, toUserID string, idempotencyKey string, text string) (notifier.ChannelSendResult, int, error) {
	settings, token, client, err := s.activeTokenAndBase(ctx)
	if err != nil {
		return notifier.ChannelSendResult{}, 0, err
	}
	if userID > 0 {
		if err := s.ensureUserActive(ctx, userID); err != nil {
			return notifier.ChannelSendResult{}, 0, err
		}
	}
	target := strings.TrimSpace(toUserID)
	if target != "" && !strings.Contains(target, "@") {
		target = ""
	}
	decryptCtx := func(cipher string) string {
		if strings.TrimSpace(cipher) == "" {
			return ""
		}
		if plain, decErr := s.codec.Open(cipher); decErr == nil {
			return plain
		}
		return ""
	}

	var contextToken string
	isNonOwnerUser := userID > 0 && userID != settings.OwnerUserID
	if target != "" {
		if isNonOwnerUser {
			contact, cErr := s.store.GetWeChatContact(ctx, target)
			if cErr != nil {
				if errors.Is(cErr, domain.ErrNotFound) {
					return notifier.ChannelSendResult{}, 0, domain.NewAppError(domain.ErrorKindForbidden, "wechat_target_forbidden", "无权向该微信号推送消息", "service.wechat.send_proactive", false, nil)
				}
				return notifier.ChannelSendResult{}, 0, cErr
			}
			if contact.UserID != userID || (contact.Role != domain.WeChatContactRoleOwner && contact.Role != domain.WeChatContactRoleAllowed) {
				return notifier.ChannelSendResult{}, 0, domain.NewAppError(domain.ErrorKindForbidden, "wechat_target_forbidden", "无权向该微信号推送消息", "service.wechat.send_proactive", false, nil)
			}
			contextToken = decryptCtx(contact.ContextTokenCiphertext)
		} else if contact, cErr := s.store.GetWeChatContact(ctx, target); cErr == nil {
			contextToken = decryptCtx(contact.ContextTokenCiphertext)
		}
	} else {
		if userID > 0 {
			contact, cErr := s.store.GetWeChatContactByUserID(ctx, userID)
			if cErr == nil {
				target = strings.TrimSpace(contact.ExternalUserID)
				contextToken = decryptCtx(contact.ContextTokenCiphertext)
			} else if !errors.Is(cErr, domain.ErrNotFound) {
				return notifier.ChannelSendResult{}, 0, cErr
			}
			if target == "" && isNonOwnerUser {
				return notifier.ChannelSendResult{}, 0, ErrWeChatNotBound
			}
		} else {
			owner, oErr := s.store.GetOwnerWeChatContact(ctx, userID)
			if oErr == nil {
				target = strings.TrimSpace(owner.ExternalUserID)
				contextToken = decryptCtx(owner.ContextTokenCiphertext)
			}
		}
	}
	if target == "" {
		if isNonOwnerUser {
			return notifier.ChannelSendResult{}, 0, ErrWeChatNotBound
		}
		target = strings.TrimSpace(settings.OwnerExternalUserID)
	}
	if target == "" {
		return notifier.ChannelSendResult{}, 0, ErrWeChatUnavailable
	}
	if contextToken == "" {
		if contact, cErr := s.store.GetWeChatContact(ctx, target); cErr == nil {
			contextToken = decryptCtx(contact.ContextTokenCiphertext)
		}
	}
	return s.sendWithLedger(ctx, client, token, target, contextToken, true, idempotencyKey, text)
}

func (s *WeChatSettingsService) sendWithLedger(
	ctx context.Context,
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
			return lastResult, sentCount, sendErr
		}
		outcome := wechatchannel.ClassifySendResponse(res, true)
		if outcome == wechatchannel.SendOutcomeTokenExpired {
			_ = s.store.UpdateWeChatSendLedger(ctx, partKey, domain.WeChatSendStatusUnknown, "", s.now().UTC())
			s.handleTokenExpired(ctx)
			return lastResult, sentCount, wechatchannel.ErrTokenExpired
		}
		if outcome != wechatchannel.SendOutcomeOK {
			_ = s.store.UpdateWeChatSendLedger(ctx, partKey, domain.WeChatSendStatusUnknown, res.MessageID.String(), s.now().UTC())
			return lastResult, sentCount, fmt.Errorf("wechat send rejected code=%d ret=%d msg=%s", res.Code, res.Ret, res.ErrMsg)
		}
		_ = s.store.UpdateWeChatSendLedger(ctx, partKey, domain.WeChatSendStatusSent, res.MessageID.String(), s.now().UTC())
		_ = s.store.UpsertWeChatQuote(ctx, domain.WeChatQuoteEntry{
			MessageID:   res.MessageID.String(),
			FromRole:    "bot",
			Kind:        "text",
			TextContent: chunk,
			CreatedAt:   s.now().UTC(),
		})
		lastResult = notifier.ChannelSendResult{MessageID: res.MessageID.String()}
		sentCount++
	}
	return lastResult, sentCount, nil
}

func (s *WeChatSettingsService) SendTyping(ctx context.Context, toUserID string, start bool) {
	_, token, client, err := s.activeTokenAndBase(ctx)
	if err != nil {
		return
	}
	target := strings.TrimSpace(toUserID)
	if target == "" {
		return
	}
	now := s.now().UTC()

	var ctxTok string
	loadCtxToken := func() string {
		if ctxTok != "" {
			return ctxTok
		}
		contact, cErr := s.store.GetWeChatContact(ctx, target)
		if cErr != nil || strings.TrimSpace(contact.ContextTokenCiphertext) == "" {
			return ""
		}
		plain, decErr := s.codec.Open(contact.ContextTokenCiphertext)
		if decErr != nil {
			return ""
		}
		ctxTok = strings.TrimSpace(plain)
		return ctxTok
	}

	fetchTicket := func() (string, error) {
		tok := loadCtxToken()
		if tok == "" {
			return "", fmt.Errorf("missing context token")
		}
		fetched, cfgErr := client.GetConfig(ctx, token, target, tok)
		if cfgErr != nil {
			return "", cfgErr
		}
		if fetched == "" {
			return "", fmt.Errorf("empty typing ticket")
		}
		s.mu.Lock()
		s.typingCache[target] = wechatTypingCacheEntry{Ticket: fetched, FetchedAt: now}
		s.mu.Unlock()
		return fetched, nil
	}

	s.mu.Lock()
	cached, ok := s.typingCache[target]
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
			slog.Warn("wechat ilink sendtyping failed", "stage", "getconfig", "start", start, "error", fErr)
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
			delete(s.typingCache, target)
			s.mu.Unlock()
			refreshed, fErr := fetchTicket()
			if fErr != nil {
				slog.Warn("wechat ilink sendtyping failed", "stage", "getconfig_retry", "start", start, "error", fErr)
				return
			}
			if retryErr := client.SendTyping(ctx, token, target, refreshed, status); retryErr != nil {
				slog.Warn("wechat ilink sendtyping failed", "stage", "send_retry", "start", start, "error", retryErr)
			}
			return
		}
		slog.Warn("wechat ilink sendtyping failed", "stage", "send", "start", start, "error", sendErr)
	}
}

func (s *WeChatSettingsService) DownloadInboundMedia(ctx context.Context, item wechatchannel.RawMessageItem) ([]byte, string, error) {
	if s == nil || s.client == nil {
		return nil, "", ErrWeChatUnavailable
	}
	return s.client.DownloadMediaItem(ctx, item, s.cfg.MediaMaxBytes)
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
