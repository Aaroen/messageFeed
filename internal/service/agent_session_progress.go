package service

import (
	"context"
	"fmt"
	"messagefeed/internal/domain"
	"messagefeed/internal/observability"
	"sort"
	"strings"
	"time"
)

func (s *AgentSessionService) RequestCallbackReplayApproval(ctx context.Context, auth CurrentAuth, input AgentCallbackReplayInput) (AgentCallbackReplayAPIResult, error) {
	if s == nil || s.repository == nil {
		return AgentCallbackReplayAPIResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_callback_replay_unavailable", "agent callback replay service is unavailable", "service.agent_session.callback_replay.request", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentCallbackReplayAPIResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	callbackKey := strings.TrimSpace(input.CallbackKey)
	if callbackKey == "" {
		callbackKey = "wechat_approval_callback"
	}
	replayEntry := strings.TrimSpace(input.ReplayEntry)
	if replayEntry == "" {
		replayEntry = "web.agent.callback.replay." + callbackKey
	}
	execution := AgentCallbackReplayExecutionResponse{
		Status:          "approval_required",
		Summary:         fmt.Sprintf("callback replay request for %s requires approval", callbackKey),
		RequestEntry:    "/api/v1/agent/callback-replay/requests",
		ExecuteEntry:    "/api/v1/agent/callback-replay/execute",
		ApprovalStatus:  "approval_required",
		ExecutionGate:   "blocked_until_approved",
		IdempotencyKey:  callbackReplayIdempotencyKey(auth.User.ID, input.PlanID, callbackKey, replayEntry),
		AuditEvent:      "agent.callback_replay_requested",
		FailureFallback: "manual_review_without_replay",
	}
	execution.Checks = callbackReplayExecutionChecks(execution)
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    auth.User.ID,
		EventType: execution.AuditEvent,
		Status:    execution.Status,
		Message:   execution.Summary,
		Metadata: domain.AgentJSON{
			"plan_id":         input.PlanID,
			"callback_key":    callbackKey,
			"replay_entry":    replayEntry,
			"reason":          strings.TrimSpace(input.Reason),
			"idempotency_key": execution.IdempotencyKey,
			"execution_gate":  execution.ExecutionGate,
		},
		CreatedAt: s.now().UTC(),
	})
	return AgentCallbackReplayAPIResult{ReplayExecution: execution, AuditEvent: execution.AuditEvent}, nil
}
func (s *AgentSessionService) ExecuteCallbackReplay(ctx context.Context, auth CurrentAuth, input AgentCallbackReplayInput) (AgentCallbackReplayAPIResult, error) {
	if s == nil || s.repository == nil {
		return AgentCallbackReplayAPIResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_callback_replay_unavailable", "agent callback replay service is unavailable", "service.agent_session.callback_replay.execute", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentCallbackReplayAPIResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	callbackKey := strings.TrimSpace(input.CallbackKey)
	if callbackKey == "" {
		callbackKey = "wechat_approval_callback"
	}
	replayEntry := strings.TrimSpace(input.ReplayEntry)
	if replayEntry == "" {
		replayEntry = "web.agent.callback.replay." + callbackKey
	}
	status := "blocked"
	approvalStatus := "approval_required"
	executionGate := "blocked_until_approved"
	auditEvent := "agent.callback_replay_execute_blocked"
	summary := fmt.Sprintf("callback replay execution for %s is blocked until approval", callbackKey)
	planApproved := false
	if input.PlanID > 0 {
		plan, planErr := s.repository.GetAgentPlan(ctx, auth.User.ID, input.PlanID)
		if planErr != nil {
			return AgentCallbackReplayAPIResult{}, planErr
		}
		if plan.UserID != auth.User.ID {
			return AgentCallbackReplayAPIResult{}, domain.NewAppError(domain.ErrorKindForbidden, "agent_callback_replay_plan_forbidden", "callback replay plan does not belong to current user", "service.agent_session.callback_replay.execute", false, nil)
		}
		planApproved = callbackReplayPlanApproved(plan)
	}
	if input.Approved && planApproved {
		status = "ready"
		approvalStatus = "approved"
		executionGate = "approved_and_idempotency_verified"
		auditEvent = "agent.callback_replay_execute_requested"
		summary = fmt.Sprintf("callback replay execution for %s passed execution gate", callbackKey)
	}
	execution := AgentCallbackReplayExecutionResponse{
		Status:          status,
		Summary:         summary,
		RequestEntry:    "/api/v1/agent/callback-replay/requests",
		ExecuteEntry:    "/api/v1/agent/callback-replay/execute",
		ApprovalStatus:  approvalStatus,
		ExecutionGate:   executionGate,
		IdempotencyKey:  callbackReplayIdempotencyKey(auth.User.ID, input.PlanID, callbackKey, replayEntry),
		AuditEvent:      auditEvent,
		FailureFallback: "manual_review_without_replay",
	}
	execution.Checks = callbackReplayExecutionChecks(execution)
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    auth.User.ID,
		EventType: auditEvent,
		Status:    status,
		Message:   summary,
		Metadata: domain.AgentJSON{
			"plan_id":         input.PlanID,
			"callback_key":    callbackKey,
			"replay_entry":    replayEntry,
			"approved":        input.Approved,
			"idempotency_key": execution.IdempotencyKey,
			"execution_gate":  execution.ExecutionGate,
			"fallback":        execution.FailureFallback,
		},
		CreatedAt: s.now().UTC(),
	})
	return AgentCallbackReplayAPIResult{ReplayExecution: execution, AuditEvent: auditEvent}, nil
}
func callbackReplayPlanApproved(plan domain.AgentPlan) bool {
	if plan.ApprovedAt != nil {
		return true
	}
	switch plan.Status {
	case domain.AgentPlanStatusApproved, domain.AgentPlanStatusExecuting, domain.AgentPlanStatusCompleted:
		return true
	}
	for _, approval := range plan.Approvals {
		if approval.Status == domain.AgentApprovalStatusApproved {
			return true
		}
	}
	return false
}

func callbackReplayIdempotencyKey(userID int64, planID int64, callbackKey string, replayEntry string) string {
	return fmt.Sprintf("agent_callback_replay:%d:%d:%s:%s", userID, planID, strings.TrimSpace(callbackKey), strings.TrimSpace(replayEntry))
}
func callbackReplayExecutionChecks(execution AgentCallbackReplayExecutionResponse) []AgentDeploymentCheckResponse {
	return []AgentDeploymentCheckResponse{
		{Key: "request_entry", Status: readyIf(execution.RequestEntry != ""), Summary: execution.RequestEntry},
		{Key: "execute_entry", Status: readyIf(execution.ExecuteEntry != ""), Summary: execution.ExecuteEntry},
		{Key: "approval_status", Status: readyIf(execution.ApprovalStatus != ""), Summary: execution.ApprovalStatus},
		{Key: "execution_gate", Status: readyIf(execution.ExecutionGate != ""), Summary: execution.ExecutionGate},
		{Key: "idempotency_key", Status: readyIf(execution.IdempotencyKey != ""), Summary: execution.IdempotencyKey},
		{Key: "audit_event", Status: readyIf(execution.AuditEvent != ""), Summary: execution.AuditEvent},
		{Key: "failure_fallback", Status: readyIf(execution.FailureFallback != ""), Summary: execution.FailureFallback},
	}
}
func (s *AgentSessionService) CancelScheduledTask(ctx context.Context, auth CurrentAuth, taskID int64) (CancelAgentScheduledTaskResult, error) {
	if s == nil || s.repository == nil {
		return CancelAgentScheduledTaskResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_tasks_unavailable", "agent task service is unavailable", "service.agent_session.cancel_scheduled_task", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 || taskID < 1 {
		return CancelAgentScheduledTaskResult{}, fmt.Errorf("%w: authenticated user and task id are required", domain.ErrInvalidInput)
	}
	task, err := s.repository.GetAgentScheduledTask(ctx, auth.User.ID, taskID)
	if err != nil {
		return CancelAgentScheduledTaskResult{}, err
	}
	if task.Status != domain.AgentScheduledTaskStatusQueued && task.Status != domain.AgentScheduledTaskStatusRunning && task.Status != domain.AgentScheduledTaskStatusInputRequired {
		return CancelAgentScheduledTaskResult{}, domain.NewAppError(domain.ErrorKindConflict, "agent_scheduled_task_not_cancelable", "scheduled task is not cancelable", "service.agent_session.cancel_scheduled_task", false, nil)
	}
	now := s.now().UTC()
	task.Status = domain.AgentScheduledTaskStatusCanceled
	task.LockedBy = ""
	task.LockedAt = nil
	task.LeaseUntil = nil
	task.LastError = ""
	task.NextRunAt = nil
	task.CompletedAt = &now
	task.UpdatedAt = now
	task, err = s.repository.UpdateAgentScheduledTask(ctx, task)
	if err != nil {
		return CancelAgentScheduledTaskResult{}, err
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		SessionID: task.SessionID,
		TurnID:    task.TurnID,
		UserID:    task.UserID,
		EventType: "agent.scheduled_task_canceled",
		Status:    "canceled",
		Message:   "agent scheduled task canceled by user",
		Metadata: domain.AgentJSON{
			"scheduled_task_id": task.ID,
			"plan_id":           task.PlanID,
		},
		CreatedAt: now,
	})
	return CancelAgentScheduledTaskResult{Task: agentScheduledTaskResponse(task)}, nil
}
func (s *AgentSessionService) GetProgress(ctx context.Context, auth CurrentAuth, query AgentProgressQuery) (AgentProgressResult, error) {
	if s == nil || s.repository == nil {
		return AgentProgressResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_progress_unavailable", "agent progress service is unavailable", "service.agent_session.progress", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentProgressResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	if query.PlanID < 1 && query.TurnID < 1 && query.RunID < 1 && query.ScheduledTaskID < 1 {
		return AgentProgressResult{}, fmt.Errorf("%w: progress query id is required", domain.ErrInvalidInput)
	}

	var plan domain.AgentPlan
	var planLoaded bool
	var scheduledTasks []domain.AgentScheduledTask
	if query.ScheduledTaskID > 0 {
		task, err := s.repository.GetAgentScheduledTask(ctx, auth.User.ID, query.ScheduledTaskID)
		if err != nil {
			return AgentProgressResult{}, err
		}
		scheduledTasks = append(scheduledTasks, task)
		if query.PlanID < 1 {
			query.PlanID = task.PlanID
		}
		if query.TurnID < 1 {
			query.TurnID = task.TurnID
		}
		if query.RunID < 1 {
			query.RunID = task.SourceRunID
		}
	}
	if query.PlanID > 0 {
		loaded, err := s.repository.GetAgentPlan(ctx, auth.User.ID, query.PlanID)
		if err != nil {
			return AgentProgressResult{}, err
		}
		plan = loaded
		planLoaded = true
		if query.TurnID < 1 {
			query.TurnID = plan.TurnID
		}
		if query.RunID < 1 {
			query.RunID = plan.ControllerRunID
		}
	}
	if query.RunID > 0 && query.TurnID < 1 {
		run, err := s.repository.GetAgentRunDetail(ctx, auth.User.ID, query.RunID)
		if err != nil {
			return AgentProgressResult{}, err
		}
		query.TurnID = run.TurnID
	}
	if !planLoaded && query.TurnID > 0 {
		plans, err := s.repository.ListAgentPlans(ctx, auth.User.ID, 0, query.TurnID, 10)
		if err != nil {
			return AgentProgressResult{}, err
		}
		if len(plans) > 0 {
			plan = plans[0]
			planLoaded = true
			if query.PlanID < 1 {
				query.PlanID = plan.ID
			}
		}
	}

	if query.TurnID < 1 && !planLoaded && len(scheduledTasks) == 0 {
		return AgentProgressResult{}, domain.ErrNotFound
	}

	runs := make([]domain.AgentRun, 0)
	if query.TurnID > 0 {
		list, err := s.repository.ListAgentRunsByTurn(ctx, auth.User.ID, query.TurnID)
		if err != nil {
			return AgentProgressResult{}, err
		}
		for _, run := range list {
			detail, err := s.repository.GetAgentRunDetail(ctx, auth.User.ID, run.ID)
			if err != nil {
				return AgentProgressResult{}, err
			}
			runs = append(runs, detail)
		}
	} else if query.RunID > 0 {
		run, err := s.repository.GetAgentRunDetail(ctx, auth.User.ID, query.RunID)
		if err != nil {
			return AgentProgressResult{}, err
		}
		runs = append(runs, run)
	}
	if query.ScheduledTaskID < 1 {
		tasks, err := s.repository.ListAgentScheduledTasksByRefs(ctx, auth.User.ID, query.PlanID, query.TurnID, query.RunID, 50)
		if err != nil {
			return AgentProgressResult{}, err
		}
		scheduledTasks = append(scheduledTasks, tasks...)
	}
	auditLogs, err := s.repository.ListAuditLogsByRefs(ctx, domain.AgentAuditLogListOptions{
		UserID:    auth.User.ID,
		SessionID: plan.SessionID,
		TurnID:    query.TurnID,
		Limit:     50,
	})
	if err != nil {
		return AgentProgressResult{}, err
	}

	progress := s.buildProgressSnapshot(plan, planLoaded, runs, scheduledTasks, auditLogs, query)
	return AgentProgressResult{Progress: progress}, nil
}
func (s *AgentSessionService) GetTraceBundle(ctx context.Context, auth CurrentAuth, query AgentTraceQuery) (AgentTraceBundleResult, error) {
	if s == nil || s.repository == nil {
		return AgentTraceBundleResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_trace_unavailable", "agent trace service is unavailable", "service.agent_session.trace_bundle", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentTraceBundleResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	query.RequestID = strings.TrimSpace(query.RequestID)
	query.TraceID = strings.TrimSpace(query.TraceID)
	query.JobID = strings.TrimSpace(query.JobID)
	if query.RequestID == "" && query.TraceID == "" && query.TurnID < 1 && query.RunID < 1 && query.PlanID < 1 && query.JobID == "" {
		return AgentTraceBundleResult{}, fmt.Errorf("%w: trace query id is required", domain.ErrInvalidInput)
	}
	limit := query.Limit
	if limit <= 0 {
		limit = 300
	}
	if limit > 1000 {
		limit = 1000
	}
	query.Limit = limit

	ctx, span := observability.StartSpan(ctx, "service.agent.trace_bundle")
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	eventOptions := domain.AgentTraceEventListOptions{
		UserID:    auth.User.ID,
		RequestID: query.RequestID,
		TraceID:   query.TraceID,
		TurnID:    query.TurnID,
		RunID:     query.RunID,
		PlanID:    query.PlanID,
		Limit:     limit,
	}
	recallOptions := domain.AgentRecallTraceListOptions{
		UserID:    auth.User.ID,
		RequestID: query.RequestID,
		TraceID:   query.TraceID,
		TurnID:    query.TurnID,
		RunID:     query.RunID,
		PlanID:    query.PlanID,
		Limit:     limit,
	}
	embeddingOptions := domain.AgentEmbeddingTraceListOptions{
		UserID:    auth.User.ID,
		RequestID: query.RequestID,
		TraceID:   query.TraceID,
		JobID:     query.JobID,
		Limit:     limit,
	}

	events, err := s.repository.ListAgentTraceEvents(ctx, eventOptions)
	if err != nil {
		opErr = err
		return AgentTraceBundleResult{}, err
	}
	recallTraces, err := s.repository.ListAgentRecallTraces(ctx, recallOptions)
	if err != nil {
		opErr = err
		return AgentTraceBundleResult{}, err
	}
	embeddingTraces, err := s.repository.ListAgentEmbeddingTraces(ctx, embeddingOptions)
	if err != nil {
		opErr = err
		return AgentTraceBundleResult{}, err
	}

	now := s.now().UTC()
	return AgentTraceBundleResult{
		Query:           agentTraceQueryResponse(query),
		Events:          agentTraceEventResponses(events),
		RecallTraces:    agentRecallTraceResponses(recallTraces),
		EmbeddingTraces: agentEmbeddingTraceResponses(embeddingTraces),
		GeneratedAt:     formatOptionalTime(&now),
	}, nil
}
func (s *AgentSessionService) buildProgressSnapshot(plan domain.AgentPlan, planLoaded bool, runs []domain.AgentRun, scheduledTasks []domain.AgentScheduledTask, auditLogs []domain.AgentAuditLog, query AgentProgressQuery) AgentProgressSnapshot {
	now := s.now().UTC()
	status := "unknown"
	summary := "暂无可用进度"
	subjectType := "turn"
	subjectID := query.TurnID
	var planResponse *AgentPlanResponse
	if planLoaded {
		response := agentPlanResponse(plan, true)
		planResponse = &response
		status = string(plan.Status)
		summary = plan.Summary
		subjectType = "plan"
		subjectID = plan.ID
	}
	if !planLoaded && len(scheduledTasks) > 0 {
		status = string(scheduledTasks[0].Status)
		summary = scheduledTasks[0].Goal
		subjectType = "scheduled_task"
		subjectID = scheduledTasks[0].ID
	}
	if !planLoaded && len(scheduledTasks) == 0 && len(runs) > 0 {
		status = string(runs[0].Status)
		summary = runs[0].ResultRef
		subjectType = "run"
		subjectID = runs[0].ID
	}

	runResponses := make([]AgentRunResponse, 0, len(runs))
	for _, run := range runs {
		runResponses = append(runResponses, agentRunResponse(run, true))
	}
	taskResponses := make([]AgentScheduledTaskResponse, 0, len(scheduledTasks))
	for _, task := range scheduledTasks {
		taskResponses = append(taskResponses, agentScheduledTaskResponse(task))
	}

	phases := buildAgentProgressPhases(plan, planLoaded, runs, scheduledTasks)
	events := buildAgentProgressEvents(plan, planLoaded, runs, scheduledTasks, auditLogs)
	updatedAt := latestProgressUpdatedAt(plan, planLoaded, runs, scheduledTasks, events, now)
	eventCursor := agentProgressEventCursor(events, updatedAt)
	return AgentProgressSnapshot{
		SubjectType:    subjectType,
		SubjectID:      subjectID,
		Status:         status,
		Summary:        summary,
		NextAction:     agentProgressNextAction(status, planLoaded, plan, scheduledTasks),
		Version:        agentProgressVersion(updatedAt, events),
		EventCursor:    eventCursor,
		UpdatedAt:      formatOptionalTime(&updatedAt),
		RefreshedAt:    formatOptionalTime(&now),
		Plan:           planResponse,
		Runs:           runResponses,
		ScheduledTasks: taskResponses,
		Phases:         phases,
		RecentEvents:   events,
	}
}
func buildAgentProgressPhases(plan domain.AgentPlan, planLoaded bool, runs []domain.AgentRun, scheduledTasks []domain.AgentScheduledTask) []AgentProgressPhaseResponse {
	phases := []AgentProgressPhaseResponse{
		{Key: "input", Title: "入口消息", Status: "completed", Summary: "session / turn 已归档"},
	}
	if planLoaded {
		phases = append(phases, AgentProgressPhaseResponse{
			Key:       "plan",
			Title:     "结构化计划",
			Status:    string(plan.Status),
			Summary:   plan.Summary,
			UpdatedAt: formatOptionalTime(&plan.UpdatedAt),
		})
		phases = append(phases, AgentProgressPhaseResponse{
			Key:       "permission",
			Title:     "权限策略",
			Status:    planPermissionStatus(plan),
			Summary:   planPermissionSummary(plan),
			UpdatedAt: formatOptionalTime(&plan.UpdatedAt),
		})
		phases = append(phases, AgentProgressPhaseResponse{
			Key:       "budget",
			Title:     "预算治理",
			Status:    planBudgetStatus(plan),
			Summary:   planBudgetSummary(plan),
			UpdatedAt: formatOptionalTime(&plan.UpdatedAt),
		})
		if metadataMap(plan.Metadata, "recovery") != nil {
			phases = append(phases, AgentProgressPhaseResponse{
				Key:       "recovery",
				Title:     "恢复策略",
				Status:    metadataString(metadataMap(plan.Metadata, "recovery"), "recovery_result"),
				Summary:   planRecoverySummary(plan),
				UpdatedAt: formatOptionalTime(&plan.UpdatedAt),
			})
		}
		if metadataMap(plan.Metadata, "result_quality") != nil {
			phases = append(phases, AgentProgressPhaseResponse{
				Key:       "quality",
				Title:     "结果质量",
				Status:    metadataString(metadataMap(plan.Metadata, "result_quality"), "status"),
				Summary:   planResultQualitySummary(plan),
				UpdatedAt: formatOptionalTime(&plan.UpdatedAt),
			})
		}
		if metadataMap(plan.Metadata, "cost_summary") != nil {
			phases = append(phases, AgentProgressPhaseResponse{
				Key:       "cost",
				Title:     "成本摘要",
				Status:    "recorded",
				Summary:   planCostSummary(plan),
				UpdatedAt: formatOptionalTime(&plan.UpdatedAt),
			})
		}
		if metadataMap(plan.Metadata, "deployment_acceptance") != nil {
			phases = append(phases, AgentProgressPhaseResponse{
				Key:       "deployment_acceptance",
				Title:     "部署验收",
				Status:    metadataString(metadataMap(plan.Metadata, "deployment_acceptance"), "status"),
				Summary:   planDeploymentAcceptanceSummary(plan),
				UpdatedAt: formatOptionalTime(&plan.UpdatedAt),
			})
			phases = append(phases, AgentProgressPhaseResponse{
				Key:       "cluster_consistency",
				Title:     "多节点一致性",
				Status:    metadataString(metadataMap(plan.Metadata, "deployment_acceptance"), "status"),
				Summary:   planClusterConsistencySummary(plan),
				UpdatedAt: formatOptionalTime(&plan.UpdatedAt),
			})
		}
		if metadataMap(plan.Metadata, "runtime_observability") != nil {
			phases = append(phases, AgentProgressPhaseResponse{
				Key:       "runtime_observability",
				Title:     "运行观测",
				Status:    metadataString(metadataMap(plan.Metadata, "runtime_observability"), "status"),
				Summary:   planRuntimeObservabilitySummary(plan),
				UpdatedAt: formatOptionalTime(&plan.UpdatedAt),
			})
		}
		if metadataMap(plan.Metadata, "handoff") != nil {
			phases = append(phases, AgentProgressPhaseResponse{
				Key:       "handoff",
				Title:     "人工接管",
				Status:    metadataString(metadataMap(plan.Metadata, "handoff"), "status"),
				Summary:   planHandoffSummary(plan),
				UpdatedAt: formatOptionalTime(&plan.UpdatedAt),
			})
		}
		approvalStatus := "not_required"
		approvalSummary := "无需额外确认"
		approvalUpdatedAt := ""
		if len(plan.Approvals) > 0 {
			approval := plan.Approvals[0]
			approvalStatus = string(approval.Status)
			approvalSummary = approval.Channel
			approvalUpdatedAt = formatOptionalTime(&approval.UpdatedAt)
		} else if plan.ConfirmationPolicy == "prompt" || plan.Status == domain.AgentPlanStatusAwaitingApproval {
			approvalStatus = "pending"
			approvalSummary = "等待用户确认"
		}
		phases = append(phases, AgentProgressPhaseResponse{Key: "approval", Title: "确认审批", Status: approvalStatus, Summary: approvalSummary, UpdatedAt: approvalUpdatedAt})
	}
	phases = append(phases, AgentProgressPhaseResponse{
		Key:       "execution",
		Title:     "运行执行",
		Status:    aggregateRunStatus(runs),
		Summary:   fmt.Sprintf("%d 个 run，%d 条 observation", len(runs), countAgentObservations(runs)),
		UpdatedAt: latestRunUpdatedAt(runs),
	})
	if len(scheduledTasks) > 0 {
		phases = append(phases, AgentProgressPhaseResponse{
			Key:       "schedule",
			Title:     "定时任务",
			Status:    aggregateScheduledTaskStatus(scheduledTasks),
			Summary:   fmt.Sprintf("%d 个调度任务", len(scheduledTasks)),
			UpdatedAt: latestScheduledTaskUpdatedAt(scheduledTasks),
		})
	}
	phases = append(phases, AgentProgressPhaseResponse{
		Key:     "response",
		Title:   "用户响应",
		Status:  aggregateResponseStatus(plan, planLoaded, runs, scheduledTasks),
		Summary: "企微或 Web 可基于当前快照展示结果",
	})
	return phases
}
func buildAgentProgressEvents(plan domain.AgentPlan, planLoaded bool, runs []domain.AgentRun, scheduledTasks []domain.AgentScheduledTask, auditLogs []domain.AgentAuditLog) []AgentProgressEventResponse {
	events := make([]agentProgressEvent, 0)
	if planLoaded {
		events = append(events, agentProgressEvent{
			response: AgentProgressEventResponse{ID: fmt.Sprintf("plan:%d", plan.ID), Kind: "plan", Title: "计划状态", Status: string(plan.Status), Summary: plan.Summary, CreatedAt: formatOptionalTime(&plan.UpdatedAt)},
			at:       plan.UpdatedAt,
		})
		for _, step := range plan.Steps {
			events = append(events, agentProgressEvent{
				response: AgentProgressEventResponse{ID: fmt.Sprintf("plan_step:%d", step.ID), Kind: "plan_step", Title: step.Title, Status: string(step.Status), Summary: agentProgressFirstNonEmpty(step.OutputSummary, step.InputSummary, step.CapabilityKey), CreatedAt: formatOptionalTime(&step.UpdatedAt)},
				at:       step.UpdatedAt,
			})
		}
		for _, approval := range plan.Approvals {
			events = append(events, agentProgressEvent{
				response: AgentProgressEventResponse{ID: fmt.Sprintf("approval:%d", approval.ID), Kind: "approval", Title: approval.Channel, Status: string(approval.Status), Summary: "用户确认记录", CreatedAt: formatOptionalTime(&approval.UpdatedAt)},
				at:       approval.UpdatedAt,
			})
		}
	}
	for _, run := range runs {
		events = append(events, agentProgressEvent{
			response: AgentProgressEventResponse{ID: fmt.Sprintf("run:%d", run.ID), Kind: "run", Title: string(run.Role), Status: string(run.Status), Summary: agentProgressFirstNonEmpty(run.ErrorMessage, run.ResultRef, run.ContextTraceRef, run.ModelKey), CreatedAt: formatOptionalTime(&run.UpdatedAt)},
			at:       run.UpdatedAt,
		})
		for _, observation := range run.Observations {
			events = append(events, agentProgressEvent{
				response: AgentProgressEventResponse{
					ID:        fmt.Sprintf("observation:%d", observation.ID),
					Kind:      "observation",
					Title:     agentProgressObservationTitle(observation),
					Status:    agentProgressFirstNonEmpty(observation.Status, "created"),
					Summary:   agentProgressFirstNonEmpty(observation.OutputSummary, observation.InputSummary, observation.Error, "能力调用已记录"),
					Ref:       fmt.Sprintf("run:%d", observation.RunID),
					CreatedAt: formatOptionalTime(&observation.CreatedAt),
				},
				at: observation.CreatedAt,
			})
		}
		for _, artifact := range run.Artifacts {
			events = append(events, agentProgressEvent{
				response: AgentProgressEventResponse{
					ID:        fmt.Sprintf("artifact:%d", artifact.ID),
					Kind:      "artifact",
					Title:     agentProgressFirstNonEmpty(artifact.ArtifactType, "artifact"),
					Status:    "created",
					Summary:   agentProgressFirstNonEmpty(artifact.Summary, artifact.ContentRef, "执行产物已记录"),
					Ref:       artifact.ContentRef,
					CreatedAt: formatOptionalTime(&artifact.CreatedAt),
				},
				at: artifact.CreatedAt,
			})
		}
	}
	for _, task := range scheduledTasks {
		events = append(events, agentProgressEvent{
			response: AgentProgressEventResponse{ID: fmt.Sprintf("scheduled_task:%d", task.ID), Kind: "scheduled_task", Title: task.TaskType, Status: string(task.Status), Summary: task.Goal, CreatedAt: formatOptionalTime(&task.UpdatedAt)},
			at:       task.UpdatedAt,
		})
	}
	for _, log := range auditLogs {
		events = append(events, agentProgressEvent{
			response: AgentProgressEventResponse{
				ID:        fmt.Sprintf("audit:%d", log.ID),
				Kind:      "audit",
				Source:    agentAuditEventSource(log.EventType),
				Title:     log.EventType,
				Status:    agentProgressFirstNonEmpty(log.Status, "recorded"),
				Summary:   agentProgressFirstNonEmpty(log.Message, agentAuditEventSummary(log)),
				Ref:       agentAuditEventRef(log),
				CreatedAt: formatOptionalTime(&log.CreatedAt),
			},
			at: log.CreatedAt,
		})
	}
	sort.SliceStable(events, func(i, j int) bool {
		return events[i].at.After(events[j].at)
	})
	if len(events) > 20 {
		events = events[:20]
	}
	responses := make([]AgentProgressEventResponse, 0, len(events))
	for _, event := range events {
		responses = append(responses, event.response)
	}
	return responses
}
func agentAuditEventSource(eventType string) string {
	eventType = strings.TrimSpace(eventType)
	if strings.Contains(eventType, "retry") || strings.Contains(eventType, "recover") || strings.Contains(eventType, "approval") || strings.Contains(eventType, "canceled") {
		return "user_action"
	}
	if strings.Contains(eventType, "notification") || strings.Contains(eventType, "reply") || strings.Contains(eventType, "report") || strings.Contains(eventType, "feedback") {
		return "notification"
	}
	if strings.Contains(eventType, "capability") || strings.Contains(eventType, "observation") {
		return "capability"
	}
	return "system"
}
func agentAuditEventSummary(log domain.AgentAuditLog) string {
	if log.Metadata != nil {
		if stage, ok := log.Metadata["stage"].(string); ok && strings.TrimSpace(stage) != "" {
			return strings.TrimSpace(stage)
		}
		if reason, ok := log.Metadata["reason"].(string); ok && strings.TrimSpace(reason) != "" {
			return strings.TrimSpace(reason)
		}
	}
	return log.EventType
}
func agentAuditEventRef(log domain.AgentAuditLog) string {
	if log.Metadata != nil {
		for _, key := range []string{"plan_id", "step_id", "scheduled_task_id", "run_id"} {
			if value, ok := log.Metadata[key]; ok {
				return fmt.Sprintf("%s:%v", key, value)
			}
		}
	}
	if log.TurnID > 0 {
		return fmt.Sprintf("turn:%d", log.TurnID)
	}
	if log.SessionID > 0 {
		return fmt.Sprintf("session:%d", log.SessionID)
	}
	return ""
}
func agentScheduledTaskResponse(task domain.AgentScheduledTask) AgentScheduledTaskResponse {
	return AgentScheduledTaskResponse{
		ID:                  task.ID,
		UserID:              task.UserID,
		SessionID:           task.SessionID,
		TurnID:              task.TurnID,
		PlanID:              task.PlanID,
		SourceRunID:         task.SourceRunID,
		Status:              string(task.Status),
		TaskType:            task.TaskType,
		Goal:                task.Goal,
		TargetChannel:       task.TargetChannel,
		TargetRef:           task.TargetRef,
		ScheduledAt:         formatOptionalTime(&task.ScheduledAt),
		DeliverAt:           formatOptionalTime(task.DeliverAt),
		FreshnessPolicy:     task.FreshnessPolicy,
		AllowedCapabilities: append([]string(nil), task.AllowedCapabilities...),
		ModelPolicy:         cloneApprovalMetadata(task.ModelPolicy),
		FailurePolicy:       cloneApprovalMetadata(task.FailurePolicy),
		Payload:             cloneApprovalMetadata(task.Payload),
		AttemptCount:        task.AttemptCount,
		MaxAttempts:         task.MaxAttempts,
		LastError:           task.LastError,
		NextRunAt:           formatOptionalTime(task.NextRunAt),
		CompletedAt:         formatOptionalTime(task.CompletedAt),
		CreatedAt:           formatOptionalTime(&task.CreatedAt),
		UpdatedAt:           formatOptionalTime(&task.UpdatedAt),
	}
}
func aggregateRunStatus(runs []domain.AgentRun) string {
	if len(runs) == 0 {
		return "pending"
	}
	hasRunning := false
	hasFailed := false
	allSucceeded := true
	for _, run := range runs {
		switch run.Status {
		case domain.AgentRunStatusRunning:
			hasRunning = true
			allSucceeded = false
		case domain.AgentRunStatusFailed, domain.AgentRunStatusCanceled:
			hasFailed = true
			allSucceeded = false
		case domain.AgentRunStatusSucceeded:
		default:
			allSucceeded = false
		}
	}
	if hasFailed {
		return "failed"
	}
	if hasRunning {
		return "running"
	}
	if allSucceeded {
		return "succeeded"
	}
	return "pending"
}
func aggregateScheduledTaskStatus(tasks []domain.AgentScheduledTask) string {
	if len(tasks) == 0 {
		return "none"
	}
	for _, task := range tasks {
		if task.Status == domain.AgentScheduledTaskStatusRunning {
			return "running"
		}
	}
	for _, task := range tasks {
		if task.Status == domain.AgentScheduledTaskStatusQueued {
			return "queued"
		}
	}
	for _, task := range tasks {
		if task.Status == domain.AgentScheduledTaskStatusFailed || task.Status == domain.AgentScheduledTaskStatusExpired || task.Status == domain.AgentScheduledTaskStatusCanceled {
			return string(task.Status)
		}
	}
	return string(tasks[0].Status)
}
func aggregateResponseStatus(plan domain.AgentPlan, planLoaded bool, runs []domain.AgentRun, tasks []domain.AgentScheduledTask) string {
	if planLoaded {
		switch plan.Status {
		case domain.AgentPlanStatusCompleted:
			return "succeeded"
		case domain.AgentPlanStatusFailed, domain.AgentPlanStatusRejected, domain.AgentPlanStatusExpired:
			return "failed"
		case domain.AgentPlanStatusAwaitingApproval:
			return "input_required"
		}
	}
	if aggregateRunStatus(runs) == "running" || aggregateScheduledTaskStatus(tasks) == "running" {
		return "running"
	}
	return "pending"
}
func agentProgressNextAction(status string, planLoaded bool, plan domain.AgentPlan, tasks []domain.AgentScheduledTask) string {
	if planLoaded {
		switch plan.Status {
		case domain.AgentPlanStatusAwaitingApproval:
			return "等待用户在 Web 或企业微信中确认计划"
		case domain.AgentPlanStatusApproved, domain.AgentPlanStatusExecuting:
			return "等待 executor 写入 observation 和 artifact"
		case domain.AgentPlanStatusCompleted:
			return "任务已完成，可查看结果与审计细节"
		case domain.AgentPlanStatusFailed:
			return "任务失败，需要查看错误和失败步骤"
		case domain.AgentPlanStatusRejected:
			return "计划已拒绝，不会继续执行"
		case domain.AgentPlanStatusExpired:
			return "确认已过期，需要重新发起任务"
		}
	}
	for _, task := range tasks {
		if task.Status == domain.AgentScheduledTaskStatusQueued {
			return "等待调度时间到达后创建 controller run"
		}
		if task.Status == domain.AgentScheduledTaskStatusRunning {
			return "调度任务正在执行"
		}
	}
	if status == "running" {
		return "等待当前 run 完成"
	}
	return "暂无后续动作"
}
func countAgentObservations(runs []domain.AgentRun) int {
	count := 0
	for _, run := range runs {
		count += len(run.Observations)
	}
	return count
}
func latestRunUpdatedAt(runs []domain.AgentRun) string {
	var latest *time.Time
	for index := range runs {
		if latest == nil || runs[index].UpdatedAt.After(*latest) {
			latest = &runs[index].UpdatedAt
		}
	}
	return formatOptionalTime(latest)
}
func latestScheduledTaskUpdatedAt(tasks []domain.AgentScheduledTask) string {
	var latest *time.Time
	for index := range tasks {
		if latest == nil || tasks[index].UpdatedAt.After(*latest) {
			latest = &tasks[index].UpdatedAt
		}
	}
	return formatOptionalTime(latest)
}
func agentProgressFirstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}
func latestProgressUpdatedAt(plan domain.AgentPlan, planLoaded bool, runs []domain.AgentRun, tasks []domain.AgentScheduledTask, events []AgentProgressEventResponse, fallback time.Time) time.Time {
	latest := fallback
	if planLoaded && plan.UpdatedAt.After(latest) {
		latest = plan.UpdatedAt
	}
	for _, step := range plan.Steps {
		if step.UpdatedAt.After(latest) {
			latest = step.UpdatedAt
		}
	}
	for _, approval := range plan.Approvals {
		if approval.UpdatedAt.After(latest) {
			latest = approval.UpdatedAt
		}
	}
	for _, run := range runs {
		if run.UpdatedAt.After(latest) {
			latest = run.UpdatedAt
		}
		for _, observation := range run.Observations {
			if observation.CreatedAt.After(latest) {
				latest = observation.CreatedAt
			}
		}
		for _, artifact := range run.Artifacts {
			if artifact.CreatedAt.After(latest) {
				latest = artifact.CreatedAt
			}
		}
	}
	for _, task := range tasks {
		if task.UpdatedAt.After(latest) {
			latest = task.UpdatedAt
		}
	}
	for _, event := range events {
		if event.CreatedAt == "" {
			continue
		}
		if parsed, err := time.Parse(time.RFC3339, event.CreatedAt); err == nil && parsed.After(latest) {
			latest = parsed
		}
	}
	return latest.UTC()
}
func agentProgressVersion(updatedAt time.Time, events []AgentProgressEventResponse) int64 {
	if updatedAt.IsZero() {
		return int64(len(events))
	}
	return updatedAt.UnixNano() + int64(len(events))
}
func agentProgressEventCursor(events []AgentProgressEventResponse, updatedAt time.Time) string {
	if len(events) == 0 {
		return fmt.Sprintf("%s:0", updatedAt.UTC().Format(time.RFC3339Nano))
	}
	return fmt.Sprintf("%s:%s:%d", updatedAt.UTC().Format(time.RFC3339Nano), events[0].ID, len(events))
}
func agentProgressObservationTitle(observation domain.AgentObservation) string {
	if observation.CapabilityKey == "" {
		return "能力调用"
	}
	return "能力调用：" + observation.CapabilityKey
}
func AgentProgressTextSummary(progress AgentProgressSnapshot) string {
	var builder strings.Builder
	if progress.Summary != "" {
		builder.WriteString(progress.Summary)
	} else {
		builder.WriteString("Agent 任务")
	}
	builder.WriteString("\n状态：")
	builder.WriteString(progressStatusText(progress.Status))
	if progress.NextAction != "" {
		builder.WriteString("\n下一步：")
		builder.WriteString(progress.NextAction)
	}
	if progress.Plan != nil {
		builder.WriteString("\n权限：")
		builder.WriteString(planPermissionSummary(agentPlanResponseToDomain(*progress.Plan)))
		builder.WriteString("\n预算：")
		builder.WriteString(planBudgetSummary(agentPlanResponseToDomain(*progress.Plan)))
		if metadataMap(progress.Plan.Metadata, "result_quality") != nil {
			builder.WriteString("\n质量：")
			builder.WriteString(planResultQualitySummary(agentPlanResponseToDomain(*progress.Plan)))
		}
		if metadataMap(progress.Plan.Metadata, "cost_summary") != nil {
			builder.WriteString("\n成本：")
			builder.WriteString(planCostSummary(agentPlanResponseToDomain(*progress.Plan)))
		}
		if metadataMap(progress.Plan.Metadata, "runtime_observability") != nil {
			builder.WriteString("\n运行观测：")
			builder.WriteString(planRuntimeObservabilitySummary(agentPlanResponseToDomain(*progress.Plan)))
		}
		if metadataMap(progress.Plan.Metadata, "handoff") != nil {
			builder.WriteString("\n人工接管：")
			builder.WriteString(planHandoffSummary(agentPlanResponseToDomain(*progress.Plan)))
		}
		refs := agentPlanResponseEvidenceRefs(*progress.Plan)
		if len(refs) > 0 {
			builder.WriteString("\n证据引用：")
			builder.WriteString(strings.Join(refs, ", "))
		}
	}
	if progress.EventCursor != "" {
		builder.WriteString("\n进度版本：")
		builder.WriteString(progress.EventCursor)
	}
	return strings.TrimSpace(builder.String())
}
func progressStatusText(status string) string {
	switch status {
	case "awaiting_approval", "input_required":
		return "等待确认"
	case "approved", "executing", "running":
		return "执行中"
	case "completed", "succeeded":
		return "已完成"
	case "failed":
		return "失败"
	case "rejected":
		return "已拒绝"
	case "expired":
		return "已过期"
	case "queued":
		return "排队中"
	case "canceled":
		return "已取消"
	default:
		if status == "" {
			return "未知"
		}
		return status
	}
}
