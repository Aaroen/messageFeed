package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
)

const (
	maintenanceIdleMinTokens     = 120000
	maintenanceIdleMinFileBytes  = int64(0)
	maintenanceIdleMinIdleMs     = int64(20 * 60 * 1000)
	maintenanceDailyMinTokens    = 80000
	maintenanceDailyMinFileBytes = int64(0)
	maintenanceDailyMinIdleMs    = int64(5 * 60 * 1000)
	maintenanceCandidateMaxAge   = 14 * 24 * time.Hour
	maintenanceMemoryInterval    = 6 * time.Hour
	maintenanceLLMDedupeInterval = 12 * time.Hour
)

type agentMemoryConsolidationStore interface {
	ListAgentMemoryBlocks(ctx context.Context, options domain.AgentMemoryBlockQueryOptions) ([]domain.AgentMemoryBlock, error)
	RevokeAgentMemoryBlock(ctx context.Context, userID int64, blockID int64, now time.Time) (domain.AgentMemoryBlock, error)
	ListAgentMemoryCandidates(ctx context.Context, userID int64, status domain.AgentMemoryCandidateStatus, limit int) ([]domain.AgentMemoryCandidate, error)
	ApplyAgentMemoryCandidate(ctx context.Context, userID int64, candidateID int64, now time.Time) (domain.AgentMemoryBlock, error)
	UpdateAgentMemoryCandidateStatus(ctx context.Context, userID int64, candidateID int64, status domain.AgentMemoryCandidateStatus, reason string, now time.Time) (domain.AgentMemoryCandidate, error)
}

type agentPrimarySessionLister interface {
	ListPrimaryAgentSessions(ctx context.Context, afterID int64, limit int) ([]domain.AgentSession, error)
}

type AgentMemoryConsolidationResult struct {
	PromotedCandidates int
	ExpiredCandidates  int
	RevokedBlocks      int
	LLMDedupedBlocks   int
}

type AgentMaintenanceInput struct {
	ForceDaily bool
	Limit      int
}

type AgentMaintenanceResult struct {
	Mode               string
	CheckedSessions    int
	CompactedSessions  int
	SkippedSessions    int
	FailedSessions     int
	PromotedCandidates int
	ExpiredCandidates  int
	RevokedBlocks      int
}

func (s *AgentConversationService) ConsolidateUserMemory(ctx context.Context, userID int64) (AgentMemoryConsolidationResult, error) {
	var res AgentMemoryConsolidationResult
	if s == nil || s.repository == nil || userID < 1 {
		return res, nil
	}
	store, ok := s.repository.(agentMemoryConsolidationStore)
	if !ok {
		return res, nil
	}
	now := s.now().UTC()

	blocks, err := store.ListAgentMemoryBlocks(ctx, domain.AgentMemoryBlockQueryOptions{
		UserID:   userID,
		Statuses: []domain.AgentMemoryBlockStatus{domain.AgentMemoryBlockActive},
		Limit:    200,
		ReadOnly: true,
	})
	if err != nil {
		return res, err
	}

	// 1. 活跃记忆块精确去重：同内容保留高重要度/最新的一条。
	keptByKey := make(map[string]domain.AgentMemoryBlock, len(blocks))
	revokedIDs := make(map[int64]bool)
	for _, b := range blocks {
		key := normalizeMemoryDedupeKey(firstNonEmptyString(b.Content, b.Summary))
		if key == "" {
			continue
		}
		prev, exists := keptByKey[key]
		if !exists {
			keptByKey[key] = b
			continue
		}
		keepNew := memoryBlockWinsDedupe(b, prev)
		loser := prev
		if !keepNew {
			loser = b
		} else {
			keptByKey[key] = b
		}
		if _, revErr := store.RevokeAgentMemoryBlock(ctx, userID, loser.ID, now); revErr == nil {
			revokedIDs[loser.ID] = true
			res.RevokedBlocks++
		}
	}

	activeKeys := make(map[string]bool, len(keptByKey))
	remaining := make([]domain.AgentMemoryBlock, 0, len(blocks))
	for _, b := range blocks {
		if revokedIDs[b.ID] {
			continue
		}
		remaining = append(remaining, b)
		if key := normalizeMemoryDedupeKey(firstNonEmptyString(b.Content, b.Summary)); key != "" {
			activeKeys[key] = true
		}
	}

	// 2. 沉淀高质量低风险 pending 候选，避免压缩旧上下文前丢失重要偏好；清理过期低重要度候选。
	candidates, candErr := store.ListAgentMemoryCandidates(ctx, userID, domain.AgentMemoryCandidatePending, 100)
	if candErr == nil {
		for _, c := range candidates {
			norm := normalizeMemoryDedupeKey(firstNonEmptyString(c.CandidateText, c.Summary))
			if c.RiskLevel == domain.AgentMemoryRiskLow && c.Confidence >= 0.8 && c.Importance >= 75 {
				if norm != "" && activeKeys[norm] {
					if _, expErr := store.UpdateAgentMemoryCandidateStatus(ctx, userID, c.ID, domain.AgentMemoryCandidateExpired, "duplicate_active_memory", now); expErr == nil {
						res.ExpiredCandidates++
					}
					continue
				}
				applied, appErr := store.ApplyAgentMemoryCandidate(ctx, userID, c.ID, now)
				if appErr == nil {
					res.PromotedCandidates++
					if norm != "" {
						activeKeys[norm] = true
					}
					remaining = append(remaining, applied)
				}
				continue
			}
			if c.Importance < 60 && !c.CreatedAt.IsZero() && now.Sub(c.CreatedAt) > maintenanceCandidateMaxAge {
				if _, expErr := store.UpdateAgentMemoryCandidateStatus(ctx, userID, c.ID, domain.AgentMemoryCandidateExpired, "expired_stale_candidate", now); expErr == nil {
					res.ExpiredCandidates++
				}
			}
		}
	}

	// 3. 轻量语义去重（仅当活跃记忆 >= 6 条且距上次整理 >= 12h 时执行，单次最多撤销 1/3）。
	if len(remaining) >= 6 && s.llmClient != nil && s.shouldRunLLMMemoryDedupe(userID, now) {
		deduped := s.dedupeMemoryBlocksWithLLM(ctx, store, userID, remaining, now)
		res.LLMDedupedBlocks += deduped
		res.RevokedBlocks += deduped
	}

	return res, nil
}

func (s *AgentConversationService) shouldRunLLMMemoryDedupe(userID int64, now time.Time) bool {
	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()
	if s.lastMemoryConsolidate == nil {
		s.lastMemoryConsolidate = map[int64]time.Time{}
	}
	last := s.lastMemoryConsolidate[userID]
	if !last.IsZero() && now.Sub(last) < maintenanceLLMDedupeInterval {
		return false
	}
	s.lastMemoryConsolidate[userID] = now
	return true
}

func (s *AgentConversationService) dedupeMemoryBlocksWithLLM(
	ctx context.Context,
	store agentMemoryConsolidationStore,
	userID int64,
	blocks []domain.AgentMemoryBlock,
	now time.Time,
) int {
	type memoryItem struct {
		ID         int64  `json:"id"`
		Kind       string `json:"kind"`
		Importance int    `json:"importance"`
		UpdatedAt  string `json:"updated_at"`
		Content    string `json:"content"`
	}
	items := make([]memoryItem, 0, len(blocks))
	validIDs := make(map[int64]bool, len(blocks))
	for _, b := range blocks {
		validIDs[b.ID] = true
		items = append(items, memoryItem{
			ID:         b.ID,
			Kind:       string(b.MemoryKind),
			Importance: b.Importance,
			UpdatedAt:  b.UpdatedAt.UTC().Format(time.RFC3339),
			Content:    safeSummary(firstNonEmptyString(b.Content, b.Summary), 240),
		})
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		return 0
	}
	llmCtx, cancel := context.WithTimeout(withAgentLLMUserID(ctx, userID), 30*time.Second)
	defer cancel()
	resp, err := s.llmClient.Chat(llmCtx, llm.ChatRequest{
		Messages: []llm.ChatMessage{
			{
				Role:    "system",
				Content: `你是记忆整理助手。找出给定长期记忆中**明确重复**或**已被更新记录完全覆盖**的旧条目 ID，不要删除仍有独立价值的记忆。只输出 JSON：{"revoke_ids":[1,2],"reason":"..."}；没有可删条目时输出 {"revoke_ids":[],"reason":"none"}。`,
			},
			{
				Role:    "user",
				Content: string(encoded),
			},
		},
		MaxTokens:   400,
		Temperature: 0,
	})
	if err != nil {
		return 0
	}
	raw := strings.TrimSpace(resp.Content)
	if start := strings.Index(raw, "{"); start >= 0 {
		if end := strings.LastIndex(raw, "}"); end > start {
			raw = raw[start : end+1]
		}
	}
	var parsed struct {
		RevokeIDs []int64 `json:"revoke_ids"`
		Reason    string  `json:"reason"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return 0
	}
	maxRevokes := len(blocks) / 3
	if maxRevokes < 1 {
		return 0
	}
	revoked := 0
	seen := map[int64]bool{}
	for _, id := range parsed.RevokeIDs {
		if revoked >= maxRevokes {
			break
		}
		if !validIDs[id] || seen[id] {
			continue
		}
		seen[id] = true
		if _, revErr := store.RevokeAgentMemoryBlock(ctx, userID, id, now); revErr == nil {
			revoked++
		}
	}
	return revoked
}

func (s *AgentConversationService) RunAgentMaintenanceOnce(ctx context.Context, input AgentMaintenanceInput) (AgentMaintenanceResult, error) {
	var res AgentMaintenanceResult
	if s == nil || s.repository == nil || s.piClient == nil {
		return res, nil
	}
	if !strings.EqualFold(strings.TrimSpace(s.agentEngine), "pi") {
		return res, nil
	}
	lister, ok := s.repository.(agentPrimarySessionLister)
	if !ok {
		return res, nil
	}
	limit := input.Limit
	if limit < 1 {
		limit = 20
	}
	var sessions []domain.AgentSession
	var afterID int64
	for {
		if ctx.Err() != nil {
			break
		}
		batch, listErr := lister.ListPrimaryAgentSessions(ctx, afterID, limit)
		if listErr != nil {
			return res, listErr
		}
		if len(batch) == 0 {
			break
		}
		lastID := batch[len(batch)-1].ID
		if lastID <= afterID {
			break
		}
		sessions = append(sessions, batch...)
		afterID = lastID
		if len(batch) < limit {
			break
		}
	}
	now := s.now().UTC()
	shanghai, locErr := time.LoadLocation("Asia/Shanghai")
	if locErr != nil {
		shanghai = time.FixedZone("CST", 8*3600)
	}
	localNow := now.In(shanghai)
	todayKey := localNow.Format("2006-01-02")

	dailyMode := input.ForceDaily
	if !dailyMode && localNow.Hour() == 3 && localNow.Minute() >= 30 {
		s.maintenanceMu.Lock()
		if s.lastDailyMaintenanceDate != todayKey {
			dailyMode = true
		}
		s.maintenanceMu.Unlock()
	}

	minTokens := maintenanceIdleMinTokens
	minFileBytes := maintenanceIdleMinFileBytes
	minIdleMs := maintenanceIdleMinIdleMs
	res.Mode = "idle"
	if dailyMode {
		minTokens = maintenanceDailyMinTokens
		minFileBytes = maintenanceDailyMinFileBytes
		minIdleMs = maintenanceDailyMinIdleMs
		res.Mode = "daily"
	}

	llmRuntime := s.resolvePiLLMRuntime()
	for _, session := range sessions {
		if ctx.Err() != nil {
			break
		}
		if session.UserID < 1 || strings.TrimSpace(session.ChannelSessionKey) == "" {
			continue
		}
		res.CheckedSessions++
		sessCtx, cancel := context.WithTimeout(ctx, 180*time.Second)

		if dailyMode || s.shouldConsolidateMemoryOnIdle(session.UserID, now) {
			memRes, memErr := s.ConsolidateUserMemory(sessCtx, session.UserID)
			if memErr != nil {
				slog.Warn("agent memory consolidation failed", "user_id", session.UserID, "session_key", session.ChannelSessionKey, "error", memErr)
			} else {
				res.PromotedCandidates += memRes.PromotedCandidates
				res.ExpiredCandidates += memRes.ExpiredCandidates
				res.RevokedBlocks += memRes.RevokedBlocks
			}
		}

		if llmRuntime == nil {
			cancel()
			res.SkippedSessions++
			continue
		}
		directLLM, cfgErr := llmRuntime.ResolveDirectConfig(withAgentLLMUserID(sessCtx, session.UserID), session.UserID)
		if cfgErr != nil {
			cancel()
			res.FailedSessions++
			slog.Warn("agent maintenance failed to resolve llm config", "user_id", session.UserID, "error", cfgErr)
			continue
		}
		if strings.TrimSpace(directLLM.BaseURL) == "" && strings.EqualFold(directLLM.Provider, "openai") {
			directLLM.BaseURL = "https://api.openai.com/v1"
		}
		compactRes, compErr := s.piClient.CompactSession(sessCtx, AgentPiCompactRequest{
			SessionKey:   session.ChannelSessionKey,
			MinTokens:    minTokens,
			MinFileBytes: minFileBytes,
			MinIdleMs:    minIdleMs,
			LLM: AgentPiLLMConfig{
				Provider:        directLLM.Provider,
				BaseURL:         directLLM.BaseURL,
				APIKey:          directLLM.APIKey,
				Model:           directLLM.Model,
				ModelKey:        directLLM.ModelKey,
				ReasoningEffort: directLLM.ReasoningEffort,
				ContextWindow:   directLLM.ContextWindow,
			},
		})
		cancel()
		if compErr != nil {
			res.FailedSessions++
			slog.Warn("agent background compaction failed", "user_id", session.UserID, "session_key", session.ChannelSessionKey, "error", compErr)
			continue
		}
		if compactRes.Status == "compacted" {
			res.CompactedSessions++
			llmRuntime.recordPiUsageWithSource(
				sessCtx,
				"compaction",
				session.UserID,
				directLLM.ConfigUserID,
				session.ID,
				0,
				directLLM.Provider,
				directLLM.Model,
				nil,
			)
			slog.Info("agent background compaction completed",
				"mode", res.Mode,
				"user_id", session.UserID,
				"session_key", session.ChannelSessionKey,
				"tokens_before", compactRes.TokensBefore,
				"tokens_after", compactRes.TokensAfter,
				"bytes_before", compactRes.FileBytesBefore,
				"bytes_after", compactRes.FileBytesAfter,
			)
		} else {
			res.SkippedSessions++
		}
	}

	if dailyMode && res.FailedSessions == 0 {
		s.maintenanceMu.Lock()
		s.lastDailyMaintenanceDate = todayKey
		s.maintenanceMu.Unlock()
	}
	return res, nil
}

func (s *AgentConversationService) shouldConsolidateMemoryOnIdle(userID int64, now time.Time) bool {
	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()
	if s.lastMemoryConsolidate == nil {
		return true
	}
	last := s.lastMemoryConsolidate[userID]
	return last.IsZero() || now.Sub(last) >= maintenanceMemoryInterval
}

func normalizeMemoryDedupeKey(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func memoryBlockWinsDedupe(candidate, existing domain.AgentMemoryBlock) bool {
	if candidate.Importance != existing.Importance {
		return candidate.Importance > existing.Importance
	}
	if !candidate.UpdatedAt.Equal(existing.UpdatedAt) {
		return candidate.UpdatedAt.After(existing.UpdatedAt)
	}
	return candidate.ID > existing.ID
}

func (s *AgentConversationService) StringSummary() string {
	return fmt.Sprintf("agent_engine=%s", s.agentEngine)
}
