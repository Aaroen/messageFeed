package domain

import "time"

const (
	WeChatStatusUnconfigured = "unconfigured"
	WeChatStatusWaitingBind  = "waiting_bind"
	WeChatStatusActive       = "active"
	WeChatStatusExpired      = "expired"
	WeChatStatusDisabled     = "disabled"

	WeChatSendStatusIntent  = "intent"
	WeChatSendStatusSent    = "sent"
	WeChatSendStatusUnknown = "unknown"
)

type WeChatUserSettings struct {
	UserID                  int64
	Enabled                 bool
	BotTokenCiphertext      string
	BaseURL                 string
	BotID                   string
	Status                  string
	ExternalUserID          string
	ContextTokenCiphertext  string
	PollCursor              string
	LoginAt                 *time.Time
	TokenExpiresAt          *time.Time
	LastPollAt              *time.Time
	LastPollError           string
	LastSendError           string
	LastSendErrorAt         *time.Time
	ConsecutiveSendFailures int
	CreatedAt               time.Time
	UpdatedAt               time.Time
}

type WeChatSendLedgerEntry struct {
	IdempotencyKey string
	ClientID       string
	ToUserID       string
	Status         string
	MessageID      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type WeChatQuoteEntry struct {
	MessageID   string
	SvrID       string
	FromRole    string
	Kind        string
	TextContent string
	MediaRef    string
	CreatedAt   time.Time
}
