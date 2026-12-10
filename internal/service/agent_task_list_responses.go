package service

import (
	"fmt"
	"messagefeed/internal/domain"
	"strings"
)

type AgentTaskListResult struct {
	Tasks       []AgentTaskSummaryResponse     `json:"tasks"`
	SLA         AgentSLASummaryResponse        `json:"sla"`
	Cost        AgentCostSummaryResponse       `json:"cost"`
	Alerts      AgentAlertSummaryResponse      `json:"alerts"`
	AlertPolicy AgentAlertPolicyResponse       `json:"alert_policy"`
	CostTrend   []AgentCostTrendBucketResponse `json:"cost_trend"`
}

type AgentCostSummaryResponse struct {
	ToolCalls         int `json:"tool_calls"`
	ExternalCalls     int `json:"external_calls"`
	EstimatedTokens   int `json:"estimated_tokens"`
	RetryCount        int `json:"retry_count"`
	NotificationCount int `json:"notification_count"`
	ScheduledTasks    int `json:"scheduled_tasks"`
}

type AgentSLASummaryResponse struct {
	PlanCount               int     `json:"plan_count"`
	PlanSucceeded           int     `json:"plan_succeeded"`
	PlanFailed              int     `json:"plan_failed"`
	ScheduledTaskCount      int     `json:"scheduled_task_count"`
	ScheduledTaskSucceeded  int     `json:"scheduled_task_succeeded"`
	ScheduledTaskFailed     int     `json:"scheduled_task_failed"`
	AveragePlanSeconds      float64 `json:"average_plan_seconds"`
	RecoveryCount           int     `json:"recovery_count"`
	HandoffCount            int     `json:"handoff_count"`
	NotificationSentCount   int     `json:"notification_sent_count"`
	NotificationFailedCount int     `json:"notification_failed_count"`
}

type AgentAlertSummaryResponse struct {
	Total    int      `json:"total"`
	Critical int      `json:"critical"`
	Warning  int      `json:"warning"`
	Reasons  []string `json:"reasons"`
}

type AgentAlertPolicyResponse struct {
	Status         string                             `json:"status"`
	Summary        string                             `json:"summary"`
	EnabledReasons []string                           `json:"enabled_reasons"`
	MutedReasons   []string                           `json:"muted_reasons"`
	Decisions      []AgentAlertPolicyDecisionResponse `json:"decisions"`
}

type AgentAlertPolicyDecisionResponse struct {
	Reason   string `json:"reason"`
	Severity string `json:"severity"`
	Enabled  bool   `json:"enabled"`
	Action   string `json:"action"`
}

type AgentCostTrendBucketResponse struct {
	Date              string `json:"date"`
	ToolCalls         int    `json:"tool_calls"`
	ExternalCalls     int    `json:"external_calls"`
	EstimatedTokens   int    `json:"estimated_tokens"`
	RetryCount        int    `json:"retry_count"`
	NotificationCount int    `json:"notification_count"`
}

type AgentTaskSummaryResponse struct {
	ID               string `json:"id"`
	Kind             string `json:"kind"`
	SessionID        int64  `json:"session_id"`
	TurnID           int64  `json:"turn_id"`
	PlanID           int64  `json:"plan_id"`
	ScheduledTaskID  int64  `json:"scheduled_task_id"`
	Status           string `json:"status"`
	Goal             string `json:"goal"`
	Summary          string `json:"summary"`
	PermissionStatus string `json:"permission_status"`
	BudgetStatus     string `json:"budget_status"`
	QualityStatus    string `json:"quality_status"`
	HandoffStatus    string `json:"handoff_status"`
	Observability    string `json:"observability"`
	LatestProgress   string `json:"latest_progress"`
	NextAction       string `json:"next_action"`
	ProgressURL      string `json:"progress_url"`
	UpdatedAt        string `json:"updated_at"`
}

func agentTaskSummaryFromPlan(plan domain.AgentPlan) AgentTaskSummaryResponse {
	permissionStatus := planPermissionStatus(plan)
	budgetStatus := planBudgetStatus(plan)
	return AgentTaskSummaryResponse{
		ID:               fmt.Sprintf("plan:%d", plan.ID),
		Kind:             "plan",
		SessionID:        plan.SessionID,
		TurnID:           plan.TurnID,
		PlanID:           plan.ID,
		Status:           string(plan.Status),
		Goal:             plan.Goal,
		Summary:          plan.Summary,
		PermissionStatus: permissionStatus,
		BudgetStatus:     budgetStatus,
		QualityStatus:    metadataString(metadataMap(plan.Metadata, "result_quality"), "status"),
		HandoffStatus:    metadataString(metadataMap(plan.Metadata, "handoff"), "status"),
		Observability:    planRuntimeObservabilitySummary(plan),
		LatestProgress:   planLatestProgress(plan),
		NextAction:       agentProgressNextAction(string(plan.Status), true, plan, nil),
		ProgressURL:      fmt.Sprintf("/agent/plans/%d", plan.ID),
		UpdatedAt:        formatOptionalTime(&plan.UpdatedAt),
	}
}

func agentTaskSummaryFromScheduledTask(task domain.AgentScheduledTask) AgentTaskSummaryResponse {
	progressURL := fmt.Sprintf("/agent?scheduled_task_id=%d", task.ID)
	if task.PlanID > 0 {
		progressURL = fmt.Sprintf("/agent/plans/%d", task.PlanID)
	}
	return AgentTaskSummaryResponse{
		ID:               fmt.Sprintf("scheduled_task:%d", task.ID),
		Kind:             "scheduled_task",
		SessionID:        task.SessionID,
		TurnID:           task.TurnID,
		PlanID:           task.PlanID,
		ScheduledTaskID:  task.ID,
		Status:           string(task.Status),
		Goal:             task.Goal,
		Summary:          strings.TrimSpace(task.TaskType + " " + task.TargetChannel),
		PermissionStatus: "scheduled_task",
		BudgetStatus:     scheduledTaskBudgetStatus(task),
		QualityStatus:    "not_applicable",
		HandoffStatus:    scheduledTaskHandoffStatus(task),
		Observability:    scheduledTaskObservabilitySummary(task),
		LatestProgress:   agentProgressFirstNonEmpty(task.LastError, task.FreshnessPolicy, "等待调度"),
		NextAction:       agentProgressNextAction(string(task.Status), false, domain.AgentPlan{}, []domain.AgentScheduledTask{task}),
		ProgressURL:      progressURL,
		UpdatedAt:        formatOptionalTime(&task.UpdatedAt),
	}
}

func scheduledTaskBudgetStatus(task domain.AgentScheduledTask) string {
	if strings.TrimSpace(task.LastError) != "" {
		return "failed"
	}
	if task.AttemptCount >= task.MaxAttempts && task.MaxAttempts > 0 {
		return "exhausted"
	}
	return "within_budget"
}

func scheduledTaskHandoffStatus(task domain.AgentScheduledTask) string {
	if task.Status == domain.AgentScheduledTaskStatusFailed || task.Status == domain.AgentScheduledTaskStatusInputRequired {
		return "required"
	}
	return "not_required"
}

func scheduledTaskObservabilitySummary(task domain.AgentScheduledTask) string {
	if strings.TrimSpace(task.LastError) != "" {
		return "最近失败：" + strings.TrimSpace(task.LastError)
	}
	return fmt.Sprintf("状态 %s，尝试 %d/%d", task.Status, task.AttemptCount, task.MaxAttempts)
}

func planLatestProgress(plan domain.AgentPlan) string {
	for _, step := range plan.Steps {
		if step.Status == domain.AgentPlanStepStatusFailed {
			return agentProgressFirstNonEmpty(step.ErrorMessage, step.OutputSummary, step.Title)
		}
	}
	for index := len(plan.Steps) - 1; index >= 0; index-- {
		step := plan.Steps[index]
		if step.OutputSummary != "" || step.InputSummary != "" {
			return agentProgressFirstNonEmpty(step.OutputSummary, step.InputSummary, step.Title)
		}
	}
	return agentProgressFirstNonEmpty(plan.ErrorMessage, plan.Summary, plan.Goal)
}
