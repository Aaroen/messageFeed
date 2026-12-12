package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"messagefeed/internal/domain"
)

type fakeApprovalSourceWriter struct {
	created []CreateSourceInput
	updated []UpdateSourceInput
}

func (f *fakeApprovalSourceWriter) CreateSource(_ context.Context, input CreateSourceInput) (domain.Source, error) {
	f.created = append(f.created, input)
	return domain.Source{ID: 42, UserID: input.UserID, Name: input.Name, URL: input.URL, Status: domain.SourceStatusActive}, nil
}

func (f *fakeApprovalSourceWriter) UpdateSource(_ context.Context, input UpdateSourceInput) (domain.Source, error) {
	f.updated = append(f.updated, input)
	status := domain.SourceStatusActive
	if input.Status != nil {
		status = *input.Status
	}
	return domain.Source{ID: input.ID, UserID: input.UserID, Status: status}, nil
}

type fakeApprovalItemWriter struct {
	updates []UpdateItemStateInput
}

func (f *fakeApprovalItemWriter) SetFavorite(_ context.Context, input UpdateItemStateInput) (domain.UserItemState, error) {
	f.updates = append(f.updates, input)
	return domain.UserItemState{UserID: input.UserID, ItemID: input.ItemID, IsFavorite: input.Value}, nil
}

func TestPhase4WriteApprovalsAndMarkdownExport(t *testing.T) {
	now := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)

	t.Run("source_manage creates pending approval and executes only after user approves", func(t *testing.T) {
		repo := newFakeAgentConversationRepository()
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationNow(func() time.Time { return now }),
			WithAgentConversationPublicBaseURL("https://aroen.eu.cc"),
		)
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceManage,
			Arguments: []byte(`{"action":"add","url":"https://go.dev/blog/feed.atom","name":"Go Blog","category":"tech"}`),
		})
		if err != nil {
			t.Fatalf("ExecuteInternalTool error: %v", err)
		}
		if !res.OK || !strings.Contains(res.Content, "https://aroen.eu.cc/agent/approvals/") {
			t.Fatalf("unexpected source_manage result: %+v", res)
		}
		if len(repo.approvals) != 1 {
			t.Fatalf("expected 1 approval created, got %d", len(repo.approvals))
		}
		approval := repo.approvals[0]

		approvalStore := &fakeAgentApprovalStore{approval: approval}
		sourceWriter := &fakeApprovalSourceWriter{}
		itemWriter := &fakeApprovalItemWriter{}
		approvalSvc := NewAgentApprovalService(
			approvalStore,
			WithAgentApprovalNow(func() time.Time { return now }),
			WithAgentApprovalSourceWriter(sourceWriter),
			WithAgentApprovalItemWriter(itemWriter),
		)

		detail, err := approvalSvc.DecideByID(context.Background(), 1, approval.ID, AgentApprovalDecisionInput{
			Decision: string(domain.AgentApprovalDecisionApprove),
		})
		if err != nil {
			t.Fatalf("DecideByID error: %v", err)
		}
		if detail.Metadata["write_execution"] != "succeeded" || len(sourceWriter.created) != 1 {
			t.Fatalf("expected source created on approval, detail=%+v created=%+v", detail, sourceWriter.created)
		}
		if sourceWriter.created[0].URL != "https://go.dev/blog/feed.atom" {
			t.Fatalf("unexpected url: %+v", sourceWriter.created[0])
		}
	})

	t.Run("item_favorite creates pending approval and executes on approve", func(t *testing.T) {
		repo := newFakeAgentConversationRepository()
		svc := NewAgentConversationService(
			repo,
			WithAgentConversationNow(func() time.Time { return now }),
			WithAgentConversationPublicBaseURL("https://aroen.eu.cc"),
		)
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolItemFavorite,
			Arguments: []byte(`{"item_id":99,"favorite":true,"title":"Rust 1.90 发布"}`),
		})
		if err != nil || !res.OK {
			t.Fatalf("item_favorite failed: res=%+v err=%v", res, err)
		}
		approval := repo.approvals[0]
		approvalStore := &fakeAgentApprovalStore{approval: approval}
		itemWriter := &fakeApprovalItemWriter{}
		approvalSvc := NewAgentApprovalService(
			approvalStore,
			WithAgentApprovalNow(func() time.Time { return now }),
			WithAgentApprovalItemWriter(itemWriter),
		)

		detail, err := approvalSvc.DecideByID(context.Background(), 1, approval.ID, AgentApprovalDecisionInput{
			Decision: string(domain.AgentApprovalDecisionApprove),
		})
		if err != nil {
			t.Fatalf("DecideByID error: %v", err)
		}
		if detail.Metadata["write_execution"] != "succeeded" || len(itemWriter.updates) != 1 || itemWriter.updates[0].ItemID != 99 {
			t.Fatalf("unexpected item favorite outcome: detail=%+v updates=%+v", detail, itemWriter.updates)
		}
	})

	t.Run("note_export_markdown generates Obsidian YAML frontmatter and persists artifact", func(t *testing.T) {
		repo := newFakeAgentConversationRepository()
		svc := NewAgentConversationService(repo, WithAgentConversationNow(func() time.Time { return now }))
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:          1,
			ControllerRunID: 12,
			Tool:            PiToolNoteExport,
			Arguments:       []byte(`{"title":"AI 周报归档","summary":"本周核心进展","tags":["ai","digest"],"folder":"AI/Weekly","body_markdown":"## 重点\n- 新模型发布","sources":[{"title":"OpenAI News","url":"https://openai.com/news","source_name":"OpenAI"}]}`),
		})
		if err != nil {
			t.Fatalf("note_export_markdown error: %v", err)
		}
		if !res.OK {
			t.Fatalf("expected OK, got %+v", res)
		}
		if !strings.Contains(res.Content, "---\ntitle: \"AI 周报归档\"") || !strings.Contains(res.Content, "https://openai.com/news") {
			t.Fatalf("unexpected markdown content: %s", res.Content)
		}
		if len(repo.artifacts) != 1 || repo.artifacts[0].ArtifactType != "obsidian_markdown" {
			t.Fatalf("expected persisted artifact, got %+v", repo.artifacts)
		}
	})
}

func TestExecuteItemFavoriteListUsesFavoriteFilter(test *testing.T) {
	var seen ListItemsInput
	svc := &AgentConversationService{
		recentItems: agentItemListRecorder{onList: func(input ListItemsInput) {
			seen = input
		}},
	}
	result, err := svc.executeItemFavoriteApproval(context.Background(), ExecuteInternalToolInput{UserID: 7}, `{"action":"list","limit":5,"offset":3}`)
	if err != nil {
		test.Fatalf("item_favorite list error: %v", err)
	}
	if !result.OK {
		test.Fatalf("expected OK, got %+v", result)
	}
	if seen.IsFavorite == nil || !*seen.IsFavorite {
		test.Fatalf("expected favorites-only filter, got %+v", seen.IsFavorite)
	}
	if seen.UserID != 7 || seen.Limit != 5 || seen.Offset != 3 {
		test.Fatalf("unexpected list input: %+v", seen)
	}
	if !strings.Contains(result.Content, "当前收藏共") {
		test.Fatalf("unexpected content: %s", result.Content)
	}
}

type agentItemListRecorder struct {
	onList func(input ListItemsInput)
}

func (r agentItemListRecorder) ListItems(_ context.Context, input ListItemsInput) (ListItemsResult, error) {
	if r.onList != nil {
		r.onList(input)
	}
	return ListItemsResult{
		Items:  []domain.Item{{ID: 11, Title: "收藏的文章", SourceName: "示例来源", URL: "https://example.com/a"}},
		Total:  1,
		Limit:  input.Limit,
		Offset: input.Offset,
	}, nil
}

func TestNormalizeProactiveSkillNameAcceptsCustomSlug(test *testing.T) {
	cases := map[string]string{
		"intel-triage":   "intel-triage",
		"daily-digest":   "daily-digest",
		"":               "proactive-watch",
		"Bad Name":       "proactive-watch",
		"custom-watch-2": "custom-watch-2",
	}
	for input, want := range cases {
		if got := normalizeProactiveSkillName(input, domain.AgentProactiveRuleTypeTopicWatch); got != want {
			test.Fatalf("normalizeProactiveSkillName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestIsPrimaryAgentSessionMarksPrimarySession(test *testing.T) {
	primary := domain.AgentSession{ID: 82, UserID: 1, ChannelSessionKey: primaryAgentSessionKey(1), Title: "主会话"}
	if !isPrimaryAgentSession(primary) {
		test.Fatalf("expected primary session to be detected")
	}
	manual := domain.AgentSession{ID: 30, UserID: 1, ChannelSessionKey: "web:user:1:assistant"}
	if isPrimaryAgentSession(manual) {
		test.Fatalf("expected manual session not to be primary")
	}
	otherUser := domain.AgentSession{ID: 5, UserID: 2, ChannelSessionKey: "primary:user:1"}
	if isPrimaryAgentSession(otherUser) {
		test.Fatalf("primary key of a different user must not mark this session primary")
	}
}
