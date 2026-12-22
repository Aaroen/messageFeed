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

type KeenableDailyUsage struct {
	UserID          int64
	UsageDate       time.Time
	TotalCalls      int
	SearchCalls     int
	FetchCalls      int
	EnrichmentCalls int
	DiscoveryCalls  int
	AgentCalls      int
	CreditsSpent    float64
	UpdatedAt       time.Time
}
