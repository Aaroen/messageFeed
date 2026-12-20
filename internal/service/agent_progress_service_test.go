package service

import (
	"context"
	"messagefeed/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestAgentSessionServiceGetProgressAggregatesPlanRunsAndScheduledTasks(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	plan := domain.AgentPlan{
		ID:                 10,
		UserID:             1,
		SessionID:          2,
		TurnID:             3,
		ControllerRunID:    4,
		Status:             domain.AgentPlanStatusExecuting,
		Summary:            "执行定时摘要",
		ConfirmationPolicy: "auto",
		UpdatedAt:          now,
		Metadata: domain.AgentJSON{
			"permission_governance": domain.AgentJSON{"has_external_access": true, "requires_confirmation": false},
			"budget_governance":     domain.AgentJSON{"status": "within_budget", "tool_calls": 1, "tool_call_budget": 8, "external_calls": 1, "external_call_budget": 4},
			"result_quality":        domain.AgentJSON{"status": "passed", "score": 0.9, "evidence_completeness": 1.0, "goal_coverage": 1.0},
			"cost_summary":          domain.AgentJSON{"tool_calls": 1, "external_calls": 1, "estimated_tokens": 12, "retry_count": 0, "notification_count": 1, "scheduled_task_count": 0},
			"deployment_acceptance": domain.AgentJSON{"status": "ready", "checks": []any{domain.AgentJSON{"key": "web_entry", "status": "ready"}}},
			"runtime_observability": domain.AgentJSON{"status": "executing", "summary": "status executing, failed steps 0, recoveries 0, quality 0.90"},
			"handoff":               domain.AgentJSON{"status": "not_required", "next_action": "无需人工接管"},
		},
		Steps: []domain.AgentPlanStep{
			{ID: 11, PlanID: 10, StepOrder: 1, Status: domain.AgentPlanStepStatusCompleted, CapabilityKey: "web.search", Title: "搜索网页", OutputSummary: "已搜索", UpdatedAt: now},
		},
	}
	run := domain.AgentRun{
		ID:        4,
		SessionID: 2,
		TurnID:    3,
		Role:      domain.AgentRunRoleController,
		Status:    domain.AgentRunStatusRunning,
		ModelKey:  "model-a",
		StartedAt: now,
		CreatedAt: now,
		UpdatedAt: now,
		Observations: []domain.AgentObservation{
			{ID: 21, RunID: 4, CapabilityKey: "web.search", OutputSummary: "2 条结果", Status: "succeeded", CreatedAt: now},
		},
	}
	task := domain.AgentScheduledTask{
		ID:                  30,
		UserID:              1,
		SessionID:           2,
		TurnID:              3,
		PlanID:              10,
		SourceRunID:         4,
		Status:              domain.AgentScheduledTaskStatusQueued,
		TaskType:            "digest",
		Goal:                "汇总 AI 新闻",
		ScheduledAt:         now.Add(time.Hour),
		AllowedCapabilities: []string{"web.search"},
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	repository := &fakeAgentProgressRepository{plan: plan, runs: []domain.AgentRun{run}, tasks: []domain.AgentScheduledTask{task}}
	service := NewAgentSessionService(repository, WithAgentSessionNow(func() time.Time { return now }))

	result, err := service.GetProgress(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}, AgentProgressQuery{PlanID: 10})
	if err != nil {
		t.Fatalf("GetProgress() error = %v", err)
	}
	progress := result.Progress
	if progress.SubjectType != "plan" || progress.SubjectID != 10 {
		t.Fatalf("subject = %s/%d, want plan/10", progress.SubjectType, progress.SubjectID)
	}
	if progress.Plan == nil || progress.Plan.ID != 10 {
		t.Fatalf("plan = %#v", progress.Plan)
	}
	if len(progress.Runs) != 1 || len(progress.Runs[0].Observations) != 1 {
		t.Fatalf("runs = %#v", progress.Runs)
	}
	if len(progress.ScheduledTasks) != 1 || progress.ScheduledTasks[0].ID != 30 {
		t.Fatalf("scheduled tasks = %#v", progress.ScheduledTasks)
	}
	if len(progress.Phases) < 4 {
		t.Fatalf("phases = %#v", progress.Phases)
	}
	if !fakeProgressPhaseExists(progress.Phases, "permission") || !fakeProgressPhaseExists(progress.Phases, "budget") || !fakeProgressPhaseExists(progress.Phases, "quality") || !fakeProgressPhaseExists(progress.Phases, "cost") || !fakeProgressPhaseExists(progress.Phases, "deployment_acceptance") || !fakeProgressPhaseExists(progress.Phases, "cluster_consistency") || !fakeProgressPhaseExists(progress.Phases, "runtime_observability") || !fakeProgressPhaseExists(progress.Phases, "handoff") {
		t.Fatalf("governance phases missing: %#v", progress.Phases)
	}
	if len(progress.RecentEvents) == 0 {
		t.Fatal("recent events should not be empty")
	}
	if progress.Version == 0 || progress.EventCursor == "" || progress.UpdatedAt == "" {
		t.Fatalf("incremental fields missing: %#v", progress)
	}
	foundObservation := false
	for _, event := range progress.RecentEvents {
		if event.Kind == "observation" {
			foundObservation = true
			if event.Title != "能力调用：web.search" || event.Ref != "run:4" {
				t.Fatalf("observation event = %#v", event)
			}
		}
	}
	if !foundObservation {
		t.Fatalf("events = %#v, want observation event", progress.RecentEvents)
	}
	summary := AgentProgressTextSummary(progress)
	if summary == "" || !strings.Contains(summary, "状态：执行中") || !strings.Contains(summary, "质量：") || !strings.Contains(summary, "成本：") || !strings.Contains(summary, "运行观测：") || !strings.Contains(summary, "人工接管：") || !strings.Contains(summary, "进度版本：") {
		t.Fatalf("summary = %q", summary)
	}
}

func TestAgentSessionServiceListTasksCombinesPlansAndScheduledTasks(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	repository := &fakeAgentProgressRepository{
		plans: []domain.AgentPlan{
			{ID: 10, UserID: 1, SessionID: 2, TurnID: 3, Status: domain.AgentPlanStatusCompleted, Goal: "执行 Web 任务", Summary: "已执行", Metadata: domain.AgentJSON{"budget_governance": domain.AgentJSON{"status": "within_budget"}, "cost_summary": domain.AgentJSON{"tool_calls": 1, "external_calls": 1, "estimated_tokens": 20, "retry_count": 1, "notification_count": 1}, "deployment_acceptance": domain.AgentJSON{"status": "ready", "checks": []domain.AgentJSON{{"key": "web_entry", "status": "ready", "summary": "web ready"}}}, "handoff": domain.AgentJSON{"status": "required"}, "admission_policy": domain.AgentJSON{"entry": "web"}}, Steps: []domain.AgentPlanStep{{ID: 11, CapabilityKey: "web.search"}}, CreatedAt: now.Add(-2 * time.Minute), CompletedAt: timePtr(now.Add(-time.Minute)), UpdatedAt: now.Add(-time.Minute)},
		},
		tasks: []domain.AgentScheduledTask{
			{ID: 20, UserID: 1, SessionID: 2, TurnID: 3, PlanID: 10, Status: domain.AgentScheduledTaskStatusSucceeded, TaskType: "digest", Goal: "定时摘要", TargetChannel: domain.AgentProviderWeChatWorkApp, UpdatedAt: now},
		},
		audits: []domain.AgentAuditLog{
			{ID: 30, UserID: 1, EventType: "wechat_work.reply_sent", Status: "succeeded", Metadata: domain.AgentJSON{"message_type": "template_card_with_text", "template_status": "succeeded", "text_status": "succeeded", "progress_url": "https://messagefeed.example/agent/plans/10"}, CreatedAt: now},
			{ID: 31, UserID: 1, EventType: "agent.plan_progress_notification", Status: "succeeded", Metadata: domain.AgentJSON{"progress_url": "https://messagefeed.example/agent/plans/10", "target_channel": "wechat_work", "template_status": "succeeded", "fallback_status": "not_attempted"}, CreatedAt: now.Add(time.Second)},
		},
	}
	service := NewAgentSessionService(repository, WithAgentSessionNow(func() time.Time { return now }))

	result, err := service.ListTasks(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}, 10)
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	if len(result.Tasks) != 2 {
		t.Fatalf("tasks = %#v", result.Tasks)
	}

	// 子域断言拆为顶层函数，避免 gocognit 把内联闭包聚合进本函数。
	subtests := []struct {
		name string
		run  func(t *testing.T, result AgentTaskListResult, repository *fakeAgentProgressRepository)
	}{
		{"task_merge", assertListTasksTaskMerge},
		{"sla_cost_alert", assertListTasksSLACostAlert},
	}
	for _, subtest := range subtests {
		t.Run(subtest.name, func(t *testing.T) {
			subtest.run(t, result, repository)
		})
	}
}

func assertListTasksTaskMerge(t *testing.T, result AgentTaskListResult, _ *fakeAgentProgressRepository) {
	if result.Tasks[0].Kind != "scheduled_task" || result.Tasks[0].ProgressURL != "/agent/plans/10" {
		t.Fatalf("first task = %#v", result.Tasks[0])
	}
	if result.Tasks[1].Kind != "plan" || result.Tasks[1].ProgressURL != "/agent/plans/10" {
		t.Fatalf("second task = %#v", result.Tasks[1])
	}
	if result.Tasks[1].PermissionStatus == "" || result.Tasks[1].BudgetStatus != "within_budget" || result.Tasks[1].NextAction == "" {
		t.Fatalf("second task governance fields = %#v", result.Tasks[1])
	}
}

func assertListTasksSLACostAlert(t *testing.T, result AgentTaskListResult, _ *fakeAgentProgressRepository) {
	if result.SLA.PlanSucceeded != 1 || result.SLA.ScheduledTaskSucceeded != 1 || result.SLA.HandoffCount != 1 || result.SLA.NotificationSentCount != 1 {
		t.Fatalf("sla = %#v", result.SLA)
	}
	if result.Cost.ToolCalls < 1 || result.Cost.ExternalCalls < 1 || result.Cost.EstimatedTokens < 20 || result.Cost.NotificationCount < 1 {
		t.Fatalf("cost = %#v", result.Cost)
	}
	if result.Alerts.Warning < 1 || !stringSliceContains(result.Alerts.Reasons, "handoff_required") {
		t.Fatalf("alerts = %#v", result.Alerts)
	}
	if result.AlertPolicy.Status != "active" || !stringSliceContains(result.AlertPolicy.EnabledReasons, "handoff_required") {
		t.Fatalf("alert policy = %#v", result.AlertPolicy)
	}
	if len(result.CostTrend) != 1 || result.CostTrend[0].ToolCalls != 1 || result.CostTrend[0].NotificationCount < 1 {
		t.Fatalf("cost trend = %#v", result.CostTrend)
	}
}

func TestAgentSessionServiceProgressRejectsUnauthenticatedUser(t *testing.T) {
	service := NewAgentSessionService(&fakeAgentProgressRepository{})

	_, err := service.GetProgress(context.Background(), CurrentAuth{}, AgentProgressQuery{PlanID: 10})
	if err == nil {
		t.Fatal("GetProgress() error = nil, want unauthenticated error")
	}
}

func TestAgentSessionServiceGetTraceBundleFiltersByUserAndPlan(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	repository := &fakeAgentProgressRepository{
		traceEvents: []domain.AgentTraceEvent{
			{ID: 1, RequestID: "req-a", UserID: 1, PlanID: 10, EventKind: domain.AgentTraceEventPlanner, EventName: "planner", Status: domain.AgentTraceEventSucceeded, StartedAt: now, CreatedAt: now},
			{ID: 2, UserID: 2, PlanID: 10, EventKind: domain.AgentTraceEventPlanner, EventName: "cross-user", Status: domain.AgentTraceEventSucceeded, StartedAt: now, CreatedAt: now},
		},
		recallTraces: []domain.AgentRecallTrace{
			{ID: 3, RequestID: "req-a", UserID: 1, PlanID: 10, Mode: domain.AgentFactRecallModeHybrid, Status: domain.AgentRecallTraceSucceeded, FinalHitCount: 2, CreatedAt: now},
			{ID: 4, UserID: 2, PlanID: 10, Mode: domain.AgentFactRecallModeHybrid, Status: domain.AgentRecallTraceSucceeded, CreatedAt: now},
		},
		embeddingTraces: []domain.AgentEmbeddingTrace{
			{ID: 5, UserID: 1, RequestID: "req-a", CanonicalRef: "memory_chunk:1", Status: domain.AgentEmbeddingTraceSucceeded, CreatedAt: now},
			{ID: 6, UserID: 2, RequestID: "req-a", CanonicalRef: "memory_chunk:2", Status: domain.AgentEmbeddingTraceSucceeded, CreatedAt: now},
		},
	}
	service := NewAgentSessionService(repository, WithAgentSessionNow(func() time.Time { return now }))

	result, err := service.GetTraceBundle(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}, AgentTraceQuery{PlanID: 10, RequestID: "req-a", Limit: 50})
	if err != nil {
		t.Fatalf("GetTraceBundle() error = %v", err)
	}
	if result.Query.PlanID != 10 || result.Query.RequestID != "req-a" || result.Query.Limit != 50 {
		t.Fatalf("query = %#v", result.Query)
	}
	if len(result.Events) != 1 || result.Events[0].ID != 1 {
		t.Fatalf("events = %#v", result.Events)
	}
	if len(result.RecallTraces) != 1 || result.RecallTraces[0].ID != 3 {
		t.Fatalf("recall traces = %#v", result.RecallTraces)
	}
	if len(result.EmbeddingTraces) != 1 || result.EmbeddingTraces[0].ID != 5 {
		t.Fatalf("embedding traces = %#v", result.EmbeddingTraces)
	}
}

func TestAgentSessionServiceProgressRejectsCrossUserPlan(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	repository := &fakeAgentProgressRepository{
		enforceUserScope: true,
		plan:             domain.AgentPlan{ID: 10, UserID: 2, TurnID: 3, Status: domain.AgentPlanStatusExecuting, CreatedAt: now, UpdatedAt: now},
	}
	service := NewAgentSessionService(repository)

	_, err := service.GetProgress(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}, AgentProgressQuery{PlanID: 10})
	if err == nil {
		t.Fatal("GetProgress() error = nil, want cross-user rejection")
	}
}

func TestAgentSessionServicePlanDetailRejectsCrossUserPlan(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	repository := &fakeAgentProgressRepository{
		enforceUserScope: true,
		plan:             domain.AgentPlan{ID: 10, UserID: 2, TurnID: 3, Status: domain.AgentPlanStatusExecuting, CreatedAt: now, UpdatedAt: now},
	}
	service := NewAgentSessionService(repository)

	_, err := service.GetPlanDetail(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}, 10)
	if err == nil {
		t.Fatal("GetPlanDetail() error = nil, want cross-user rejection")
	}
}

func TestAgentSessionServiceProgressRejectsCrossUserScheduledTask(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	repository := &fakeAgentProgressRepository{
		enforceUserScope: true,
		tasks:            []domain.AgentScheduledTask{{ID: 20, UserID: 2, PlanID: 10, Status: domain.AgentScheduledTaskStatusRunning, UpdatedAt: now}},
	}
	service := NewAgentSessionService(repository)

	_, err := service.GetProgress(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}, AgentProgressQuery{ScheduledTaskID: 20})
	if err == nil {
		t.Fatal("GetProgress() error = nil, want cross-user scheduled task rejection")
	}
}

func stringSliceContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func fakeProgressPhaseExists(phases []AgentProgressPhaseResponse, key string) bool {
	for _, phase := range phases {
		if phase.Key == key {
			return true
		}
	}
	return false
}

func TestAgentSessionServiceCancelScheduledTaskWritesAuditAndProgressEvent(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	lockedAt := now.Add(-time.Second)
	leaseUntil := now.Add(time.Minute)
	repository := &fakeAgentProgressRepository{
		tasks: []domain.AgentScheduledTask{
			{ID: 20, UserID: 1, SessionID: 2, TurnID: 3, Status: domain.AgentScheduledTaskStatusQueued, Goal: "定时摘要", LockedBy: "worker-1", LockedAt: &lockedAt, LeaseUntil: &leaseUntil, UpdatedAt: now.Add(-time.Minute)},
		},
	}
	service := NewAgentSessionService(repository, WithAgentSessionNow(func() time.Time { return now }))

	result, err := service.CancelScheduledTask(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}, 20)
	if err != nil {
		t.Fatalf("CancelScheduledTask() error = %v", err)
	}
	if result.Task.Status != string(domain.AgentScheduledTaskStatusCanceled) {
		t.Fatalf("task = %#v", result.Task)
	}
	if repository.tasks[0].LockedBy != "" || repository.tasks[0].LockedAt != nil || repository.tasks[0].LeaseUntil != nil {
		t.Fatalf("cancelled task lease = %#v", repository.tasks[0])
	}
	if len(repository.audits) != 1 || repository.audits[0].EventType != "agent.scheduled_task_canceled" {
		t.Fatalf("audits = %#v", repository.audits)
	}
	progress, err := service.GetProgress(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}, AgentProgressQuery{ScheduledTaskID: 20})
	if err != nil {
		t.Fatalf("GetProgress() error = %v", err)
	}
	found := false
	foundAudit := false
	for _, event := range progress.Progress.RecentEvents {
		if event.Kind == "scheduled_task" && event.Status == string(domain.AgentScheduledTaskStatusCanceled) {
			found = true
		}
		if event.Kind == "audit" && event.Source == "user_action" && event.Title == "agent.scheduled_task_canceled" {
			foundAudit = true
		}
	}
	if !found {
		t.Fatalf("events = %#v", progress.Progress.RecentEvents)
	}
	if !foundAudit {
		t.Fatalf("events = %#v, want audit event", progress.Progress.RecentEvents)
	}
}

func TestAgentSessionServiceCallbackReplayAPIsWriteAuditAndGateExecution(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	repository := &fakeAgentProgressRepository{
		enforceUserScope: true,
		plan: domain.AgentPlan{
			ID:         10,
			UserID:     1,
			Status:     domain.AgentPlanStatusApproved,
			ApprovedAt: &now,
		},
	}
	service := NewAgentSessionService(repository, WithAgentSessionNow(func() time.Time { return now }))
	auth := CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}

	requested, err := service.RequestCallbackReplayApproval(context.Background(), auth, AgentCallbackReplayInput{PlanID: 10, CallbackKey: "approval", ReplayEntry: "web.agent.callback.replay.approval", Reason: "验证回调"})
	if err != nil {
		t.Fatalf("RequestCallbackReplayApproval() error = %v", err)
	}
	if requested.ReplayExecution.ApprovalStatus != "approval_required" || requested.ReplayExecution.ExecutionGate == "" || requested.ReplayExecution.IdempotencyKey == "" {
		t.Fatalf("requested = %#v", requested)
	}

	blocked, err := service.ExecuteCallbackReplay(context.Background(), auth, AgentCallbackReplayInput{PlanID: 10, CallbackKey: "approval", ReplayEntry: "web.agent.callback.replay.approval"})
	if err != nil {
		t.Fatalf("ExecuteCallbackReplay() blocked error = %v", err)
	}
	if blocked.ReplayExecution.Status != "blocked" || blocked.ReplayExecution.ApprovalStatus != "approval_required" {
		t.Fatalf("blocked = %#v", blocked)
	}

	approved, err := service.ExecuteCallbackReplay(context.Background(), auth, AgentCallbackReplayInput{PlanID: 10, CallbackKey: "approval", ReplayEntry: "web.agent.callback.replay.approval", Approved: true})
	if err != nil {
		t.Fatalf("ExecuteCallbackReplay() approved error = %v", err)
	}
	if approved.ReplayExecution.Status != "ready" || approved.ReplayExecution.ApprovalStatus != "approved" || approved.ReplayExecution.ExecutionGate != "approved_and_idempotency_verified" {
		t.Fatalf("approved = %#v", approved)
	}
	if !auditEventExists(repository.audits, "agent.callback_replay_requested") ||
		!auditEventExists(repository.audits, "agent.callback_replay_execute_blocked") ||
		!auditEventExists(repository.audits, "agent.callback_replay_execute_requested") {
		t.Fatalf("audits = %#v", repository.audits)
	}

	// 跨用户回放必须被拒绝。
	crossAuth := CurrentAuth{Authenticated: true, User: domain.User{ID: 2}}
	if _, err := service.ExecuteCallbackReplay(context.Background(), crossAuth, AgentCallbackReplayInput{PlanID: 10, CallbackKey: "approval", ReplayEntry: "web.agent.callback.replay.approval", Approved: true}); err == nil {
		t.Fatalf("expected cross-user callback replay to be rejected")
	}

	// 客户端伪造 Approved=true 但服务端计划尚未审批时必须保持 blocked。
	repository.plan = domain.AgentPlan{ID: 10, UserID: 1, Status: domain.AgentPlanStatusAwaitingApproval}
	forged, err := service.ExecuteCallbackReplay(context.Background(), auth, AgentCallbackReplayInput{PlanID: 10, CallbackKey: "approval", ReplayEntry: "web.agent.callback.replay.approval", Approved: true})
	if err != nil {
		t.Fatalf("ExecuteCallbackReplay() forged error = %v", err)
	}
	if forged.ReplayExecution.Status == "ready" || forged.ReplayExecution.ApprovalStatus == "approved" {
		t.Fatalf("client-forged approval must not pass, got %#v", forged)
	}
}

type fakeAgentProgressRepository struct {
	plan             domain.AgentPlan
	plans            []domain.AgentPlan
	runs             []domain.AgentRun
	tasks            []domain.AgentScheduledTask
	audits           []domain.AgentAuditLog
	traceEvents      []domain.AgentTraceEvent
	recallTraces     []domain.AgentRecallTrace
	embeddingTraces  []domain.AgentEmbeddingTrace
	enforceUserScope bool
}

func (r *fakeAgentProgressRepository) ListAgentSessions(context.Context, int64) ([]domain.AgentSession, error) {
	return nil, nil
}

func (r *fakeAgentProgressRepository) GetAgentSession(context.Context, int64, int64) (domain.AgentSession, error) {
	return domain.AgentSession{}, domain.ErrNotFound
}

func (r *fakeAgentProgressRepository) CreateAgentSession(context.Context, domain.AgentSession) (domain.AgentSession, error) {
	return domain.AgentSession{}, nil
}

func (r *fakeAgentProgressRepository) ListExternalAccounts(context.Context, int64) ([]domain.ExternalAccount, error) {
	return nil, nil
}

func (r *fakeAgentProgressRepository) GetExternalAccount(context.Context, int64, int64) (domain.ExternalAccount, error) {
	return domain.ExternalAccount{}, domain.ErrNotFound
}

func (r *fakeAgentProgressRepository) SetExternalAccountActiveSession(context.Context, int64, int64, int64) (domain.ExternalAccount, error) {
	return domain.ExternalAccount{}, nil
}

func (r *fakeAgentProgressRepository) GetAgentSessionStats(context.Context, int64, int64) (domain.AgentSessionStats, error) {
	return domain.AgentSessionStats{}, nil
}

func (r *fakeAgentProgressRepository) ClearAgentSessionContext(context.Context, int64, int64, time.Time) (domain.AgentSessionStats, error) {
	return domain.AgentSessionStats{}, nil
}

func (r *fakeAgentProgressRepository) RebuildAgentSessionContext(context.Context, int64, int64, time.Time) (domain.AgentSessionStats, error) {
	return domain.AgentSessionStats{}, nil
}

func (r *fakeAgentProgressRepository) DeleteAgentSession(context.Context, int64, int64) error {
	return nil
}

func (r *fakeAgentProgressRepository) ListRecentTranscriptEntries(context.Context, domain.AgentTranscriptListOptions) ([]domain.AgentTranscriptEntry, error) {
	return nil, nil
}

func (r *fakeAgentProgressRepository) ListAgentRunsByTurn(_ context.Context, userID int64, turnID int64) ([]domain.AgentRun, error) {
	runs := make([]domain.AgentRun, 0)
	for _, run := range r.runs {
		if run.TurnID == turnID {
			runs = append(runs, run)
		}
	}
	return runs, nil
}

func (r *fakeAgentProgressRepository) GetAgentRunDetail(_ context.Context, userID int64, runID int64) (domain.AgentRun, error) {
	for _, run := range r.runs {
		if run.ID == runID {
			return run, nil
		}
	}
	return domain.AgentRun{}, domain.ErrNotFound
}

func (r *fakeAgentProgressRepository) ListAgentPlans(_ context.Context, userID int64, _ int64, turnID int64, _ int) ([]domain.AgentPlan, error) {
	if turnID == 0 && len(r.plans) > 0 {
		plans := make([]domain.AgentPlan, 0, len(r.plans))
		for _, plan := range r.plans {
			if !r.enforceUserScope || plan.UserID == userID {
				plans = append(plans, plan)
			}
		}
		return plans, nil
	}
	if r.plan.TurnID == turnID {
		if r.enforceUserScope && r.plan.UserID != userID {
			return nil, nil
		}
		return []domain.AgentPlan{r.plan}, nil
	}
	return nil, nil
}

func (r *fakeAgentProgressRepository) GetAgentPlan(_ context.Context, userID int64, planID int64) (domain.AgentPlan, error) {
	if r.plan.ID == planID {
		if r.enforceUserScope && r.plan.UserID != userID {
			return domain.AgentPlan{}, domain.ErrNotFound
		}
		return r.plan, nil
	}
	return domain.AgentPlan{}, domain.ErrNotFound
}

func (r *fakeAgentProgressRepository) GetAgentScheduledTask(_ context.Context, userID int64, taskID int64) (domain.AgentScheduledTask, error) {
	for _, task := range r.tasks {
		if task.ID == taskID {
			if r.enforceUserScope && task.UserID != userID {
				return domain.AgentScheduledTask{}, domain.ErrNotFound
			}
			return task, nil
		}
	}
	return domain.AgentScheduledTask{}, domain.ErrNotFound
}

func (r *fakeAgentProgressRepository) ListAgentScheduledTasks(_ context.Context, options domain.AgentScheduledTaskListOptions) ([]domain.AgentScheduledTask, error) {
	tasks := make([]domain.AgentScheduledTask, 0, len(r.tasks))
	for _, task := range r.tasks {
		if !r.enforceUserScope || task.UserID == options.UserID {
			tasks = append(tasks, task)
		}
	}
	return tasks, nil
}

func (r *fakeAgentProgressRepository) UpdateAgentScheduledTask(_ context.Context, task domain.AgentScheduledTask) (domain.AgentScheduledTask, error) {
	for index, existing := range r.tasks {
		if existing.ID == task.ID && existing.UserID == task.UserID {
			r.tasks[index] = task
			return task, nil
		}
	}
	return domain.AgentScheduledTask{}, domain.ErrNotFound
}

func (r *fakeAgentProgressRepository) CreateAuditLog(_ context.Context, log domain.AgentAuditLog) (domain.AgentAuditLog, error) {
	log.ID = int64(len(r.audits) + 1)
	r.audits = append(r.audits, log)
	return log, nil
}

func (r *fakeAgentProgressRepository) ListAgentScheduledTasksByRefs(_ context.Context, _ int64, planID int64, turnID int64, runID int64, _ int) ([]domain.AgentScheduledTask, error) {
	tasks := make([]domain.AgentScheduledTask, 0)
	for _, task := range r.tasks {
		if (planID > 0 && task.PlanID == planID) || (turnID > 0 && task.TurnID == turnID) || (runID > 0 && task.SourceRunID == runID) {
			tasks = append(tasks, task)
		}
	}
	return tasks, nil
}

func (r *fakeAgentProgressRepository) ListAuditLogsByRefs(_ context.Context, options domain.AgentAuditLogListOptions) ([]domain.AgentAuditLog, error) {
	logs := make([]domain.AgentAuditLog, 0)
	for _, log := range r.audits {
		if options.UserID > 0 && log.UserID != options.UserID {
			continue
		}
		if options.SessionID > 0 && log.SessionID != options.SessionID {
			continue
		}
		if options.TurnID > 0 && log.TurnID != options.TurnID {
			continue
		}
		logs = append(logs, log)
	}
	return logs, nil
}

func (r *fakeAgentProgressRepository) ListAgentMemoryCandidates(context.Context, int64, domain.AgentMemoryCandidateStatus, int) ([]domain.AgentMemoryCandidate, error) {
	return nil, nil
}

func (r *fakeAgentProgressRepository) UpdateAgentMemoryCandidateStatus(context.Context, int64, int64, domain.AgentMemoryCandidateStatus, string, time.Time) (domain.AgentMemoryCandidate, error) {
	return domain.AgentMemoryCandidate{}, nil
}

func (r *fakeAgentProgressRepository) ApplyAgentMemoryCandidate(context.Context, int64, int64, time.Time) (domain.AgentMemoryBlock, error) {
	return domain.AgentMemoryBlock{}, nil
}

func (r *fakeAgentProgressRepository) ListAgentMemoryBlocks(_ context.Context, _ domain.AgentMemoryBlockQueryOptions) ([]domain.AgentMemoryBlock, error) {
	return nil, nil
}

func (r *fakeAgentProgressRepository) ListAgentTraceEvents(_ context.Context, options domain.AgentTraceEventListOptions) ([]domain.AgentTraceEvent, error) {
	events := make([]domain.AgentTraceEvent, 0, len(r.traceEvents))
	for _, event := range r.traceEvents {
		if options.UserID > 0 && event.UserID != options.UserID {
			continue
		}
		if strings.TrimSpace(options.RequestID) != "" && event.RequestID != strings.TrimSpace(options.RequestID) {
			continue
		}
		if options.TurnID > 0 && event.TurnID != options.TurnID {
			continue
		}
		if options.RunID > 0 && event.RunID != options.RunID && event.ParentRunID != options.RunID {
			continue
		}
		if options.PlanID > 0 && event.PlanID != options.PlanID {
			continue
		}
		events = append(events, event)
	}
	return events, nil
}

func (r *fakeAgentProgressRepository) ListAgentRecallTraces(_ context.Context, options domain.AgentRecallTraceListOptions) ([]domain.AgentRecallTrace, error) {
	traces := make([]domain.AgentRecallTrace, 0, len(r.recallTraces))
	for _, trace := range r.recallTraces {
		if options.UserID > 0 && trace.UserID != options.UserID {
			continue
		}
		if strings.TrimSpace(options.RequestID) != "" && trace.RequestID != strings.TrimSpace(options.RequestID) {
			continue
		}
		if options.TurnID > 0 && trace.TurnID != options.TurnID {
			continue
		}
		if options.RunID > 0 && trace.RunID != options.RunID {
			continue
		}
		if options.PlanID > 0 && trace.PlanID != options.PlanID {
			continue
		}
		traces = append(traces, trace)
	}
	return traces, nil
}

func (r *fakeAgentProgressRepository) ListAgentEmbeddingTraces(_ context.Context, options domain.AgentEmbeddingTraceListOptions) ([]domain.AgentEmbeddingTrace, error) {
	traces := make([]domain.AgentEmbeddingTrace, 0, len(r.embeddingTraces))
	for _, trace := range r.embeddingTraces {
		if options.UserID > 0 && trace.UserID != options.UserID {
			continue
		}
		if strings.TrimSpace(options.RequestID) != "" && trace.RequestID != strings.TrimSpace(options.RequestID) {
			continue
		}
		if strings.TrimSpace(options.JobID) != "" && trace.JobID != strings.TrimSpace(options.JobID) {
			continue
		}
		traces = append(traces, trace)
	}
	return traces, nil
}
