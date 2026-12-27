package domain

import "time"

const (
	AgentEventWatchModeLive   = "live"
	AgentEventWatchModeShadow = "shadow"

	AgentEventSourceTierFirsthand  = "firsthand"
	AgentEventSourceTierMainstream = "mainstream"
	AgentEventSourceTierSecondary  = "secondary"
	AgentEventSourceTierUnknown    = "unknown"

	AgentEventClusterStatusCollecting      = "collecting"
	AgentEventClusterStatusTriaged         = "triaged"
	AgentEventClusterStatusReady           = "ready"
	AgentEventClusterStatusResearching     = "researching"
	AgentEventClusterStatusPushed          = "pushed"
	AgentEventClusterStatusWatch           = "watch"
	AgentEventClusterStatusDeferredQuiet   = "deferred_quiet"
	AgentEventClusterStatusDeferredChannel = "deferred_channel"
	AgentEventClusterStatusShadowLogged    = "shadow_logged"
	AgentEventClusterStatusDropped         = "dropped"
	AgentEventClusterStatusExpired         = "expired"
	AgentEventClusterStatusFailed          = "failed"

	AgentEventUrgencyNormal   = "normal"
	AgentEventUrgencyCritical = "critical"

	AgentEventVerificationFirsthand    = "firsthand_confirmed"
	AgentEventVerificationCorroborated = "corroborated"
	AgentEventVerificationUnverified   = "unverified"
	AgentEventVerificationDebunked     = "debunked"

	AgentEventVerdictPush            = "PUSH"
	AgentEventVerdictWatch           = "WATCH"
	AgentEventVerdictDrop            = "DROP"
	AgentEventVerdictUpdateConfirmed = "UPDATE_CONFIRMED"
	AgentEventVerdictUpdateDebunked  = "UPDATE_DEBUNKED"

	AgentEventCriticApprove             = "APPROVE"
	AgentEventCriticDowngradeUnverified = "DOWNGRADE_UNVERIFIED"
	AgentEventCriticDowngradeWatch      = "DOWNGRADE_WATCH"
	AgentEventCriticDrop                = "DROP"

	AgentEventRunKindInitial = "initial_research"
	AgentEventRunKindRecheck = "recheck"
	AgentEventRunKindManual  = "manual"
)

type AgentEventWatchSettings struct {
	UserID                   int64
	Enabled                  bool
	Mode                     string
	TriageThreshold          int
	CriticalThreshold        int
	DebounceSeconds          int
	FreshnessHours           int
	DailyResearchLimit       int
	DailyPushLimit           int
	ClusterCooldownMinutes   int
	AllowCriticalBreakQuiet  bool
	AllowUnverifiedRumorPush bool
	SoftToolCalls            int
	HardToolCalls            int
	SoftDurationSeconds      int
	HardDurationSeconds      int
	TriageModel              string
	ResearchModel            string
	VerifierModel            string
	TargetChannel            string
	FallbackChannel          string
	WatchlistKeywords        []string
	WatchlistSourceIDs       []int64
	BlocklistKeywords        []string
	BlocklistSourceIDs       []int64
	CreatedAt                time.Time
	UpdatedAt                time.Time
}

func DefaultAgentEventWatchSettings(userID int64) AgentEventWatchSettings {
	return AgentEventWatchSettings{
		UserID:                   userID,
		Enabled:                  true,
		Mode:                     AgentEventWatchModeLive,
		TriageThreshold:          85,
		CriticalThreshold:        92,
		DebounceSeconds:          240,
		FreshnessHours:           24,
		DailyResearchLimit:       25,
		DailyPushLimit:           10,
		ClusterCooldownMinutes:   210,
		AllowCriticalBreakQuiet:  true,
		AllowUnverifiedRumorPush: true,
		SoftToolCalls:            14,
		HardToolCalls:            20,
		SoftDurationSeconds:      210,
		HardDurationSeconds:      300,
		WatchlistKeywords:        []string{},
		WatchlistSourceIDs:       []int64{},
		BlocklistKeywords:        []string{},
		BlocklistSourceIDs:       []int64{},
	}
}

type AgentEventCluster struct {
	ID                 int64
	UserID             int64
	Fingerprint        string
	CanonicalTitle     string
	PrimaryItemID      int64
	PrimarySourceID    int64
	PrimarySourceName  string
	PrimaryURL         string
	SourceTier         string
	ItemIDs            []int64
	SourceIDs          []int64
	ItemCount          int
	SourceCount        int
	HardScore          int
	TriageScore        int
	TriageReason       string
	Status             string
	Verdict            string
	Urgency            string
	VerificationStatus string
	Confidence         float64
	PushedCount        int
	PushTitle          string
	PushMarkdown       string
	PrimaryBrief       string
	EvidenceURLs       []string
	CriticDecision     string
	CriticReason       string
	DropReason         string
	WatchReason        string
	RecheckCount       int
	MaxRechecks        int
	DebounceUntil      time.Time
	NextRecheckAt      *time.Time
	DeferredUntil      *time.Time
	DeferredSince      *time.Time
	DeliveryChannel    string
	LastDeliveryError  string
	LastPushedAt       *time.Time
	PublishedAt        *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type AgentEventResearchRun struct {
	ID               int64
	ClusterID        int64
	UserID           int64
	RunKind          string
	TriageModel      string
	ResearchModel    string
	VerifierModel    string
	TriageScore      int
	ToolCallsCount   int
	WrapUpTriggered  bool
	DurationMS       int
	ResearchVerdict  string
	CriticDecision   string
	CriticReason     string
	FinalAction      string
	ReportMarkdown   string
	EvidenceSnapshot []string
	ErrorMessage     string
	CreatedAt        time.Time
	CompletedAt      *time.Time
}
