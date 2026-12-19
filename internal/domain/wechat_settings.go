package domain

import "time"

const (
	WeChatStatusUnconfigured = "unconfigured"
	WeChatStatusWaitingBind  = "waiting_bind"
	WeChatStatusActive       = "active"
	WeChatStatusExpired      = "expired"
	WeChatStatusDisabled     = "disabled"

	WeChatContactRoleOwner   = "owner"
	WeChatContactRoleAllowed = "allowed"
	WeChatContactRolePending = "pending"

	WeChatSendStatusIntent  = "intent"
	WeChatSendStatusSent    = "sent"
	WeChatSendStatusUnknown = "unknown"
)

type WeChatSettings struct {
	ID                  int64
	Enabled             bool
	BotTokenCiphertext  string
	BaseURL             string
	BotID               string
	Status              string
	OwnerUserID         int64
	OwnerExternalUserID string
	PollCursor          string
	LoginAt             *time.Time
	TokenExpiresAt      *time.Time
	LastPollAt          *time.Time
	LastPollError       string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type WeChatUserSettings struct {
	UserID                 int64
	Enabled                bool
	BotTokenCiphertext     string
	BaseURL                string
	BotID                  string
	Status                 string
	ExternalUserID         string
	ContextTokenCiphertext string
	PollCursor             string
	LoginAt                *time.Time
	TokenExpiresAt         *time.Time
	LastPollAt             *time.Time
	LastPollError          string
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

type WeChatContact struct {
	ExternalUserID         string
	UserID                 int64
	Role                   string
	ContextTokenCiphertext string
	FirstSeenAt            time.Time
	LastSeenAt             time.Time
	SeenCount              int64
	CreatedAt              time.Time
	UpdatedAt              time.Time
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
