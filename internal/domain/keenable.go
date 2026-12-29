package domain

import "time"

type KeenableCallKind string

type KeenableCallSource = KeenableCallKind

const (
	KeenableCallKindSearch     KeenableCallKind = "search"
	KeenableCallKindFetch      KeenableCallKind = "fetch"
	KeenableCallKindEnrichment KeenableCallKind = "enrichment"
	KeenableCallKindDiscovery  KeenableCallKind = "discovery"
	KeenableCallKindAgent      KeenableCallKind = "agent"

	KeenableCallSourceSearch     = KeenableCallKindSearch
	KeenableCallSourceFetch      = KeenableCallKindFetch
	KeenableCallSourceEnrichment = KeenableCallKindEnrichment
	KeenableCallSourceDiscovery  = KeenableCallKindDiscovery
	KeenableCallSourceAgent      = KeenableCallKindAgent
)

const (
	KeenableDiscoverySourceName = "Keenable 主动发现"
	KeenableDiscoverySourceURL  = "keenable://discovery"
)

func (k KeenableCallKind) Valid() bool {
	switch k {
	case KeenableCallKindSearch, KeenableCallKindFetch, KeenableCallKindEnrichment, KeenableCallKindDiscovery, KeenableCallKindAgent:
		return true
	default:
		return false
	}
}

type KeenableUserSettings struct {
	UserID                   int64
	Enabled                  bool
	APIKeyCiphertext         string
	APIKeyHint               string
	DailyCallLimit           int
	RPSLimit                 int
	EnrichmentEnabled        bool
	EnrichmentDailyLimit     int
	DiscoveryEnabled         bool
	DiscoveryKeywords        []string
	DiscoveryIntervalMinutes int
	DiscoveryMaxResults      int
	LastDiscoveryAt          *time.Time
	CreditsRemaining         *float64
	CreditsUpdatedAt         *time.Time
	BackoffUntil             *time.Time
	ConsecutiveFailures      int
	LastError                string
	CreatedAt                time.Time
	UpdatedAt                time.Time
}

// KeenablePool 区分实时交互对话池与后台自动任务池，防止后台失败或配额耗尽锁死实时对话。
type KeenablePool string

const (
	KeenablePoolInteractive KeenablePool = "interactive"
	KeenablePoolBackground  KeenablePool = "background"
)

func (p KeenablePool) Valid() bool {
	return p == KeenablePoolInteractive || p == KeenablePoolBackground
}

// KeenableCircuitStateName 定义五态熔断器状态。
type KeenableCircuitStateName string

const (
	KeenableCircuitClosed           KeenableCircuitStateName = "closed"
	KeenableCircuitOpen             KeenableCircuitStateName = "open"
	KeenableCircuitHalfOpen         KeenableCircuitStateName = "half_open"
	KeenableCircuitOpenExtended     KeenableCircuitStateName = "open_extended"
	KeenableCircuitHalfOpenExtended KeenableCircuitStateName = "half_open_extended"
)

// KeenableErrorClass 细分导致熔断或限流的错误类别。
type KeenableErrorClass string

const (
	KeenableErrorClassNone                KeenableErrorClass = ""
	KeenableErrorClassRateLimit           KeenableErrorClass = "rate_limit"
	KeenableErrorClassServerError         KeenableErrorClass = "server_error"
	KeenableErrorClassInsufficientCredits KeenableErrorClass = "insufficient_credits"
	KeenableErrorClassAuthError           KeenableErrorClass = "auth_error"
)

type KeenableCircuitState struct {
	UserID              int64
	Pool                KeenablePool
	State               KeenableCircuitStateName
	ConsecutiveFailures int
	WindowStartedAt     *time.Time
	BackoffUntil        *time.Time
	ProbeLeasedUntil    *time.Time
	LastErrorClass      KeenableErrorClass
	LastError           string
	UpdatedAt           time.Time
}

type KeenableCircuitGateResult struct {
	Allowed bool
	Probe   bool
	State   KeenableCircuitState
}

type KeenableCircuitFailureInput struct {
	ErrorClass KeenableErrorClass
	LastError  string
	RetryAfter time.Duration
	Now        time.Time
}

type KeenableDailyUsage struct {
	UserID           int64
	UsageDate        time.Time
	TotalCalls       int
	SearchCalls      int
	FetchCalls       int
	EnrichmentCalls  int
	DiscoveryCalls   int
	AgentCalls       int
	InteractiveCalls int
	BackgroundCalls  int
	CreditsSpent     float64
	UpdatedAt        time.Time
}
