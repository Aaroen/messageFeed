package domain

import "time"

type LLMUsageLedgerEntry struct {
	ID               int64
	UserID           int64
	ConfigUserID     int64
	IsSharedOwnerKey bool
	Source           string
	ModelProvider    string
	Model            string
	InputTokens      int
	OutputTokens     int
	TotalTokens      int
	CostTotal        float64
	SessionID        int64
	TurnID           int64
	CreatedAt        time.Time
}

type LLMUsageWindowSummary struct {
	Calls       int64
	TotalTokens int64
	CostTotal   float64
}
