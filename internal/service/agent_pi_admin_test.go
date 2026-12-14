package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"messagefeed/internal/domain"
)

type fakeAgentSourceManager struct {
	sources       []domain.Source
	listErr       error
	fetchErr      error
	fetchResult   FetchSourceResult
	bulkResult    FetchSourcesResult
	testResult    SourceURLTestResult
	testErr       error
	fetchedIDs    []int64
	bulkCalls     int
	testURLInputs []SourceURLTestInput
}

func (f *fakeAgentSourceManager) ListSources(_ context.Context, _ int64) ([]domain.Source, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.sources, nil
}

func (f *fakeAgentSourceManager) TriggerFetch(_ context.Context, input FetchSourceInput) (FetchSourceResult, error) {
	f.fetchedIDs = append(f.fetchedIDs, input.ID)
	if f.fetchErr != nil {
		return FetchSourceResult{}, f.fetchErr
	}
	result := f.fetchResult
	result.Source = domain.Source{ID: input.ID}
	return result, nil
}

func (f *fakeAgentSourceManager) FetchActiveSources(_ context.Context, _ FetchActiveSourcesInput) (FetchSourcesResult, error) {
	f.bulkCalls++
	if f.fetchErr != nil {
		return FetchSourcesResult{}, f.fetchErr
	}
	return f.bulkResult, nil
}

func (f *fakeAgentSourceManager) TestSourceURL(_ context.Context, input SourceURLTestInput) (SourceURLTestResult, error) {
	f.testURLInputs = append(f.testURLInputs, input)
	if f.testErr != nil {
		return SourceURLTestResult{}, f.testErr
	}
	return f.testResult, nil
}

type fakeMcpApplier struct {
	inputs []McpApplyInput
	result McpApplyResult
	err    error
}

func (f *fakeMcpApplier) ApplyMCPChange(_ context.Context, input McpApplyInput) (McpApplyResult, error) {
	f.inputs = append(f.inputs, input)
	if f.err != nil {
		return McpApplyResult{}, f.err
	}
	return f.result, nil
}

func newAdminTestService(t *testing.T, manager AgentSourceManager) (*AgentConversationService, *fakeAgentConversationRepository) {
	t.Helper()
	repo := newFakeAgentConversationRepository()
	opts := []AgentConversationServiceOption{
		WithAgentConversationPublicBaseURL("https://aroen.eu.cc"),
		WithAgentConversationOwnerChecker(func(context.Context, int64) (bool, error) { return true, nil }),
	}
	if manager != nil {
		opts = append(opts, WithAgentConversationSourceManager(manager))
	}
	return NewAgentConversationService(repo, opts...), repo
}

func TestSourceRefreshCooldownAndExecution(t *testing.T) {
	now := time.Date(2026, 1, 8, 10, 0, 0, 0, time.UTC)
	manager := &fakeAgentSourceManager{
		sources: []domain.Source{
			{ID: 7, Name: "Go Blog", Status: domain.SourceStatusActive, Tags: []string{"tech"}},
			{ID: 8, Name: "Rust Blog", Status: domain.SourceStatusActive, Tags: []string{"tech"}},
			{ID: 9, Name: "归档源", Status: domain.SourceStatusInactive, Tags: []string{"tech"}},
		},
		fetchResult: FetchSourceResult{ItemCount: 5, CreatedCount: 3, UpdatedCount: 2},
		bulkResult:  FetchSourcesResult{RequestedCount: 2, SuccessCount: 2},
	}
	repo := newFakeAgentConversationRepository()
	svc := NewAgentConversationService(
		repo,
		WithAgentConversationNow(func() time.Time { return now }),
		WithAgentConversationSourceManager(manager),
	)

	t.Run("single source fetch then cooldown", func(t *testing.T) {
		args := []byte(`{"scope":"source","source_id":7}`)
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceRefresh,
			Arguments: args,
		})
		if err != nil || !res.OK {
			t.Fatalf("first refresh failed: res=%+v err=%v", res, err)
		}
		if len(manager.fetchedIDs) != 1 || manager.fetchedIDs[0] != 7 {
			t.Fatalf("expected source 7 fetched, got %+v", manager.fetchedIDs)
		}
		if !strings.Contains(res.Content, "新增 3 条") {
			t.Fatalf("unexpected content: %s", res.Content)
		}

		again, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceRefresh,
			Arguments: args,
		})
		if err != nil || !again.OK {
			t.Fatalf("second refresh failed: res=%+v err=%v", again, err)
		}
		if len(manager.fetchedIDs) != 1 {
			t.Fatalf("cooldown should skip upstream fetch, got %+v", manager.fetchedIDs)
		}
		if !strings.Contains(again.Content, "冷却中") {
			t.Fatalf("expected cooldown notice, got %s", again.Content)
		}

		now = now.Add(2 * time.Minute)
		third, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceRefresh,
			Arguments: args,
		})
		if err != nil || !third.OK {
			t.Fatalf("third refresh failed: res=%+v err=%v", third, err)
		}
		if len(manager.fetchedIDs) != 2 {
			t.Fatalf("cooldown expired, expected second fetch, got %+v", manager.fetchedIDs)
		}
	})

	t.Run("bulk fetch uses longer cooldown", func(t *testing.T) {
		manager.bulkCalls = 0
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceRefresh,
			Arguments: []byte(`{"scope":"all"}`),
		})
		if err != nil || !res.OK {
			t.Fatalf("bulk refresh failed: res=%+v err=%v", res, err)
		}
		if manager.bulkCalls != 1 {
			t.Fatalf("expected one bulk call, got %d", manager.bulkCalls)
		}
		now = now.Add(3 * time.Minute)
		blocked, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceRefresh,
			Arguments: []byte(`{"scope":"all"}`),
		})
		if err != nil || !blocked.OK {
			t.Fatalf("bulk refresh failed: res=%+v err=%v", blocked, err)
		}
		if manager.bulkCalls != 1 {
			t.Fatalf("bulk cooldown should block second call, got %d", manager.bulkCalls)
		}
		if !strings.Contains(blocked.Content, "冷却中") {
			t.Fatalf("expected cooldown notice, got %s", blocked.Content)
		}
	})

	t.Run("category scope skips inactive sources and unknown category fails", func(t *testing.T) {
		manager.fetchedIDs = nil
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceRefresh,
			Arguments: []byte(`{"scope":"category","category":"tech"}`),
		})
		if err != nil || !res.OK {
			t.Fatalf("category refresh failed: res=%+v err=%v", res, err)
		}
		if len(manager.fetchedIDs) != 2 {
			t.Fatalf("category scope should skip inactive sources, got %+v", manager.fetchedIDs)
		}
		bad, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceRefresh,
			Arguments: []byte(`{"scope":"category","category":"finance"}`),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if bad.OK || !strings.Contains(bad.Content, "finance") {
			t.Fatalf("expected category miss failure, got %+v", bad)
		}
	})
}

func TestSourceManageTestUpdateDelete(t *testing.T) {
	now := time.Date(2026, 2, 3, 9, 0, 0, 0, time.UTC)

	t.Run("test action probes without approval", func(t *testing.T) {
		manager := &fakeAgentSourceManager{
			testResult: SourceURLTestResult{
				URL:           "https://go.dev/blog/feed.atom",
				Status:        200,
				ContentType:   "application/atom+xml",
				FeedDetected:  true,
				HealthStatus:  domain.SourceCatalogHealthHealthy,
				HealthMessage: "可正常解析",
				NormalizedURL: "https://go.dev/blog/feed.atom",
			},
		}
		svc, repo := newAdminTestService(t, manager)
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceManage,
			Arguments: []byte(`{"action":"test","url":"https://go.dev/blog/feed.atom"}`),
		})
		if err != nil || !res.OK {
			t.Fatalf("source test failed: res=%+v err=%v", res, err)
		}
		if len(repo.approvals) != 0 {
			t.Fatalf("test action must not create approval, got %d", len(repo.approvals))
		}
		if len(manager.testURLInputs) != 1 || manager.testURLInputs[0].URL != "https://go.dev/blog/feed.atom" {
			t.Fatalf("unexpected probe input: %+v", manager.testURLInputs)
		}
		if !strings.Contains(res.Content, "已识别为可解析订阅源") {
			t.Fatalf("unexpected content: %s", res.Content)
		}
	})

	t.Run("update action creates approval and applies fields", func(t *testing.T) {
		svc, repo := newAdminTestService(t, &fakeAgentSourceManager{})
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceManage,
			Arguments: []byte(`{"action":"update","source_id":11,"name":"新名称","category":"ai","fetch_interval_seconds":1800,"enabled":false}`),
		})
		if err != nil || !res.OK {
			t.Fatalf("update approval failed: res=%+v err=%v", res, err)
		}
		if len(repo.approvals) != 1 {
			t.Fatalf("expected 1 approval, got %d", len(repo.approvals))
		}
		approval := repo.approvals[0]
		if approval.Metadata["action"] != "update" || metadataInt64(approval.Metadata, "source_id") != 11 {
			t.Fatalf("unexpected metadata: %+v", approval.Metadata)
		}
		if metadataInt64(approval.Metadata, "fetch_interval_seconds") != 1800 {
			t.Fatalf("interval not recorded: %+v", approval.Metadata)
		}
		if enabled, ok := approval.Metadata["enabled"].(bool); !ok || enabled {
			t.Fatalf("enabled not recorded: %+v", approval.Metadata)
		}

		writer := &fakeApprovalSourceWriter{}
		approvalSvc := NewAgentApprovalService(
			&fakeAgentApprovalStore{approval: approval},
			WithAgentApprovalNow(func() time.Time { return now }),
			WithAgentApprovalSourceWriter(writer),
			WithAgentApprovalOwnerChecker(func(context.Context, int64) (bool, error) { return true, nil }),
		)
		detail, err := approvalSvc.DecideByID(context.Background(), 1, approval.ID, AgentApprovalDecisionInput{
			Decision: string(domain.AgentApprovalDecisionApprove),
		})
		if err != nil {
			t.Fatalf("DecideByID error: %v", err)
		}
		if detail.Metadata["write_execution"] != "succeeded" || len(writer.updated) != 1 {
			t.Fatalf("expected update applied, detail=%+v updated=%+v", detail, writer.updated)
		}
		update := writer.updated[0]
		if update.ID != 11 || update.Name == nil || *update.Name != "新名称" {
			t.Fatalf("unexpected update input: %+v", update)
		}
		if update.FetchIntervalSeconds == nil || *update.FetchIntervalSeconds != 1800 {
			t.Fatalf("interval not applied: %+v", update)
		}
		if update.Status == nil || *update.Status != domain.SourceStatusInactive {
			t.Fatalf("enabled=false should map to inactive: %+v", update)
		}
		if update.Tags == nil || len(*update.Tags) != 1 || (*update.Tags)[0] != "ai" {
			t.Fatalf("category not applied: %+v", update)
		}
	})

	t.Run("update without any field fails fast", func(t *testing.T) {
		svc, repo := newAdminTestService(t, &fakeAgentSourceManager{})
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceManage,
			Arguments: []byte(`{"action":"update","source_id":11}`),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.OK || len(repo.approvals) != 0 {
			t.Fatalf("expected failure without approval, got %+v approvals=%d", res, len(repo.approvals))
		}
	})

	t.Run("delete action deactivates source after approval", func(t *testing.T) {
		svc, repo := newAdminTestService(t, &fakeAgentSourceManager{})
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolSourceManage,
			Arguments: []byte(`{"action":"delete","source_id":21,"name":"旧源"}`),
		})
		if err != nil || !res.OK {
			t.Fatalf("delete approval failed: res=%+v err=%v", res, err)
		}
		approval := repo.approvals[0]
		writer := &fakeApprovalSourceWriter{}
		approvalSvc := NewAgentApprovalService(
			&fakeAgentApprovalStore{approval: approval},
			WithAgentApprovalNow(func() time.Time { return now }),
			WithAgentApprovalSourceWriter(writer),
		)
		detail, err := approvalSvc.DecideByID(context.Background(), 1, approval.ID, AgentApprovalDecisionInput{
			Decision: string(domain.AgentApprovalDecisionApprove),
		})
		if err != nil {
			t.Fatalf("DecideByID error: %v", err)
		}
		if detail.Metadata["write_execution"] != "succeeded" {
			t.Fatalf("expected success, got %+v", detail.Metadata)
		}
		if len(writer.updated) != 1 || writer.updated[0].Status == nil || *writer.updated[0].Status != domain.SourceStatusInactive {
			t.Fatalf("delete should deactivate source, got %+v", writer.updated)
		}
		if len(writer.created) != 0 {
			t.Fatalf("delete must not create source, got %+v", writer.created)
		}
	})
}

func TestMcpManageApprovalAndApply(t *testing.T) {
	now := time.Date(2026, 3, 4, 8, 30, 0, 0, time.UTC)

	t.Run("add masks secrets in approval metadata", func(t *testing.T) {
		svc, repo := newAdminTestService(t, &fakeAgentSourceManager{})
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolMCPManage,
			Arguments: []byte(`{"action":"add","name":"exa","url":"https://mcp.exa.ai/mcp","env":{"EXA_API_KEY":"sk-real"},"headers":{"Authorization":"Bearer sk-real"},"description":"搜索"}`),
		})
		if err != nil || !res.OK {
			t.Fatalf("mcp add failed: res=%+v err=%v", res, err)
		}
		if len(repo.approvals) != 1 {
			t.Fatalf("expected 1 approval, got %d", len(repo.approvals))
		}
		approval := repo.approvals[0]
		if approval.Metadata["write_action"] != "mcp.manage" || approval.Metadata["action"] != "add" {
			t.Fatalf("unexpected metadata: %+v", approval.Metadata)
		}
		preview, _ := approval.Metadata["server_preview"].(string)
		if strings.Contains(preview, "sk-real") {
			t.Fatalf("secret leaked in preview: %s", preview)
		}
		if !strings.Contains(preview, "EXA_API_KEY") || !strings.Contains(preview, "Authorization") {
			t.Fatalf("preview should list env and header keys: %s", preview)
		}
		server, ok := approval.Metadata["server"].(map[string]any)
		if !ok {
			payload, marshalErr := json.Marshal(approval.Metadata["server"])
			if marshalErr != nil {
				t.Fatalf("server metadata not serializable: %v", marshalErr)
			}
			if err := json.Unmarshal(payload, &server); err != nil {
				t.Fatalf("server metadata not an object: %v", err)
			}
		}
		if server["url"] != "https://mcp.exa.ai/mcp" {
			t.Fatalf("server url missing: %+v", server)
		}
	})

	t.Run("approve writes config through applier", func(t *testing.T) {
		svc, repo := newAdminTestService(t, &fakeAgentSourceManager{})
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolMCPManage,
			Arguments: []byte(`{"action":"add","name":"exa","url":"https://mcp.exa.ai/mcp"}`),
		})
		if err != nil || !res.OK {
			t.Fatalf("mcp add failed: res=%+v err=%v", res, err)
		}
		applier := &fakeMcpApplier{result: McpApplyResult{Action: "add", Name: "exa", Servers: []string{"exa"}}}
		approvalSvc := NewAgentApprovalService(
			&fakeAgentApprovalStore{approval: repo.approvals[0]},
			WithAgentApprovalNow(func() time.Time { return now }),
			WithAgentApprovalMCPApplier(applier),
			WithAgentApprovalOwnerChecker(func(context.Context, int64) (bool, error) { return true, nil }),
		)
		detail, err := approvalSvc.DecideByID(context.Background(), 1, repo.approvals[0].ID, AgentApprovalDecisionInput{
			Decision: string(domain.AgentApprovalDecisionApprove),
		})
		if err != nil {
			t.Fatalf("DecideByID error: %v", err)
		}
		if detail.Metadata["write_execution"] != "succeeded" {
			t.Fatalf("expected success, got %+v", detail.Metadata)
		}
		if len(applier.inputs) != 1 {
			t.Fatalf("expected 1 apply call, got %d", len(applier.inputs))
		}
		applied := applier.inputs[0]
		if applied.Action != "add" || applied.Name != "exa" || applied.Server == nil || applied.Server.URL != "https://mcp.exa.ai/mcp" {
			t.Fatalf("unexpected apply input: %+v", applied)
		}
	})

	t.Run("toggle requires enabled and records approval", func(t *testing.T) {
		svc, repo := newAdminTestService(t, &fakeAgentSourceManager{})
		bad, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolMCPManage,
			Arguments: []byte(`{"action":"toggle","name":"exa"}`),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if bad.OK || len(repo.approvals) != 0 {
			t.Fatalf("toggle without enabled must fail, got %+v", bad)
		}
		ok, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolMCPManage,
			Arguments: []byte(`{"action":"toggle","name":"exa","enabled":false}`),
		})
		if err != nil || !ok.OK {
			t.Fatalf("toggle failed: res=%+v err=%v", ok, err)
		}
		if enabled, present := repo.approvals[0].Metadata["enabled"].(bool); !present || enabled {
			t.Fatalf("enabled not recorded: %+v", repo.approvals[0].Metadata)
		}
	})

	t.Run("invalid server name is rejected", func(t *testing.T) {
		svc, repo := newAdminTestService(t, &fakeAgentSourceManager{})
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolMCPManage,
			Arguments: []byte(`{"action":"add","name":"bad name!","url":"https://example.com/mcp"}`),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.OK || len(repo.approvals) != 0 {
			t.Fatalf("invalid name must be rejected, got %+v", res)
		}
	})

	t.Run("list reads config through pi client", func(t *testing.T) {
		var receivedToken string
		var mu sync.Mutex
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/healthz":
				w.WriteHeader(http.StatusOK)
				return
			case "/v1/admin/mcp":
				mu.Lock()
				receivedToken = r.Header.Get("X-Internal-Agent-Token")
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(McpConfigSummary{
					Enabled:    true,
					ConfigPath: "/data/messagefeed/pi-mcp/mcp.json",
					Exists:     true,
					Servers: []McpServerSummary{
						{Name: "exa", Enabled: true, Transport: "http", Target: "https://mcp.exa.ai/mcp", EnvKeys: []string{"EXA_API_KEY"}},
					},
				})
				return
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		client := NewAgentPiClient(AgentPiClientOptions{BaseURL: server.URL, InternalToken: "secret-token"})
		repo := newFakeAgentConversationRepository()
		svc := NewAgentConversationService(repo, WithAgentConversationPiEngine("pi", client, nil), WithAgentConversationOwnerChecker(func(context.Context, int64) (bool, error) { return true, nil }))
		res, err := svc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
			UserID:    1,
			Tool:      PiToolMCPManage,
			Arguments: []byte(`{"action":"list"}`),
		})
		if err != nil || !res.OK {
			t.Fatalf("mcp list failed: res=%+v err=%v", res, err)
		}
		mu.Lock()
		token := receivedToken
		mu.Unlock()
		if token != "secret-token" {
			t.Fatalf("internal token not sent, got %q", token)
		}
		if !strings.Contains(res.Content, "exa") || !strings.Contains(res.Content, "EXA_API_KEY") {
			t.Fatalf("unexpected content: %s", res.Content)
		}
		if len(repo.approvals) != 0 {
			t.Fatalf("list must not create approval, got %d", len(repo.approvals))
		}
	})
}

func TestAgentPiClientApplyMCPChange(t *testing.T) {
	var payload McpApplyInput
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(http.StatusOK)
			return
		case "/v1/admin/mcp/apply":
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(McpApplyResult{Action: payload.Action, Name: payload.Name, Servers: []string{payload.Name}, BackupPath: "/data/messagefeed/pi-mcp/mcp.1.bak.json"})
			return
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := NewAgentPiClient(AgentPiClientOptions{BaseURL: server.URL, InternalToken: "tok"})
	result, err := client.ApplyMCPChange(context.Background(), McpApplyInput{
		Action: "add",
		Name:   "exa",
		Server: &McpServerPayload{URL: "https://mcp.exa.ai/mcp"},
	})
	if err != nil {
		t.Fatalf("ApplyMCPChange error: %v", err)
	}
	if result.Action != "add" || result.Name != "exa" || len(result.Servers) != 1 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if payload.Server == nil || payload.Server.URL != "https://mcp.exa.ai/mcp" {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

func TestResolveRefreshSources(t *testing.T) {
	sources := []domain.Source{
		{ID: 1, Name: "Go Blog", Status: domain.SourceStatusActive, Tags: []string{"tech"}},
		{ID: 2, Name: "Rust Blog", Status: domain.SourceStatusInactive, Tags: []string{"tech"}},
	}
	t.Run("source by name fuzzy match", func(t *testing.T) {
		matched, err := resolveRefreshSources(sources, sourceRefreshArgs{Scope: "source", SourceName: "go"})
		if err != nil || len(matched) != 1 || matched[0].ID != 1 {
			t.Fatalf("unexpected match: %+v err=%v", matched, err)
		}
	})
	t.Run("all keeps only active sources", func(t *testing.T) {
		matched, err := resolveRefreshSources(sources, sourceRefreshArgs{Scope: "all"})
		if err != nil || len(matched) != 1 || matched[0].ID != 1 {
			t.Fatalf("unexpected match: %+v err=%v", matched, err)
		}
	})
	t.Run("unknown scope fails", func(t *testing.T) {
		if _, err := resolveRefreshSources(sources, sourceRefreshArgs{Scope: "planet"}); err == nil {
			t.Fatal("expected error for unknown scope")
		}
	})
}
