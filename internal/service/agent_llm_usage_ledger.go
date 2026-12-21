package service

import (
	"context"
	"log/slog"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
)

type LLMUsageLedgerStore interface {
	RecordLLMUsage(ctx context.Context, entry domain.LLMUsageLedgerEntry) error
	SumUserSharedLLMUsageSince(ctx context.Context, userID int64, since time.Time) (domain.LLMUsageWindowSummary, error)
}

func WithAgentLLMRuntimeUsageLedger(ledger LLMUsageLedgerStore) AgentLLMRuntimeOption {
	return func(runtime *AgentLLMRuntime) {
		runtime.usageLedger = ledger
	}
}

func WithAgentLLMRuntimeSharedQuota(dailyCallLimit int, dailyTokenLimit int64) AgentLLMRuntimeOption {
	return func(runtime *AgentLLMRuntime) {
		runtime.sharedDailyCallLimit = dailyCallLimit
		runtime.sharedDailyTokenLimit = dailyTokenLimit
	}
}

func (r *AgentLLMRuntime) currentTime() time.Time {
	if r != nil && r.now != nil {
		return r.now().UTC()
	}
	return time.Now().UTC()
}

func (r *AgentLLMRuntime) checkSharedOwnerQuota(ctx context.Context, userID int64) error {
	if r == nil || r.usageLedger == nil || userID < 1 {
		return nil
	}
	callLimit := r.sharedDailyCallLimit
	tokenLimit := r.sharedDailyTokenLimit
	if callLimit <= 0 && tokenLimit <= 0 {
		return nil
	}
	now := r.currentTime()
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	summary, err := r.usageLedger.SumUserSharedLLMUsageSince(ctx, userID, since)
	if err != nil {
		return err
	}
	if (callLimit > 0 && summary.Calls >= int64(callLimit)) ||
		(tokenLimit > 0 && summary.TotalTokens >= tokenLimit) {
		return domain.NewAppError(
			domain.ErrorKindRateLimited,
			"agent_llm_shared_quota_exceeded",
			"已达共享模型今日配额，请在设置中配置个人 API Key",
			"service.agent_llm_runtime.shared_quota",
			false,
			nil,
		)
	}
	return nil
}

func (r *AgentLLMRuntime) recordLLMUsage(ctx context.Context, entry domain.LLMUsageLedgerEntry) {
	if r == nil || r.usageLedger == nil || entry.UserID < 1 {
		return
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = r.currentTime()
	}
	if err := r.usageLedger.RecordLLMUsage(context.WithoutCancel(ctx), entry); err != nil {
		slog.WarnContext(ctx, "写入 LLM 用量账本失败", "user_id", entry.UserID, "source", entry.Source, "error", err)
	}
}

func (r *AgentLLMRuntime) recordPiTurnUsage(
	ctx context.Context,
	userID int64,
	configUserID int64,
	sessionID int64,
	turnID int64,
	provider string,
	model string,
	summary *domain.AgentTurnUsageSummary,
) {
	r.recordPiUsageWithSource(ctx, "pi_turn", userID, configUserID, sessionID, turnID, provider, model, summary)
}

func (r *AgentLLMRuntime) recordPiUsageWithSource(
	ctx context.Context,
	source string,
	userID int64,
	configUserID int64,
	sessionID int64,
	turnID int64,
	provider string,
	model string,
	summary *domain.AgentTurnUsageSummary,
) {
	entry := domain.LLMUsageLedgerEntry{
		UserID:           userID,
		ConfigUserID:     configUserID,
		IsSharedOwnerKey: agentLLMUsesSharedOwnerProvider(configUserID, userID),
		Source:           source,
		ModelProvider:    provider,
		Model:            model,
		SessionID:        sessionID,
		TurnID:           turnID,
	}
	if summary != nil {
		entry.InputTokens = summary.TotalInputTokens
		entry.OutputTokens = summary.TotalOutputTokens
		entry.TotalTokens = summary.TotalTokens
		entry.CostTotal = summary.TotalCost
	}
	r.recordLLMUsage(ctx, entry)
}

func (r *AgentLLMRuntime) recordDirectChatUsage(
	ctx context.Context,
	userID int64,
	configUserID int64,
	sessionID int64,
	turnID int64,
	provider string,
	model string,
	usage *llm.TokenUsage,
) {
	entry := domain.LLMUsageLedgerEntry{
		UserID:           userID,
		ConfigUserID:     configUserID,
		IsSharedOwnerKey: agentLLMUsesSharedOwnerProvider(configUserID, userID),
		Source:           "direct_chat",
		ModelProvider:    provider,
		Model:            model,
		SessionID:        sessionID,
		TurnID:           turnID,
	}
	if usage != nil {
		entry.InputTokens = usage.InputTokens
		entry.OutputTokens = usage.OutputTokens
		entry.TotalTokens = usage.TotalTokens
		if entry.TotalTokens == 0 {
			entry.TotalTokens = usage.InputTokens + usage.OutputTokens
		}
	}
	r.recordLLMUsage(ctx, entry)
}
