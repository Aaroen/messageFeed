package domain

import "time"

type AgentContextBreakdownItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"` // system | tools | skills | results | history
	Tokens   int    `json:"tokens"`
	Count    int    `json:"count"`
	Tag      string `json:"tag,omitempty"`
	Snippet  string `json:"snippet,omitempty"`
}

type AgentCompactionInfo struct {
	TokensBefore int `json:"tokens_before"`
	TokensAfter  int `json:"tokens_after"`
}

type AgentTurnUsageStep struct {
	ID                    int64                       `json:"id,omitempty"`
	UserID                int64                       `json:"user_id,omitempty"`
	SessionID             int64                       `json:"session_id,omitempty"`
	TurnID                int64                       `json:"turn_id,omitempty"`
	RunID                 int64                       `json:"run_id,omitempty"`
	StepIndex             int                         `json:"step_index"`
	Label                 string                      `json:"label"`
	ModelProvider         string                      `json:"model_provider"`
	Model                 string                      `json:"model"`
	InputTokens           int                         `json:"input_tokens"`
	OutputTokens          int                         `json:"output_tokens"`
	CacheReadTokens       int                         `json:"cache_read_tokens"`
	CacheWriteTokens      int                         `json:"cache_write_tokens"`
	ReasoningTokens       int                         `json:"reasoning_tokens"`
	TotalTokens           int                         `json:"total_tokens"`
	CostTotal             float64                     `json:"cost_total"`
	CostTotalFromProvider bool                        `json:"cost_total_from_provider"`
	ContextTokens         int                         `json:"context_tokens"`
	ContextWindow         int                         `json:"context_window"`
	ContextPercent        float64                     `json:"context_percent"`
	CacheHitRatio         float64                     `json:"cache_hit_ratio"`
	TTFTMs                int                         `json:"ttft_ms"`
	TTCTMs                int                         `json:"ttct_ms"`
	ThinkingMs            int                         `json:"thinking_ms"`
	ToolMs                int                         `json:"tool_ms"`
	TotalMs               int                         `json:"total_ms"`
	TokensPerSec          float64                     `json:"tokens_per_sec"`
	ContextBreakdown      []AgentContextBreakdownItem `json:"context_breakdown,omitempty"`
	CacheMissReason       string                      `json:"cache_miss_reason,omitempty"`
	MessageEntryID        string                      `json:"message_entry_id,omitempty"`
	ResponseID            string                      `json:"response_id,omitempty"`
	CreatedAt             time.Time                   `json:"created_at,omitempty"`
}

type AgentTurnUsageSummary struct {
	StepCount             int                  `json:"step_count"`
	TotalInputTokens      int                  `json:"total_input_tokens"`
	TotalOutputTokens     int                  `json:"total_output_tokens"`
	TotalCacheReadTokens  int                  `json:"total_cache_read_tokens"`
	TotalCacheWriteTokens int                  `json:"total_cache_write_tokens"`
	TotalReasoningTokens  int                  `json:"total_reasoning_tokens"`
	TotalTokens           int                  `json:"total_tokens"`
	TotalCost             float64              `json:"total_cost"`
	PeakContextTokens     int                  `json:"peak_context_tokens"`
	ContextWindow         int                  `json:"context_window"`
	ContextPercent        float64              `json:"context_percent"`
	CacheHitRatio         float64              `json:"cache_hit_ratio"`
	TTFTMs                int                  `json:"ttft_ms"`
	TTCTMs                int                  `json:"ttct_ms"`
	ThinkingMs            int                  `json:"thinking_ms"`
	ToolMs                int                  `json:"tool_ms"`
	TotalMs               int                  `json:"total_ms"`
	TokensPerSec          float64              `json:"tokens_per_sec"`
	Compaction            *AgentCompactionInfo `json:"compaction,omitempty"`
}

type AgentTurnUsageDetail struct {
	TurnID        int64                  `json:"turn_id"`
	SessionID     int64                  `json:"session_id"`
	SessionTitle  string                 `json:"session_title,omitempty"`
	ModelProvider string                 `json:"model_provider,omitempty"`
	Model         string                 `json:"model,omitempty"`
	InputText     string                 `json:"input_text,omitempty"`
	CreatedAt     string                 `json:"created_at,omitempty"`
	Summary       *AgentTurnUsageSummary `json:"summary,omitempty"`
	Steps         []AgentTurnUsageStep   `json:"steps"`
}

type AgentUsageStatsTurnItem struct {
	TurnID        int64                 `json:"turn_id"`
	SessionID     int64                 `json:"session_id"`
	SessionTitle  string                `json:"session_title"`
	ModelProvider string                `json:"model_provider"`
	Model         string                `json:"model"`
	InputText     string                `json:"input_text"`
	CreatedAt     string                `json:"created_at"`
	Summary       AgentTurnUsageSummary `json:"summary"`
}

type AgentUsageStats struct {
	Range                 string                    `json:"range"`
	ModelFilter           string                    `json:"model_filter"`
	TurnCount             int                       `json:"turn_count"`
	StepCount             int                       `json:"step_count"`
	AvgTTFTMs             int                       `json:"avg_ttft_ms"`
	AvgTTCTMs             int                       `json:"avg_ttct_ms"`
	AvgTokensPerSec       float64                   `json:"avg_tokens_per_sec"`
	OverallCacheHitRatio  float64                   `json:"overall_cache_hit_ratio"`
	TotalInputTokens      int64                     `json:"total_input_tokens"`
	TotalOutputTokens     int64                     `json:"total_output_tokens"`
	TotalCacheReadTokens  int64                     `json:"total_cache_read_tokens"`
	TotalCacheWriteTokens int64                     `json:"total_cache_write_tokens"`
	TotalTokens           int64                     `json:"total_tokens"`
	CompactionCount       int                       `json:"compaction_count"`
	AvailableModels       []string                  `json:"available_models"`
	RecentTurns           []AgentUsageStatsTurnItem `json:"recent_turns"`
}
