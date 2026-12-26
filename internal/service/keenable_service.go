package service

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/keenable"
)

const (
	keenableDefaultDailyCallLimit           = 100
	keenableDefaultRPSLimit                 = 2
	keenableDefaultEnrichmentDailyLimit     = 30
	keenableDefaultDiscoveryIntervalMinutes = 120
	keenableDefaultDiscoveryMaxResults      = 5
	keenableBackoffBase                     = 30 * time.Second
	keenableBackoffMax                      = 30 * time.Minute
	keenableInsufficientCreditsCooldown     = time.Hour
)

func keenableInsufficientCreditsActive(settings domain.KeenableUserSettings, now time.Time) bool {
	if settings.CreditsRemaining == nil || *settings.CreditsRemaining > 0 {
		return false
	}
	// 额度归零后静默冷却 1 小时再放行探活，避免用户充值后永久锁死或被迫轮换 API Key。
	if settings.CreditsUpdatedAt != nil && !now.Before(settings.CreditsUpdatedAt.Add(keenableInsufficientCreditsCooldown)) {
		return false
	}
	return true
}

type KeenableStore interface {
	GetKeenableUserSettings(ctx context.Context, userID int64) (domain.KeenableUserSettings, error)
	SaveKeenableUserSettings(ctx context.Context, settings domain.KeenableUserSettings) (domain.KeenableUserSettings, error)
	ConsumeKeenableDailyCall(ctx context.Context, userID int64, usageDate time.Time, kind domain.KeenableCallKind, dailyCallLimit int, enrichmentDailyLimit int) (domain.KeenableDailyUsage, bool, error)
	RecordKeenableSuccess(ctx context.Context, userID int64, usageDate time.Time, creditsRemaining *float64, startedAt time.Time, completedAt time.Time) error
	RecordKeenableFailure(ctx context.Context, userID int64, consecutiveFailures int, backoffUntil time.Time, lastError string, now time.Time) error
	RecordKeenableInsufficientCredits(ctx context.Context, userID int64, now time.Time) error
}

type KeenableServiceOption func(*KeenableService)

type KeenableService struct {
	store         KeenableStore
	codec         agentLLMConfigCodec
	canSave       bool
	now           func() time.Time
	baseURL       string
	httpClient    *http.Client
	clientFactory func(apiKey string) (*keenable.Client, error)
	limiterMu     sync.Mutex
	limiters      map[int64]*keenableTokenBucket
}

func NewKeenableService(store KeenableStore, cfg config.Config, options ...KeenableServiceOption) *KeenableService {
	secret := AgentLLMConfigSecretFromConfig(cfg)
	codec := newAgentLLMConfigCodecWithNamespace(secret, "keenable")
	service := &KeenableService{
		store:    store,
		codec:    codec,
		canSave:  codec.configured,
		now:      time.Now,
		limiters: map[int64]*keenableTokenBucket{},
	}
	for _, option := range options {
		if option != nil {
			option(service)
		}
	}
	if service.now == nil {
		service.now = time.Now
	}
	if service.limiters == nil {
		service.limiters = map[int64]*keenableTokenBucket{}
	}
	return service
}

func WithKeenableNow(now func() time.Time) KeenableServiceOption {
	return func(service *KeenableService) {
		service.now = now
	}
}

func WithKeenableBaseURL(baseURL string) KeenableServiceOption {
	return func(service *KeenableService) {
		service.baseURL = strings.TrimSpace(baseURL)
	}
}

func WithKeenableHTTPClient(httpClient *http.Client) KeenableServiceOption {
	return func(service *KeenableService) {
		service.httpClient = httpClient
	}
}

func WithKeenableClientFactory(factory func(apiKey string) (*keenable.Client, error)) KeenableServiceOption {
	return func(service *KeenableService) {
		service.clientFactory = factory
	}
}

type KeenableDailyUsageStatus struct {
	UsageDate       string  `json:"usage_date"`
	TotalCalls      int     `json:"total_calls"`
	SearchCalls     int     `json:"search_calls"`
	FetchCalls      int     `json:"fetch_calls"`
	EnrichmentCalls int     `json:"enrichment_calls"`
	DiscoveryCalls  int     `json:"discovery_calls"`
	AgentCalls      int     `json:"agent_calls"`
	CreditsSpent    float64 `json:"credits_spent"`
}

type KeenableSettingsStatus struct {
	CanSave                  bool                     `json:"can_save"`
	Configured               bool                     `json:"configured"`
	HasAPIKey                bool                     `json:"has_api_key"`
	Enabled                  bool                     `json:"enabled"`
	APIKeyHint               string                   `json:"api_key_hint"`
	DailyCallLimit           int                      `json:"daily_call_limit"`
	RPSLimit                 int                      `json:"rps_limit"`
	EnrichmentEnabled        bool                     `json:"enrichment_enabled"`
	EnrichmentDailyLimit     int                      `json:"enrichment_daily_limit"`
	DiscoveryEnabled         bool                     `json:"discovery_enabled"`
	DiscoveryKeywords        []string                 `json:"discovery_keywords"`
	DiscoveryIntervalMinutes int                      `json:"discovery_interval_minutes"`
	DiscoveryMaxResults      int                      `json:"discovery_max_results"`
	LastDiscoveryAt          *time.Time               `json:"last_discovery_at"`
	CreditsRemaining         *float64                 `json:"credits_remaining"`
	CreditsUpdatedAt         *time.Time               `json:"credits_updated_at"`
	BackoffUntil             *time.Time               `json:"backoff_until"`
	ConsecutiveFailures      int                      `json:"consecutive_failures"`
	LastError                string                   `json:"last_error"`
	TodayUsage               KeenableDailyUsageStatus `json:"today_usage"`
}

type UpdateKeenableSettingsInput struct {
	Enabled                  *bool     `json:"enabled"`
	APIKey                   *string   `json:"api_key"`
	ClearAPIKey              bool      `json:"clear_api_key"`
	DailyCallLimit           *int      `json:"daily_call_limit"`
	RPSLimit                 *int      `json:"rps_limit"`
	EnrichmentEnabled        *bool     `json:"enrichment_enabled"`
	EnrichmentDailyLimit     *int      `json:"enrichment_daily_limit"`
	DiscoveryEnabled         *bool     `json:"discovery_enabled"`
	DiscoveryKeywords        *[]string `json:"discovery_keywords"`
	DiscoveryIntervalMinutes *int      `json:"discovery_interval_minutes"`
	DiscoveryMaxResults      *int      `json:"discovery_max_results"`
}

type keenableTokenBucket struct {
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
}

func defaultKeenableUserSettings(userID int64) domain.KeenableUserSettings {
	return domain.KeenableUserSettings{
		UserID:                   userID,
		Enabled:                  false,
		DailyCallLimit:           keenableDefaultDailyCallLimit,
		RPSLimit:                 keenableDefaultRPSLimit,
		EnrichmentEnabled:        false,
		EnrichmentDailyLimit:     keenableDefaultEnrichmentDailyLimit,
		DiscoveryEnabled:         false,
		DiscoveryKeywords:        []string{},
		DiscoveryIntervalMinutes: keenableDefaultDiscoveryIntervalMinutes,
		DiscoveryMaxResults:      keenableDefaultDiscoveryMaxResults,
	}
}

func normalizeKeenableSettings(settings domain.KeenableUserSettings) domain.KeenableUserSettings {
	if settings.DailyCallLimit <= 0 {
		settings.DailyCallLimit = keenableDefaultDailyCallLimit
	}
	if settings.RPSLimit <= 0 {
		settings.RPSLimit = keenableDefaultRPSLimit
	}
	if settings.RPSLimit > 5 {
		settings.RPSLimit = 5
	}
	if settings.EnrichmentDailyLimit < 0 {
		settings.EnrichmentDailyLimit = keenableDefaultEnrichmentDailyLimit
	}
	if settings.DiscoveryIntervalMinutes <= 0 {
		settings.DiscoveryIntervalMinutes = keenableDefaultDiscoveryIntervalMinutes
	}
	if settings.DiscoveryMaxResults <= 0 {
		settings.DiscoveryMaxResults = keenableDefaultDiscoveryMaxResults
	}
	if settings.DiscoveryMaxResults > 50 {
		settings.DiscoveryMaxResults = 50
	}
	if settings.DiscoveryKeywords == nil {
		settings.DiscoveryKeywords = []string{}
	}
	return settings
}

func (s *KeenableService) statusFromSettings(settings domain.KeenableUserSettings) KeenableSettingsStatus {
	keywords := append([]string(nil), settings.DiscoveryKeywords...)
	if keywords == nil {
		keywords = []string{}
	}
	configured := strings.TrimSpace(settings.APIKeyCiphertext) != ""
	return KeenableSettingsStatus{
		CanSave:                  s != nil && s.canSave,
		Configured:               configured,
		HasAPIKey:                configured,
		Enabled:                  settings.Enabled,
		APIKeyHint:               settings.APIKeyHint,
		DailyCallLimit:           settings.DailyCallLimit,
		RPSLimit:                 settings.RPSLimit,
		EnrichmentEnabled:        settings.EnrichmentEnabled,
		EnrichmentDailyLimit:     settings.EnrichmentDailyLimit,
		DiscoveryEnabled:         settings.DiscoveryEnabled,
		DiscoveryKeywords:        keywords,
		DiscoveryIntervalMinutes: settings.DiscoveryIntervalMinutes,
		DiscoveryMaxResults:      settings.DiscoveryMaxResults,
		LastDiscoveryAt:          settings.LastDiscoveryAt,
		CreditsRemaining:         settings.CreditsRemaining,
		CreditsUpdatedAt:         settings.CreditsUpdatedAt,
		BackoffUntil:             settings.BackoffUntil,
		ConsecutiveFailures:      settings.ConsecutiveFailures,
		LastError:                settings.LastError,
	}
}

func (s *KeenableService) GetSettings(ctx context.Context, userID int64) (KeenableSettingsStatus, error) {
	if userID <= 0 {
		return KeenableSettingsStatus{}, keenableAppError(domain.ErrorKindInvalidInput, "keenable_invalid_user", "用户标识无效", "keenable.settings.get", false, nil)
	}
	if s == nil || s.store == nil {
		return KeenableSettingsStatus{}, keenableAppError(domain.ErrorKindUnavailable, "keenable_unavailable", "Keenable 服务不可用", "keenable.settings.get", true, nil)
	}
	settings, err := s.store.GetKeenableUserSettings(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			status := s.statusFromSettings(defaultKeenableUserSettings(userID))
			status.TodayUsage = s.loadTodayUsage(ctx, userID, s.currentTime())
			return status, nil
		}
		return KeenableSettingsStatus{}, err
	}
	settings = normalizeKeenableSettings(settings)
	status := s.statusFromSettings(settings)
	status.TodayUsage = s.loadTodayUsage(ctx, userID, s.currentTime())
	return status, nil
}

func (s *KeenableService) UpdateSettings(ctx context.Context, userID int64, input UpdateKeenableSettingsInput) (KeenableSettingsStatus, error) {
	if userID <= 0 {
		return KeenableSettingsStatus{}, keenableAppError(domain.ErrorKindInvalidInput, "keenable_invalid_user", "用户标识无效", "keenable.settings.update", false, nil)
	}
	if s == nil || s.store == nil {
		return KeenableSettingsStatus{}, keenableAppError(domain.ErrorKindUnavailable, "keenable_unavailable", "Keenable 服务不可用", "keenable.settings.update", true, nil)
	}
	if !s.canSave {
		return KeenableSettingsStatus{}, keenableAppError(domain.ErrorKindUnavailable, "keenable_secret_required", "服务端未配置加密密钥，无法保存 Keenable 设置", "keenable.settings.update", false, nil)
	}
	settings, err := s.store.GetKeenableUserSettings(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			settings = defaultKeenableUserSettings(userID)
		} else {
			return KeenableSettingsStatus{}, err
		}
	} else {
		settings = normalizeKeenableSettings(settings)
		settings.UserID = userID
	}

	wasEnabled := settings.Enabled
	keyChanged := false
	keyCleared := false
	if input.APIKey != nil || input.ClearAPIKey {
		rawKey := ""
		if input.APIKey != nil {
			rawKey = strings.TrimSpace(*input.APIKey)
		}
		if input.ClearAPIKey || rawKey == "" {
			settings.APIKeyCiphertext = ""
			settings.APIKeyHint = ""
			keyCleared = true
		} else {
			ciphertext, sealErr := s.codec.Seal(rawKey)
			if sealErr != nil {
				return KeenableSettingsStatus{}, keenableAppError(domain.ErrorKindInternal, "keenable_encrypt_failed", "保存 Keenable API Key 失败", "keenable.settings.update", false, sealErr)
			}
			settings.APIKeyCiphertext = ciphertext
			settings.APIKeyHint = maskKeenableAPIKey(rawKey)
			keyChanged = true
		}
	}
	reEnabledOrCreditsReset := input.Enabled != nil && *input.Enabled &&
		(!wasEnabled || (settings.CreditsRemaining != nil && *settings.CreditsRemaining <= 0))
	if keyChanged || keyCleared || reEnabledOrCreditsReset {
		settings.BackoffUntil = nil
		settings.ConsecutiveFailures = 0
		settings.LastError = ""
		settings.CreditsRemaining = nil
		settings.CreditsUpdatedAt = nil
	}
	if keyChanged && input.Enabled == nil {
		settings.Enabled = true
	}
	if keyCleared {
		settings.Enabled = false
	}

	if input.Enabled != nil {
		settings.Enabled = *input.Enabled
	}
	if input.DailyCallLimit != nil {
		value := *input.DailyCallLimit
		if value < 1 || value > 1000000 {
			return KeenableSettingsStatus{}, keenableAppError(domain.ErrorKindInvalidInput, "keenable_invalid_daily_limit", "每日调用上限必须在 1 到 1000000 之间", "keenable.settings.update", false, nil)
		}
		settings.DailyCallLimit = value
	}
	if input.RPSLimit != nil {
		value := *input.RPSLimit
		if value < 1 || value > 5 {
			return KeenableSettingsStatus{}, keenableAppError(domain.ErrorKindInvalidInput, "keenable_invalid_rps_limit", "每秒请求上限必须在 1 到 5 之间", "keenable.settings.update", false, nil)
		}
		settings.RPSLimit = value
	}
	if input.EnrichmentEnabled != nil {
		settings.EnrichmentEnabled = *input.EnrichmentEnabled
	}
	if input.EnrichmentDailyLimit != nil {
		value := *input.EnrichmentDailyLimit
		if value < 0 || value > 1000000 {
			return KeenableSettingsStatus{}, keenableAppError(domain.ErrorKindInvalidInput, "keenable_invalid_enrichment_limit", "正文补全每日上限必须在 0 到 1000000 之间", "keenable.settings.update", false, nil)
		}
		settings.EnrichmentDailyLimit = value
	}
	if input.DiscoveryEnabled != nil {
		settings.DiscoveryEnabled = *input.DiscoveryEnabled
	}
	if input.DiscoveryKeywords != nil {
		keywords, keywordErr := normalizeKeenableDiscoveryKeywords(*input.DiscoveryKeywords)
		if keywordErr != nil {
			return KeenableSettingsStatus{}, keywordErr
		}
		settings.DiscoveryKeywords = keywords
	}
	if input.DiscoveryIntervalMinutes != nil {
		value := *input.DiscoveryIntervalMinutes
		if value < 1 || value > 525600 {
			return KeenableSettingsStatus{}, keenableAppError(domain.ErrorKindInvalidInput, "keenable_invalid_discovery_interval", "发现任务间隔必须大于 0 分钟", "keenable.settings.update", false, nil)
		}
		settings.DiscoveryIntervalMinutes = value
	}
	if input.DiscoveryMaxResults != nil {
		value := *input.DiscoveryMaxResults
		if value < 1 || value > 50 {
			return KeenableSettingsStatus{}, keenableAppError(domain.ErrorKindInvalidInput, "keenable_invalid_discovery_results", "发现任务结果数量必须在 1 到 50 之间", "keenable.settings.update", false, nil)
		}
		settings.DiscoveryMaxResults = value
	}
	if strings.TrimSpace(settings.APIKeyCiphertext) == "" {
		settings.Enabled = false
	}
	now := s.currentTime()
	settings.UserID = userID
	if settings.CreatedAt.IsZero() {
		settings.CreatedAt = now
	}
	settings.UpdatedAt = now
	saved, err := s.store.SaveKeenableUserSettings(ctx, settings)
	if err != nil {
		return KeenableSettingsStatus{}, err
	}
	saved = normalizeKeenableSettings(saved)
	status := s.statusFromSettings(saved)
	status.TodayUsage = s.loadTodayUsage(ctx, userID, s.currentTime())
	return status, nil
}

func (s *KeenableService) loadTodayUsage(ctx context.Context, userID int64, now time.Time) KeenableDailyUsageStatus {
	result := KeenableDailyUsageStatus{UsageDate: now.UTC().Format("2006-01-02")}
	if s == nil || s.store == nil {
		return result
	}
	reader, ok := s.store.(interface {
		GetKeenableDailyUsage(ctx context.Context, userID int64, usageDate time.Time) (domain.KeenableDailyUsage, error)
	})
	if !ok {
		return result
	}
	usage, err := reader.GetKeenableDailyUsage(ctx, userID, keenableUsageDate(now))
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			slog.Warn("keenable load today usage failed", "user_id", userID, "error", err)
		}
		return result
	}
	result.TotalCalls = usage.TotalCalls
	result.SearchCalls = usage.SearchCalls
	result.FetchCalls = usage.FetchCalls
	result.EnrichmentCalls = usage.EnrichmentCalls
	result.DiscoveryCalls = usage.DiscoveryCalls
	result.AgentCalls = usage.AgentCalls
	result.CreditsSpent = usage.CreditsSpent
	return result
}

func (s *KeenableService) Search(ctx context.Context, userID int64, request keenable.SearchRequest) (keenable.SearchResponse, error) {
	return s.SearchForUser(ctx, userID, domain.KeenableCallSourceSearch, request)
}

func (s *KeenableService) SearchForUser(ctx context.Context, userID int64, source domain.KeenableCallSource, request keenable.SearchRequest) (keenable.SearchResponse, error) {
	var response keenable.SearchResponse
	err := s.execute(ctx, userID, domain.KeenableCallKind(source), func(client *keenable.Client, settings domain.KeenableUserSettings) (*float64, error) {
		result, callErr := client.Search(ctx, request)
		if callErr != nil {
			return nil, callErr
		}
		response = result
		return result.Usage.CreditsRemaining, nil
	})
	if err != nil {
		return keenable.SearchResponse{}, err
	}
	return response, nil
}

func (s *KeenableService) Fetch(ctx context.Context, userID int64, request keenable.FetchRequest) (keenable.FetchResponse, error) {
	return s.FetchForUser(ctx, userID, domain.KeenableCallSourceFetch, request)
}

func (s *KeenableService) FetchForUser(ctx context.Context, userID int64, source domain.KeenableCallSource, request keenable.FetchRequest) (keenable.FetchResponse, error) {
	var response keenable.FetchResponse
	err := s.execute(ctx, userID, domain.KeenableCallKind(source), func(client *keenable.Client, settings domain.KeenableUserSettings) (*float64, error) {
		result, callErr := client.Fetch(ctx, request)
		if callErr != nil {
			return nil, callErr
		}
		response = result
		return result.EffectiveCreditsRemaining(), nil
	})
	if err != nil {
		return keenable.FetchResponse{}, err
	}
	return response, nil
}

func (s *KeenableService) execute(
	ctx context.Context,
	userID int64,
	kind domain.KeenableCallKind,
	call func(client *keenable.Client, settings domain.KeenableUserSettings) (*float64, error),
) error {
	if userID <= 0 {
		return keenableAppError(domain.ErrorKindInvalidInput, "keenable_invalid_user", "用户标识无效", "keenable.execute", false, nil)
	}
	if s == nil || s.store == nil {
		return keenableAppError(domain.ErrorKindUnavailable, "keenable_unavailable", "Keenable 服务不可用", "keenable.execute", true, nil)
	}
	if !s.codec.configured {
		return keenableAppError(domain.ErrorKindUnavailable, "keenable_secret_required", "服务端未配置加密密钥", "keenable.execute", false, nil)
	}
	if !kind.Valid() {
		return keenableAppError(domain.ErrorKindInvalidInput, "keenable_invalid_call_kind", "Keenable 调用类型无效", "keenable.execute", false, nil)
	}
	settings, err := s.store.GetKeenableUserSettings(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return keenableAppError(domain.ErrorKindForbidden, "keenable_disabled", "Keenable 尚未配置", "keenable.execute", false, err)
		}
		return err
	}
	settings = normalizeKeenableSettings(settings)
	now := s.currentTime()
	if !settings.Enabled || strings.TrimSpace(settings.APIKeyCiphertext) == "" {
		return keenableAppError(domain.ErrorKindForbidden, "keenable_disabled", "Keenable 尚未启用", "keenable.execute", false, nil)
	}
	if settings.BackoffUntil != nil && now.Before(*settings.BackoffUntil) {
		return keenableAppError(domain.ErrorKindRateLimited, "keenable_backoff_active", "Keenable 调用处于退避期", "keenable.execute", true, nil)
	}
	if keenableInsufficientCreditsActive(settings, now) {
		return keenableAppError(domain.ErrorKindRateLimited, "keenable_insufficient_credits", "Keenable 额度已用完", "keenable.execute", false, nil)
	}
	apiKey, err := s.codec.Open(settings.APIKeyCiphertext)
	if err != nil {
		return keenableAppError(domain.ErrorKindInternal, "keenable_decrypt_failed", "无法解密 Keenable API Key", "keenable.execute", false, err)
	}
	if !s.allowKeenableRate(userID, settings.RPSLimit, now) {
		return keenableAppError(domain.ErrorKindRateLimited, "keenable_rate_limited", "Keenable 本地限流已触发", "keenable.execute", true, nil)
	}
	usageDate := keenableUsageDate(now)
	if _, allowed, err := s.store.ConsumeKeenableDailyCall(ctx, userID, usageDate, kind, settings.DailyCallLimit, settings.EnrichmentDailyLimit); err != nil {
		return err
	} else if !allowed {
		return keenableAppError(domain.ErrorKindRateLimited, "keenable_daily_limit_exceeded", "Keenable 当日调用额度已用完", "keenable.execute", false, nil)
	}
	client, err := s.newKeenableClient(apiKey)
	if err != nil {
		return err
	}
	startedAt := now
	creditsRemaining, callErr := call(client, settings)
	completedAt := s.currentTime()
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if callErr != nil {
		s.recordKeenableCallError(persistCtx, userID, apiKey, settings, completedAt, callErr)
		return callErr
	}
	if err := s.store.RecordKeenableSuccess(persistCtx, userID, usageDate, creditsRemaining, startedAt, completedAt); err != nil {
		slog.Warn("keenable record success failed", "user_id", userID, "error", err)
	}
	return nil
}

func (s *KeenableService) recordKeenableCallError(
	ctx context.Context,
	userID int64,
	apiKey string,
	settings domain.KeenableUserSettings,
	now time.Time,
	callErr error,
) {
	lastError := sanitizeKeenableError(callErr, apiKey)
	var apiErr *keenable.APIError
	if !errors.As(callErr, &apiErr) {
		failures := settings.ConsecutiveFailures + 1
		if err := s.store.RecordKeenableFailure(ctx, userID, failures, now.Add(keenableBackoffDuration(failures)), lastError, now); err != nil {
			slog.Warn("keenable record failure failed", "user_id", userID, "error", err)
		}
		return
	}
	switch apiErr.Kind {
	case keenable.ErrorKindInsufficientCredits:
		if err := s.store.RecordKeenableInsufficientCredits(ctx, userID, now); err != nil {
			slog.Warn("keenable record insufficient credits failed", "user_id", userID, "error", err)
		}
	case keenable.ErrorKindRateLimited:
		failures := settings.ConsecutiveFailures + 1
		delay := apiErr.RetryAfter
		if delay <= 0 {
			delay = keenableBackoffDuration(failures)
		}
		if err := s.store.RecordKeenableFailure(ctx, userID, failures, now.Add(delay), lastError, now); err != nil {
			slog.Warn("keenable record failure failed", "user_id", userID, "error", err)
		}
	case keenable.ErrorKindUnauthorized:
		failures := settings.ConsecutiveFailures + 1
		message := "authentication failed: " + lastError
		if err := s.store.RecordKeenableFailure(ctx, userID, failures, now.Add(keenableBackoffDuration(failures)), message, now); err != nil {
			slog.Warn("keenable record failure failed", "user_id", userID, "error", err)
		}
	case keenable.ErrorKindForbidden:
		failures := settings.ConsecutiveFailures + 1
		message := "authorization failed: " + lastError
		if err := s.store.RecordKeenableFailure(ctx, userID, failures, now.Add(keenableBackoffDuration(failures)), message, now); err != nil {
			slog.Warn("keenable record failure failed", "user_id", userID, "error", err)
		}
	case keenable.ErrorKindServerError, keenable.ErrorKindNetworkError:
		failures := settings.ConsecutiveFailures + 1
		if err := s.store.RecordKeenableFailure(ctx, userID, failures, now.Add(keenableBackoffDuration(failures)), lastError, now); err != nil {
			slog.Warn("keenable record failure failed", "user_id", userID, "error", err)
		}
	}
}

func (s *KeenableService) newKeenableClient(apiKey string) (*keenable.Client, error) {
	if s.clientFactory != nil {
		return s.clientFactory(apiKey)
	}
	options := make([]keenable.Option, 0, 2)
	if s.baseURL != "" {
		options = append(options, keenable.WithBaseURL(s.baseURL))
	}
	if s.httpClient != nil {
		options = append(options, keenable.WithHTTPClient(s.httpClient))
	}
	return keenable.NewClient(apiKey, options...)
}

func (s *KeenableService) allowKeenableRate(userID int64, rps int, now time.Time) bool {
	if rps < 1 {
		rps = 1
	}
	if rps > 5 {
		rps = 5
	}
	rate := float64(rps)
	s.limiterMu.Lock()
	defer s.limiterMu.Unlock()
	if s.limiters == nil {
		s.limiters = map[int64]*keenableTokenBucket{}
	}
	bucket := s.limiters[userID]
	if bucket == nil || bucket.rate != rate {
		bucket = &keenableTokenBucket{rate: rate, burst: rate, tokens: rate, last: now}
		s.limiters[userID] = bucket
	} else if elapsed := now.Sub(bucket.last).Seconds(); elapsed > 0 {
		bucket.tokens += elapsed * bucket.rate
		if bucket.tokens > bucket.burst {
			bucket.tokens = bucket.burst
		}
		bucket.last = now
	}
	if bucket.tokens < 1 {
		return false
	}
	bucket.tokens -= 1
	return true
}

func (s *KeenableService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

func maskKeenableAPIKey(apiKey string) string {
	trimmed := strings.TrimSpace(apiKey)
	runes := []rune(trimmed)
	if len(runes) <= 8 {
		return "****"
	}
	return string(runes[:4]) + "****" + string(runes[len(runes)-4:])
}

func normalizeKeenableDiscoveryKeywords(raw []string) ([]string, error) {
	seen := map[string]struct{}{}
	keywords := make([]string, 0, len(raw))
	for _, keyword := range raw {
		trimmed := strings.TrimSpace(keyword)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if _, exists := seen[lower]; exists {
			continue
		}
		seen[lower] = struct{}{}
		keywords = append(keywords, trimmed)
		if len(keywords) > 50 {
			return nil, keenableAppError(domain.ErrorKindInvalidInput, "keenable_too_many_keywords", "发现关键词最多 50 个", "keenable.settings.update", false, nil)
		}
	}
	return keywords, nil
}

func keenableBackoffDuration(consecutiveFailures int) time.Duration {
	if consecutiveFailures < 1 {
		consecutiveFailures = 1
	}
	delay := keenableBackoffBase
	for i := 1; i < consecutiveFailures; i++ {
		delay *= 2
		if delay >= keenableBackoffMax {
			return keenableBackoffMax
		}
	}
	if delay > keenableBackoffMax {
		return keenableBackoffMax
	}
	return delay
}

func keenableUsageDate(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
}

func sanitizeKeenableError(err error, apiKey string) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if apiKey != "" {
		message = strings.ReplaceAll(message, apiKey, "***")
	}
	message = strings.TrimSpace(message)
	runes := []rune(message)
	if len(runes) > 500 {
		message = string(runes[:500])
	}
	return message
}

func keenableAppError(kind domain.ErrorKind, code, message, operation string, retryable bool, err error) error {
	return domain.NewAppError(kind, code, message, operation, retryable, err)
}
