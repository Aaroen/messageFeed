package repository

import (
	"context"
	"fmt"
	"time"

	"messagefeed/internal/domain"

	"gorm.io/gorm"
)

type LLMUsageLedgerRepository struct {
	db *gorm.DB
}

func NewLLMUsageLedgerRepository(db *gorm.DB) *LLMUsageLedgerRepository {
	return &LLMUsageLedgerRepository{db: db}
}

type llmUsageLedgerModel struct {
	ID               int64     `gorm:"primaryKey"`
	UserID           int64     `gorm:"not null"`
	ConfigUserID     int64     `gorm:"not null"`
	IsSharedOwnerKey bool      `gorm:"not null"`
	Source           string    `gorm:"not null"`
	ModelProvider    string    `gorm:"not null"`
	Model            string    `gorm:"not null"`
	InputTokens      int       `gorm:"not null"`
	OutputTokens     int       `gorm:"not null"`
	TotalTokens      int       `gorm:"not null"`
	CostTotal        float64   `gorm:"not null"`
	SessionID        int64     `gorm:"not null"`
	TurnID           int64     `gorm:"not null"`
	CreatedAt        time.Time `gorm:"not null"`
}

func (llmUsageLedgerModel) TableName() string {
	return "llm_usage_ledger"
}

func (r *LLMUsageLedgerRepository) RecordLLMUsage(ctx context.Context, entry domain.LLMUsageLedgerEntry) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.llm_usage_ledger.record", "insert", "llm_usage_ledger")
	var opErr error
	defer func() { finish(opErr) }()

	if r == nil || r.db == nil {
		opErr = fmt.Errorf("llm usage ledger repository is unavailable")
		return opErr
	}
	if entry.UserID < 1 {
		opErr = domain.ErrInvalidInput
		return opErr
	}
	createdAt := entry.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	model := llmUsageLedgerModel{
		UserID:           entry.UserID,
		ConfigUserID:     entry.ConfigUserID,
		IsSharedOwnerKey: entry.IsSharedOwnerKey,
		Source:           entry.Source,
		ModelProvider:    entry.ModelProvider,
		Model:            entry.Model,
		InputTokens:      entry.InputTokens,
		OutputTokens:     entry.OutputTokens,
		TotalTokens:      entry.TotalTokens,
		CostTotal:        entry.CostTotal,
		SessionID:        entry.SessionID,
		TurnID:           entry.TurnID,
		CreatedAt:        createdAt,
	}
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return opErr
	}
	return nil
}

func (r *LLMUsageLedgerRepository) SumUserSharedLLMUsageSince(ctx context.Context, userID int64, since time.Time) (domain.LLMUsageWindowSummary, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.llm_usage_ledger.sum_user_shared_since", "select", "llm_usage_ledger")
	var opErr error
	defer func() { finish(opErr) }()

	if r == nil || r.db == nil {
		opErr = fmt.Errorf("llm usage ledger repository is unavailable")
		return domain.LLMUsageWindowSummary{}, opErr
	}
	if userID < 1 {
		opErr = domain.ErrInvalidInput
		return domain.LLMUsageWindowSummary{}, opErr
	}
	var row struct {
		Calls       int64
		TotalTokens int64
		CostTotal   float64
	}
	if err := r.db.WithContext(ctx).
		Table("llm_usage_ledger").
		Select("COUNT(*) AS calls, COALESCE(SUM(total_tokens), 0) AS total_tokens, COALESCE(SUM(cost_total), 0) AS cost_total").
		Where("user_id = ? AND is_shared_owner_key = TRUE AND created_at >= ?", userID, since).
		Scan(&row).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.LLMUsageWindowSummary{}, opErr
	}
	return domain.LLMUsageWindowSummary{
		Calls:       row.Calls,
		TotalTokens: row.TotalTokens,
		CostTotal:   row.CostTotal,
	}, nil
}
