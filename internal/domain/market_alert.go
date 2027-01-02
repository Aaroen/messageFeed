package domain

import "time"

type MarketAlertConditionType string

const (
	MarketAlertConditionChangePctAbsGTE MarketAlertConditionType = "change_pct_abs_gte"
	MarketAlertConditionChangePctGTE    MarketAlertConditionType = "change_pct_gte"
	MarketAlertConditionChangePctLTE    MarketAlertConditionType = "change_pct_lte"
	MarketAlertConditionPriceGTE        MarketAlertConditionType = "price_gte"
	MarketAlertConditionPriceLTE        MarketAlertConditionType = "price_lte"
)

func (c MarketAlertConditionType) Valid() bool {
	switch c {
	case MarketAlertConditionChangePctAbsGTE,
		MarketAlertConditionChangePctGTE,
		MarketAlertConditionChangePctLTE,
		MarketAlertConditionPriceGTE,
		MarketAlertConditionPriceLTE:
		return true
	default:
		return false
	}
}

type MarketAlertActionMode string

const (
	MarketAlertActionDirectPush MarketAlertActionMode = "direct_push"
	MarketAlertActionWakeAgent  MarketAlertActionMode = "wake_agent"
)

func (m MarketAlertActionMode) Valid() bool {
	switch m {
	case MarketAlertActionDirectPush, MarketAlertActionWakeAgent:
		return true
	default:
		return false
	}
}

type InboundWebhookSourceKind string

const (
	InboundWebhookSourceTradingView InboundWebhookSourceKind = "tradingview"
	InboundWebhookSourceGrafana     InboundWebhookSourceKind = "grafana"
	InboundWebhookSourceGeneric     InboundWebhookSourceKind = "generic"
)

func (k InboundWebhookSourceKind) Valid() bool {
	switch k {
	case InboundWebhookSourceTradingView, InboundWebhookSourceGrafana, InboundWebhookSourceGeneric:
		return true
	default:
		return false
	}
}

const (
	MarketAlertTriggerKind    = "market_alert"
	InboundWebhookTriggerKind = "inbound_webhook"

	MaxMarketAlertRulesPerUser       = 30
	MaxInboundWebhookTriggersPerUser = 20
)

// MarketAlertRuleState 记录规则评估的迟滞与阶梯档位状态，持久化在 last_state_json。
type MarketAlertRuleState struct {
	Active                 bool       `json:"active,omitempty"`
	Level                  int        `json:"level,omitempty"`
	TradingDay             string     `json:"trading_day,omitempty"`
	LastPrice              float64    `json:"last_price,omitempty"`
	LastChangePct          float64    `json:"last_change_pct,omitempty"`
	LastQuoteAsOf          string     `json:"last_quote_as_of,omitempty"`
	LastTriggeredQuoteAsOf string     `json:"last_triggered_quote_as_of,omitempty"`
	LastEvaluatedAt        *time.Time `json:"last_evaluated_at,omitempty"`
}

type MarketAlertRule struct {
	ID              int64
	UserID          int64
	Name            string
	Symbol          string
	ConditionType   MarketAlertConditionType
	Threshold       float64
	StepPct         float64
	Hysteresis      float64
	CooldownMinutes int
	ActionMode      MarketAlertActionMode
	PromptTemplate  string
	Enabled         bool
	LastState       MarketAlertRuleState
	LastTriggeredAt *time.Time
	TriggerCount    int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type InboundWebhookTrigger struct {
	ID              int64
	UserID          int64
	Name            string
	TokenHash       string
	SourceKind      InboundWebhookSourceKind
	ActionMode      MarketAlertActionMode
	PromptTemplate  string
	CooldownSeconds int
	Enabled         bool
	LastTriggeredAt *time.Time
	TriggerCount    int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}
