package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
)

type fakeMaintenanceRepo struct {
	*fakeAgentConversationRepository
	primarySessions []domain.AgentSession
	blocks          []domain.AgentMemoryBlock
	candidates      []domain.AgentMemoryCandidate
	revokedIDs      []int64
	appliedIDs      []int64
	expiredIDs      []int64
	nextBlockID     int64
}

func (f *fakeMaintenanceRepo) ListPrimaryAgentSessions(_ context.Context, afterID int64, limit int) ([]domain.AgentSession, error) {
	if limit < 1 {
		limit = 20
	}
	out := make([]domain.AgentSession, 0, len(f.primarySessions))
	for _, session := range f.primarySessions {
		if session.ID <= afterID {
			continue
		}
		out = append(out, session)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (f *fakeMaintenanceRepo) ListAgentMemoryBlocks(_ context.Context, opts domain.AgentMemoryBlockQueryOptions) ([]domain.AgentMemoryBlock, error) {
	out := make([]domain.AgentMemoryBlock, 0, len(f.blocks))
	for _, b := range f.blocks {
		if b.UserID != opts.UserID {
			continue
		}
		if len(opts.Statuses) > 0 && b.Status != opts.Statuses[0] {
			continue
		}
		out = append(out, b)
	}
	return out, nil
}

func (f *fakeMaintenanceRepo) RevokeAgentMemoryBlock(_ context.Context, _ int64, blockID int64, now time.Time) (domain.AgentMemoryBlock, error) {
	for i := range f.blocks {
		if f.blocks[i].ID == blockID {
			f.blocks[i].Status = domain.AgentMemoryBlockRevoked
			f.blocks[i].UpdatedAt = now
			f.revokedIDs = append(f.revokedIDs, blockID)
			return f.blocks[i], nil
		}
	}
	return domain.AgentMemoryBlock{}, domain.ErrNotFound
}

func (f *fakeMaintenanceRepo) ListAgentMemoryCandidates(_ context.Context, userID int64, status domain.AgentMemoryCandidateStatus, _ int) ([]domain.AgentMemoryCandidate, error) {
	var out []domain.AgentMemoryCandidate
	for _, c := range f.candidates {
		if c.UserID == userID && c.Status == status {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeMaintenanceRepo) ApplyAgentMemoryCandidate(_ context.Context, userID int64, candidateID int64, now time.Time) (domain.AgentMemoryBlock, error) {
	for i := range f.candidates {
		if f.candidates[i].ID == candidateID {
			f.candidates[i].Status = domain.AgentMemoryCandidateApplied
			f.appliedIDs = append(f.appliedIDs, candidateID)
			f.nextBlockID++
			b := domain.AgentMemoryBlock{
				ID:         f.nextBlockID,
				UserID:     userID,
				Content:    f.candidates[i].CandidateText,
				Importance: f.candidates[i].Importance,
				Status:     domain.AgentMemoryBlockActive,
				CreatedAt:  now,
				UpdatedAt:  now,
			}
			f.blocks = append(f.blocks, b)
			return b, nil
		}
	}
	return domain.AgentMemoryBlock{}, domain.ErrNotFound
}

func (f *fakeMaintenanceRepo) UpdateAgentMemoryCandidateStatus(_ context.Context, _ int64, candidateID int64, status domain.AgentMemoryCandidateStatus, _ string, now time.Time) (domain.AgentMemoryCandidate, error) {
	for i := range f.candidates {
		if f.candidates[i].ID == candidateID {
			f.candidates[i].Status = status
			f.candidates[i].UpdatedAt = now
			if status == domain.AgentMemoryCandidateExpired {
				f.expiredIDs = append(f.expiredIDs, candidateID)
			}
			return f.candidates[i], nil
		}
	}
	return domain.AgentMemoryCandidate{}, domain.ErrNotFound
}

func TestConsolidateUserMemoryAndMaintenance(t *testing.T) {
	now := time.Date(2026, 12, 19, 3, 35, 0, 0, time.FixedZone("CST", 8*3600)).UTC()
	var seenCompactReq AgentPiCompactRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sessions/compact" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&seenCompactReq); err != nil {
			t.Fatalf("decode compact req: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(AgentPiCompactResult{
			Status:          "compacted",
			FileBytesBefore: 4000000,
			FileBytesAfter:  300000,
			TokensBefore:    220000,
			TokensAfter:     28000,
		})
	}))
	defer srv.Close()

	repo := &fakeMaintenanceRepo{
		fakeAgentConversationRepository: newFakeAgentConversationRepository(),
		nextBlockID:                     100,
		primarySessions: []domain.AgentSession{
			{ID: 1, UserID: 1, ChannelSessionKey: "primary:user:1"},
		},
		blocks: []domain.AgentMemoryBlock{
			{ID: 1, UserID: 1, Content: "推送渠道改为个人微信，不回退 Slack。", Importance: 80, Status: domain.AgentMemoryBlockActive, UpdatedAt: now.Add(-48 * time.Hour)},
			{ID: 2, UserID: 1, Content: "推送渠道改为个人微信不回退Slack", Importance: 95, Status: domain.AgentMemoryBlockActive, UpdatedAt: now.Add(-24 * time.Hour)},
		},
		candidates: []domain.AgentMemoryCandidate{
			{ID: 11, UserID: 1, CandidateText: "日报中不要展示数据库内部编号", RiskLevel: domain.AgentMemoryRiskLow, Confidence: 0.92, Importance: 85, Status: domain.AgentMemoryCandidatePending, CreatedAt: now.Add(-time.Hour)},
			{ID: 12, UserID: 1, CandidateText: "临时问了一句天气", RiskLevel: domain.AgentMemoryRiskLow, Confidence: 0.5, Importance: 30, Status: domain.AgentMemoryCandidatePending, CreatedAt: now.Add(-15 * 24 * time.Hour)},
		},
	}
	store := newAgentLLMConfigMemoryStore()
	store.configs[1] = proactiveLLMConfig(t, "secret", "sk-key", "https://llm.example.com/v1")
	ledger := &fakeLLMUsageLedger{}
	runtime := NewAgentLLMRuntime(store, WithAgentLLMRuntimeSecret("secret"), WithAgentLLMRuntimeAllowPrivateBaseURL(true), WithAgentLLMRuntimeUsageLedger(ledger))
	llmFake := &fakeAgentConversationLLM{response: llm.ChatResponse{Content: `{"revoke_ids":[],"reason":"none"}`}}

	svc := NewAgentConversationService(
		repo,
		WithAgentConversationLLM(llmFake),
		WithAgentConversationPiEngine("pi", NewAgentPiClient(AgentPiClientOptions{BaseURL: srv.URL, Timeout: 5 * time.Second}), runtime),
	)
	svc.now = func() time.Time { return now }

	res, err := svc.RunAgentMaintenanceOnce(context.Background(), AgentMaintenanceInput{})
	if err != nil {
		t.Fatalf("RunAgentMaintenanceOnce error: %v", err)
	}
	if res.Mode != "daily" || res.CompactedSessions != 1 || res.RevokedBlocks != 1 || res.PromotedCandidates != 1 || res.ExpiredCandidates != 1 {
		t.Fatalf("unexpected maintenance result: %+v", res)
	}
	if seenCompactReq.SessionKey != "primary:user:1" || seenCompactReq.MinTokens != maintenanceDailyMinTokens {
		t.Fatalf("unexpected compact request: %+v", seenCompactReq)
	}
	if len(repo.revokedIDs) != 1 || repo.revokedIDs[0] != 1 {
		t.Fatalf("expected lower-importance duplicate block 1 revoked, got %v", repo.revokedIDs)
	}
	if len(repo.appliedIDs) != 1 || repo.appliedIDs[0] != 11 {
		t.Fatalf("expected candidate 11 applied, got %v", repo.appliedIDs)
	}
	if len(repo.expiredIDs) != 1 || repo.expiredIDs[0] != 12 {
		t.Fatalf("expected stale candidate 12 expired, got %v", repo.expiredIDs)
	}
	var compactEntry *domain.LLMUsageLedgerEntry
	for i := range ledger.entries {
		if ledger.entries[i].Source == "compaction" {
			compactEntry = &ledger.entries[i]
			break
		}
	}
	if compactEntry == nil {
		t.Fatalf("compaction usage entry missing: %+v", ledger.entries)
	}
	if compactEntry.UserID != 1 || compactEntry.SessionID != 1 || compactEntry.TotalTokens != 0 || compactEntry.CostTotal != 0 || compactEntry.InputTokens != 0 || compactEntry.OutputTokens != 0 {
		t.Fatalf("compaction usage entry = %+v", *compactEntry)
	}
}
