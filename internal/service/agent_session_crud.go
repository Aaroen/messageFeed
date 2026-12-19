package service

import (
	"context"
	"fmt"
	"log/slog"
	"messagefeed/internal/domain"
	"messagefeed/internal/observability"
	"strings"
	"time"
)

type agentSessionPrimarySessionStore interface {
	EnsureExternalAccount(ctx context.Context, account domain.ExternalAccount) (domain.ExternalAccount, error)
	GetOrCreateSession(ctx context.Context, session domain.AgentSession) (domain.AgentSession, error)
}

func (s *AgentSessionService) ListSessions(ctx context.Context, auth CurrentAuth) (AgentSessionListResult, error) {
	if s == nil || s.repository == nil {
		return AgentSessionListResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_sessions_unavailable", "agent session service is unavailable", "service.agent_session.list", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentSessionListResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	accounts, err := s.repository.ListExternalAccounts(ctx, auth.User.ID)
	if err != nil {
		return AgentSessionListResult{}, err
	}
	sessions, err := s.repository.ListAgentSessions(ctx, auth.User.ID)
	if err != nil {
		return AgentSessionListResult{}, err
	}
	hasPrimary := false
	for _, session := range sessions {
		if isPrimaryAgentSession(session) {
			hasPrimary = true
			break
		}
	}
	if !hasPrimary {
		if store, ok := s.repository.(agentSessionPrimarySessionStore); ok {
			account, err := store.EnsureExternalAccount(ctx, domain.ExternalAccount{
				UserID:         auth.User.ID,
				Provider:       domain.AgentProviderWeb,
				CorpID:         domain.AgentProviderWeb,
				AgentID:        "assistant",
				ExternalUserID: fmt.Sprintf("user:%d", auth.User.ID),
				DisplayName:    auth.User.DisplayName,
				BindingStatus:  domain.ExternalAccountBindingStatusActive,
			})
			if err != nil {
				return AgentSessionListResult{}, err
			}
			now := s.now().UTC()
			primary, err := store.GetOrCreateSession(ctx, domain.AgentSession{
				UserID:            auth.User.ID,
				ExternalAccountID: account.ID,
				Provider:          account.Provider,
				ChannelSessionKey: primaryAgentSessionKey(auth.User.ID),
				Status:            domain.AgentSessionStatusActive,
				Title:             "主会话",
				StartedAt:         now,
				LastActiveAt:      now,
				CreatedAt:         now,
				UpdatedAt:         now,
			})
			if err != nil {
				return AgentSessionListResult{}, err
			}
			listed := false
			for _, session := range sessions {
				if session.ID == primary.ID {
					listed = true
					break
				}
			}
			if !listed {
				sessions = append([]domain.AgentSession{primary}, sessions...)
			}
			replaced := false
			for i := range accounts {
				if accounts[i].ID == account.ID {
					accounts[i] = account
					replaced = true
					break
				}
			}
			if !replaced {
				accounts = append(accounts, account)
			}
		}
	}
	activeByAccount := map[int64]int64{}
	accountResponses := make([]AgentExternalAccountResponse, 0, len(accounts))
	for _, account := range accounts {
		activeByAccount[account.ID] = account.ActiveAgentSessionID
		accountResponses = append(accountResponses, agentExternalAccountResponse(account))
	}
	sessionResponses := make([]AgentSessionResponse, 0, len(sessions))
	for _, session := range sessions {
		stats, err := s.repository.GetAgentSessionStats(ctx, auth.User.ID, session.ID)
		if err != nil {
			return AgentSessionListResult{}, err
		}
		sessionResponses = append(sessionResponses, agentSessionResponse(session, stats, activeByAccount[session.ExternalAccountID] == session.ID))
	}
	return AgentSessionListResult{Accounts: accountResponses, Sessions: sessionResponses}, nil
}
func (s *AgentSessionService) CreateSession(ctx context.Context, auth CurrentAuth, externalAccountID int64, title string) (AgentSessionResponse, error) {
	if s == nil || s.repository == nil {
		return AgentSessionResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_sessions_unavailable", "agent session service is unavailable", "service.agent_session.create", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentSessionResponse{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	var account domain.ExternalAccount
	var err error
	if externalAccountID == 0 {
		store, ok := s.repository.(AgentConversationAccountStore)
		if !ok {
			return AgentSessionResponse{}, fmt.Errorf("web account store is unavailable")
		}
		account, err = store.EnsureExternalAccount(ctx, domain.ExternalAccount{UserID: auth.User.ID, Provider: domain.AgentProviderWeb, CorpID: domain.AgentProviderWeb, AgentID: "assistant", ExternalUserID: fmt.Sprintf("user:%d", auth.User.ID), DisplayName: auth.User.DisplayName, BindingStatus: domain.ExternalAccountBindingStatusActive})
	} else {
		account, err = s.repository.GetExternalAccount(ctx, auth.User.ID, externalAccountID)
	}
	if err != nil {
		return AgentSessionResponse{}, err
	}
	now := s.now().UTC()
	title = strings.TrimSpace(title)
	if title == "" {
		title = "新对话"
	}
	session, err := s.repository.CreateAgentSession(ctx, domain.AgentSession{
		UserID:            auth.User.ID,
		ExternalAccountID: account.ID,
		Provider:          account.Provider,
		ChannelSessionKey: manualAgentSessionKey(account),
		Status:            domain.AgentSessionStatusActive,
		Title:             title,
		StartedAt:         now,
		LastActiveAt:      now,
		CreatedAt:         now,
		UpdatedAt:         now,
	})
	if err != nil {
		return AgentSessionResponse{}, err
	}
	stats, err := s.repository.GetAgentSessionStats(ctx, auth.User.ID, session.ID)
	if err != nil {
		return AgentSessionResponse{}, err
	}
	return agentSessionResponse(session, stats, false), nil
}
func (s *AgentSessionService) SelectSession(ctx context.Context, auth CurrentAuth, sessionID int64) (AgentExternalAccountResponse, error) {
	if s == nil || s.repository == nil {
		return AgentExternalAccountResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_sessions_unavailable", "agent session service is unavailable", "service.agent_session.select", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentExternalAccountResponse{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	session, err := s.repository.GetAgentSession(ctx, auth.User.ID, sessionID)
	if err != nil {
		return AgentExternalAccountResponse{}, err
	}
	account, err := s.repository.SetExternalAccountActiveSession(ctx, auth.User.ID, session.ExternalAccountID, session.ID)
	if err != nil {
		return AgentExternalAccountResponse{}, err
	}
	return agentExternalAccountResponse(account), nil
}
func (s *AgentSessionService) RebuildContext(ctx context.Context, auth CurrentAuth, sessionID int64) (AgentSessionStats, error) {
	if s == nil || s.repository == nil {
		return AgentSessionStats{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_sessions_unavailable", "agent session service is unavailable", "service.agent_session.rebuild", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentSessionStats{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	stats, err := s.repository.RebuildAgentSessionContext(ctx, auth.User.ID, sessionID, s.now().UTC())
	if err != nil {
		return AgentSessionStats{}, err
	}
	return agentSessionStats(stats), nil
}
func (s *AgentSessionService) ClearContext(ctx context.Context, auth CurrentAuth, sessionID int64) (AgentSessionStats, error) {
	if s == nil || s.repository == nil {
		return AgentSessionStats{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_sessions_unavailable", "agent session service is unavailable", "service.agent_session.clear", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentSessionStats{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	stats, err := s.repository.ClearAgentSessionContext(ctx, auth.User.ID, sessionID, s.now().UTC())
	if err != nil {
		return AgentSessionStats{}, err
	}
	return agentSessionStats(stats), nil
}
func (s *AgentSessionService) ListMemoryCandidates(ctx context.Context, auth CurrentAuth, status string, limit int) (AgentMemoryCandidateListResult, error) {
	if s == nil || s.repository == nil {
		return AgentMemoryCandidateListResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_memory_unavailable", "agent memory service is unavailable", "service.agent_session.memory_candidates", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentMemoryCandidateListResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	candidates, err := s.repository.ListAgentMemoryCandidates(ctx, auth.User.ID, domain.AgentMemoryCandidateStatus(strings.TrimSpace(status)), limit)
	if err != nil {
		return AgentMemoryCandidateListResult{}, err
	}
	result := AgentMemoryCandidateListResult{Candidates: make([]AgentMemoryCandidateResponse, 0, len(candidates))}
	for _, candidate := range candidates {
		result.Candidates = append(result.Candidates, agentMemoryCandidateResponse(candidate))
	}
	return result, nil
}
func (s *AgentSessionService) RunFactIndexBackfill(ctx context.Context, auth CurrentAuth, input AgentFactIndexBackfillInput) (AgentFactIndexBackfillResult, error) {
	if s == nil || s.repository == nil {
		return AgentFactIndexBackfillResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_fact_index_unavailable", "agent fact index service is unavailable", "service.agent_session.fact_index_backfill", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentFactIndexBackfillResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	if auth.User.Role != domain.UserRoleOwner {
		return AgentFactIndexBackfillResult{}, domain.NewAppError(domain.ErrorKindForbidden, "agent_fact_index_owner_required", "事实索引重建仅限 owner 执行", "service.agent_session.fact_index_backfill", false, nil)
	}
	store, ok := any(s.repository).(agentFactIndexOperationsRepository)
	if !ok {
		return AgentFactIndexBackfillResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_fact_index_store_unavailable", "agent fact index store is unavailable", "service.agent_session.fact_index_backfill", false, nil)
	}
	limit := input.Limit
	if limit <= 0 {
		limit = 500
	}
	if limit > 5000 {
		limit = 5000
	}
	startedAt := s.now().UTC()
	s.factBackfillMu.Lock()
	if s.factBackfillRunning {
		s.factBackfillMu.Unlock()
		return AgentFactIndexBackfillResult{StartedAt: formatOptionalTime(&startedAt), Status: "already_running"}, nil
	}
	s.factBackfillRunning = true
	s.factBackfillMu.Unlock()
	observability.SafeGo(nil, "service.agent.fact_backfill", func() {
		defer func() {
			s.factBackfillMu.Lock()
			s.factBackfillRunning = false
			s.factBackfillMu.Unlock()
		}()
		runCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if _, err := store.BackfillAgentFactArchiveIndex(runCtx, limit); err != nil {
			slog.Error("agent fact index backfill failed", "error", err)
		}
	})
	return AgentFactIndexBackfillResult{StartedAt: formatOptionalTime(&startedAt), Status: "queued"}, nil
}
func (s *AgentSessionService) GetFactIndexStats(ctx context.Context, auth CurrentAuth) (AgentFactIndexStatsResult, error) {
	if s == nil || s.repository == nil {
		return AgentFactIndexStatsResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_fact_index_unavailable", "agent fact index service is unavailable", "service.agent_session.fact_index_stats", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentFactIndexStatsResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	store, ok := any(s.repository).(agentFactIndexOperationsRepository)
	if !ok {
		return AgentFactIndexStatsResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_fact_index_store_unavailable", "agent fact index store is unavailable", "service.agent_session.fact_index_stats", false, nil)
	}
	stats, err := store.GetAgentFactIndexStats(ctx, auth.User.ID)
	if err != nil {
		return AgentFactIndexStatsResult{}, err
	}
	return agentFactIndexStatsResult(stats), nil
}
func (s *AgentSessionService) PreviewFactRecall(ctx context.Context, auth CurrentAuth, input AgentFactRecallPreviewInput) (AgentFactRecallPreviewResult, error) {
	if s == nil || s.repository == nil {
		return AgentFactRecallPreviewResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_fact_recall_unavailable", "agent fact recall service is unavailable", "service.agent_session.fact_recall_preview", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentFactRecallPreviewResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	query := strings.TrimSpace(input.Query)
	if query == "" {
		return AgentFactRecallPreviewResult{}, fmt.Errorf("%w: query is required", domain.ErrInvalidInput)
	}
	store, ok := any(s.repository).(AgentConversationRepository)
	if !ok {
		return AgentFactRecallPreviewResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_fact_recall_store_unavailable", "agent fact recall store is unavailable", "service.agent_session.fact_recall_preview", false, nil)
	}
	mode := domain.AgentFactRecallMode(strings.TrimSpace(input.Mode))
	if !mode.Valid() {
		mode = domain.AgentFactRecallModeHybrid
	}
	factTypes, err := parseAgentFactTypeStrings(input.FactTypes)
	if err != nil {
		return AgentFactRecallPreviewResult{}, err
	}
	memoryKinds, err := parseAgentMemoryKindStrings(input.MemoryKinds)
	if err != nil {
		return AgentFactRecallPreviewResult{}, err
	}
	riskLevel := domain.AgentMemoryRiskLevel(strings.TrimSpace(input.MaxRiskLevel))
	if !riskLevel.Valid() {
		riskLevel = domain.AgentMemoryRiskMedium
	}
	limit := input.Limit
	if limit <= 0 {
		limit = 8
	}
	if limit > 30 {
		limit = 30
	}
	retriever := newAgentFactRetriever(store, s.embedding, s.embeddingModel, s.now)
	result, err := retriever.Recall(ctx, domain.AgentFactRecallPlan{
		Mode:            mode,
		Query:           query,
		UserID:          auth.User.ID,
		SessionID:       input.SessionID,
		TurnID:          input.TurnID,
		FactTypes:       factTypes,
		MemoryKinds:     memoryKinds,
		Limit:           limit,
		NeedsSourceFact: true,
		MaxRiskLevel:    riskLevel,
		EmbeddingModel:  s.embeddingModel,
	})
	if err != nil {
		return AgentFactRecallPreviewResult{}, err
	}
	return agentFactRecallPreviewResult(result), nil
}
func (s *AgentSessionService) ApplyMemoryCandidate(ctx context.Context, auth CurrentAuth, candidateID int64) (AgentMemoryCandidateDecisionResult, error) {
	if s == nil || s.repository == nil {
		return AgentMemoryCandidateDecisionResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_memory_unavailable", "agent memory service is unavailable", "service.agent_session.memory_apply", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 || candidateID < 1 {
		return AgentMemoryCandidateDecisionResult{}, fmt.Errorf("%w: authenticated user and candidate id are required", domain.ErrInvalidInput)
	}
	block, err := s.repository.ApplyAgentMemoryCandidate(ctx, auth.User.ID, candidateID, s.now().UTC())
	if err != nil {
		return AgentMemoryCandidateDecisionResult{}, err
	}
	response := agentMemoryBlockResponse(block)
	return AgentMemoryCandidateDecisionResult{Memory: &response}, nil
}
func (s *AgentSessionService) RejectMemoryCandidate(ctx context.Context, auth CurrentAuth, candidateID int64, input AgentMemoryCandidateDecisionInput) (AgentMemoryCandidateDecisionResult, error) {
	return s.updateMemoryCandidateStatus(ctx, auth, candidateID, domain.AgentMemoryCandidateRejected, input.Reason)
}
func (s *AgentSessionService) RevokeMemoryCandidate(ctx context.Context, auth CurrentAuth, candidateID int64, input AgentMemoryCandidateDecisionInput) (AgentMemoryCandidateDecisionResult, error) {
	return s.updateMemoryCandidateStatus(ctx, auth, candidateID, domain.AgentMemoryCandidateRevoked, input.Reason)
}
func (s *AgentSessionService) updateMemoryCandidateStatus(ctx context.Context, auth CurrentAuth, candidateID int64, status domain.AgentMemoryCandidateStatus, reason string) (AgentMemoryCandidateDecisionResult, error) {
	if s == nil || s.repository == nil {
		return AgentMemoryCandidateDecisionResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_memory_unavailable", "agent memory service is unavailable", "service.agent_session.memory_status", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 || candidateID < 1 {
		return AgentMemoryCandidateDecisionResult{}, fmt.Errorf("%w: authenticated user and candidate id are required", domain.ErrInvalidInput)
	}
	candidate, err := s.repository.UpdateAgentMemoryCandidateStatus(ctx, auth.User.ID, candidateID, status, reason, s.now().UTC())
	if err != nil {
		return AgentMemoryCandidateDecisionResult{}, err
	}
	response := agentMemoryCandidateResponse(candidate)
	return AgentMemoryCandidateDecisionResult{Candidate: &response}, nil
}

// agentMemoryBlockWriter 是长期记忆手动写入与删除所需的存储能力。
type agentMemoryBlockWriter interface {
	CreateAgentMemoryBlock(ctx context.Context, block domain.AgentMemoryBlock) (domain.AgentMemoryBlock, error)
	RevokeAgentMemoryBlock(ctx context.Context, userID int64, blockID int64, now time.Time) (domain.AgentMemoryBlock, error)
}

func (s *AgentSessionService) ListMemoryBlocks(ctx context.Context, auth CurrentAuth, query string, limit int, offset int) (AgentMemoryBlockListResult, error) {
	if s == nil || s.repository == nil {
		return AgentMemoryBlockListResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_memory_unavailable", "agent memory service is unavailable", "service.agent_session.memory_blocks", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentMemoryBlockListResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	blocks, err := s.repository.ListAgentMemoryBlocks(ctx, domain.AgentMemoryBlockQueryOptions{
		UserID:   auth.User.ID,
		Statuses: []domain.AgentMemoryBlockStatus{domain.AgentMemoryBlockActive},
		Query:    strings.TrimSpace(query),
		Limit:    limit,
		Offset:   offset,
		ReadOnly: true,
	})
	if err != nil {
		return AgentMemoryBlockListResult{}, err
	}
	result := AgentMemoryBlockListResult{Memories: make([]AgentMemoryBlockResponse, 0, len(blocks))}
	for _, block := range blocks {
		result.Memories = append(result.Memories, agentMemoryBlockResponse(block))
	}
	return result, nil
}

func (s *AgentSessionService) CreateMemoryBlock(ctx context.Context, auth CurrentAuth, input AgentMemoryBlockCreateInput) (AgentMemoryBlockResponse, error) {
	if s == nil || s.repository == nil {
		return AgentMemoryBlockResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_memory_unavailable", "agent memory service is unavailable", "service.agent_session.memory_block_create", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentMemoryBlockResponse{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	content := strings.TrimSpace(input.Content)
	if content == "" {
		return AgentMemoryBlockResponse{}, fmt.Errorf("%w: content is required", domain.ErrInvalidInput)
	}
	store, ok := any(s.repository).(agentMemoryBlockWriter)
	if !ok {
		return AgentMemoryBlockResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_memory_write_unsupported", "agent memory write is unsupported", "service.agent_session.memory_block_create", false, nil)
	}
	kind := domain.AgentMemoryKind(strings.TrimSpace(input.MemoryKind))
	if !kind.Valid() {
		kind = domain.AgentMemoryKindPreference
	}
	importance := input.Importance
	if importance <= 0 {
		importance = 50
	}
	if importance > 100 {
		importance = 100
	}
	now := s.now().UTC()
	block, err := store.CreateAgentMemoryBlock(ctx, domain.AgentMemoryBlock{
		UserID:     auth.User.ID,
		MemoryKind: kind,
		Title:      firstNonEmptyString(strings.TrimSpace(input.Title), safeSummary(content, 60)),
		Content:    content,
		Summary:    safeSummary(content, 160),
		Confidence: 0.9,
		Importance: importance,
		Status:     domain.AgentMemoryBlockActive,
		Version:    1,
		Metadata:   domain.AgentJSON{"source": "settings_memory_panel"},
		CreatedAt:  now,
		UpdatedAt:  now,
	})
	if err != nil {
		return AgentMemoryBlockResponse{}, err
	}
	return agentMemoryBlockResponse(block), nil
}

func (s *AgentSessionService) DeleteMemoryBlock(ctx context.Context, auth CurrentAuth, blockID int64) error {
	if s == nil || s.repository == nil {
		return domain.NewAppError(domain.ErrorKindUnavailable, "agent_memory_unavailable", "agent memory service is unavailable", "service.agent_session.memory_block_delete", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 || blockID < 1 {
		return fmt.Errorf("%w: authenticated user and memory id are required", domain.ErrInvalidInput)
	}
	store, ok := any(s.repository).(agentMemoryBlockWriter)
	if !ok {
		return domain.NewAppError(domain.ErrorKindUnavailable, "agent_memory_write_unsupported", "agent memory write is unsupported", "service.agent_session.memory_block_delete", false, nil)
	}
	_, err := store.RevokeAgentMemoryBlock(ctx, auth.User.ID, blockID, s.now().UTC())
	return err
}

func (s *AgentSessionService) RenameSession(ctx context.Context, auth CurrentAuth, sessionID int64, title string) (AgentSessionResponse, error) {
	if s == nil || s.repository == nil {
		return AgentSessionResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_sessions_unavailable", "agent session service is unavailable", "service.agent_session.rename", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentSessionResponse{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	cleaned := strings.TrimSpace(title)
	if cleaned == "" {
		return AgentSessionResponse{}, fmt.Errorf("%w: title is required", domain.ErrInvalidInput)
	}
	existing, err := s.repository.GetAgentSession(ctx, auth.User.ID, sessionID)
	if err != nil {
		return AgentSessionResponse{}, err
	}
	if isPrimaryAgentSession(existing) {
		return AgentSessionResponse{}, domain.NewAppError(domain.ErrorKindForbidden, "agent_primary_session_rename_forbidden", "主会话不支持重命名，请使用会话列表中的其他会话。", "service.agent_session.rename", false, nil)
	}
	if runes := []rune(cleaned); len(runes) > 120 {
		cleaned = string(runes[:120])
	}
	renamer, ok := s.repository.(interface {
		UpdateAgentSessionTitle(ctx context.Context, userID int64, sessionID int64, title string, now time.Time) (domain.AgentSession, error)
	})
	if !ok {
		return AgentSessionResponse{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_session_rename_unsupported", "agent session rename is unsupported", "service.agent_session.rename", false, nil)
	}
	session, err := renamer.UpdateAgentSessionTitle(ctx, auth.User.ID, sessionID, cleaned, s.now().UTC())
	if err != nil {
		return AgentSessionResponse{}, err
	}
	stats, err := s.repository.GetAgentSessionStats(ctx, auth.User.ID, session.ID)
	if err != nil {
		return AgentSessionResponse{}, err
	}
	return agentSessionResponse(session, stats, false), nil
}

func (s *AgentSessionService) DeleteSession(ctx context.Context, auth CurrentAuth, sessionID int64) error {
	if s == nil || s.repository == nil {
		return domain.NewAppError(domain.ErrorKindUnavailable, "agent_sessions_unavailable", "agent session service is unavailable", "service.agent_session.delete", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	if sessionID < 1 {
		return fmt.Errorf("%w: session id is required", domain.ErrInvalidInput)
	}
	if err := s.ensureSessionDeletable(ctx, auth.User.ID, sessionID); err != nil {
		return err
	}
	return s.repository.DeleteAgentSession(ctx, auth.User.ID, sessionID)
}

// ensureSessionDeletable 阻止删除主会话；主会话上下文通过「清空会话上下文」重置。
func (s *AgentSessionService) ensureSessionDeletable(ctx context.Context, userID int64, sessionID int64) error {
	session, err := s.repository.GetAgentSession(ctx, userID, sessionID)
	if err != nil {
		return err
	}
	if isPrimaryAgentSession(session) {
		return domain.NewAppError(domain.ErrorKindForbidden, "agent_primary_session_delete_forbidden", "主会话不支持删除，如需重置请使用清空会话上下文。", "service.agent_session.delete", false, nil)
	}
	return nil
}
func (s *AgentSessionService) ListTranscripts(ctx context.Context, auth CurrentAuth, sessionID int64, beforeEntryID int64, limit int) (AgentTranscriptListResult, error) {
	if s == nil || s.repository == nil {
		return AgentTranscriptListResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_sessions_unavailable", "agent session service is unavailable", "service.agent_session.transcripts", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentTranscriptListResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	if _, err := s.repository.GetAgentSession(ctx, auth.User.ID, sessionID); err != nil {
		return AgentTranscriptListResult{}, err
	}
	entries, err := s.repository.ListRecentTranscriptEntries(ctx, domain.AgentTranscriptListOptions{
		SessionID:     sessionID,
		UserID:        auth.User.ID,
		BeforeEntryID: beforeEntryID,
		Roles:         []domain.AgentTranscriptRole{domain.AgentTranscriptRoleUser, domain.AgentTranscriptRoleAssistant, domain.AgentTranscriptRoleTool, domain.AgentTranscriptRoleSystem},
		Limit:         limit,
	})
	if err != nil {
		return AgentTranscriptListResult{}, err
	}
	responses := make([]AgentTranscriptEntryResponse, 0, len(entries))
	for _, entry := range entries {
		if domain.IsProactiveTranscriptEntry(entry) {
			continue
		}
		responses = append(responses, AgentTranscriptEntryResponse{
			ID:        entry.ID,
			TurnID:    entry.TurnID,
			Role:      string(entry.Role),
			Content:   entry.Content,
			CreatedAt: formatOptionalTime(&entry.CreatedAt),
		})
	}
	return AgentTranscriptListResult{Entries: responses}, nil
}
func (s *AgentSessionService) ListRunsByTurn(ctx context.Context, auth CurrentAuth, turnID int64) (AgentRunListResult, error) {
	if s == nil || s.repository == nil {
		return AgentRunListResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_runs_unavailable", "agent run service is unavailable", "service.agent_session.runs", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentRunListResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	if turnID < 1 {
		return AgentRunListResult{}, fmt.Errorf("%w: turn id is required", domain.ErrInvalidInput)
	}
	runs, err := s.repository.ListAgentRunsByTurn(ctx, auth.User.ID, turnID)
	if err != nil {
		return AgentRunListResult{}, err
	}
	responses := make([]AgentRunResponse, 0, len(runs))
	for _, run := range runs {
		responses = append(responses, agentRunResponse(run, false))
	}
	return AgentRunListResult{Runs: responses}, nil
}
func (s *AgentSessionService) GetRunDetail(ctx context.Context, auth CurrentAuth, runID int64) (AgentRunDetailResult, error) {
	if s == nil || s.repository == nil {
		return AgentRunDetailResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_runs_unavailable", "agent run service is unavailable", "service.agent_session.run_detail", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentRunDetailResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	if runID < 1 {
		return AgentRunDetailResult{}, fmt.Errorf("%w: run id is required", domain.ErrInvalidInput)
	}
	run, err := s.repository.GetAgentRunDetail(ctx, auth.User.ID, runID)
	if err != nil {
		return AgentRunDetailResult{}, err
	}
	return AgentRunDetailResult{Run: agentRunResponse(run, true)}, nil
}
func (s *AgentSessionService) ListPlans(ctx context.Context, auth CurrentAuth, sessionID int64, turnID int64, limit int) (AgentPlanListResult, error) {
	if s == nil || s.repository == nil {
		return AgentPlanListResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_plans_unavailable", "agent plan service is unavailable", "service.agent_session.plans", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentPlanListResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	plans, err := s.repository.ListAgentPlans(ctx, auth.User.ID, sessionID, turnID, limit)
	if err != nil {
		return AgentPlanListResult{}, err
	}
	responses := make([]AgentPlanResponse, 0, len(plans))
	for _, plan := range plans {
		responses = append(responses, agentPlanResponse(plan, false))
	}
	return AgentPlanListResult{Plans: responses}, nil
}
func (s *AgentSessionService) GetPlanDetail(ctx context.Context, auth CurrentAuth, planID int64) (AgentPlanDetailResult, error) {
	if s == nil || s.repository == nil {
		return AgentPlanDetailResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_plans_unavailable", "agent plan service is unavailable", "service.agent_session.plan_detail", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentPlanDetailResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	if planID < 1 {
		return AgentPlanDetailResult{}, fmt.Errorf("%w: plan id is required", domain.ErrInvalidInput)
	}
	plan, err := s.repository.GetAgentPlan(ctx, auth.User.ID, planID)
	if err != nil {
		return AgentPlanDetailResult{}, err
	}
	return AgentPlanDetailResult{Plan: agentPlanResponse(plan, true)}, nil
}
