package service

import (
	"context"
	"messagefeed/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestAgentApprovalServiceGetAndApprove(t *testing.T) {
	now := time.Date(2026, 6, 23, 12, 0, 0, 0, time.UTC)
	planID := int64(22)
	store := fakeAgentApprovalStore{
		approval: domain.AgentApproval{
			ID:                9,
			PlanID:            &planID,
			UserID:            1,
			ApprovalTokenHash: hashSecret("token"),
			Channel:           "web",
			Status:            domain.AgentApprovalStatusPending,
			ExpiresAt:         now.Add(time.Hour),
			Metadata:          domain.AgentJSON{"summary": "调整通知配置"},
		},
	}
	service := NewAgentApprovalService(&store, WithAgentApprovalNow(func() time.Time { return now }))

	detail, err := service.Get(context.Background(), 1, "token")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if detail.Status != "pending" {
		t.Fatalf("Status = %q, want pending", detail.Status)
	}

	decided, err := service.Decide(context.Background(), 1, "token", AgentApprovalDecisionInput{Decision: "approve"})
	if err != nil {
		t.Fatalf("Decide() error = %v", err)
	}
	if decided.Status != "approved" {
		t.Fatalf("Decide status = %q, want approved", decided.Status)
	}
	if store.planID != planID || store.plan != domain.AgentPlanStatusApproved {
		t.Fatalf("plan status = (%d, %q), want (%d, approved)", store.planID, store.plan, planID)
	}
}

func TestAgentApprovalServiceMarksExpiredDetail(t *testing.T) {
	now := time.Date(2026, 6, 23, 12, 0, 0, 0, time.UTC)
	store := fakeAgentApprovalStore{
		approval: domain.AgentApproval{
			ID:                10,
			UserID:            1,
			ApprovalTokenHash: hashSecret("expired"),
			Channel:           "web",
			Status:            domain.AgentApprovalStatusPending,
			ExpiresAt:         now.Add(-time.Minute),
		},
	}
	service := NewAgentApprovalService(&store, WithAgentApprovalNow(func() time.Time { return now }))

	detail, err := service.Get(context.Background(), 1, "expired")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if detail.Status != "expired" {
		t.Fatalf("Status = %q, want expired", detail.Status)
	}
}

func TestAgentApprovalServiceDecideByIDRecordsAudit(t *testing.T) {
	now := time.Date(2026, 6, 23, 12, 0, 0, 0, time.UTC)
	planID := int64(22)
	store := fakeAgentApprovalStore{
		approval: domain.AgentApproval{
			ID:        9,
			PlanID:    &planID,
			UserID:    1,
			Channel:   "web",
			Status:    domain.AgentApprovalStatusPending,
			ExpiresAt: now.Add(time.Hour),
			RequestID: "request-1",
			TraceID:   "trace-1",
		},
	}
	service := NewAgentApprovalService(&store, WithAgentApprovalNow(func() time.Time { return now }))

	decided, err := service.DecideByID(context.Background(), 1, 9, AgentApprovalDecisionInput{Decision: "reject"})
	if err != nil {
		t.Fatalf("DecideByID() error = %v", err)
	}
	if decided.Status != "rejected" || store.plan != domain.AgentPlanStatusRejected {
		t.Fatalf("decision = %#v, plan = %q", decided, store.plan)
	}
	if len(store.audits) != 1 || store.audits[0].EventType != "agent.approval_decided" || store.audits[0].Status != "rejected" {
		t.Fatalf("audits = %#v", store.audits)
	}
}

type fakeAgentApprovalStore struct {
	approval domain.AgentApproval
	planID   int64
	plan     domain.AgentPlanStatus
	audits   []domain.AgentAuditLog
}

func (s *fakeAgentApprovalStore) GetByTokenHash(ctx context.Context, userID int64, tokenHash string) (domain.AgentApproval, error) {
	if s.approval.UserID != userID || s.approval.ApprovalTokenHash != tokenHash {
		return domain.AgentApproval{}, domain.ErrNotFound
	}
	return s.approval, nil
}

func (s *fakeAgentApprovalStore) GetByID(ctx context.Context, userID int64, approvalID int64) (domain.AgentApproval, error) {
	if s.approval.UserID != userID || s.approval.ID != approvalID {
		return domain.AgentApproval{}, domain.ErrNotFound
	}
	return s.approval, nil
}

func (s *fakeAgentApprovalStore) Decide(ctx context.Context, userID int64, tokenHash string, status domain.AgentApprovalStatus, now time.Time) (domain.AgentApproval, error) {
	if s.approval.UserID != userID ||
		s.approval.ApprovalTokenHash != tokenHash ||
		s.approval.Status != domain.AgentApprovalStatusPending ||
		!now.Before(s.approval.ExpiresAt) {
		return domain.AgentApproval{}, domain.ErrNotFound
	}
	s.approval.Status = status
	s.approval.DecidedAt = &now
	return s.approval, nil
}

func (s *fakeAgentApprovalStore) DecideByID(ctx context.Context, userID int64, approvalID int64, status domain.AgentApprovalStatus, now time.Time) (domain.AgentApproval, error) {
	if s.approval.UserID != userID ||
		s.approval.ID != approvalID ||
		s.approval.Status != domain.AgentApprovalStatusPending ||
		!now.Before(s.approval.ExpiresAt) {
		return domain.AgentApproval{}, domain.ErrNotFound
	}
	s.approval.Status = status
	s.approval.DecidedAt = &now
	return s.approval, nil
}

func (s *fakeAgentApprovalStore) UpdateAgentPlanStatusForApproval(_ context.Context, userID int64, planID int64, status domain.AgentPlanStatus, _ time.Time) error {
	if s.approval.UserID != userID || s.approval.PlanID == nil || *s.approval.PlanID != planID {
		return domain.ErrNotFound
	}
	s.planID = planID
	s.plan = status
	return nil
}

func (s *fakeAgentApprovalStore) CreateAuditLog(_ context.Context, log domain.AgentAuditLog) (domain.AgentAuditLog, error) {
	log.ID = int64(len(s.audits) + 1)
	s.audits = append(s.audits, log)
	return log, nil
}

func (s *fakeAgentApprovalStore) SaveXApprovalOutcome(_ context.Context, approval domain.AgentApproval) error {
	s.approval.Metadata = cloneApprovalMetadata(approval.Metadata)
	return nil
}

type fakeConflictApprovalSourceWriter struct {
	sources      []domain.Source
	createErr    error
	updatedInput UpdateSourceInput
	updateCalls  int
}

func (f *fakeConflictApprovalSourceWriter) CreateSource(_ context.Context, input CreateSourceInput) (domain.Source, error) {
	if f.createErr != nil {
		return domain.Source{}, f.createErr
	}
	return domain.Source{ID: 99, UserID: input.UserID, Name: input.Name, URL: input.URL, Tags: input.Tags, Status: domain.SourceStatusActive}, nil
}

func (f *fakeConflictApprovalSourceWriter) ListSources(_ context.Context, _ int64) ([]domain.Source, error) {
	return f.sources, nil
}

func (f *fakeConflictApprovalSourceWriter) UpdateSource(_ context.Context, input UpdateSourceInput) (domain.Source, error) {
	f.updateCalls++
	f.updatedInput = input
	for i := range f.sources {
		if f.sources[i].ID == input.ID {
			if input.Status != nil {
				f.sources[i].Status = *input.Status
			}
			if input.Tags != nil {
				f.sources[i].Tags = append([]string(nil), (*input.Tags)...)
			}
			return f.sources[i], nil
		}
	}
	return domain.Source{}, domain.ErrNotFound
}

func TestAgentApprovalServiceAddSourceConflictReactivatesAndMergesCategory(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	normURL, _, err := NormalizeSourceURL("https://sspai.com/feed")
	if err != nil {
		t.Fatalf("NormalizeSourceURL() error = %v", err)
	}
	store := &fakeAgentApprovalStore{
		approval: domain.AgentApproval{
			ID:                42,
			UserID:            7,
			ApprovalTokenHash: hashSecret("tok-conflict"),
			Channel:           "web",
			Status:            domain.AgentApprovalStatusPending,
			ExpiresAt:         now.Add(15 * time.Minute),
			Metadata: domain.AgentJSON{
				"write_action": "source.manage_subscription",
				"action":       "add",
				"name":         "少数派",
				"url":          "https://sspai.com/feed",
				"category":     "数字生活",
			},
		},
	}
	writer := &fakeConflictApprovalSourceWriter{
		createErr: domain.ErrConflict,
		sources: []domain.Source{
			{
				ID:            14,
				UserID:        7,
				Name:          "少数派",
				URL:           "https://sspai.com/feed",
				NormalizedURL: normURL,
				Status:        domain.SourceStatusInactive,
				Tags:          []string{"科技"},
			},
		},
	}
	svc := NewAgentApprovalService(store, WithAgentApprovalNow(func() time.Time { return now }), WithAgentApprovalSourceWriter(writer))

	detail, err := svc.Decide(context.Background(), 7, "tok-conflict", AgentApprovalDecisionInput{Decision: "approve"})
	if err != nil {
		t.Fatalf("Decide() error = %v", err)
	}
	if detail.Metadata["write_execution"] != "succeeded" {
		t.Fatalf("write_execution = %v, want succeeded (msg=%v)", detail.Metadata["write_execution"], detail.Metadata["write_message"])
	}
	if writer.updateCalls != 1 {
		t.Fatalf("updateCalls = %d, want 1", writer.updateCalls)
	}
	if writer.sources[0].Status != domain.SourceStatusActive {
		t.Fatalf("source status = %q, want active", writer.sources[0].Status)
	}
	msg, _ := detail.Metadata["write_message"].(string)
	if !strings.Contains(msg, "重新启用") || !strings.Contains(msg, "数字生活") {
		t.Fatalf("write_message = %q, want reactivation + category merge message", msg)
	}
}

func TestAgentApprovalServiceAddSourceConflictAlreadyActiveIsIdempotent(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	normURL, _, _ := NormalizeSourceURL("https://sspai.com/feed")
	store := &fakeAgentApprovalStore{
		approval: domain.AgentApproval{
			ID:                43,
			UserID:            7,
			ApprovalTokenHash: hashSecret("tok-active"),
			Channel:           "web",
			Status:            domain.AgentApprovalStatusPending,
			ExpiresAt:         now.Add(15 * time.Minute),
			Metadata: domain.AgentJSON{
				"write_action": "source.manage_subscription",
				"action":       "add",
				"name":         "少数派",
				"url":          "https://sspai.com/feed",
				"category":     "数字生活",
			},
		},
	}
	writer := &fakeConflictApprovalSourceWriter{
		createErr: domain.ErrConflict,
		sources: []domain.Source{
			{
				ID:            14,
				UserID:        7,
				Name:          "少数派",
				URL:           "https://sspai.com/feed",
				NormalizedURL: normURL,
				Status:        domain.SourceStatusActive,
				Tags:          []string{"数字生活"},
			},
		},
	}
	svc := NewAgentApprovalService(store, WithAgentApprovalNow(func() time.Time { return now }), WithAgentApprovalSourceWriter(writer))

	detail, err := svc.Decide(context.Background(), 7, "tok-active", AgentApprovalDecisionInput{Decision: "approve"})
	if err != nil {
		t.Fatalf("Decide() error = %v", err)
	}
	if detail.Metadata["write_execution"] != "succeeded" {
		t.Fatalf("write_execution = %v, want succeeded", detail.Metadata["write_execution"])
	}
	if writer.updateCalls != 0 {
		t.Fatalf("updateCalls = %d, want 0", writer.updateCalls)
	}
}

func TestAgentApprovalServiceWriteMessagesHideDatabaseIDs(t *testing.T) {
	now := time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC)
	normURL, _, err := NormalizeSourceURL("https://deepseek.example/feed")
	if err != nil {
		t.Fatalf("NormalizeSourceURL() error = %v", err)
	}

	for _, scenario := range []struct {
		name           string
		metadata       domain.AgentJSON
		wantMessage    string
		withItemWriter bool
	}{
		{
			name: "add source",
			metadata: domain.AgentJSON{
				"write_action": "source.manage_subscription",
				"action":       "add",
				"name":         "DeepSeek 镜像",
				"url":          "https://deepseek.example/feed",
			},
			wantMessage: "已新增订阅源「DeepSeek 镜像」",
		},
		{
			name: "enable source",
			metadata: domain.AgentJSON{
				"write_action": "source.manage_subscription",
				"action":       "enable",
				"source_id":    int64(14),
			},
			wantMessage: "已更新订阅源「DeepSeek 镜像」状态为 active",
		},
		{
			name: "update source",
			metadata: domain.AgentJSON{
				"write_action": "source.manage_subscription",
				"action":       "update",
				"source_id":    int64(14),
				"name":         "DeepSeek 镜像",
			},
			wantMessage: "已更新订阅源「DeepSeek 镜像」",
		},
		{
			name: "delete source",
			metadata: domain.AgentJSON{
				"write_action": "source.manage_subscription",
				"action":       "delete",
				"source_id":    int64(14),
			},
			wantMessage: "已停用订阅源「DeepSeek 镜像」，历史条目保留",
		},
		{
			name: "favorite item",
			metadata: domain.AgentJSON{
				"write_action": "item.set_favorite",
				"item_id":      int64(77),
				"favorite":     true,
			},
			wantMessage:    "文章收藏状态已更新为 true",
			withItemWriter: true,
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			store := &fakeAgentApprovalStore{
				approval: domain.AgentApproval{
					ID:                51,
					UserID:            7,
					ApprovalTokenHash: hashSecret("tok"),
					Channel:           "web",
					Status:            domain.AgentApprovalStatusPending,
					ExpiresAt:         now.Add(15 * time.Minute),
					Metadata:          scenario.metadata,
				},
			}
			writer := &fakeConflictApprovalSourceWriter{
				sources: []domain.Source{
					{
						ID:            14,
						UserID:        7,
						Name:          "DeepSeek 镜像",
						URL:           "https://deepseek.example/feed",
						NormalizedURL: normURL,
						Status:        domain.SourceStatusActive,
					},
				},
			}
			options := []AgentApprovalServiceOption{
				WithAgentApprovalNow(func() time.Time { return now }),
				WithAgentApprovalSourceWriter(writer),
			}
			if scenario.withItemWriter {
				options = append(options, WithAgentApprovalItemWriter(&fakeApprovalItemWriter{}))
			}
			svc := NewAgentApprovalService(store, options...)
			detail, err := svc.Decide(context.Background(), 7, "tok", AgentApprovalDecisionInput{Decision: "approve"})
			if err != nil {
				t.Fatalf("Decide() error = %v", err)
			}
			message, _ := detail.Metadata["write_message"].(string)
			if strings.Contains(message, "#") {
				t.Fatalf("write_message = %q, must not expose database id", message)
			}
			if message != scenario.wantMessage {
				t.Fatalf("write_message = %q, want %q", message, scenario.wantMessage)
			}
		})
	}
}

func TestAgentApprovalServiceResolvedSourceMessagesHideDatabaseIDs(t *testing.T) {
	now := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)
	normURL, _, err := NormalizeSourceURL("https://deepseek.example/feed")
	if err != nil {
		t.Fatalf("NormalizeSourceURL() error = %v", err)
	}
	for _, scenario := range []struct {
		name        string
		status      domain.SourceStatus
		tags        []string
		wantMessage string
	}{
		{
			name:        "reactivate and merge category",
			status:      domain.SourceStatusInactive,
			tags:        []string{"资讯"},
			wantMessage: "订阅源「DeepSeek 镜像」已存在，已重新启用并补充分类「AI」",
		},
		{
			name:        "reactivate only",
			status:      domain.SourceStatusInactive,
			tags:        []string{"AI"},
			wantMessage: "订阅源「DeepSeek 镜像」已存在，已重新启用",
		},
		{
			name:        "merge category only",
			status:      domain.SourceStatusActive,
			tags:        []string{"资讯"},
			wantMessage: "订阅源「DeepSeek 镜像」已存在，已补充分类「AI」",
		},
		{
			name:        "already subscribed",
			status:      domain.SourceStatusActive,
			tags:        []string{"AI"},
			wantMessage: "订阅源「DeepSeek 镜像」已在订阅列表中",
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			store := &fakeAgentApprovalStore{
				approval: domain.AgentApproval{
					ID:                52,
					UserID:            7,
					ApprovalTokenHash: hashSecret("tok-conflict-message"),
					Channel:           "web",
					Status:            domain.AgentApprovalStatusPending,
					ExpiresAt:         now.Add(15 * time.Minute),
					Metadata: domain.AgentJSON{
						"write_action": "source.manage_subscription",
						"action":       "add",
						"name":         "DeepSeek 镜像",
						"url":          "https://deepseek.example/feed",
						"category":     "AI",
					},
				},
			}
			writer := &fakeConflictApprovalSourceWriter{
				createErr: domain.ErrConflict,
				sources: []domain.Source{
					{
						ID:            14,
						UserID:        7,
						Name:          "DeepSeek 镜像",
						URL:           "https://deepseek.example/feed",
						NormalizedURL: normURL,
						Status:        scenario.status,
						Tags:          scenario.tags,
					},
				},
			}
			svc := NewAgentApprovalService(
				store,
				WithAgentApprovalNow(func() time.Time { return now }),
				WithAgentApprovalSourceWriter(writer),
			)
			detail, err := svc.Decide(context.Background(), 7, "tok-conflict-message", AgentApprovalDecisionInput{Decision: "approve"})
			if err != nil {
				t.Fatalf("Decide() error = %v", err)
			}
			message, _ := detail.Metadata["write_message"].(string)
			if strings.Contains(message, "#") {
				t.Fatalf("write_message = %q, must not expose database id", message)
			}
			if message != scenario.wantMessage {
				t.Fatalf("write_message = %q, want %q", message, scenario.wantMessage)
			}
		})
	}
}
