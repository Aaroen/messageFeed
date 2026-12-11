package repository

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"messagefeed/internal/domain"

	"gorm.io/gorm"
)

type agentTurnUsageStepModel struct {
	ID                    int64     `gorm:"primaryKey"`
	UserID                int64     `gorm:"not null"`
	SessionID             int64     `gorm:"not null"`
	TurnID                int64     `gorm:"not null"`
	RunID                 int64     `gorm:"not null"`
	StepIndex             int       `gorm:"not null"`
	Label                 string    `gorm:"not null"`
	ModelProvider         string    `gorm:"not null"`
	Model                 string    `gorm:"not null"`
	InputTokens           int       `gorm:"not null"`
	OutputTokens          int       `gorm:"not null"`
	CacheReadTokens       int       `gorm:"not null"`
	CacheWriteTokens      int       `gorm:"not null"`
	ReasoningTokens       int       `gorm:"not null"`
	TotalTokens           int       `gorm:"not null"`
	CostTotal             float64   `gorm:"not null"`
	CostTotalFromProvider bool      `gorm:"not null"`
	ContextTokens         int       `gorm:"not null"`
	ContextWindow         int       `gorm:"not null"`
	ContextPercent        float64   `gorm:"not null"`
	CacheHitRatio         float64   `gorm:"not null"`
	TTFTMs                int       `gorm:"not null"`
	TTCTMs                int       `gorm:"not null"`
	ThinkingMs            int       `gorm:"not null"`
	ToolMs                int       `gorm:"not null"`
	TotalMs               int       `gorm:"not null"`
	TokensPerSec          float64   `gorm:"not null"`
	ContextBreakdownJSON  string    `gorm:"column:context_breakdown_json;type:jsonb;not null"`
	CacheMissReason       string    `gorm:"not null"`
	MessageEntryID        string    `gorm:"not null"`
	ResponseID            string    `gorm:"not null"`
	CreatedAt             time.Time `gorm:"not null"`
}

func (agentTurnUsageStepModel) TableName() string {
	return "agent_turn_usage_steps"
}

func (r *AgentRepository) SaveAgentTurnUsage(
	ctx context.Context,
	userID int64,
	sessionID int64,
	turnID int64,
	runID int64,
	summary *domain.AgentTurnUsageSummary,
	steps []domain.AgentTurnUsageStep,
) error {
	if r == nil || r.db == nil || userID < 1 || turnID < 1 {
		return nil
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(steps) > 0 {
			if err := tx.Where("turn_id = ? AND user_id = ?", turnID, userID).Delete(&agentTurnUsageStepModel{}).Error; err != nil {
				return mapRepositoryError(err)
			}
			now := time.Now().UTC()
			models := make([]agentTurnUsageStepModel, 0, len(steps))
			for idx, step := range steps {
				breakdownBytes, _ := json.Marshal(step.ContextBreakdown)
				if len(breakdownBytes) == 0 || string(breakdownBytes) == "null" {
					breakdownBytes = []byte("[]")
				}
				stepIdx := step.StepIndex
				if stepIdx < 1 {
					stepIdx = idx + 1
				}
				createdAt := step.CreatedAt
				if createdAt.IsZero() {
					createdAt = now
				}
				models = append(models, agentTurnUsageStepModel{
					UserID:                userID,
					SessionID:             sessionID,
					TurnID:                turnID,
					RunID:                 runID,
					StepIndex:             stepIdx,
					Label:                 strings.TrimSpace(step.Label),
					ModelProvider:         strings.TrimSpace(step.ModelProvider),
					Model:                 strings.TrimSpace(step.Model),
					InputTokens:           step.InputTokens,
					OutputTokens:          step.OutputTokens,
					CacheReadTokens:       step.CacheReadTokens,
					CacheWriteTokens:      step.CacheWriteTokens,
					ReasoningTokens:       step.ReasoningTokens,
					TotalTokens:           step.TotalTokens,
					CostTotal:             step.CostTotal,
					CostTotalFromProvider: step.CostTotalFromProvider,
					ContextTokens:         step.ContextTokens,
					ContextWindow:         step.ContextWindow,
					ContextPercent:        step.ContextPercent,
					CacheHitRatio:         step.CacheHitRatio,
					TTFTMs:                step.TTFTMs,
					TTCTMs:                step.TTCTMs,
					ThinkingMs:            step.ThinkingMs,
					ToolMs:                step.ToolMs,
					TotalMs:               step.TotalMs,
					TokensPerSec:          step.TokensPerSec,
					ContextBreakdownJSON:  string(breakdownBytes),
					CacheMissReason:       strings.TrimSpace(step.CacheMissReason),
					MessageEntryID:        strings.TrimSpace(step.MessageEntryID),
					ResponseID:            strings.TrimSpace(step.ResponseID),
					CreatedAt:             createdAt,
				})
			}
			if err := tx.Create(&models).Error; err != nil {
				return mapRepositoryError(err)
			}
		}
		if summary != nil {
			summaryBytes, err := json.Marshal(summary)
			if err == nil {
				if err := tx.Table("agent_turns").
					Where("id = ? AND user_id = ?", turnID, userID).
					Update("usage_summary_json", string(summaryBytes)).Error; err != nil {
					return mapRepositoryError(err)
				}
			}
		}
		return nil
	})
}

func (r *AgentRepository) GetAgentTurnUsage(ctx context.Context, userID int64, turnID int64) (domain.AgentTurnUsageDetail, error) {
	if r == nil || r.db == nil || userID < 1 || turnID < 1 {
		return domain.AgentTurnUsageDetail{}, domain.ErrInvalidInput
	}
	var turnRow struct {
		ID               int64
		SessionID        int64
		SessionTitle     string
		ModelProvider    string
		Model            string
		InputText        string
		UsageSummaryJSON *string
		CreatedAt        time.Time
	}
	err := r.db.WithContext(ctx).
		Table("agent_turns t").
		Select("t.id, t.session_id, COALESCE(s.title, '') AS session_title, t.model_provider, t.model, t.input_text, t.usage_summary_json::text AS usage_summary_json, t.created_at").
		Joins("LEFT JOIN agent_sessions s ON s.id = t.session_id").
		Where("t.id = ? AND t.user_id = ?", turnID, userID).
		Take(&turnRow).Error
	if err != nil {
		return domain.AgentTurnUsageDetail{}, mapRepositoryError(err)
	}

	var stepModels []agentTurnUsageStepModel
	if err := r.db.WithContext(ctx).
		Where("turn_id = ? AND user_id = ?", turnID, userID).
		Order("step_index ASC, id ASC").
		Find(&stepModels).Error; err != nil {
		return domain.AgentTurnUsageDetail{}, mapRepositoryError(err)
	}

	steps := make([]domain.AgentTurnUsageStep, 0, len(stepModels))
	for _, m := range stepModels {
		var breakdown []domain.AgentContextBreakdownItem
		if strings.TrimSpace(m.ContextBreakdownJSON) != "" {
			_ = json.Unmarshal([]byte(m.ContextBreakdownJSON), &breakdown)
		}
		steps = append(steps, domain.AgentTurnUsageStep{
			ID:                    m.ID,
			UserID:                m.UserID,
			SessionID:             m.SessionID,
			TurnID:                m.TurnID,
			RunID:                 m.RunID,
			StepIndex:             m.StepIndex,
			Label:                 m.Label,
			ModelProvider:         m.ModelProvider,
			Model:                 m.Model,
			InputTokens:           m.InputTokens,
			OutputTokens:          m.OutputTokens,
			CacheReadTokens:       m.CacheReadTokens,
			CacheWriteTokens:      m.CacheWriteTokens,
			ReasoningTokens:       m.ReasoningTokens,
			TotalTokens:           m.TotalTokens,
			CostTotal:             m.CostTotal,
			CostTotalFromProvider: m.CostTotalFromProvider,
			ContextTokens:         m.ContextTokens,
			ContextWindow:         m.ContextWindow,
			ContextPercent:        m.ContextPercent,
			CacheHitRatio:         m.CacheHitRatio,
			TTFTMs:                m.TTFTMs,
			TTCTMs:                m.TTCTMs,
			ThinkingMs:            m.ThinkingMs,
			ToolMs:                m.ToolMs,
			TotalMs:               m.TotalMs,
			TokensPerSec:          m.TokensPerSec,
			ContextBreakdown:      breakdown,
			CacheMissReason:       m.CacheMissReason,
			MessageEntryID:        m.MessageEntryID,
			ResponseID:            m.ResponseID,
			CreatedAt:             m.CreatedAt,
		})
	}

	var summary *domain.AgentTurnUsageSummary
	if turnRow.UsageSummaryJSON != nil && strings.TrimSpace(*turnRow.UsageSummaryJSON) != "" {
		var parsed domain.AgentTurnUsageSummary
		if json.Unmarshal([]byte(*turnRow.UsageSummaryJSON), &parsed) == nil {
			summary = &parsed
		}
	}

	return domain.AgentTurnUsageDetail{
		TurnID:        turnRow.ID,
		SessionID:     turnRow.SessionID,
		SessionTitle:  turnRow.SessionTitle,
		ModelProvider: turnRow.ModelProvider,
		Model:         turnRow.Model,
		InputText:     turnRow.InputText,
		CreatedAt:     turnRow.CreatedAt.UTC().Format(time.RFC3339),
		Summary:       summary,
		Steps:         steps,
	}, nil
}

func (r *AgentRepository) GetAgentUsageStats(
	ctx context.Context,
	userID int64,
	since time.Time,
	rangeLabel string,
	modelFilter string,
	limit int,
) (domain.AgentUsageStats, error) {
	if r == nil || r.db == nil || userID < 1 {
		return domain.AgentUsageStats{}, domain.ErrInvalidInput
	}
	if limit < 1 || limit > 100 {
		limit = 30
	}
	filterTrimmed := strings.TrimSpace(modelFilter)
	if filterTrimmed == "all" {
		filterTrimmed = ""
	}

	var rows []struct {
		ID               int64
		SessionID        int64
		SessionTitle     string
		ModelProvider    string
		Model            string
		InputText        string
		UsageSummaryJSON string
		CreatedAt        time.Time
	}
	q := r.db.WithContext(ctx).
		Table("agent_turns t").
		Select("t.id, t.session_id, COALESCE(s.title, '') AS session_title, t.model_provider, t.model, t.input_text, t.usage_summary_json::text AS usage_summary_json, t.created_at").
		Joins("LEFT JOIN agent_sessions s ON s.id = t.session_id").
		Where("t.user_id = ? AND t.usage_summary_json IS NOT NULL AND t.created_at >= ?", userID, since.UTC()).
		Order("t.created_at DESC, t.id DESC").
		Limit(200)

	if err := q.Find(&rows).Error; err != nil {
		return domain.AgentUsageStats{}, mapRepositoryError(err)
	}

	modelSet := map[string]struct{}{}
	var availableModels []string
	var (
		turnCount       int
		stepCount       int
		ttftSum         int64
		ttftCount       int64
		ttctSum         int64
		ttctCount       int64
		tpsSum          float64
		tpsCount        int64
		totalInput      int64
		totalOutput     int64
		totalCacheRead  int64
		totalCacheWrite int64
		totalTokens     int64
		compactionCount int
	)
	recent := make([]domain.AgentUsageStatsTurnItem, 0, limit)

	for _, row := range rows {
		fullModel := strings.TrimSpace(row.Model)
		if strings.TrimSpace(row.ModelProvider) != "" && fullModel != "" && !strings.Contains(fullModel, "/") {
			fullModel = strings.TrimSpace(row.ModelProvider) + "/" + fullModel
		}
		if fullModel != "" {
			if _, ok := modelSet[fullModel]; !ok {
				modelSet[fullModel] = struct{}{}
				availableModels = append(availableModels, fullModel)
			}
		}
		if filterTrimmed != "" && fullModel != filterTrimmed && strings.TrimSpace(row.Model) != filterTrimmed {
			continue
		}
		var sum domain.AgentTurnUsageSummary
		if err := json.Unmarshal([]byte(row.UsageSummaryJSON), &sum); err != nil {
			continue
		}
		turnCount++
		stepCount += sum.StepCount
		if sum.TTFTMs > 0 {
			ttftSum += int64(sum.TTFTMs)
			ttftCount++
		}
		if sum.TTCTMs > 0 {
			ttctSum += int64(sum.TTCTMs)
			ttctCount++
		}
		if sum.TokensPerSec > 0 {
			tpsSum += sum.TokensPerSec
			tpsCount++
		}
		totalInput += int64(sum.TotalInputTokens)
		totalOutput += int64(sum.TotalOutputTokens)
		totalCacheRead += int64(sum.TotalCacheReadTokens)
		totalCacheWrite += int64(sum.TotalCacheWriteTokens)
		totalTokens += int64(sum.TotalTokens)
		if sum.Compaction != nil && sum.Compaction.TokensBefore > 0 {
			compactionCount++
		}
		if len(recent) < limit {
			recent = append(recent, domain.AgentUsageStatsTurnItem{
				TurnID:        row.ID,
				SessionID:     row.SessionID,
				SessionTitle:  row.SessionTitle,
				ModelProvider: row.ModelProvider,
				Model:         fullModel,
				InputText:     row.InputText,
				CreatedAt:     row.CreatedAt.UTC().Format(time.RFC3339),
				Summary:       sum,
			})
		}
	}

	avgTTFT := 0
	if ttftCount > 0 {
		avgTTFT = int(ttftSum / ttftCount)
	}
	avgTTCT := 0
	if ttctCount > 0 {
		avgTTCT = int(ttctSum / ttctCount)
	}
	avgTPS := 0.0
	if tpsCount > 0 {
		avgTPS = float64(int((tpsSum/float64(tpsCount))*10)) / 10
	}
	cacheDenom := totalInput + totalCacheRead + totalCacheWrite
	overallCache := 0.0
	if cacheDenom > 0 {
		overallCache = float64(totalCacheRead) / float64(cacheDenom)
	}

	return domain.AgentUsageStats{
		Range:                 rangeLabel,
		ModelFilter:           filterTrimmed,
		TurnCount:             turnCount,
		StepCount:             stepCount,
		AvgTTFTMs:             avgTTFT,
		AvgTTCTMs:             avgTTCT,
		AvgTokensPerSec:       avgTPS,
		OverallCacheHitRatio:  overallCache,
		TotalInputTokens:      totalInput,
		TotalOutputTokens:     totalOutput,
		TotalCacheReadTokens:  totalCacheRead,
		TotalCacheWriteTokens: totalCacheWrite,
		TotalTokens:           totalTokens,
		CompactionCount:       compactionCount,
		AvailableModels:       availableModels,
		RecentTurns:           recent,
	}, nil
}
