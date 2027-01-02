package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/keenable"
	"messagefeed/internal/metrics"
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
	keenableBackgroundMaxRatio              = 0.60
	keenableBackgroundMaxRPS                = 2
	keenableCircuitProbeLease               = 30 * time.Second
)

type keenablePoolContextKey struct{}

// WithKeenablePool 在调用上下文中显式声明本次 Keenable 调用所属资源池（interactive / background）。
func WithKeenablePool(ctx context.Context, pool domain.KeenablePool) context.Context {
	if !pool.Valid() {
		return ctx
	}
	return context.WithValue(ctx, keenablePoolContextKey{}, pool)
}

func KeenablePoolFromContext(ctx context.Context) (domain.KeenablePool, bool) {
	if ctx == nil {
		return "", false
	}
	pool, ok := ctx.Value(keenablePoolContextKey{}).(domain.KeenablePool)
	if !ok || !pool.Valid() {
		return "", false
	}
	return pool, true
}

func resolveKeenablePool(ctx context.Context, kind domain.KeenableCallKind) domain.KeenablePool {
	if kind == domain.KeenableCallKindDiscovery || kind == domain.KeenableCallKindEnrichment {
		return domain.KeenablePoolBackground
	}
	if pool, ok := KeenablePoolFromContext(ctx); ok {
		return pool
	}
	return domain.KeenablePoolInteractive
}

// KeenablePoolCircuitStore 是 KeenableStore 的分池熔断与分池配额扩展接口。
type KeenablePoolCircuitStore interface {
	ListKeenableCircuitStates(ctx context.Context, userID int64) ([]domain.KeenableCircuitState, error)
	AcquireKeenableCircuitGate(ctx context.Context, userID int64, pool domain.KeenablePool, now time.Time, probeLeaseDuration time.Duration) (domain.KeenableCircuitGateResult, error)
	RecordKeenableCircuitSuccess(ctx context.Context, userID int64, pool domain.KeenablePool, now time.Time) error
	RecordKeenableCircuitFailure(ctx context.Context, userID int64, pool domain.KeenablePool, input domain.KeenableCircuitFailureInput) error
	ResetKeenableCircuitStates(ctx context.Context, userID int64, now time.Time) error
	ConsumeKeenableDailyCallForPool(ctx context.Context, userID int64, usageDate time.Time, kind domain.KeenableCallKind, pool domain.KeenablePool, dailyCallLimit int, enrichmentDailyLimit int, backgroundMaxRatio float64) (domain.KeenableDailyUsage, bool, error)
}

type keenablePoolBucketKey struct {
	userID int64
	pool   domain.KeenablePool
}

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
	cache         SearchCacheStore
	limiterMu     sync.Mutex
	limiters      map[keenablePoolBucketKey]*keenableTokenBucket
	bgSemMu       sync.Mutex
	bgSems        map[int64]chan struct{}
}

func NewKeenableService(store KeenableStore, cfg config.Config, options ...KeenableServiceOption) *KeenableService {
	secret := AgentLLMConfigSecretFromConfig(cfg)
	codec := newAgentLLMConfigCodecWithNamespace(secret, "keenable")
	service := &KeenableService{
		store:    store,
		codec:    codec,
		canSave:  codec.configured,
		now:      time.Now,
		cache:    NewInMemorySearchCache(defaultSearchCacheMaxEntries),
		limiters: map[keenablePoolBucketKey]*keenableTokenBucket{},
		bgSems:   map[int64]chan struct{}{},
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
		service.limiters = map[keenablePoolBucketKey]*keenableTokenBucket{}
	}
	if service.bgSems == nil {
		service.bgSems = map[int64]chan struct{}{}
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

func WithKeenableSearchCache(cache SearchCacheStore) KeenableServiceOption {
	return func(service *KeenableService) {
		service.cache = cache
	}
}

type KeenableCircuitStatus struct {
	Pool                string     `json:"pool"`
	State               string     `json:"state"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	BackoffUntil        *time.Time `json:"backoff_until,omitempty"`
	LastErrorClass      string     `json:"last_error_class,omitempty"`
	LastError           string     `json:"last_error,omitempty"`
}

type KeenableDailyUsageStatus struct {
	UsageDate        string  `json:"usage_date"`
	TotalCalls       int     `json:"total_calls"`
	SearchCalls      int     `json:"search_calls"`
	FetchCalls       int     `json:"fetch_calls"`
	EnrichmentCalls  int     `json:"enrichment_calls"`
	DiscoveryCalls   int     `json:"discovery_calls"`
	AgentCalls       int     `json:"agent_calls"`
	InteractiveCalls int     `json:"interactive_calls"`
	BackgroundCalls  int     `json:"background_calls"`
	CreditsSpent     float64 `json:"credits_spent"`
}

type KeenableSettingsStatus struct {
	CanSave                  bool                             `json:"can_save"`
	Configured               bool                             `json:"configured"`
	HasAPIKey                bool                             `json:"has_api_key"`
	Enabled                  bool                             `json:"enabled"`
	APIKeyHint               string                           `json:"api_key_hint"`
	DailyCallLimit           int                              `json:"daily_call_limit"`
	RPSLimit                 int                              `json:"rps_limit"`
	EnrichmentEnabled        bool                             `json:"enrichment_enabled"`
	EnrichmentDailyLimit     int                              `json:"enrichment_daily_limit"`
	DiscoveryEnabled         bool                             `json:"discovery_enabled"`
	DiscoveryKeywords        []string                         `json:"discovery_keywords"`
	DiscoveryIntervalMinutes int                              `json:"discovery_interval_minutes"`
	DiscoveryMaxResults      int                              `json:"discovery_max_results"`
	LastDiscoveryAt          *time.Time                       `json:"last_discovery_at"`
	CreditsRemaining         *float64                         `json:"credits_remaining"`
	CreditsUpdatedAt         *time.Time                       `json:"credits_updated_at"`
	BackoffUntil             *time.Time                       `json:"backoff_until"`
	ConsecutiveFailures      int                              `json:"consecutive_failures"`
	LastError                string                           `json:"last_error"`
	TodayUsage               KeenableDailyUsageStatus         `json:"today_usage"`
	Circuits                 map[string]KeenableCircuitStatus `json:"circuits,omitempty"`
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
	status.Circuits = s.loadCircuitStatuses(ctx, userID)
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
	if keyChanged || keyCleared || reEnabledOrCreditsReset {
		if circuitStore, ok := s.store.(KeenablePoolCircuitStore); ok {
			if resetErr := circuitStore.ResetKeenableCircuitStates(ctx, userID, now); resetErr != nil {
				slog.Warn("keenable reset circuit states failed", "user_id", userID, "error", resetErr)
			}
		}
	}
	status := s.statusFromSettings(saved)
	status.TodayUsage = s.loadTodayUsage(ctx, userID, s.currentTime())
	status.Circuits = s.loadCircuitStatuses(ctx, userID)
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
	result.InteractiveCalls = usage.InteractiveCalls
	result.BackgroundCalls = usage.BackgroundCalls
	result.CreditsSpent = usage.CreditsSpent
	return result
}

func (s *KeenableService) loadCircuitStatuses(ctx context.Context, userID int64) map[string]KeenableCircuitStatus {
	if s == nil || s.store == nil || userID <= 0 {
		return nil
	}
	circuitStore, ok := s.store.(KeenablePoolCircuitStore)
	if !ok {
		return nil
	}
	states, err := circuitStore.ListKeenableCircuitStates(ctx, userID)
	if err != nil || len(states) == 0 {
		return nil
	}
	out := make(map[string]KeenableCircuitStatus, len(states))
	for _, st := range states {
		out[string(st.Pool)] = KeenableCircuitStatus{
			Pool:                string(st.Pool),
			State:               string(st.State),
			ConsecutiveFailures: st.ConsecutiveFailures,
			BackoffUntil:        st.BackoffUntil,
			LastErrorClass:      string(st.LastErrorClass),
			LastError:           st.LastError,
		}
	}
	return out
}

func (s *KeenableService) Search(ctx context.Context, userID int64, request keenable.SearchRequest) (keenable.SearchResponse, error) {
	return s.SearchForUser(ctx, userID, domain.KeenableCallSourceSearch, request)
}

func (s *KeenableService) SearchForUser(ctx context.Context, userID int64, source domain.KeenableCallSource, request keenable.SearchRequest) (keenable.SearchResponse, error) {
	now := s.currentTime()
	mode := strings.ToLower(strings.TrimSpace(request.Mode))
	cacheKey := ""
	if s != nil && s.cache != nil && userID > 0 && strings.TrimSpace(request.Query) != "" {
		cacheKey = buildUserSearchCacheKey(userID, "keenable", request.Query, mode, request.PublishedAfter)
	}
	var staleEntry *SearchCacheEntry
	if cacheKey != "" {
		entry, fresh, stale := s.cache.Get(cacheKey, now)
		if fresh {
			metrics.SearchCacheHitsTotal.WithLabelValues("keenable", "fresh").Inc()
			return keenableResponseFromCacheEntry(entry, request.MaxResults), nil
		}
		if stale {
			copied := cloneSearchCacheEntry(entry)
			staleEntry = &copied
		}
		metrics.SearchCacheHitsTotal.WithLabelValues("keenable", "miss").Inc()
	}

	fetchReq := request
	if cacheKey != "" && (fetchReq.MaxResults <= 0 || fetchReq.MaxResults < defaultSearchCacheMaxResults) {
		fetchReq.MaxResults = defaultSearchCacheMaxResults
	}
	runUpstream := func(callCtx context.Context) (keenable.SearchResponse, SearchCacheEntry, error) {
		var upstreamResp keenable.SearchResponse
		err := s.execute(callCtx, userID, domain.KeenableCallKind(source), func(client *keenable.Client, settings domain.KeenableUserSettings) (*float64, error) {
			result, callErr := client.Search(callCtx, fetchReq)
			if callErr != nil {
				return nil, callErr
			}
			upstreamResp = result
			return result.Usage.CreditsRemaining, nil
		})
		if err != nil {
			return keenable.SearchResponse{}, SearchCacheEntry{}, err
		}
		var entry SearchCacheEntry
		if cacheKey != "" && len(upstreamResp.Results) > 0 {
			realtime := mode == "realtime" || strings.TrimSpace(request.PublishedAfter) != ""
			freshTTL, staleTTL := searchCacheTTLs(realtime)
			cachedAt := s.currentTime()
			items := make([]agentWebSearchResult, 0, min(len(upstreamResp.Results), defaultSearchCacheMaxResults))
			for _, item := range upstreamResp.Results {
				if len(items) >= defaultSearchCacheMaxResults {
					break
				}
				items = append(items, agentWebSearchResult{
					Title:       item.Title,
					URL:         item.URL,
					Snippet:     item.Snippet,
					PublishedAt: item.PublishedAt,
					Source:      hostNameForURL(item.URL),
				})
			}
			// 缓存载荷绝不包含 CreditsRemaining，避免并发/跨请求误报余额。
			entry = SearchCacheEntry{
				Results:     items,
				SourceURL:   "keenable",
				StatusCode:  http.StatusOK,
				ContentType: "application/json",
				Engine:      "keenable",
				CachedAt:    cachedAt,
				FreshUntil:  cachedAt.Add(freshTTL),
				StaleUntil:  cachedAt.Add(staleTTL),
			}
			s.cache.Set(cacheKey, entry)
		}
		return upstreamResp, entry, nil
	}

	var (
		response keenable.SearchResponse
		err      error
	)
	if cacheKey != "" {
		if sf, ok := s.cache.(interface {
			DoSingleflight(ctx context.Context, key string, fn func(context.Context) (SearchCacheEntry, error)) (SearchCacheEntry, error)
		}); ok {
			var (
				executed   bool
				directResp keenable.SearchResponse
			)
			entry, sfErr := sf.DoSingleflight(ctx, cacheKey, func(flightCtx context.Context) (SearchCacheEntry, error) {
				executed = true
				resp, cacheEntry, upErr := runUpstream(flightCtx)
				if upErr != nil {
					return SearchCacheEntry{}, upErr
				}
				directResp = resp
				return cacheEntry, nil
			})
			err = sfErr
			if err == nil {
				if executed {
					response = directResp
				} else {
					response = keenableResponseFromCacheEntry(entry, request.MaxResults)
				}
			}
		} else {
			response, _, err = runUpstream(ctx)
		}
	} else {
		response, _, err = runUpstream(ctx)
	}
	if err != nil {
		if staleEntry != nil {
			metrics.SearchCacheHitsTotal.WithLabelValues("keenable", "stale").Inc()
			return keenableResponseFromCacheEntry(*staleEntry, request.MaxResults), nil
		}
		return keenable.SearchResponse{}, err
	}
	if request.MaxResults > 0 && len(response.Results) > request.MaxResults {
		response.Results = response.Results[:request.MaxResults]
	}
	return response, nil
}

func keenableResponseFromCacheEntry(entry SearchCacheEntry, maxResults int) keenable.SearchResponse {
	items := entry.Results
	if maxResults > 0 && len(items) > maxResults {
		items = items[:maxResults]
	}
	results := make([]keenable.SearchResult, 0, len(items))
	for _, item := range items {
		results = append(results, keenable.SearchResult{
			Title:       item.Title,
			URL:         item.URL,
			Snippet:     item.Snippet,
			PublishedAt: item.PublishedAt,
			AcquiredAt:  entry.CachedAt.UTC().Format(time.RFC3339),
		})
	}
	return keenable.SearchResponse{Results: results}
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
	pool := resolveKeenablePool(ctx, kind)
	circuitStore, hasCircuitStore := s.store.(KeenablePoolCircuitStore)
	if hasCircuitStore {
		gate, gateErr := circuitStore.AcquireKeenableCircuitGate(ctx, userID, pool, now, keenableCircuitProbeLease)
		if gateErr != nil {
			return gateErr
		}
		if !gate.Allowed {
			until := gate.State.BackoffUntil
			if until == nil || !until.After(now) {
				until = gate.State.ProbeLeasedUntil
			}
			switch gate.State.LastErrorClass {
			case domain.KeenableErrorClassAuthError:
				return keenableAppError(domain.ErrorKindForbidden, "keenable_auth_error", "Keenable API Key 鉴权失败，请在设置中更新 Key", "keenable.execute", false, nil)
			case domain.KeenableErrorClassInsufficientCredits:
				appErr := keenableAppError(domain.ErrorKindRateLimited, "keenable_insufficient_credits", "Keenable 额度已用完", "keenable.execute", false, nil)
				return wrapKeenableBackoffError(appErr, until, now)
			default:
				appErr := keenableAppError(domain.ErrorKindRateLimited, "keenable_backoff_active", "Keenable 调用处于退避或单探活等待期", "keenable.execute", true, nil)
				return wrapKeenableBackoffError(appErr, until, now)
			}
		}
	} else {
		if settings.BackoffUntil != nil && now.Before(*settings.BackoffUntil) {
			appErr := keenableAppError(domain.ErrorKindRateLimited, "keenable_backoff_active", "Keenable 调用处于退避期", "keenable.execute", true, nil)
			return wrapKeenableBackoffError(appErr, settings.BackoffUntil, now)
		}
		if keenableInsufficientCreditsActive(settings, now) {
			return keenableAppError(domain.ErrorKindRateLimited, "keenable_insufficient_credits", "Keenable 额度已用完", "keenable.execute", false, nil)
		}
	}
	apiKey, err := s.codec.Open(settings.APIKeyCiphertext)
	if err != nil {
		return keenableAppError(domain.ErrorKindInternal, "keenable_decrypt_failed", "无法解密 Keenable API Key", "keenable.execute", false, err)
	}
	rpsLimit := settings.RPSLimit
	if pool == domain.KeenablePoolBackground && rpsLimit > keenableBackgroundMaxRPS {
		rpsLimit = keenableBackgroundMaxRPS
	}
	if !s.allowKeenableRate(userID, pool, rpsLimit, now) {
		return keenableAppError(domain.ErrorKindRateLimited, "keenable_rate_limited", "Keenable 本地限流已触发", "keenable.execute", true, nil)
	}
	if pool == domain.KeenablePoolBackground {
		release, acquired := s.tryAcquireBackgroundSlot(userID)
		if !acquired {
			return keenableAppError(domain.ErrorKindRateLimited, "keenable_background_busy", "Keenable 后台并发已满", "keenable.execute", true, nil)
		}
		defer release()
	}
	usageDate := keenableUsageDate(now)
	if hasCircuitStore {
		if _, allowed, err := circuitStore.ConsumeKeenableDailyCallForPool(ctx, userID, usageDate, kind, pool, settings.DailyCallLimit, settings.EnrichmentDailyLimit, keenableBackgroundMaxRatio); err != nil {
			return err
		} else if !allowed {
			if pool == domain.KeenablePoolBackground {
				return keenableAppError(domain.ErrorKindRateLimited, "keenable_background_limit_exceeded", "Keenable 后台池当日额度已用完（已为实时对话预留 40%）", "keenable.execute", false, nil)
			}
			return keenableAppError(domain.ErrorKindRateLimited, "keenable_daily_limit_exceeded", "Keenable 当日调用额度已用完", "keenable.execute", false, nil)
		}
	} else {
		if _, allowed, err := s.store.ConsumeKeenableDailyCall(ctx, userID, usageDate, kind, settings.DailyCallLimit, settings.EnrichmentDailyLimit); err != nil {
			return err
		} else if !allowed {
			return keenableAppError(domain.ErrorKindRateLimited, "keenable_daily_limit_exceeded", "Keenable 当日调用额度已用完", "keenable.execute", false, nil)
		}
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
		s.recordKeenableCallError(persistCtx, userID, pool, apiKey, settings, completedAt, callErr)
		return callErr
	}
	if hasCircuitStore {
		if err := circuitStore.RecordKeenableCircuitSuccess(persistCtx, userID, pool, completedAt); err != nil {
			slog.Warn("keenable record circuit success failed", "user_id", userID, "pool", pool, "error", err)
		}
	}
	if err := s.store.RecordKeenableSuccess(persistCtx, userID, usageDate, creditsRemaining, startedAt, completedAt); err != nil {
		slog.Warn("keenable record success failed", "user_id", userID, "error", err)
	}
	return nil
}

func (s *KeenableService) recordKeenableCallError(
	ctx context.Context,
	userID int64,
	pool domain.KeenablePool,
	apiKey string,
	settings domain.KeenableUserSettings,
	now time.Time,
	callErr error,
) {
	lastError := sanitizeKeenableError(callErr, apiKey)
	var apiErr *keenable.APIError
	if circuitStore, ok := s.store.(KeenablePoolCircuitStore); ok {
		if !errors.As(callErr, &apiErr) {
			if err := circuitStore.RecordKeenableCircuitFailure(ctx, userID, pool, domain.KeenableCircuitFailureInput{
				ErrorClass: domain.KeenableErrorClassServerError,
				LastError:  lastError,
				Now:        now,
			}); err != nil {
				slog.Warn("keenable record circuit failure failed", "user_id", userID, "pool", pool, "error", err)
			}
			return
		}
		switch apiErr.Kind {
		case keenable.ErrorKindInvalidRequest, keenable.ErrorKindTargetBlocked:
			return
		case keenable.ErrorKindInsufficientCredits:
			if err := circuitStore.RecordKeenableCircuitFailure(ctx, userID, pool, domain.KeenableCircuitFailureInput{
				ErrorClass: domain.KeenableErrorClassInsufficientCredits,
				LastError:  "insufficient credits",
				Now:        now,
			}); err != nil {
				slog.Warn("keenable record insufficient credits failed", "user_id", userID, "pool", pool, "error", err)
			}
		case keenable.ErrorKindRateLimited:
			if err := circuitStore.RecordKeenableCircuitFailure(ctx, userID, pool, domain.KeenableCircuitFailureInput{
				ErrorClass: domain.KeenableErrorClassRateLimit,
				LastError:  lastError,
				RetryAfter: apiErr.RetryAfter,
				Now:        now,
			}); err != nil {
				slog.Warn("keenable record rate limit failure failed", "user_id", userID, "pool", pool, "error", err)
			}
		case keenable.ErrorKindUnauthorized, keenable.ErrorKindForbidden:
			message := "authentication failed: " + lastError
			if apiErr.Kind == keenable.ErrorKindForbidden {
				message = "authorization failed: " + lastError
			}
			if err := circuitStore.RecordKeenableCircuitFailure(ctx, userID, pool, domain.KeenableCircuitFailureInput{
				ErrorClass: domain.KeenableErrorClassAuthError,
				LastError:  message,
				Now:        now,
			}); err != nil {
				slog.Warn("keenable record auth error failed", "user_id", userID, "pool", pool, "error", err)
			}
		case keenable.ErrorKindServerError, keenable.ErrorKindNetworkError:
			if err := circuitStore.RecordKeenableCircuitFailure(ctx, userID, pool, domain.KeenableCircuitFailureInput{
				ErrorClass: domain.KeenableErrorClassServerError,
				LastError:  lastError,
				Now:        now,
			}); err != nil {
				slog.Warn("keenable record server failure failed", "user_id", userID, "pool", pool, "error", err)
			}
		}
		return
	}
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

func (s *KeenableService) allowKeenableRate(userID int64, pool domain.KeenablePool, rps int, now time.Time) bool {
	if rps < 1 {
		rps = 1
	}
	if rps > 5 {
		rps = 5
	}
	rate := float64(rps)
	key := keenablePoolBucketKey{userID: userID, pool: pool}
	s.limiterMu.Lock()
	defer s.limiterMu.Unlock()
	if s.limiters == nil {
		s.limiters = map[keenablePoolBucketKey]*keenableTokenBucket{}
	}
	bucket := s.limiters[key]
	if bucket == nil || bucket.rate != rate {
		bucket = &keenableTokenBucket{rate: rate, burst: rate, tokens: rate, last: now}
		s.limiters[key] = bucket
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

func (s *KeenableService) tryAcquireBackgroundSlot(userID int64) (func(), bool) {
	s.bgSemMu.Lock()
	if s.bgSems == nil {
		s.bgSems = map[int64]chan struct{}{}
	}
	sem := s.bgSems[userID]
	if sem == nil {
		sem = make(chan struct{}, 1)
		s.bgSems[userID] = sem
	}
	s.bgSemMu.Unlock()
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, true
	default:
		return nil, false
	}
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

type keenableBackoffError struct {
	AppError      *domain.AppError
	BackoffUntil  time.Time
	RetryAfterSec int
}

func (e *keenableBackoffError) Error() string {
	if e == nil || e.AppError == nil {
		return "keenable backoff active"
	}
	return fmt.Sprintf("%s (retry_after_seconds=%d, backoff_until=%s)", e.AppError.Message, e.RetryAfterSec, e.BackoffUntil.UTC().Format(time.RFC3339))
}

func (e *keenableBackoffError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.AppError
}

func wrapKeenableBackoffError(err error, until *time.Time, now time.Time) error {
	var appErr *domain.AppError
	if !errors.As(err, &appErr) {
		return err
	}
	if until == nil || !until.After(now) {
		return appErr
	}
	retrySec := max(1, int(math.Ceil(until.Sub(now).Seconds())))
	return &keenableBackoffError{
		AppError:      appErr,
		BackoffUntil:  until.UTC(),
		RetryAfterSec: retrySec,
	}
}
