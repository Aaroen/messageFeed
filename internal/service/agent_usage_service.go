package service

import (
	"context"
	"strings"
	"time"

	"messagefeed/internal/domain"
)

type agentTurnUsageStore interface {
	SaveAgentTurnUsage(ctx context.Context, userID, sessionID, turnID, runID int64, summary *domain.AgentTurnUsageSummary, steps []domain.AgentTurnUsageStep) error
	GetAgentTurnUsage(ctx context.Context, userID, turnID int64) (domain.AgentTurnUsageDetail, error)
	GetAgentUsageStats(ctx context.Context, userID int64, since time.Time, rangeLabel, modelFilter string, limit int) (domain.AgentUsageStats, error)
}

func (s *AgentSessionService) GetTurnUsage(ctx context.Context, auth CurrentAuth, turnID int64) (domain.AgentTurnUsageDetail, error) {
	if !auth.Authenticated || auth.User.ID < 1 || turnID < 1 {
		return domain.AgentTurnUsageDetail{}, domain.ErrInvalidInput
	}
	store, ok := s.repository.(agentTurnUsageStore)
	if !ok {
		return domain.AgentTurnUsageDetail{TurnID: turnID, Steps: []domain.AgentTurnUsageStep{}}, nil
	}
	return store.GetAgentTurnUsage(ctx, auth.User.ID, turnID)
}

func (s *AgentSessionService) GetUsageStats(ctx context.Context, auth CurrentAuth, rangeParam string, modelFilter string) (domain.AgentUsageStats, error) {
	if !auth.Authenticated || auth.User.ID < 1 {
		return domain.AgentUsageStats{}, domain.ErrInvalidInput
	}
	rangeLabel := strings.ToLower(strings.TrimSpace(rangeParam))
	var window time.Duration
	switch rangeLabel {
	case "24h":
		window = 24 * time.Hour
	case "30d":
		window = 30 * 24 * time.Hour
	default:
		rangeLabel = "7d"
		window = 7 * 24 * time.Hour
	}
	store, ok := s.repository.(agentTurnUsageStore)
	if !ok {
		return domain.AgentUsageStats{
			Range:           rangeLabel,
			ModelFilter:     strings.TrimSpace(modelFilter),
			AvailableModels: []string{},
			RecentTurns:     []domain.AgentUsageStatsTurnItem{},
		}, nil
	}
	now := time.Now().UTC()
	if s.now != nil {
		now = s.now().UTC()
	}
	return store.GetAgentUsageStats(ctx, auth.User.ID, now.Add(-window), rangeLabel, modelFilter, 40)
}
