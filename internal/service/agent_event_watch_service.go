package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
	"messagefeed/internal/observability"
)

const (
	eventWatchClusterWindow     = 72 * time.Hour
	eventWatchSimilarityMin     = 0.42
	eventWatchHardScoreMin      = 45
	eventWatchRecheckDelay      = 150 * time.Minute
	eventWatchChannelRetryDelay = 15 * time.Minute
	eventWatchChannelMaxAge     = 24 * time.Hour
)

type AgentEventWatchStore interface {
	GetEventWatchSettings(ctx context.Context, userID int64) (domain.AgentEventWatchSettings, error)
	UpsertEventWatchSettings(ctx context.Context, settings domain.AgentEventWatchSettings) (domain.AgentEventWatchSettings, error)
	FindRecentEventClusters(ctx context.Context, userID int64, since time.Time, limit int) ([]domain.AgentEventCluster, error)
	CreateEventCluster(ctx context.Context, cluster domain.AgentEventCluster) (domain.AgentEventCluster, error)
	UpdateEventCluster(ctx context.Context, cluster domain.AgentEventCluster) (domain.AgentEventCluster, error)
	GetEventCluster(ctx context.Context, userID int64, clusterID int64) (domain.AgentEventCluster, error)
	ListEventClusters(ctx context.Context, userID int64, status string, limit int) ([]domain.AgentEventCluster, error)
	ReclaimStuckResearchClusters(ctx context.Context, staleBefore time.Time) (int64, error)
	ClaimNextPendingEventCluster(ctx context.Context, now time.Time) (domain.AgentEventCluster, bool, string, bool, error)
	ListDueDeferredQuietClusters(ctx context.Context, now time.Time, limit int) ([]domain.AgentEventCluster, error)
	ListDueDeferredChannelClusters(ctx context.Context, now time.Time, oldest time.Time, limit int) ([]domain.AgentEventCluster, error)
	CreateEventResearchRun(ctx context.Context, run domain.AgentEventResearchRun) (domain.AgentEventResearchRun, error)
	UpdateEventResearchRun(ctx context.Context, run domain.AgentEventResearchRun) (domain.AgentEventResearchRun, error)
	ListEventResearchRunsByCluster(ctx context.Context, userID int64, clusterID int64, limit int) ([]domain.AgentEventResearchRun, error)
	CountEventWatchDailyUsage(ctx context.Context, userID int64, sinceUTC time.Time) (int, int, error)
	ListRecentPushedEventClusters(ctx context.Context, userID int64, sinceUTC time.Time, limit int) ([]domain.AgentEventCluster, error)
}

type AgentEventMemoryReader interface {
	ListAgentMemoryBlocks(ctx context.Context, options domain.AgentMemoryBlockQueryOptions) ([]domain.AgentMemoryBlock, error)
	GetAgentNotificationPreference(ctx context.Context, userID int64) (domain.AgentNotificationPreference, error)
	ListAgentProactiveRuns(ctx context.Context, userID int64, limit int) ([]domain.AgentProactiveRun, error)
}

type AgentEventItemReader interface {
	GetByIDForUser(ctx context.Context, userID int64, itemID int64) (domain.Item, error)
}

type AgentEventWatchConversationBridge interface {
	HasActiveInteractiveTurn() bool
	AppendPrimaryEventBrief(ctx context.Context, userID int64, clusterID int64, title string, badge string, brief string, urls []string) error
}

type AgentEventWatchTaskLocker interface {
	WithLock(ctx context.Context, name string, ttl time.Duration, run func(context.Context) error) error
}

type eventWatchStaleDeferredExpirer interface {
	ExpireStaleDeferredChannelClusters(ctx context.Context, cutoff time.Time, now time.Time) (int64, error)
}

type eventWatchSplitTrackStore interface {
	ListDueCollectingEventClusters(ctx context.Context, now time.Time, limit int) ([]domain.AgentEventCluster, error)
	UpdateEventClusterTriageOutcome(ctx context.Context, userID int64, clusterID int64, status string, triageScore int, triageReason string, urgency string, dropReason string, watchReason string, now time.Time) (bool, error)
	ClaimNextResearchEventCluster(ctx context.Context, now time.Time) (domain.AgentEventCluster, bool, string, bool, error)
}

type AgentEventWatchDeliveryResult struct {
	FlushedQuiet   int
	RetriedChannel int
}

type AgentEventWatchTriageResult struct {
	ScannedCount int
	TriagedCount int
	DroppedCount int
	FailedCount  int
}

type AgentEventWatchServiceOptions struct {
	Store           AgentEventWatchStore
	MemoryReader    AgentEventMemoryReader
	ItemReader      AgentEventItemReader
	UserCtx         AgentUserContextProvider
	LLMRuntime      *AgentLLMRuntime
	PiClient        *AgentPiClient
	Conversation    AgentEventWatchConversationBridge
	WeChatSender    AgentWeChatILinkSender
	DeliveryRouter  *ProactiveDeliveryRouter
	TaskLocker      AgentEventWatchTaskLocker
	OwnerChecker    func(ctx context.Context, userID int64) (bool, error)
	KeenableService AgentKeenableToolService
	SearchBackend   AgentSearchBackendConfiguration
	Now             func() time.Time
}

type AgentEventWatchService struct {
	store           AgentEventWatchStore
	memoryReader    AgentEventMemoryReader
	itemReader      AgentEventItemReader
	userCtx         AgentUserContextProvider
	llmRuntime      *AgentLLMRuntime
	piClient        *AgentPiClient
	conversation    AgentEventWatchConversationBridge
	wechatSender    AgentWeChatILinkSender
	deliveryRouter  *ProactiveDeliveryRouter
	taskLocker      AgentEventWatchTaskLocker
	ownerChecker    func(ctx context.Context, userID int64) (bool, error)
	keenableService AgentKeenableToolService
	searchBackend   AgentSearchBackendConfiguration
	now             func() time.Time
}

func NewAgentEventWatchService(options AgentEventWatchServiceOptions) *AgentEventWatchService {
	nowFn := options.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	router := options.DeliveryRouter
	if router == nil && options.WeChatSender != nil {
		router = NewProactiveDeliveryRouter(ProactiveDeliveryRouterOptions{
			PreferenceReader: options.MemoryReader,
			WeChatSender:     options.WeChatSender,
			OwnerChecker:     options.OwnerChecker,
		})
	}
	return &AgentEventWatchService{
		store:           options.Store,
		memoryReader:    options.MemoryReader,
		itemReader:      options.ItemReader,
		userCtx:         options.UserCtx,
		llmRuntime:      options.LLMRuntime,
		piClient:        options.PiClient,
		conversation:    options.Conversation,
		wechatSender:    options.WeChatSender,
		deliveryRouter:  router,
		taskLocker:      options.TaskLocker,
		ownerChecker:    options.OwnerChecker,
		keenableService: options.KeenableService,
		searchBackend:   options.SearchBackend,
		now:             nowFn,
	}
}

type UpdateAgentEventWatchSettingsInput struct {
	Enabled                  *bool     `json:"enabled"`
	Mode                     *string   `json:"mode"`
	TriageThreshold          *int      `json:"triage_threshold"`
	CriticalThreshold        *int      `json:"critical_threshold"`
	DebounceSeconds          *int      `json:"debounce_seconds"`
	FreshnessHours           *int      `json:"freshness_hours"`
	DailyResearchLimit       *int      `json:"daily_research_limit"`
	DailyPushLimit           *int      `json:"daily_push_limit"`
	ClusterCooldownMinutes   *int      `json:"cluster_cooldown_minutes"`
	AllowCriticalBreakQuiet  *bool     `json:"allow_critical_break_quiet"`
	AllowUnverifiedRumorPush *bool     `json:"allow_unverified_rumor_push"`
	SoftToolCalls            *int      `json:"soft_tool_calls"`
	HardToolCalls            *int      `json:"hard_tool_calls"`
	SoftDurationSeconds      *int      `json:"soft_duration_seconds"`
	HardDurationSeconds      *int      `json:"hard_duration_seconds"`
	TriageModel              *string   `json:"triage_model"`
	ResearchModel            *string   `json:"research_model"`
	VerifierModel            *string   `json:"verifier_model"`
	TargetChannel            *string   `json:"target_channel"`
	FallbackChannel          *string   `json:"fallback_channel"`
	WatchlistKeywords        *[]string `json:"watchlist_keywords"`
	WatchlistSourceIDs       *[]int64  `json:"watchlist_source_ids"`
	BlocklistKeywords        *[]string `json:"blocklist_keywords"`
	BlocklistSourceIDs       *[]int64  `json:"blocklist_source_ids"`
}

type AgentEventWatchSettingsResponse struct {
	UserID                   int64    `json:"user_id"`
	Enabled                  bool     `json:"enabled"`
	Mode                     string   `json:"mode"`
	TriageThreshold          int      `json:"triage_threshold"`
	CriticalThreshold        int      `json:"critical_threshold"`
	DebounceSeconds          int      `json:"debounce_seconds"`
	FreshnessHours           int      `json:"freshness_hours"`
	DailyResearchLimit       int      `json:"daily_research_limit"`
	DailyPushLimit           int      `json:"daily_push_limit"`
	ClusterCooldownMinutes   int      `json:"cluster_cooldown_minutes"`
	AllowCriticalBreakQuiet  bool     `json:"allow_critical_break_quiet"`
	AllowUnverifiedRumorPush bool     `json:"allow_unverified_rumor_push"`
	SoftToolCalls            int      `json:"soft_tool_calls"`
	HardToolCalls            int      `json:"hard_tool_calls"`
	SoftDurationSeconds      int      `json:"soft_duration_seconds"`
	HardDurationSeconds      int      `json:"hard_duration_seconds"`
	TriageModel              string   `json:"triage_model"`
	ResearchModel            string   `json:"research_model"`
	VerifierModel            string   `json:"verifier_model"`
	TargetChannel            string   `json:"target_channel"`
	FallbackChannel          string   `json:"fallback_channel"`
	WatchlistKeywords        []string `json:"watchlist_keywords"`
	WatchlistSourceIDs       []int64  `json:"watchlist_source_ids"`
	BlocklistKeywords        []string `json:"blocklist_keywords"`
	BlocklistSourceIDs       []int64  `json:"blocklist_source_ids"`
	TodayResearchCount       int      `json:"today_research_count"`
	TodayPushCount           int      `json:"today_push_count"`
	UpdatedAt                string   `json:"updated_at,omitempty"`
}

type AgentEventClusterResponse struct {
	ID                 int64    `json:"id"`
	CanonicalTitle     string   `json:"canonical_title"`
	PrimaryItemID      int64    `json:"primary_item_id"`
	PrimarySourceID    int64    `json:"primary_source_id"`
	PrimarySourceName  string   `json:"primary_source_name"`
	PrimaryURL         string   `json:"primary_url"`
	SourceTier         string   `json:"source_tier"`
	ItemCount          int      `json:"item_count"`
	SourceCount        int      `json:"source_count"`
	HardScore          int      `json:"hard_score"`
	TriageScore        int      `json:"triage_score"`
	TriageReason       string   `json:"triage_reason,omitempty"`
	Status             string   `json:"status"`
	Verdict            string   `json:"verdict,omitempty"`
	Urgency            string   `json:"urgency"`
	VerificationStatus string   `json:"verification_status"`
	Confidence         float64  `json:"confidence"`
	PushedCount        int      `json:"pushed_count"`
	PushTitle          string   `json:"push_title,omitempty"`
	PushMarkdown       string   `json:"push_markdown,omitempty"`
	PrimaryBrief       string   `json:"primary_brief,omitempty"`
	EvidenceURLs       []string `json:"evidence_urls"`
	CriticDecision     string   `json:"critic_decision,omitempty"`
	CriticReason       string   `json:"critic_reason,omitempty"`
	DropReason         string   `json:"drop_reason,omitempty"`
	WatchReason        string   `json:"watch_reason,omitempty"`
	RecheckCount       int      `json:"recheck_count"`
	MaxRechecks        int      `json:"max_rechecks"`
	DebounceUntil      string   `json:"debounce_until,omitempty"`
	NextRecheckAt      string   `json:"next_recheck_at,omitempty"`
	DeferredUntil      string   `json:"deferred_until,omitempty"`
	DeferredSince      string   `json:"deferred_since,omitempty"`
	DeliveryChannel    string   `json:"delivery_channel,omitempty"`
	LastDeliveryError  string   `json:"last_delivery_error,omitempty"`
	LastPushedAt       string   `json:"last_pushed_at,omitempty"`
	PublishedAt        string   `json:"published_at,omitempty"`
	CreatedAt          string   `json:"created_at,omitempty"`
	UpdatedAt          string   `json:"updated_at,omitempty"`
}

type AgentEventResearchRunResponse struct {
	ID               int64    `json:"id"`
	ClusterID        int64    `json:"cluster_id"`
	RunKind          string   `json:"run_kind"`
	TriageModel      string   `json:"triage_model,omitempty"`
	ResearchModel    string   `json:"research_model,omitempty"`
	VerifierModel    string   `json:"verifier_model,omitempty"`
	TriageScore      int      `json:"triage_score"`
	ToolCallsCount   int      `json:"tool_calls_count"`
	WrapUpTriggered  bool     `json:"wrap_up_triggered"`
	DurationMS       int      `json:"duration_ms"`
	ResearchVerdict  string   `json:"research_verdict,omitempty"`
	CriticDecision   string   `json:"critic_decision,omitempty"`
	CriticReason     string   `json:"critic_reason,omitempty"`
	FinalAction      string   `json:"final_action,omitempty"`
	ReportMarkdown   string   `json:"report_markdown,omitempty"`
	EvidenceSnapshot []string `json:"evidence_snapshot"`
	ErrorMessage     string   `json:"error_message,omitempty"`
	CreatedAt        string   `json:"created_at,omitempty"`
	CompletedAt      string   `json:"completed_at,omitempty"`
}

type AgentEventClusterDetailResponse struct {
	Cluster AgentEventClusterResponse       `json:"cluster"`
	Runs    []AgentEventResearchRunResponse `json:"runs"`
}

type AgentEventWatchRunOnceResult struct {
	YieldedInteractive bool
	FlushedQuiet       int
	RetriedChannel     int
	ProcessedClusterID int64
	FinalAction        string
}

type triageLLMOutput struct {
	Score          int    `json:"score"`
	Urgency        string `json:"urgency"`
	ShouldResearch bool   `json:"should_research"`
	Reason         string `json:"reason"`
}

type researchLLMVerdict struct {
	Verdict            string   `json:"verdict"`
	Urgency            string   `json:"urgency"`
	VerificationStatus string   `json:"verification_status"`
	Confidence         float64  `json:"confidence"`
	Title              string   `json:"title"`
	WeChatMarkdown     string   `json:"wechat_markdown"`
	SummaryForPrimary  string   `json:"summary_for_primary"`
	ReportMarkdown     string   `json:"report_markdown"`
	EvidenceURLs       []string `json:"evidence_urls"`
	WatchReason        string   `json:"watch_reason"`
	DropReason         string   `json:"drop_reason"`
}

type criticLLMOutput struct {
	Decision        string `json:"decision"`
	Reason          string `json:"reason"`
	PatchedMarkdown string `json:"patched_markdown"`
}

func (s *AgentEventWatchService) ensureSettings(ctx context.Context, userID int64) (domain.AgentEventWatchSettings, error) {
	settings, err := s.store.GetEventWatchSettings(ctx, userID)
	if err == nil {
		return settings, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return domain.AgentEventWatchSettings{}, err
	}
	defaults := domain.DefaultAgentEventWatchSettings(userID)
	created, upsertErr := s.store.UpsertEventWatchSettings(ctx, defaults)
	if upsertErr != nil {
		return defaults, nil
	}
	return created, nil
}

func (s *AgentEventWatchService) userTimezoneStartOfDayUTC(ctx context.Context, userID int64, now time.Time) time.Time {
	tzName := "Asia/Shanghai"
	if s.memoryReader != nil {
		if pref, err := s.memoryReader.GetAgentNotificationPreference(ctx, userID); err == nil && strings.TrimSpace(pref.QuietHoursTimezone) != "" {
			tzName = strings.TrimSpace(pref.QuietHoursTimezone)
		}
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	local := now.In(loc)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	return start.UTC()
}

func (s *AgentEventWatchService) GetSettings(ctx context.Context, auth CurrentAuth) (AgentEventWatchSettingsResponse, error) {
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentEventWatchSettingsResponse{}, domain.ErrInvalidInput
	}
	if s == nil || s.store == nil {
		return AgentEventWatchSettingsResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "event_watch_unavailable", "event watch service is unavailable", "service.event_watch.get_settings", true, nil)
	}
	settings, err := s.ensureSettings(ctx, auth.User.ID)
	if err != nil {
		return AgentEventWatchSettingsResponse{}, err
	}
	dayStart := s.userTimezoneStartOfDayUTC(ctx, auth.User.ID, s.now().UTC())
	rCount, pCount, _ := s.store.CountEventWatchDailyUsage(ctx, auth.User.ID, dayStart)
	resp := eventWatchSettingsResponse(settings)
	resp.TodayResearchCount = rCount
	resp.TodayPushCount = pCount
	return resp, nil
}

func (s *AgentEventWatchService) UpdateSettings(ctx context.Context, auth CurrentAuth, input UpdateAgentEventWatchSettingsInput) (AgentEventWatchSettingsResponse, error) {
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentEventWatchSettingsResponse{}, domain.ErrInvalidInput
	}
	if s == nil || s.store == nil {
		return AgentEventWatchSettingsResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "event_watch_unavailable", "event watch service is unavailable", "service.event_watch.update_settings", true, nil)
	}
	cur, err := s.ensureSettings(ctx, auth.User.ID)
	if err != nil {
		return AgentEventWatchSettingsResponse{}, err
	}
	if input.Enabled != nil {
		cur.Enabled = *input.Enabled
	}
	if input.Mode != nil {
		mode := strings.ToLower(strings.TrimSpace(*input.Mode))
		if mode != domain.AgentEventWatchModeLive && mode != domain.AgentEventWatchModeShadow {
			return AgentEventWatchSettingsResponse{}, fmt.Errorf("%w: mode must be live or shadow", domain.ErrInvalidInput)
		}
		cur.Mode = mode
	}
	if input.TriageThreshold != nil {
		cur.TriageThreshold = clampInt(*input.TriageThreshold, 0, 100)
	}
	if input.CriticalThreshold != nil {
		cur.CriticalThreshold = clampInt(*input.CriticalThreshold, 0, 100)
	}
	if input.DebounceSeconds != nil {
		cur.DebounceSeconds = clampInt(*input.DebounceSeconds, 0, 3600)
	}
	if input.FreshnessHours != nil {
		cur.FreshnessHours = clampInt(*input.FreshnessHours, 1, 168)
	}
	if input.DailyResearchLimit != nil {
		cur.DailyResearchLimit = clampInt(*input.DailyResearchLimit, 0, 200)
	}
	if input.DailyPushLimit != nil {
		cur.DailyPushLimit = clampInt(*input.DailyPushLimit, 0, 100)
	}
	if input.ClusterCooldownMinutes != nil {
		cur.ClusterCooldownMinutes = clampInt(*input.ClusterCooldownMinutes, 0, 10080)
	}
	if input.AllowCriticalBreakQuiet != nil {
		cur.AllowCriticalBreakQuiet = *input.AllowCriticalBreakQuiet
	}
	if input.AllowUnverifiedRumorPush != nil {
		cur.AllowUnverifiedRumorPush = *input.AllowUnverifiedRumorPush
	}
	if input.SoftToolCalls != nil {
		cur.SoftToolCalls = clampInt(*input.SoftToolCalls, 1, 60)
	}
	if input.HardToolCalls != nil {
		cur.HardToolCalls = clampInt(*input.HardToolCalls, cur.SoftToolCalls, 80)
	}
	if cur.HardToolCalls < cur.SoftToolCalls {
		cur.HardToolCalls = cur.SoftToolCalls
	}
	if input.SoftDurationSeconds != nil {
		cur.SoftDurationSeconds = clampInt(*input.SoftDurationSeconds, 30, 600)
	}
	if input.HardDurationSeconds != nil {
		cur.HardDurationSeconds = clampInt(*input.HardDurationSeconds, cur.SoftDurationSeconds, 900)
	}
	if cur.HardDurationSeconds < cur.SoftDurationSeconds {
		cur.HardDurationSeconds = cur.SoftDurationSeconds
	}
	if input.TriageModel != nil {
		cur.TriageModel = strings.TrimSpace(*input.TriageModel)
	}
	if input.ResearchModel != nil {
		cur.ResearchModel = strings.TrimSpace(*input.ResearchModel)
	}
	if input.VerifierModel != nil {
		cur.VerifierModel = strings.TrimSpace(*input.VerifierModel)
	}
	if input.TargetChannel != nil {
		raw := strings.TrimSpace(*input.TargetChannel)
		if raw == "" {
			cur.TargetChannel = ""
		} else if IsLikelySlackChannelID(raw) {
			cur.TargetChannel = raw
		} else if norm := NormalizePushChannel(raw); norm != "" {
			cur.TargetChannel = norm
		} else {
			return AgentEventWatchSettingsResponse{}, fmt.Errorf("%w: target_channel must be empty, auto, slack, wechat_ilink, or Slack channel ID", domain.ErrInvalidInput)
		}
	}
	if input.FallbackChannel != nil {
		raw := strings.TrimSpace(*input.FallbackChannel)
		if raw == "" {
			cur.FallbackChannel = ""
		} else if norm := NormalizePushFallback(raw); norm != "" {
			cur.FallbackChannel = norm
		} else {
			return AgentEventWatchSettingsResponse{}, fmt.Errorf("%w: fallback_channel must be empty, none, slack, or wechat_ilink", domain.ErrInvalidInput)
		}
	}
	if input.WatchlistKeywords != nil {
		cur.WatchlistKeywords = sanitizeProactiveKeywords(*input.WatchlistKeywords)
	}
	if input.WatchlistSourceIDs != nil {
		cur.WatchlistSourceIDs = mergeUniqueInt64s(nil, *input.WatchlistSourceIDs)
	}
	if input.BlocklistKeywords != nil {
		cur.BlocklistKeywords = sanitizeProactiveKeywords(*input.BlocklistKeywords)
	}
	if input.BlocklistSourceIDs != nil {
		cur.BlocklistSourceIDs = mergeUniqueInt64s(nil, *input.BlocklistSourceIDs)
	}
	saved, err := s.store.UpsertEventWatchSettings(ctx, cur)
	if err != nil {
		return AgentEventWatchSettingsResponse{}, err
	}
	dayStart := s.userTimezoneStartOfDayUTC(ctx, auth.User.ID, s.now().UTC())
	rCount, pCount, _ := s.store.CountEventWatchDailyUsage(ctx, auth.User.ID, dayStart)
	resp := eventWatchSettingsResponse(saved)
	resp.TodayResearchCount = rCount
	resp.TodayPushCount = pCount
	return resp, nil
}

func (s *AgentEventWatchService) ListClusters(ctx context.Context, auth CurrentAuth, status string, limit int) ([]AgentEventClusterResponse, error) {
	if !auth.Authenticated || auth.User.ID < 1 {
		return nil, domain.ErrInvalidInput
	}
	if s == nil || s.store == nil {
		return nil, domain.NewAppError(domain.ErrorKindUnavailable, "event_watch_unavailable", "event watch service is unavailable", "service.event_watch.list_clusters", true, nil)
	}
	clusters, err := s.store.ListEventClusters(ctx, auth.User.ID, status, limit)
	if err != nil {
		return nil, err
	}
	out := make([]AgentEventClusterResponse, 0, len(clusters))
	for _, c := range clusters {
		out = append(out, eventClusterResponse(c))
	}
	return out, nil
}

func (s *AgentEventWatchService) GetClusterDetail(ctx context.Context, auth CurrentAuth, clusterID int64) (AgentEventClusterDetailResponse, error) {
	if !auth.Authenticated || auth.User.ID < 1 || clusterID < 1 {
		return AgentEventClusterDetailResponse{}, domain.ErrInvalidInput
	}
	if s == nil || s.store == nil {
		return AgentEventClusterDetailResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "event_watch_unavailable", "event watch service is unavailable", "service.event_watch.get_cluster", true, nil)
	}
	cluster, err := s.store.GetEventCluster(ctx, auth.User.ID, clusterID)
	if err != nil {
		return AgentEventClusterDetailResponse{}, err
	}
	runs, err := s.store.ListEventResearchRunsByCluster(ctx, auth.User.ID, clusterID, 20)
	if err != nil {
		return AgentEventClusterDetailResponse{}, err
	}
	runResps := make([]AgentEventResearchRunResponse, 0, len(runs))
	for _, r := range runs {
		runResps = append(runResps, eventResearchRunResponse(r))
	}
	return AgentEventClusterDetailResponse{
		Cluster: eventClusterResponse(cluster),
		Runs:    runResps,
	}, nil
}

func (s *AgentEventWatchService) RedeliverCluster(ctx context.Context, auth CurrentAuth, clusterID int64) (AgentEventClusterResponse, error) {
	if !auth.Authenticated || auth.User.ID < 1 || clusterID < 1 {
		return AgentEventClusterResponse{}, domain.ErrInvalidInput
	}
	if s == nil || s.store == nil {
		return AgentEventClusterResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "event_watch_unavailable", "event watch service is unavailable", "service.event_watch.redeliver", true, nil)
	}
	cluster, err := s.store.GetEventCluster(ctx, auth.User.ID, clusterID)
	if err != nil {
		return AgentEventClusterResponse{}, err
	}
	text := strings.TrimSpace(cluster.PushMarkdown)
	if text == "" {
		return AgentEventClusterResponse{}, domain.NewAppError(domain.ErrorKindInvalidInput, "event_watch_no_card", "该事件尚未生成可推送的快报正文，请点击「重新核实」", "service.event_watch.redeliver", false, nil)
	}
	settings, err := s.ensureSettings(ctx, auth.User.ID)
	if err != nil {
		return AgentEventClusterResponse{}, err
	}
	now := s.now().UTC()
	idemKey := fmt.Sprintf("event-watch:%d:manual-redeliver:%d", cluster.ID, now.Unix())
	delRes, sendErr := s.deliverEventCard(ctx, settings, cluster, idemKey, text)
	if sendErr != nil {
		cluster.Status = domain.AgentEventClusterStatusDeferredChannel
		cluster.WatchReason = ""
		cluster.DropReason = ""
		cluster.DeliveryChannel = delRes.Channel
		cluster.LastDeliveryError = safeSummary(sendErr.Error(), 300)
		if cluster.DeferredSince == nil {
			deferredAt := now
			cluster.DeferredSince = &deferredAt
		}
		retryAt := now.Add(eventWatchChannelRetryDelay)
		cluster.DeferredUntil = &retryAt
		cluster.UpdatedAt = now
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return AgentEventClusterResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "event_watch_redeliver_failed", "事件重推失败: "+sendErr.Error(), "service.event_watch.redeliver", true, sendErr)
	}
	pushedAt := s.now().UTC()
	cluster.Status = domain.AgentEventClusterStatusPushed
	cluster.PushedCount++
	cluster.LastPushedAt = &pushedAt
	cluster.DeferredUntil = nil
	cluster.DeferredSince = nil
	cluster.WatchReason = ""
	cluster.DropReason = ""
	cluster.DeliveryChannel = delRes.Channel
	cluster.LastDeliveryError = ""
	cluster.UpdatedAt = pushedAt
	updated, err := s.store.UpdateEventCluster(ctx, cluster)
	if err != nil {
		return AgentEventClusterResponse{}, err
	}
	if s.conversation != nil {
		_ = s.conversation.AppendPrimaryEventBrief(ctx, updated.UserID, updated.ID, firstNonEmptyString(updated.PushTitle, updated.CanonicalTitle), verificationBadge(updated.VerificationStatus, updated.Verdict), firstNonEmptyString(updated.PrimaryBrief, safeSummary(text, 260)), updated.EvidenceURLs)
	}
	return eventClusterResponse(updated), nil
}

func (s *AgentEventWatchService) TriggerManualResearch(ctx context.Context, auth CurrentAuth, clusterID int64) (AgentEventClusterResponse, error) {
	if !auth.Authenticated || auth.User.ID < 1 || clusterID < 1 {
		return AgentEventClusterResponse{}, domain.ErrInvalidInput
	}
	cluster, err := s.store.GetEventCluster(ctx, auth.User.ID, clusterID)
	if err != nil {
		return AgentEventClusterResponse{}, err
	}
	now := s.now().UTC()
	cluster.Status = domain.AgentEventClusterStatusReady
	cluster.DebounceUntil = now
	cluster.NextRecheckAt = nil
	cluster.DeferredUntil = nil
	cluster.DeferredSince = nil
	cluster.WatchReason = ""
	cluster.DropReason = ""
	cluster.LastDeliveryError = ""
	cluster.UpdatedAt = now
	updated, err := s.store.UpdateEventCluster(ctx, cluster)
	if err != nil {
		return AgentEventClusterResponse{}, err
	}
	return eventClusterResponse(updated), nil
}

func (s *AgentEventWatchService) BuildRecentPushedContext(ctx context.Context, userID int64, hours int) string {
	if s == nil || s.store == nil || userID < 1 {
		return ""
	}
	if hours <= 0 {
		hours = 24
	}
	since := s.now().UTC().Add(-time.Duration(hours) * time.Hour)
	clusters, err := s.store.ListRecentPushedEventClusters(ctx, userID, since, 15)
	if err != nil || len(clusters) == 0 {
		return ""
	}
	var b strings.Builder
	for _, c := range clusters {
		title := firstNonEmptyString(c.PushTitle, c.CanonicalTitle)
		ts := ""
		if c.LastPushedAt != nil {
			ts = c.LastPushedAt.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(&b, "- [%s | %s] %s：%s\n", ts, c.VerificationStatus, title, safeSummary(c.PrimaryBrief, 140))
	}
	return strings.TrimSpace(b.String())
}

func (s *AgentEventWatchService) buildRecentPushedAndDigestsContext(ctx context.Context, userID int64, hours int) string {
	var parts []string
	if breaking := s.BuildRecentPushedContext(ctx, userID, hours); breaking != "" {
		parts = append(parts, breaking)
	}
	if s.memoryReader != nil && userID > 0 {
		if hours <= 0 {
			hours = 72
		}
		since := s.now().UTC().Add(-time.Duration(hours) * time.Hour)
		if runs, err := s.memoryReader.ListAgentProactiveRuns(ctx, userID, 10); err == nil {
			for _, run := range runs {
				if run.Status != domain.AgentProactiveRunStatusPushed || run.CreatedAt.Before(since) {
					continue
				}
				summary := safeSummary(run.Summary, 160)
				if summary == "" {
					continue
				}
				parts = append(parts, fmt.Sprintf("- [日报/定时推送 | %s] %s", run.CreatedAt.UTC().Format(time.RFC3339), summary))
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// ProcessItemEvent 实现 Stage 0 确定性硬过滤 + 72h 模糊聚类防抖。
func (s *AgentEventWatchService) ProcessItemEvent(ctx context.Context, event domain.ItemEvent) error {
	if s == nil || s.store == nil {
		return nil
	}
	if event.EventType != domain.ItemEventTypeItemCreated || event.UserID < 1 || event.ItemID < 1 {
		return nil
	}
	settings, err := s.ensureSettings(ctx, event.UserID)
	if err != nil {
		return err
	}
	if !settings.Enabled {
		return nil
	}
	// 硬门禁 1：新源首次抓取禁止触发边缘研究风暴。
	if boolPayloadValue(event.Payload, "initial_sync") {
		return nil
	}
	now := s.now().UTC()
	freshCutoff := now.Add(-time.Duration(settings.FreshnessHours) * time.Hour)
	var publishedAt *time.Time
	if rawPub := strings.TrimSpace(stringPayloadValue(event.Payload, "published_at")); rawPub != "" {
		if parsed, pErr := time.Parse(time.RFC3339, rawPub); pErr == nil {
			utc := parsed.UTC()
			publishedAt = &utc
			if utc.Before(freshCutoff) {
				return nil
			}
		}
	} else if rawFetch := strings.TrimSpace(stringPayloadValue(event.Payload, "fetched_at")); rawFetch != "" {
		if parsed, pErr := time.Parse(time.RFC3339, rawFetch); pErr == nil && parsed.UTC().Before(freshCutoff) {
			return nil
		}
	}

	title := strings.TrimSpace(stringPayloadValue(event.Payload, "title"))
	summary := strings.TrimSpace(stringPayloadValue(event.Payload, "summary"))
	itemURL := strings.TrimSpace(stringPayloadValue(event.Payload, "url"))
	normURL := strings.TrimSpace(stringPayloadValue(event.Payload, "normalized_url"))
	sourceName := strings.TrimSpace(stringPayloadValue(event.Payload, "source_name"))
	sourceURL := strings.TrimSpace(stringPayloadValue(event.Payload, "source_url"))
	sourceTags := stringSlicePayloadValue(event.Payload, "source_tags")
	sourceWeight := intPayloadValue(event.Payload, "source_weight")
	if title == "" {
		return nil
	}

	// 硬门禁 2：屏蔽源与屏蔽关键词。
	if containsInt64(settings.BlocklistSourceIDs, event.SourceID) {
		return nil
	}
	searchText := title + " " + summary
	if matchesAnyKeywordFold(searchText, settings.BlocklistKeywords) {
		return nil
	}

	watchlistHit := containsInt64(settings.WatchlistSourceIDs, event.SourceID) || matchesAnyKeywordFold(searchText, settings.WatchlistKeywords)
	tier := classifyEventSourceTier(sourceURL, itemURL, sourceName, sourceTags)
	hardScore := computeEventHardScore(title, summary, tier, sourceWeight, watchlistHit)
	if !watchlistHit && hardScore < eventWatchHardScoreMin {
		return nil
	}

	// 72h 模糊聚类：优先匹配相同规范化 URL 或标题 token Jaccard >= 0.42。
	recent, err := s.store.FindRecentEventClusters(ctx, event.UserID, now.Add(-eventWatchClusterWindow), 120)
	if err != nil {
		return err
	}
	newTokens := normalizeEventTokens(title)
	cmpNormURL := normalizeURLForCompare(firstNonEmptyString(normURL, itemURL))
	for i := range recent {
		c := recent[i]
		if containsInt64(c.ItemIDs, event.ItemID) {
			return nil
		}
		sameURL := cmpNormURL != "" && normalizeURLForCompare(c.PrimaryURL) == cmpNormURL
		sim := eventTokenJaccard(newTokens, normalizeEventTokens(c.CanonicalTitle))
		if !sameURL && sim < eventWatchSimilarityMin {
			continue
		}
		c.ItemIDs = appendUniqueInt64(c.ItemIDs, event.ItemID)
		c.SourceIDs = appendUniqueInt64(c.SourceIDs, event.SourceID)
		c.ItemCount = len(c.ItemIDs)
		c.SourceCount = len(c.SourceIDs)
		prevTier := c.SourceTier
		c.SourceTier = higherSourceTier(c.SourceTier, tier)
		if tier == domain.AgentEventSourceTierFirsthand && prevTier != domain.AgentEventSourceTierFirsthand {
			c.PrimaryItemID = event.ItemID
			c.PrimarySourceID = event.SourceID
			c.PrimarySourceName = sourceName
			c.PrimaryURL = itemURL
			c.CanonicalTitle = title
		}
		if hardScore > c.HardScore {
			c.HardScore = hardScore
		}
		// 若已有未证实推送或观望事件收到一手权威来源，立即唤醒复查！
		if (c.Status == domain.AgentEventClusterStatusWatch || (c.Status == domain.AgentEventClusterStatusPushed && c.VerificationStatus == domain.AgentEventVerificationUnverified)) &&
			tier == domain.AgentEventSourceTierFirsthand && c.RecheckCount < c.MaxRechecks {
			recheckAt := now
			c.NextRecheckAt = &recheckAt
		}
		_, err = s.store.UpdateEventCluster(ctx, c)
		return err
	}

	debounce := time.Duration(settings.DebounceSeconds) * time.Second
	if watchlistHit && tier == domain.AgentEventSourceTierFirsthand {
		// 一手官方 + 必盯命中缩短防抖至 60s
		if debounce > 60*time.Second {
			debounce = 60 * time.Second
		}
	}
	cluster := domain.AgentEventCluster{
		UserID:             event.UserID,
		Fingerprint:        computeEventFingerprint(title, cmpNormURL),
		CanonicalTitle:     title,
		PrimaryItemID:      event.ItemID,
		PrimarySourceID:    event.SourceID,
		PrimarySourceName:  sourceName,
		PrimaryURL:         itemURL,
		SourceTier:         tier,
		ItemIDs:            []int64{event.ItemID},
		SourceIDs:          []int64{event.SourceID},
		ItemCount:          1,
		SourceCount:        1,
		HardScore:          hardScore,
		Status:             domain.AgentEventClusterStatusCollecting,
		Urgency:            domain.AgentEventUrgencyNormal,
		VerificationStatus: domain.AgentEventVerificationUnverified,
		EvidenceURLs:       []string{},
		MaxRechecks:        2,
		DebounceUntil:      now.Add(debounce),
		PublishedAt:        publishedAt,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	_, err = s.store.CreateEventCluster(ctx, cluster)
	return err
}

// RunDeliveryOnce 轨道 A：轻量投递与延迟重试轨（独立 45s 短锁，绝不被 3~5 分钟深度研究阻塞）。
func (s *AgentEventWatchService) RunDeliveryOnce(ctx context.Context) (AgentEventWatchDeliveryResult, error) {
	if s == nil || s.store == nil {
		return AgentEventWatchDeliveryResult{}, nil
	}
	var res AgentEventWatchDeliveryResult
	run := func(runCtx context.Context) error {
		now := s.now().UTC()
		res.FlushedQuiet = s.flushDeferredQuiet(runCtx, now)
		res.RetriedChannel = s.retryDeferredChannel(runCtx, now)
		return nil
	}
	if s.taskLocker != nil {
		if err := s.taskLocker.WithLock(ctx, "agent-event-watch-delivery", 45*time.Second, run); err != nil {
			return AgentEventWatchDeliveryResult{}, err
		}
		return res, nil
	}
	return res, run(ctx)
}

// RunTriageOnce 轨道 B：轻量初筛轨（独立 60s 短锁 + 2 路并发批量初筛，通过后推进到 triaged）。
func (s *AgentEventWatchService) RunTriageOnce(ctx context.Context) (AgentEventWatchTriageResult, error) {
	if s == nil || s.store == nil {
		return AgentEventWatchTriageResult{}, nil
	}
	splitStore, ok := s.store.(eventWatchSplitTrackStore)
	if !ok {
		return AgentEventWatchTriageResult{}, nil
	}
	var res AgentEventWatchTriageResult
	run := func(runCtx context.Context) error {
		now := s.now().UTC()
		clusters, err := splitStore.ListDueCollectingEventClusters(runCtx, now, 8)
		if err != nil || len(clusters) == 0 {
			return err
		}
		res.ScannedCount = len(clusters)
		var (
			mu  sync.Mutex
			sem = make(chan struct{}, 2)
			wg  sync.WaitGroup
		)
	loop:
		for _, cluster := range clusters {
			if runCtx.Err() != nil {
				break loop
			}
			cluster := cluster
			select {
			case sem <- struct{}{}:
			case <-runCtx.Done():
				break loop
			}
			wg.Add(1)
			observability.SafeGo(nil, "service.event_watch.triage", func() {
				defer wg.Done()
				defer func() { <-sem }()
				triageCtx, cancel := context.WithTimeout(runCtx, 35*time.Second)
				defer cancel()
				outcome, tErr := s.triageCollectingCluster(triageCtx, splitStore, cluster, now)
				mu.Lock()
				defer mu.Unlock()
				if tErr != nil {
					res.FailedCount++
					return
				}
				switch outcome {
				case "triaged":
					res.TriagedCount++
				case "dropped":
					res.DroppedCount++
				}
			})
		}
		wg.Wait()
		return nil
	}
	if s.taskLocker != nil {
		if err := s.taskLocker.WithLock(ctx, "agent-event-watch-triage", 60*time.Second, run); err != nil {
			return AgentEventWatchTriageResult{}, err
		}
		return res, nil
	}
	return res, run(ctx)
}

func (s *AgentEventWatchService) triageCollectingCluster(
	ctx context.Context,
	splitStore eventWatchSplitTrackStore,
	cluster domain.AgentEventCluster,
	now time.Time,
) (string, error) {
	startedAt := s.now().UTC()
	settings, err := s.ensureSettings(ctx, cluster.UserID)
	if err != nil {
		return "", err
	}
	if !settings.Enabled {
		_, err = splitStore.UpdateEventClusterTriageOutcome(ctx, cluster.UserID, cluster.ID, domain.AgentEventClusterStatusDropped, 0, "", domain.AgentEventUrgencyNormal, "event watch disabled", "", s.now().UTC())
		return "dropped", err
	}
	items := s.loadClusterItems(ctx, cluster)
	recentPushed := s.buildRecentPushedAndDigestsContext(ctx, cluster.UserID, 72)
	triageScore, urgency, shouldResearch, triageReason, usedModel := s.runStage1Triage(ctx, settings, cluster, items, recentPushed)
	if urgency == domain.AgentEventUrgencyCritical || triageScore >= settings.CriticalThreshold {
		urgency = domain.AgentEventUrgencyCritical
	} else {
		urgency = domain.AgentEventUrgencyNormal
	}
	reasonClean := safeSummary(triageReason, 300)
	doneAt := s.now().UTC()
	if triageScore < settings.TriageThreshold || !shouldResearch {
		dropReason := firstNonEmptyString(reasonClean, fmt.Sprintf("triage score %d < %d", triageScore, settings.TriageThreshold))
		ok, err := splitStore.UpdateEventClusterTriageOutcome(ctx, cluster.UserID, cluster.ID, domain.AgentEventClusterStatusDropped, triageScore, reasonClean, urgency, dropReason, "", doneAt)
		if err != nil || !ok {
			return "", err
		}
		_, _ = s.store.CreateEventResearchRun(ctx, domain.AgentEventResearchRun{
			ClusterID:   cluster.ID,
			UserID:      cluster.UserID,
			RunKind:     domain.AgentEventRunKindInitial,
			TriageModel: firstNonEmptyString(usedModel, settings.TriageModel),
			TriageScore: triageScore,
			DurationMS:  int(doneAt.Sub(startedAt).Milliseconds()),
			FinalAction: "dropped_triage",
			CreatedAt:   startedAt,
			CompletedAt: &doneAt,
		})
		return "dropped", nil
	}
	ok, err := splitStore.UpdateEventClusterTriageOutcome(ctx, cluster.UserID, cluster.ID, domain.AgentEventClusterStatusTriaged, triageScore, reasonClean, urgency, "", "", doneAt)
	if err != nil || !ok {
		return "", err
	}
	return "triaged", nil
}

// RunResearchOnce 轨道 C：重型研究与终审轨（独立 6m 锁、单并发保护 1GB 内存与交互延迟）。
func (s *AgentEventWatchService) RunResearchOnce(ctx context.Context) (AgentEventWatchRunOnceResult, error) {
	if s == nil || s.store == nil {
		return AgentEventWatchRunOnceResult{}, nil
	}
	var res AgentEventWatchRunOnceResult
	run := func(runCtx context.Context) error {
		now := s.now().UTC()
		_, _ = s.store.ReclaimStuckResearchClusters(runCtx, now.Add(-10*time.Minute))
		if s.conversation != nil && s.conversation.HasActiveInteractiveTurn() {
			res.YieldedInteractive = true
			return nil
		}
		var (
			cluster    domain.AgentEventCluster
			found      bool
			prevStatus string
			isRecheck  bool
			err        error
		)
		if splitStore, ok := s.store.(eventWatchSplitTrackStore); ok {
			cluster, found, prevStatus, isRecheck, err = splitStore.ClaimNextResearchEventCluster(runCtx, now)
		} else {
			cluster, found, prevStatus, isRecheck, err = s.store.ClaimNextPendingEventCluster(runCtx, now)
		}
		if err != nil || !found {
			return err
		}
		res.ProcessedClusterID = cluster.ID
		runKind := domain.AgentEventRunKindInitial
		if prevStatus == domain.AgentEventClusterStatusReady {
			runKind = domain.AgentEventRunKindManual
		} else if isRecheck {
			runKind = domain.AgentEventRunKindRecheck
		}
		action, runErr := s.processClaimedCluster(runCtx, cluster, runKind, prevStatus, now)
		res.FinalAction = action
		return runErr
	}
	if s.taskLocker != nil {
		if err := s.taskLocker.WithLock(ctx, "agent-event-watch-research", 6*time.Minute, run); err != nil {
			return AgentEventWatchRunOnceResult{}, err
		}
		return res, nil
	}
	return res, run(ctx)
}

func (s *AgentEventWatchService) RunOnce(ctx context.Context) (AgentEventWatchRunOnceResult, error) {
	if s == nil || s.store == nil {
		return AgentEventWatchRunOnceResult{}, nil
	}
	var res AgentEventWatchRunOnceResult
	run := func(runCtx context.Context) error {
		var err error
		res, err = s.runOnceUnlocked(runCtx)
		return err
	}
	if s.taskLocker != nil {
		if err := s.taskLocker.WithLock(ctx, "agent-event-watch", 6*time.Minute, run); err != nil {
			return AgentEventWatchRunOnceResult{}, err
		}
		return res, nil
	}
	return res, run(ctx)
}

func (s *AgentEventWatchService) runOnceUnlocked(ctx context.Context) (AgentEventWatchRunOnceResult, error) {
	var res AgentEventWatchRunOnceResult
	now := s.now().UTC()
	_, _ = s.store.ReclaimStuckResearchClusters(ctx, now.Add(-10*time.Minute))

	// 优先处理静默结束汇总与渠道恢复重推，不占模型算力。
	res.FlushedQuiet = s.flushDeferredQuiet(ctx, now)
	res.RetriedChannel = s.retryDeferredChannel(ctx, now)

	// 交互会话优先让路（保护 gcp-us 1GB 内存与微信响应延迟）。
	if s.conversation != nil && s.conversation.HasActiveInteractiveTurn() {
		res.YieldedInteractive = true
		return res, nil
	}

	cluster, found, prevStatus, isRecheck, err := s.store.ClaimNextPendingEventCluster(ctx, now)
	if err != nil || !found {
		return res, err
	}
	res.ProcessedClusterID = cluster.ID
	runKind := domain.AgentEventRunKindInitial
	if prevStatus == domain.AgentEventClusterStatusReady {
		runKind = domain.AgentEventRunKindManual
	} else if isRecheck {
		runKind = domain.AgentEventRunKindRecheck
	}
	action, runErr := s.processClaimedCluster(ctx, cluster, runKind, prevStatus, now)
	res.FinalAction = action
	return res, runErr
}

func (s *AgentEventWatchService) flushDeferredQuiet(ctx context.Context, now time.Time) int {
	if s == nil || s.store == nil || s.deliveryRouter == nil {
		return 0
	}
	clusters, err := s.store.ListDueDeferredQuietClusters(ctx, now, 20)
	if err != nil || len(clusters) == 0 {
		return 0
	}
	byUser := map[int64][]domain.AgentEventCluster{}
	for _, c := range clusters {
		byUser[c.UserID] = append(byUser[c.UserID], c)
	}
	flushed := 0
	for userID, list := range byUser {
		settings, _ := s.ensureSettings(ctx, userID)
		var b strings.Builder
		b.WriteString("静默时段突发汇总\n\n")
		var allURLs []string
		for i, c := range list {
			title := firstNonEmptyString(c.PushTitle, c.CanonicalTitle)
			badge := verificationBadge(c.VerificationStatus, c.Verdict)
			fmt.Fprintf(&b, "%d. %s **%s**\n%s\n", i+1, badge, title, safeSummary(c.PrimaryBrief, 180))
			if len(c.EvidenceURLs) > 0 {
				fmt.Fprintf(&b, "来源：%s\n", c.EvidenceURLs[0])
				allURLs = appendUniqueString(allURLs, c.EvidenceURLs[0])
			}
			b.WriteString("\n")
		}
		text := strings.TrimSpace(b.String())
		idemKey := fmt.Sprintf("event-watch:quiet-flush:%d:%s", userID, now.Format("2006010215"))
		blocks := BuildEventWatchSlackBlocks("静默时段突发汇总", fmt.Sprintf("共 %d 条重要事件", len(list)), "", text, allURLs)
		delRes, sendErr := s.deliveryRouter.Deliver(ctx, ProactiveDeliveryRequest{
			UserID:           userID,
			ExplicitChannel:  settings.TargetChannel,
			FallbackOverride: settings.FallbackChannel,
			IdempotencyKey:   idemKey,
			Text:             text,
			SlackBlocks:      blocks,
		})
		for _, c := range list {
			if sendErr != nil {
				c.Status = domain.AgentEventClusterStatusDeferredChannel
				c.WatchReason = ""
				c.DropReason = ""
				c.DeliveryChannel = delRes.Channel
				c.LastDeliveryError = safeSummary(sendErr.Error(), 300)
				if c.DeferredSince == nil {
					dAt := now
					c.DeferredSince = &dAt
				}
				retryAt := now.Add(eventWatchChannelRetryDelay)
				c.DeferredUntil = &retryAt
				_, _ = s.store.UpdateEventCluster(ctx, c)
				continue
			}
			c.Status = domain.AgentEventClusterStatusPushed
			c.PushedCount++
			pushedAt := now
			c.LastPushedAt = &pushedAt
			c.DeferredUntil = nil
			c.DeferredSince = nil
			c.WatchReason = ""
			c.DropReason = ""
			c.DeliveryChannel = delRes.Channel
			c.LastDeliveryError = ""
			if c.VerificationStatus == domain.AgentEventVerificationUnverified && c.RecheckCount < c.MaxRechecks {
				recheck := now.Add(eventWatchRecheckDelay)
				c.NextRecheckAt = &recheck
			}
			_, _ = s.store.UpdateEventCluster(ctx, c)
			flushed++
		}
		if sendErr == nil && s.conversation != nil {
			_ = s.conversation.AppendPrimaryEventBrief(ctx, userID, list[0].ID, "静默时段突发汇总", "汇总", safeSummary(text, 400), allURLs)
		}
	}
	return flushed
}

func (s *AgentEventWatchService) deliverEventCard(
	ctx context.Context,
	settings domain.AgentEventWatchSettings,
	cluster domain.AgentEventCluster,
	idemKey string,
	cardMarkdown string,
) (ProactiveDeliveryResult, error) {
	if s.deliveryRouter == nil {
		return ProactiveDeliveryResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "delivery_router_unavailable", "主动推送路由器未配置", "service.event_watch.deliver", true, nil)
	}
	title := firstNonEmptyString(cluster.PushTitle, cluster.CanonicalTitle)
	badge := verificationBadge(cluster.VerificationStatus, cluster.Verdict)
	meta := fmt.Sprintf("初筛 %d 分 · %d 源/%d 篇", cluster.TriageScore, max(cluster.SourceCount, 1), max(cluster.ItemCount, 1))
	if strings.TrimSpace(cluster.CriticDecision) != "" {
		meta += " · 终审 " + strings.TrimSpace(cluster.CriticDecision)
	}
	blocks := BuildEventWatchSlackBlocks(title, badge, meta, cardMarkdown, cluster.EvidenceURLs)
	return s.deliveryRouter.Deliver(ctx, ProactiveDeliveryRequest{
		UserID:           cluster.UserID,
		ExplicitChannel:  settings.TargetChannel,
		FallbackOverride: settings.FallbackChannel,
		IdempotencyKey:   idemKey,
		Text:             cardMarkdown,
		SlackBlocks:      blocks,
	})
}

func (s *AgentEventWatchService) retryDeferredChannel(ctx context.Context, now time.Time) int {
	if s == nil || s.store == nil {
		return 0
	}
	cutoff := now.Add(-eventWatchChannelMaxAge)
	if expirer, ok := s.store.(eventWatchStaleDeferredExpirer); ok {
		if expiredCount, expErr := expirer.ExpireStaleDeferredChannelClusters(ctx, cutoff, now); expErr != nil {
			slog.WarnContext(ctx, "expire stale deferred_channel clusters failed", "error", expErr)
		} else if expiredCount > 0 {
			slog.InfoContext(ctx, "expired stale deferred_channel clusters", "count", expiredCount)
		}
	}
	if s.deliveryRouter == nil {
		return 0
	}
	clusters, err := s.store.ListDueDeferredChannelClusters(ctx, now, cutoff, 5)
	if err != nil || len(clusters) == 0 {
		return 0
	}
	retried := 0
	for _, c := range clusters {
		text := strings.TrimSpace(c.PushMarkdown)
		if text == "" {
			c.Status = domain.AgentEventClusterStatusDropped
			c.DropReason = "empty deferred payload"
			c.WatchReason = ""
			c.DeferredUntil = nil
			_, _ = s.store.UpdateEventCluster(ctx, c)
			continue
		}
		settings, _ := s.ensureSettings(ctx, c.UserID)
		idemKey := fmt.Sprintf("event-watch:%d:v%d", c.ID, c.PushedCount+1)
		delRes, sendErr := s.deliverEventCard(ctx, settings, c, idemKey, text)
		if sendErr != nil {
			if c.DeferredSince == nil {
				dAt := c.CreatedAt
				if dAt.IsZero() {
					dAt = now
				}
				c.DeferredSince = &dAt
			}
			c.WatchReason = ""
			c.DropReason = ""
			c.DeliveryChannel = delRes.Channel
			c.LastDeliveryError = safeSummary(sendErr.Error(), 300)
			retryAt := now.Add(eventWatchChannelRetryDelay)
			c.DeferredUntil = &retryAt
			_, _ = s.store.UpdateEventCluster(ctx, c)
			continue
		}
		c.Status = domain.AgentEventClusterStatusPushed
		c.PushedCount++
		pushedAt := now
		c.LastPushedAt = &pushedAt
		c.DeferredUntil = nil
		c.DeferredSince = nil
		c.WatchReason = ""
		c.DropReason = ""
		c.DeliveryChannel = delRes.Channel
		c.LastDeliveryError = ""
		if c.VerificationStatus == domain.AgentEventVerificationUnverified && c.RecheckCount < c.MaxRechecks {
			recheck := now.Add(eventWatchRecheckDelay)
			c.NextRecheckAt = &recheck
		}
		_, _ = s.store.UpdateEventCluster(ctx, c)
		if s.conversation != nil {
			_ = s.conversation.AppendPrimaryEventBrief(ctx, c.UserID, c.ID, firstNonEmptyString(c.PushTitle, c.CanonicalTitle), verificationBadge(c.VerificationStatus, c.Verdict), c.PrimaryBrief, c.EvidenceURLs)
		}
		retried++
	}
	return retried
}

func (s *AgentEventWatchService) processClaimedCluster(
	ctx context.Context,
	cluster domain.AgentEventCluster,
	runKind string,
	prevStatus string,
	now time.Time,
) (string, error) {
	startedAt := s.now().UTC()
	settings, err := s.ensureSettings(ctx, cluster.UserID)
	if err != nil {
		return "error", err
	}
	if !settings.Enabled && runKind != domain.AgentEventRunKindManual {
		cluster.Status = domain.AgentEventClusterStatusDropped
		cluster.DropReason = "event watch disabled"
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return "dropped_disabled", nil
	}
	isRecheck := runKind == domain.AgentEventRunKindRecheck
	if isRecheck {
		cluster.RecheckCount++
		cluster.NextRecheckAt = nil
	}
	run, _ := s.store.CreateEventResearchRun(ctx, domain.AgentEventResearchRun{
		ClusterID:     cluster.ID,
		UserID:        cluster.UserID,
		RunKind:       runKind,
		TriageModel:   settings.TriageModel,
		ResearchModel: settings.ResearchModel,
		VerifierModel: settings.VerifierModel,
		CreatedAt:     startedAt,
	})
	finishRun := func(action, errMsg string) (string, error) {
		doneAt := s.now().UTC()
		run.FinalAction = action
		run.ErrorMessage = safeSummary(errMsg, 500)
		run.DurationMS = int(doneAt.Sub(startedAt).Milliseconds())
		run.CompletedAt = &doneAt
		if run.ID > 0 {
			_, _ = s.store.UpdateEventResearchRun(ctx, run)
		}
		if errMsg != "" {
			return action, errors.New(errMsg)
		}
		return action, nil
	}

	items := s.loadClusterItems(ctx, cluster)
	recentPushed := s.buildRecentPushedAndDigestsContext(ctx, cluster.UserID, 72)

	// Stage 1: 快速廉价模型初筛（已由轻量初筛轨完成、复查轮、手动触发跳过）。
	if prevStatus == domain.AgentEventClusterStatusTriaged {
		run.TriageScore = cluster.TriageScore
	} else if !isRecheck && runKind != domain.AgentEventRunKindManual {
		triageScore, urgency, shouldResearch, triageReason, usedModel := s.runStage1Triage(ctx, settings, cluster, items, recentPushed)
		cluster.TriageScore = triageScore
		cluster.TriageReason = safeSummary(triageReason, 300)
		if urgency == domain.AgentEventUrgencyCritical || triageScore >= settings.CriticalThreshold {
			cluster.Urgency = domain.AgentEventUrgencyCritical
		}
		run.TriageScore = triageScore
		if usedModel != "" {
			run.TriageModel = usedModel
		}
		if triageScore < settings.TriageThreshold || !shouldResearch {
			cluster.Status = domain.AgentEventClusterStatusDropped
			cluster.DropReason = firstNonEmptyString(triageReason, fmt.Sprintf("triage score %d < %d", triageScore, settings.TriageThreshold))
			_, _ = s.store.UpdateEventCluster(ctx, cluster)
			return finishRun("dropped_triage", "")
		}
	}

	// 检查每日深度研究配额（辟谣/未证实复查与手动触发放行）。
	dayStart := s.userTimezoneStartOfDayUTC(ctx, cluster.UserID, now)
	researchUsed, pushUsed, _ := s.store.CountEventWatchDailyUsage(ctx, cluster.UserID, dayStart)
	allowOverResearchCap := runKind == domain.AgentEventRunKindManual || (isRecheck && prevStatus == domain.AgentEventClusterStatusPushed)
	dailyResearchLimit, softToolCalls, hardToolCalls := applySharedOwnerEventWatchLimits(
		settings.DailyResearchLimit,
		settings.SoftToolCalls,
		settings.HardToolCalls,
		s.usesSharedOwnerLLM(ctx, cluster.UserID),
	)
	if !allowOverResearchCap && dailyResearchLimit >= 0 && researchUsed >= dailyResearchLimit {
		cluster.Status = domain.AgentEventClusterStatusWatch
		cluster.WatchReason = fmt.Sprintf("达到每日研究上限（%d/%d），次日待复查", researchUsed, dailyResearchLimit)
		recheck := dayStart.Add(24 * time.Hour)
		cluster.NextRecheckAt = &recheck
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("deferred_research_budget", "")
	}

	// Stage 2: 隔离 Pi 会话深度核实研究（带 5 段式上下文包 + 软/硬防循环护栏）。
	if s.piClient == nil || s.llmRuntime == nil {
		cluster.Status = domain.AgentEventClusterStatusFailed
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("failed", "pi client or llm runtime unavailable")
	}
	researchLLM, cfgErr := s.llmRuntime.ResolveDirectConfigForModel(ctx, cluster.UserID, settings.ResearchModel, "medium")
	if cfgErr != nil {
		cluster.Status = domain.AgentEventClusterStatusFailed
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("failed", "resolve research model failed: "+cfgErr.Error())
	}
	run.ResearchModel = researchLLM.ModelKey

	contextPack := s.buildResearchContextPack(ctx, cluster, items, recentPushed, runKind)
	researchCtx, researchCancel := context.WithTimeout(ctx, time.Duration(settings.HardDurationSeconds+60)*time.Second)
	defer researchCancel()
	searchBackendStatus := s.resolveUserSearchBackendStatus(ctx, cluster.UserID, "auto")

	piRes, piErr := s.piClient.StreamTurn(researchCtx, AgentPiTurnRequest{
		SessionKey:           fmt.Sprintf("research:event:%d", cluster.ID),
		UserID:               cluster.UserID,
		Channel:              "event_research",
		Message:              contextPack,
		ActiveSkill:          "event-research",
		Capabilities:         buildAgentPiCapabilities(s.isOwner(ctx, cluster.UserID)),
		EnabledTools:         eventWatchPiEnabledTools(searchBackendStatus),
		SearchBackendContext: searchBackendStatus.Context,
		ResearchGuard: &AgentPiResearchGuard{
			SoftToolCalls:        softToolCalls,
			HardToolCalls:        hardToolCalls,
			SoftDurationMs:       settings.SoftDurationSeconds * 1000,
			HardDurationMs:       settings.HardDurationSeconds * 1000,
			PerToolTimeoutMs:     20000,
			StepIdleTimeoutMs:    60000,
			MaxConsecutiveErrors: 3,
			WrapUpTimeoutMs:      45000,
			EphemeralCleanup:     true,
			ReadOnlyMemory:       true,
		},
		LLM: AgentPiLLMConfig{
			Provider:        researchLLM.Provider,
			BaseURL:         researchLLM.BaseURL,
			APIKey:          researchLLM.APIKey,
			Model:           researchLLM.Model,
			ModelKey:        researchLLM.ModelKey,
			ReasoningEffort: researchLLM.ReasoningEffort,
			ContextWindow:   researchLLM.ContextWindow,
		},
	}, nil)
	if piErr != nil {
		if cluster.RecheckCount < cluster.MaxRechecks {
			cluster.Status = domain.AgentEventClusterStatusWatch
			cluster.WatchReason = "研究执行异常，稍后复查：" + safeSummary(piErr.Error(), 160)
			recheck := now.Add(30 * time.Minute)
			cluster.NextRecheckAt = &recheck
		} else {
			cluster.Status = domain.AgentEventClusterStatusFailed
		}
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("research_error", piErr.Error())
	}
	s.llmRuntime.recordPiUsageWithSource(
		researchCtx,
		"event_research",
		cluster.UserID,
		researchLLM.ConfigUserID,
		0,
		0,
		researchLLM.Provider,
		researchLLM.Model,
		piRes.UsageSummary,
	)

	if piRes.ResearchMeta != nil {
		run.ToolCallsCount = piRes.ResearchMeta.ToolCallsCount
		run.WrapUpTriggered = piRes.ResearchMeta.WrapUpTriggered
	}

	var parsed researchLLMVerdict
	if parseErr := extractJSONObject(piRes.Reply, &parsed); parseErr != nil {
		cluster.Status = domain.AgentEventClusterStatusWatch
		cluster.WatchReason = "研判输出解析失败，待复查"
		if cluster.RecheckCount < cluster.MaxRechecks {
			recheck := now.Add(60 * time.Minute)
			cluster.NextRecheckAt = &recheck
		}
		run.ReportMarkdown = safeSummary(piRes.Reply, 4000)
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("parse_failed_watch", parseErr.Error())
	}

	verdict := strings.ToUpper(strings.TrimSpace(parsed.Verdict))
	if verdict == "" {
		verdict = domain.AgentEventVerdictWatch
	}
	vStatus := normalizeVerificationStatus(parsed.VerificationStatus)
	urgency := normalizeEventUrgency(parsed.Urgency)
	if cluster.TriageScore >= settings.CriticalThreshold && vStatus == domain.AgentEventVerificationFirsthand {
		urgency = domain.AgentEventUrgencyCritical
	}

	// 构建真实 URL 白名单（触发条目 + Pi 工具观测 URLs）。
	allowedURLs := map[string]struct{}{}
	addAllowed := func(raw string) {
		if norm := normalizeURLForCompare(raw); norm != "" {
			allowedURLs[norm] = struct{}{}
		}
	}
	addAllowed(cluster.PrimaryURL)
	for _, it := range items {
		addAllowed(it.URL)
	}
	if piRes.ResearchMeta != nil {
		for _, u := range piRes.ResearchMeta.ObservedURLs {
			addAllowed(u)
		}
	}
	for _, obs := range piRes.ToolResults {
		for _, u := range extractURLsFromText(obs.Result) {
			addAllowed(u)
		}
	}
	groundedURLs := filterGroundedURLs(parsed.EvidenceURLs, allowedURLs)
	if len(groundedURLs) == 0 && cluster.PrimaryURL != "" {
		groundedURLs = []string{cluster.PrimaryURL}
	}

	run.ResearchVerdict = verdict
	run.ReportMarkdown = strings.TrimSpace(parsed.ReportMarkdown)
	run.EvidenceSnapshot = groundedURLs

	cluster.Verdict = verdict
	cluster.Urgency = urgency
	cluster.VerificationStatus = vStatus
	cluster.Confidence = parsed.Confidence
	cluster.EvidenceURLs = groundedURLs
	if t := strings.TrimSpace(parsed.Title); t != "" {
		cluster.PushTitle = safeSummary(t, 60)
	}
	if b := strings.TrimSpace(parsed.SummaryForPrimary); b != "" {
		cluster.PrimaryBrief = safeSummary(b, 500)
	}

	if verdict == domain.AgentEventVerdictDrop {
		cluster.Status = domain.AgentEventClusterStatusDropped
		cluster.DropReason = safeSummary(parsed.DropReason, 300)
		cluster.NextRecheckAt = nil
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("dropped_research", "")
	}
	if verdict == domain.AgentEventVerdictWatch {
		cluster.Status = domain.AgentEventClusterStatusWatch
		cluster.WatchReason = safeSummary(parsed.WatchReason, 300)
		if cluster.RecheckCount < cluster.MaxRechecks {
			recheck := now.Add(eventWatchRecheckDelay)
			cluster.NextRecheckAt = &recheck
		} else {
			cluster.NextRecheckAt = nil
		}
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("watch", "")
	}

	// Stage 3: 确定性卫生门禁 + 异构 Critic 单向终审（严禁打回重跑 Stage 2）。
	cardMarkdown := sanitizeEventCardMarkdown(parsed.WeChatMarkdown, allowedURLs)
	if cardMarkdown == "" {
		cardMarkdown = fmt.Sprintf("%s **%s**\n\n%s", verificationBadge(vStatus, verdict), firstNonEmptyString(cluster.PushTitle, cluster.CanonicalTitle), cluster.PrimaryBrief)
	}
	if !settings.AllowUnverifiedRumorPush && vStatus == domain.AgentEventVerificationUnverified && verdict == domain.AgentEventVerdictPush {
		cluster.Status = domain.AgentEventClusterStatusWatch
		cluster.WatchReason = "设置禁止未证实传闻先行推送，转入复查"
		if cluster.RecheckCount < cluster.MaxRechecks {
			recheck := now.Add(eventWatchRecheckDelay)
			cluster.NextRecheckAt = &recheck
		}
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("downgraded_unverified_policy", "")
	}

	criticDecision, criticReason, patchedMD, criticModel := s.runStage3Critic(ctx, settings, cluster, verdict, vStatus, cardMarkdown, groundedURLs, piRes.ToolResults, recentPushed)
	run.CriticDecision = criticDecision
	run.CriticReason = safeSummary(criticReason, 300)
	run.VerifierModel = criticModel
	cluster.CriticDecision = criticDecision
	cluster.CriticReason = safeSummary(criticReason, 300)

	switch criticDecision {
	case domain.AgentEventCriticDrop:
		cluster.Status = domain.AgentEventClusterStatusDropped
		cluster.DropReason = "终审拦截：" + safeSummary(criticReason, 240)
		cluster.NextRecheckAt = nil
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("dropped_critic", "")
	case domain.AgentEventCriticDowngradeWatch:
		cluster.Status = domain.AgentEventClusterStatusWatch
		cluster.WatchReason = "终审转观望：" + safeSummary(criticReason, 240)
		if cluster.RecheckCount < cluster.MaxRechecks {
			recheck := now.Add(eventWatchRecheckDelay)
			cluster.NextRecheckAt = &recheck
		}
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("watch_critic", "")
	case domain.AgentEventCriticDowngradeUnverified:
		vStatus = domain.AgentEventVerificationUnverified
		cluster.VerificationStatus = vStatus
		if !settings.AllowUnverifiedRumorPush {
			cluster.Status = domain.AgentEventClusterStatusWatch
			cluster.WatchReason = "终审降级为未证实且策略禁止先行推送"
			if cluster.RecheckCount < cluster.MaxRechecks {
				recheck := now.Add(eventWatchRecheckDelay)
				cluster.NextRecheckAt = &recheck
			}
			_, _ = s.store.UpdateEventCluster(ctx, cluster)
			return finishRun("watch_critic_unverified", "")
		}
		if strings.TrimSpace(patchedMD) != "" {
			cardMarkdown = sanitizeEventCardMarkdown(patchedMD, allowedURLs)
		}
	default:
		if strings.TrimSpace(patchedMD) != "" {
			cardMarkdown = sanitizeEventCardMarkdown(patchedMD, allowedURLs)
		}
	}

	badge := verificationBadge(vStatus, verdict)
	if !strings.Contains(cardMarkdown, badge) && !strings.Contains(cardMarkdown, "尚未获一手证实") && !strings.Contains(cardMarkdown, "辟谣") && !strings.Contains(cardMarkdown, "官方确认") && !strings.Contains(cardMarkdown, "多源交叉证实") {
		cardMarkdown = badge + "\n" + cardMarkdown
	}
	cluster.PushMarkdown = cardMarkdown

	// Stage 4: 影子模式 / 配额 / 冷却 / 静默时段 / 微信直推 + 主会话零 Token 回填。
	if settings.Mode == domain.AgentEventWatchModeShadow {
		cluster.Status = domain.AgentEventClusterStatusShadowLogged
		cluster.NextRecheckAt = nil
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("shadow_logged", "")
	}

	isFollowup := verdict == domain.AgentEventVerdictUpdateConfirmed || verdict == domain.AgentEventVerdictUpdateDebunked
	isDebunk := verdict == domain.AgentEventVerdictUpdateDebunked

	if !isFollowup && cluster.LastPushedAt != nil && settings.ClusterCooldownMinutes > 0 {
		if now.Sub(*cluster.LastPushedAt) < time.Duration(settings.ClusterCooldownMinutes)*time.Minute {
			cluster.Status = domain.AgentEventClusterStatusWatch
			cluster.WatchReason = "同事件冷却期内跳过重复推送"
			_, _ = s.store.UpdateEventCluster(ctx, cluster)
			return finishRun("skipped_cooldown", "")
		}
	}
	if !isDebunk && runKind != domain.AgentEventRunKindManual && settings.DailyPushLimit >= 0 && pushUsed >= settings.DailyPushLimit {
		cluster.Status = domain.AgentEventClusterStatusWatch
		cluster.WatchReason = fmt.Sprintf("达到每日突发推送上限（%d/%d）", pushUsed, settings.DailyPushLimit)
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("skipped_daily_push_cap", "")
	}

	if s.memoryReader != nil {
		if pref, prefErr := s.memoryReader.GetAgentNotificationPreference(ctx, cluster.UserID); prefErr == nil {
			if inQuiet, resumeAt := IsInQuietHours(now, pref); inQuiet {
				canBreak := settings.AllowCriticalBreakQuiet && urgency == domain.AgentEventUrgencyCritical && vStatus == domain.AgentEventVerificationFirsthand
				if !canBreak && !isDebunk {
					cluster.Status = domain.AgentEventClusterStatusDeferredQuiet
					cluster.WatchReason = ""
					cluster.DropReason = ""
					cluster.DeferredUntil = &resumeAt
					_, _ = s.store.UpdateEventCluster(ctx, cluster)
					return finishRun("deferred_quiet", "")
				}
			}
		}
	}

	if s.deliveryRouter == nil {
		cluster.Status = domain.AgentEventClusterStatusDeferredChannel
		cluster.WatchReason = ""
		cluster.DropReason = ""
		cluster.LastDeliveryError = "主动推送路由器未配置"
		if cluster.DeferredSince == nil {
			dAt := now
			cluster.DeferredSince = &dAt
		}
		retryAt := now.Add(eventWatchChannelRetryDelay)
		cluster.DeferredUntil = &retryAt
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("deferred_channel", "delivery router unavailable")
	}

	idemKey := fmt.Sprintf("event-watch:%d:v%d", cluster.ID, cluster.PushedCount+1)
	delRes, sendErr := s.deliverEventCard(ctx, settings, cluster, idemKey, cardMarkdown)
	if sendErr != nil {
		cluster.Status = domain.AgentEventClusterStatusDeferredChannel
		cluster.WatchReason = ""
		cluster.DropReason = ""
		cluster.DeliveryChannel = delRes.Channel
		cluster.LastDeliveryError = safeSummary(sendErr.Error(), 300)
		if cluster.DeferredSince == nil {
			dAt := now
			cluster.DeferredSince = &dAt
		}
		retryAt := now.Add(eventWatchChannelRetryDelay)
		cluster.DeferredUntil = &retryAt
		_, _ = s.store.UpdateEventCluster(ctx, cluster)
		return finishRun("deferred_channel", sendErr.Error())
	}

	pushedAt := s.now().UTC()
	cluster.Status = domain.AgentEventClusterStatusPushed
	cluster.PushedCount++
	cluster.LastPushedAt = &pushedAt
	cluster.DeferredUntil = nil
	cluster.DeferredSince = nil
	cluster.WatchReason = ""
	cluster.DropReason = ""
	cluster.DeliveryChannel = delRes.Channel
	cluster.LastDeliveryError = ""
	if vStatus == domain.AgentEventVerificationUnverified && !isFollowup && cluster.RecheckCount < cluster.MaxRechecks {
		recheck := pushedAt.Add(eventWatchRecheckDelay)
		cluster.NextRecheckAt = &recheck
	} else {
		cluster.NextRecheckAt = nil
	}
	_, _ = s.store.UpdateEventCluster(ctx, cluster)

	if s.conversation != nil {
		if syncErr := s.conversation.AppendPrimaryEventBrief(
			ctx,
			cluster.UserID,
			cluster.ID,
			firstNonEmptyString(cluster.PushTitle, cluster.CanonicalTitle),
			badge,
			firstNonEmptyString(cluster.PrimaryBrief, safeSummary(cardMarkdown, 260)),
			groundedURLs,
		); syncErr != nil {
			slog.Warn("append primary event brief failed", "cluster_id", cluster.ID, "error", syncErr)
		}
	}
	return finishRun("pushed", "")
}

func (s *AgentEventWatchService) runStage1Triage(
	ctx context.Context,
	settings domain.AgentEventWatchSettings,
	cluster domain.AgentEventCluster,
	items []domain.Item,
	recentPushed string,
) (score int, urgency string, shouldResearch bool, reason string, modelKey string) {
	if s.llmRuntime == nil {
		return cluster.HardScore, domain.AgentEventUrgencyNormal, cluster.HardScore >= settings.TriageThreshold, "no llm runtime; fallback to hard score", ""
	}
	directCfg, err := s.llmRuntime.ResolveDirectConfigForModel(ctx, cluster.UserID, settings.TriageModel, "low")
	if err != nil {
		return cluster.HardScore, domain.AgentEventUrgencyNormal, cluster.HardScore >= settings.TriageThreshold, "triage model unavailable; fallback to hard score", ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "事件聚类标题：%s\n来源层级：%s | 关联来源数：%d | 关联报道数：%d | 规则底分：%d\n", cluster.CanonicalTitle, cluster.SourceTier, cluster.SourceCount, cluster.ItemCount, cluster.HardScore)
	for i, it := range items {
		if i >= 5 {
			break
		}
		fmt.Fprintf(&b, "- [%s] %s | %s\n  摘要：%s\n", it.SourceName, it.Title, it.URL, safeSummary(it.Summary, 220))
	}
	if len(settings.WatchlistKeywords) > 0 {
		fmt.Fprintf(&b, "用户必盯词：%s\n", strings.Join(settings.WatchlistKeywords, ", "))
	}
	if recentPushed != "" {
		fmt.Fprintf(&b, "近72h已推送：\n%s\n", safeSummary(recentPushed, 800))
	}
	triageCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, chatErr := s.llmRuntime.ChatDirect(triageCtx, directCfg, llm.ChatRequest{
		Messages: []llm.ChatMessage{
			{
				Role: "system",
				Content: `你是高信噪比情报初筛器。评估这条新事件是否值得投入后台深度联网核实与研究。
关注主线：AI 大厂/模型重大发布、芯片与算力供应链、重大安全漏洞/数据泄露、央行/宏观/地缘政治突变、核心金融市场异动，以及用户必盯词。
直接丢弃：常规软文/教程/二手水文/无实质变化的复读/已被近72h覆盖的旧闻。
仅输出合法 JSON：{"score":0-100,"urgency":"normal|critical","should_research":true|false,"reason":"一句简短理由"}`,
			},
			{Role: "user", Content: b.String()},
		},
		Temperature: 0.1,
		MaxTokens:   240,
	})
	if chatErr != nil {
		return cluster.HardScore, domain.AgentEventUrgencyNormal, cluster.HardScore >= settings.TriageThreshold, "triage call failed; fallback to hard score", directCfg.ModelKey
	}
	var parsed triageLLMOutput
	if parseErr := extractJSONObject(resp.Content, &parsed); parseErr != nil {
		return cluster.HardScore, domain.AgentEventUrgencyNormal, cluster.HardScore >= settings.TriageThreshold, "triage parse failed; fallback to hard score", directCfg.ModelKey
	}
	parsed.Score = clampInt(parsed.Score, 0, 100)
	return parsed.Score, normalizeEventUrgency(parsed.Urgency), parsed.ShouldResearch, strings.TrimSpace(parsed.Reason), directCfg.ModelKey
}

func (s *AgentEventWatchService) runStage3Critic(
	ctx context.Context,
	settings domain.AgentEventWatchSettings,
	cluster domain.AgentEventCluster,
	verdict string,
	vStatus string,
	cardMarkdown string,
	groundedURLs []string,
	observations []AgentPiToolObservation,
	recentPushed string,
) (decision, reason, patchedMD, modelKey string) {
	if s.llmRuntime == nil {
		return domain.AgentEventCriticApprove, "no critic runtime", "", ""
	}
	directCfg, err := s.llmRuntime.ResolveDirectConfigForModel(ctx, cluster.UserID, settings.VerifierModel, "low")
	if err != nil {
		if vStatus == domain.AgentEventVerificationUnverified {
			return domain.AgentEventCriticDowngradeWatch, "critic unavailable; conservatively hold unverified", "", ""
		}
		return domain.AgentEventCriticApprove, "critic unavailable", "", ""
	}
	var evBuf strings.Builder
	for i, obs := range observations {
		if i >= 12 {
			break
		}
		fmt.Fprintf(&evBuf, "[%s err=%v] %s\n", obs.ToolName, obs.IsError, safeSummary(obs.Result, 450))
	}
	prompt := fmt.Sprintf(
		"待终审事件：%s\n研判裁决：%s | 核实状态：%s\n可信链接：%s\n\n待推送微信卡片：\n%s\n\n本轮工具观测摘要（唯一可信事实依据）：\n%s\n\n近72h已推送摘要：\n%s\n",
		cluster.CanonicalTitle,
		verdict,
		vStatus,
		strings.Join(groundedURLs, ", "),
		cardMarkdown,
		safeSummary(evBuf.String(), 4500),
		safeSummary(recentPushed, 1000),
	)
	criticCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, chatErr := s.llmRuntime.ChatDirect(criticCtx, directCfg, llm.ChatRequest{
		Messages: []llm.ChatMessage{
			{
				Role: "system",
				Content: `你是独立单向终审 Critic（只做挑刺和放行/降级，不重新研究）。
请严格检查：
1. 卡片中是否有脱离工具观测凭空编造的数字、引述或结论；
2. 是否把单一二手传闻误写成“官方确认/多源证实”（若是请返回 DOWNGRADE_UNVERIFIED 并在 patched_markdown 改成 ⚠️ 尚未获一手证实）；
3. 是否与近72h已推送内容实质重复且无新进展（若是返回 DROP）；
4. 证据严重不足则 DOWNGRADE_WATCH。
仅输出合法 JSON：{"decision":"APPROVE|DOWNGRADE_UNVERIFIED|DOWNGRADE_WATCH|DROP","reason":"一句简短原因","patched_markdown":"可选：仅当需改标状态标签或删掉无依据句子时提供"}`,
			},
			{Role: "user", Content: prompt},
		},
		Temperature: 0.1,
		MaxTokens:   600,
	})
	if chatErr != nil {
		if vStatus == domain.AgentEventVerificationUnverified {
			return domain.AgentEventCriticDowngradeWatch, "critic error; conservatively hold unverified", "", directCfg.ModelKey
		}
		return domain.AgentEventCriticApprove, "critic call failed", "", directCfg.ModelKey
	}
	var parsed criticLLMOutput
	if parseErr := extractJSONObject(resp.Content, &parsed); parseErr != nil {
		return domain.AgentEventCriticApprove, "critic parse failed", "", directCfg.ModelKey
	}
	switch strings.ToUpper(strings.TrimSpace(parsed.Decision)) {
	case domain.AgentEventCriticDrop:
		return domain.AgentEventCriticDrop, parsed.Reason, "", directCfg.ModelKey
	case domain.AgentEventCriticDowngradeWatch:
		return domain.AgentEventCriticDowngradeWatch, parsed.Reason, "", directCfg.ModelKey
	case domain.AgentEventCriticDowngradeUnverified:
		return domain.AgentEventCriticDowngradeUnverified, parsed.Reason, parsed.PatchedMarkdown, directCfg.ModelKey
	default:
		return domain.AgentEventCriticApprove, parsed.Reason, parsed.PatchedMarkdown, directCfg.ModelKey
	}
}

func eventWatchPiEnabledTools(status userSearchBackendStatus) []string {
	tools := []string{
		PiToolFeedRecent,
		PiToolSourceLatest,
		PiToolItemGet,
		PiToolHistoryQuery,
		PiToolMemoryRecall,
	}
	if status.KeenableRegistered {
		tools = append(tools, PiToolKeenableSearch, PiToolKeenableFetch, PiToolWebSearch, PiToolWebExtract)
	} else {
		tools = append(tools, PiToolWebSearch, PiToolWebExtract)
	}
	tools = append(tools, PiToolMarketQuote, PiToolMarketHistory, PiToolMarketFundamentals, PiToolMarketMacro)
	return tools
}

func (s *AgentEventWatchService) buildResearchContextPack(
	ctx context.Context,
	cluster domain.AgentEventCluster,
	items []domain.Item,
	recentPushed string,
	runKind string,
) string {
	var b strings.Builder
	b.WriteString("请按照 event-research 技能说明对以下事件聚类执行深度核实与研判，并严格仅输出合法 JSON 裁决。\n\n")

	if s.userCtx != nil {
		if uc, err := s.userCtx.BuildAgentUserContext(ctx, cluster.UserID); err == nil && strings.TrimSpace(uc.Prompt.PlainText) != "" {
			b.WriteString("<user_profile>\n")
			b.WriteString(strings.TrimSpace(uc.Prompt.PlainText))
			b.WriteString("\n</user_profile>\n\n")
		}
	}

	if s.memoryReader != nil {
		if blocks, err := s.memoryReader.ListAgentMemoryBlocks(ctx, domain.AgentMemoryBlockQueryOptions{
			UserID:   cluster.UserID,
			Statuses: []domain.AgentMemoryBlockStatus{domain.AgentMemoryBlockActive},
			Limit:    28,
			ReadOnly: true,
		}); err == nil && len(blocks) > 0 {
			b.WriteString("<user_long_term_preferences>\n")
			for _, blk := range blocks {
				text := safeSummary(firstNonEmptyString(blk.Content, blk.Summary), 220)
				if text == "" {
					continue
				}
				fmt.Fprintf(&b, "- [%s | importance=%d] %s\n", blk.MemoryKind, blk.Importance, text)
			}
			b.WriteString("</user_long_term_preferences>\n\n")
		}
	}

	if recentPushed != "" {
		b.WriteString("<recent_pushed_72h>\n")
		b.WriteString(recentPushed)
		b.WriteString("\n</recent_pushed_72h>\n\n")
	}

	if runKind == domain.AgentEventRunKindRecheck {
		b.WriteString("<recheck_context>\n")
		fmt.Fprintf(&b, "本次为第 %d 次自动复查（此前状态：%s，上次推送标题：%s，复查关注点：%s）。\n请重点核查官方或权威来源是否已正式确认或明确辟谣：若已实锤输出 UPDATE_CONFIRMED，若已辟谣证伪输出 UPDATE_DEBUNKED，仍无定论输出 WATCH，若确认是假消息且未推送过则 DROP。\n",
			cluster.RecheckCount, cluster.VerificationStatus, firstNonEmptyString(cluster.PushTitle, cluster.CanonicalTitle), cluster.WatchReason)
		b.WriteString("</recheck_context>\n\n")
	}

	b.WriteString("<event_cluster>\n")
	fmt.Fprintf(&b, "主标题：%s\n最高来源层级：%s | 关联报道：%d 条 / %d 个来源\n", cluster.CanonicalTitle, cluster.SourceTier, cluster.ItemCount, cluster.SourceCount)
	if len(items) > 0 {
		for i, it := range items {
			pub := ""
			if it.PublishedAt != nil {
				pub = it.PublishedAt.UTC().Format(time.RFC3339)
			}
			fmt.Fprintf(&b, "\n[%d] %s\n来源：%s | 时间：%s | item_id=%d\nURL：%s\n摘要：%s\n",
				i+1, it.Title, it.SourceName, pub, it.ID, it.URL, safeSummary(it.Summary, 600))
		}
	} else {
		fmt.Fprintf(&b, "主来源：%s\n主 URL：%s\nitem_id=%d\n", cluster.PrimarySourceName, cluster.PrimaryURL, cluster.PrimaryItemID)
	}
	b.WriteString("\n</event_cluster>\n")
	return b.String()
}

func (s *AgentEventWatchService) loadClusterItems(ctx context.Context, cluster domain.AgentEventCluster) []domain.Item {
	if s.itemReader == nil {
		return nil
	}
	out := make([]domain.Item, 0, len(cluster.ItemIDs))
	for i, id := range cluster.ItemIDs {
		if i >= 6 {
			break
		}
		if it, err := s.itemReader.GetByIDForUser(ctx, cluster.UserID, id); err == nil {
			out = append(out, it)
		}
	}
	return out
}

func verificationBadge(vStatus, verdict string) string {
	if verdict == domain.AgentEventVerdictUpdateDebunked || vStatus == domain.AgentEventVerificationDebunked {
		return "❌ 辟谣更正"
	}
	if verdict == domain.AgentEventVerdictUpdateConfirmed || vStatus == domain.AgentEventVerificationFirsthand {
		return "✅ 官方确认"
	}
	if vStatus == domain.AgentEventVerificationCorroborated {
		return "🔍 多源交叉证实"
	}
	return "⚠️ 尚未获一手证实"
}

func normalizeVerificationStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case domain.AgentEventVerificationFirsthand:
		return domain.AgentEventVerificationFirsthand
	case domain.AgentEventVerificationCorroborated:
		return domain.AgentEventVerificationCorroborated
	case domain.AgentEventVerificationDebunked:
		return domain.AgentEventVerificationDebunked
	default:
		return domain.AgentEventVerificationUnverified
	}
}

func normalizeEventUrgency(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), domain.AgentEventUrgencyCritical) {
		return domain.AgentEventUrgencyCritical
	}
	return domain.AgentEventUrgencyNormal
}

func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func boolPayloadValue(payload domain.ItemEventPayload, key string) bool {
	if payload == nil {
		return false
	}
	v, ok := payload[key]
	if !ok {
		return false
	}
	b, ok := v.(bool)
	return ok && b
}

func intPayloadValue(payload domain.ItemEventPayload, key string) int {
	if payload == nil {
		return 0
	}
	switch v := payload[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}

func eventWatchSettingsResponse(s domain.AgentEventWatchSettings) AgentEventWatchSettingsResponse {
	return AgentEventWatchSettingsResponse{
		UserID:                   s.UserID,
		Enabled:                  s.Enabled,
		Mode:                     s.Mode,
		TriageThreshold:          s.TriageThreshold,
		CriticalThreshold:        s.CriticalThreshold,
		DebounceSeconds:          s.DebounceSeconds,
		FreshnessHours:           s.FreshnessHours,
		DailyResearchLimit:       s.DailyResearchLimit,
		DailyPushLimit:           s.DailyPushLimit,
		ClusterCooldownMinutes:   s.ClusterCooldownMinutes,
		AllowCriticalBreakQuiet:  s.AllowCriticalBreakQuiet,
		AllowUnverifiedRumorPush: s.AllowUnverifiedRumorPush,
		SoftToolCalls:            s.SoftToolCalls,
		HardToolCalls:            s.HardToolCalls,
		SoftDurationSeconds:      s.SoftDurationSeconds,
		HardDurationSeconds:      s.HardDurationSeconds,
		TriageModel:              s.TriageModel,
		ResearchModel:            s.ResearchModel,
		VerifierModel:            s.VerifierModel,
		TargetChannel:            s.TargetChannel,
		FallbackChannel:          s.FallbackChannel,
		WatchlistKeywords:        append([]string{}, s.WatchlistKeywords...),
		WatchlistSourceIDs:       append([]int64{}, s.WatchlistSourceIDs...),
		BlocklistKeywords:        append([]string{}, s.BlocklistKeywords...),
		BlocklistSourceIDs:       append([]int64{}, s.BlocklistSourceIDs...),
		UpdatedAt:                formatOptionalTime(&s.UpdatedAt),
	}
}

func eventClusterResponse(c domain.AgentEventCluster) AgentEventClusterResponse {
	return AgentEventClusterResponse{
		ID:                 c.ID,
		CanonicalTitle:     c.CanonicalTitle,
		PrimaryItemID:      c.PrimaryItemID,
		PrimarySourceID:    c.PrimarySourceID,
		PrimarySourceName:  c.PrimarySourceName,
		PrimaryURL:         c.PrimaryURL,
		SourceTier:         c.SourceTier,
		ItemCount:          c.ItemCount,
		SourceCount:        c.SourceCount,
		HardScore:          c.HardScore,
		TriageScore:        c.TriageScore,
		TriageReason:       c.TriageReason,
		Status:             c.Status,
		Verdict:            c.Verdict,
		Urgency:            c.Urgency,
		VerificationStatus: c.VerificationStatus,
		Confidence:         c.Confidence,
		PushedCount:        c.PushedCount,
		PushTitle:          c.PushTitle,
		PushMarkdown:       c.PushMarkdown,
		PrimaryBrief:       c.PrimaryBrief,
		EvidenceURLs:       append([]string{}, c.EvidenceURLs...),
		CriticDecision:     c.CriticDecision,
		CriticReason:       c.CriticReason,
		DropReason:         c.DropReason,
		WatchReason:        c.WatchReason,
		RecheckCount:       c.RecheckCount,
		MaxRechecks:        c.MaxRechecks,
		DebounceUntil:      formatOptionalTime(&c.DebounceUntil),
		NextRecheckAt:      formatOptionalTime(c.NextRecheckAt),
		DeferredUntil:      formatOptionalTime(c.DeferredUntil),
		DeferredSince:      formatOptionalTime(c.DeferredSince),
		DeliveryChannel:    c.DeliveryChannel,
		LastDeliveryError:  c.LastDeliveryError,
		LastPushedAt:       formatOptionalTime(c.LastPushedAt),
		PublishedAt:        formatOptionalTime(c.PublishedAt),
		CreatedAt:          formatOptionalTime(&c.CreatedAt),
		UpdatedAt:          formatOptionalTime(&c.UpdatedAt),
	}
}

func eventResearchRunResponse(r domain.AgentEventResearchRun) AgentEventResearchRunResponse {
	return AgentEventResearchRunResponse{
		ID:               r.ID,
		ClusterID:        r.ClusterID,
		RunKind:          r.RunKind,
		TriageModel:      r.TriageModel,
		ResearchModel:    r.ResearchModel,
		VerifierModel:    r.VerifierModel,
		TriageScore:      r.TriageScore,
		ToolCallsCount:   r.ToolCallsCount,
		WrapUpTriggered:  r.WrapUpTriggered,
		DurationMS:       r.DurationMS,
		ResearchVerdict:  r.ResearchVerdict,
		CriticDecision:   r.CriticDecision,
		CriticReason:     r.CriticReason,
		FinalAction:      r.FinalAction,
		ReportMarkdown:   r.ReportMarkdown,
		EvidenceSnapshot: append([]string{}, r.EvidenceSnapshot...),
		ErrorMessage:     r.ErrorMessage,
		CreatedAt:        formatOptionalTime(&r.CreatedAt),
		CompletedAt:      formatOptionalTime(r.CompletedAt),
	}
}

// HandleResearchGetToolCall 提供给主会话的只读研报查询工具。
func (s *AgentEventWatchService) HandleResearchGetToolCall(ctx context.Context, userID int64, rawArgs string) (string, map[string]any, error) {
	var args struct {
		ClusterID int64  `json:"cluster_id"`
		Status    string `json:"status"`
		Limit     int    `json:"limit"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &args)
	auth := CurrentAuth{Authenticated: true, User: domain.User{ID: userID}}
	if args.ClusterID > 0 {
		detail, err := s.GetClusterDetail(ctx, auth, args.ClusterID)
		if err != nil {
			return "", nil, err
		}
		var b strings.Builder
		fmt.Fprintf(&b, "事件：%s\n状态：%s | 核实定性：%s | 终审：%s\n", firstNonEmptyString(detail.Cluster.PushTitle, detail.Cluster.CanonicalTitle), detail.Cluster.Status, detail.Cluster.VerificationStatus, detail.Cluster.CriticDecision)
		if detail.Cluster.PrimaryBrief != "" {
			fmt.Fprintf(&b, "摘要：%s\n", detail.Cluster.PrimaryBrief)
		}
		if len(detail.Cluster.EvidenceURLs) > 0 {
			fmt.Fprintf(&b, "证据链接：\n- %s\n", strings.Join(detail.Cluster.EvidenceURLs, "\n- "))
		}
		if len(detail.Runs) > 0 && detail.Runs[0].ReportMarkdown != "" {
			fmt.Fprintf(&b, "\n完整核实笔记：\n%s\n", safeSummary(detail.Runs[0].ReportMarkdown, 2500))
		}
		return b.String(), map[string]any{"detail": detail}, nil
	}
	limit := args.Limit
	if limit <= 0 || limit > 30 {
		limit = 10
	}
	clusters, err := s.ListClusters(ctx, auth, args.Status, limit)
	if err != nil {
		return "", nil, err
	}
	if len(clusters) == 0 {
		return "暂无符合条件的事件研究记录。", map[string]any{"clusters": clusters}, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "最近 %d 条事件研究记录：\n", len(clusters))
	for _, c := range clusters {
		fmt.Fprintf(&b, "- [%s | %s | 初筛%d分] %s（来源%d家，终审=%s）\n",
			c.Status, c.VerificationStatus, c.TriageScore, firstNonEmptyString(c.PushTitle, c.CanonicalTitle), c.SourceCount, firstNonEmptyString(c.CriticDecision, "-"))
		if c.DropReason != "" {
			fmt.Fprintf(&b, "  丢弃原因：%s\n", c.DropReason)
		} else if c.WatchReason != "" {
			fmt.Fprintf(&b, "  观望原因：%s\n", c.WatchReason)
		}
	}
	return b.String(), map[string]any{"clusters": clusters}, nil
}

// HandleWatchManageToolCall 提供给主会话的事件主动引擎管理与调权工具。
func (s *AgentEventWatchService) HandleWatchManageToolCall(ctx context.Context, userID int64, rawArgs string) (string, map[string]any, error) {
	var args struct {
		Action                   string   `json:"action"`
		Enabled                  *bool    `json:"enabled"`
		Mode                     *string  `json:"mode"`
		TriageThreshold          *int     `json:"triage_threshold"`
		CriticalThreshold        *int     `json:"critical_threshold"`
		DailyResearchLimit       *int     `json:"daily_research_limit"`
		DailyPushLimit           *int     `json:"daily_push_limit"`
		AllowCriticalBreakQuiet  *bool    `json:"allow_critical_break_quiet"`
		AllowUnverifiedRumorPush *bool    `json:"allow_unverified_rumor_push"`
		TriageModel              *string  `json:"triage_model"`
		ResearchModel            *string  `json:"research_model"`
		VerifierModel            *string  `json:"verifier_model"`
		TargetChannel            *string  `json:"target_channel"`
		FallbackChannel          *string  `json:"fallback_channel"`
		Keywords                 []string `json:"keywords"`
		SourceIDs                []int64  `json:"source_ids"`
		Status                   string   `json:"status"`
		Limit                    int      `json:"limit"`
		ClusterID                int64    `json:"cluster_id"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", nil, fmt.Errorf("%w: invalid arguments: %v", domain.ErrInvalidInput, err)
	}
	auth := CurrentAuth{Authenticated: true, User: domain.User{ID: userID}}
	action := strings.ToLower(strings.TrimSpace(args.Action))

	switch action {
	case "status", "get_settings":
		cfg, err := s.GetSettings(ctx, auth)
		if err != nil {
			return "", nil, err
		}
		text := fmt.Sprintf(
			"事件主动引擎状态：enabled=%v, mode=%s, 初筛阈值=%d, 极端阈值=%d, 今日研究=%d/%d, 今日推送=%d/%d, 模型(初筛/研究/终审)=%s / %s / %s, 必盯词=%v, 屏蔽词=%v",
			cfg.Enabled, cfg.Mode, cfg.TriageThreshold, cfg.CriticalThreshold,
			cfg.TodayResearchCount, cfg.DailyResearchLimit,
			cfg.TodayPushCount, cfg.DailyPushLimit,
			defaultString(cfg.TriageModel, "默认"), defaultString(cfg.ResearchModel, "默认"), defaultString(cfg.VerifierModel, "默认"),
			cfg.WatchlistKeywords, cfg.BlocklistKeywords,
		)
		return text, map[string]any{"settings": cfg}, nil
	case "list_events":
		return s.HandleResearchGetToolCall(ctx, userID, rawArgs)
	case "update_settings":
		updated, err := s.UpdateSettings(ctx, auth, UpdateAgentEventWatchSettingsInput{
			Enabled:                  args.Enabled,
			Mode:                     args.Mode,
			TriageThreshold:          args.TriageThreshold,
			CriticalThreshold:        args.CriticalThreshold,
			DailyResearchLimit:       args.DailyResearchLimit,
			DailyPushLimit:           args.DailyPushLimit,
			AllowCriticalBreakQuiet:  args.AllowCriticalBreakQuiet,
			AllowUnverifiedRumorPush: args.AllowUnverifiedRumorPush,
			TriageModel:              args.TriageModel,
			ResearchModel:            args.ResearchModel,
			VerifierModel:            args.VerifierModel,
			TargetChannel:            args.TargetChannel,
			FallbackChannel:          args.FallbackChannel,
		})
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("已更新事件主动引擎配置（mode=%s，阈值=%d，研究上限=%d/天，推送上限=%d/天）。", updated.Mode, updated.TriageThreshold, updated.DailyResearchLimit, updated.DailyPushLimit), map[string]any{"settings": updated}, nil
	case "add_watchlist", "remove_watchlist", "add_blocklist", "remove_blocklist":
		cur, err := s.ensureSettings(ctx, userID)
		if err != nil {
			return "", nil, err
		}
		in := UpdateAgentEventWatchSettingsInput{}
		switch action {
		case "add_watchlist":
			kw := mergeUniqueStrings(cur.WatchlistKeywords, args.Keywords)
			sid := mergeUniqueInt64s(cur.WatchlistSourceIDs, args.SourceIDs)
			in.WatchlistKeywords, in.WatchlistSourceIDs = &kw, &sid
		case "remove_watchlist":
			kw := removeStringsFold(cur.WatchlistKeywords, args.Keywords)
			sid := removeInt64s(cur.WatchlistSourceIDs, args.SourceIDs)
			in.WatchlistKeywords, in.WatchlistSourceIDs = &kw, &sid
		case "add_blocklist":
			kw := mergeUniqueStrings(cur.BlocklistKeywords, args.Keywords)
			sid := mergeUniqueInt64s(cur.BlocklistSourceIDs, args.SourceIDs)
			in.BlocklistKeywords, in.BlocklistSourceIDs = &kw, &sid
		case "remove_blocklist":
			kw := removeStringsFold(cur.BlocklistKeywords, args.Keywords)
			sid := removeInt64s(cur.BlocklistSourceIDs, args.SourceIDs)
			in.BlocklistKeywords, in.BlocklistSourceIDs = &kw, &sid
		}
		updated, err := s.UpdateSettings(ctx, auth, in)
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("已更新关注清单：必盯词=%v，屏蔽词=%v。", updated.WatchlistKeywords, updated.BlocklistKeywords), map[string]any{"settings": updated}, nil
	case "recheck":
		if args.ClusterID < 1 {
			return "", nil, fmt.Errorf("%w: cluster_id is required", domain.ErrInvalidInput)
		}
		updated, err := s.TriggerManualResearch(ctx, auth, args.ClusterID)
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("已将事件「%s」加入立即核实队列。", firstNonEmptyString(updated.PushTitle, updated.CanonicalTitle)), map[string]any{"cluster": updated}, nil
	default:
		return "", nil, fmt.Errorf("%w: unsupported action %q", domain.ErrInvalidInput, args.Action)
	}
}
