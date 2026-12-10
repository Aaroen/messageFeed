package service

import (
	"fmt"
	"messagefeed/internal/domain"
	"sort"
	"strings"
)

func buildAgentTaskCostSummary(plans []domain.AgentPlan, tasks []domain.AgentScheduledTask, audits []domain.AgentAuditLog) AgentCostSummaryResponse {
	summary := AgentCostSummaryResponse{}
	for _, plan := range plans {
		cost := metadataMap(plan.Metadata, "cost_summary")
		if cost != nil {
			summary.ToolCalls += metadataNumber(cost, "tool_calls")
			summary.ExternalCalls += metadataNumber(cost, "external_calls")
			summary.EstimatedTokens += metadataNumber(cost, "estimated_tokens")
			summary.RetryCount += metadataNumber(cost, "retry_count")
			summary.NotificationCount += metadataNumber(cost, "notification_count")
			summary.ScheduledTasks += metadataNumber(cost, "scheduled_task_count")
			continue
		}
		for _, step := range plan.Steps {
			if strings.TrimSpace(step.CapabilityKey) == "" {
				continue
			}
			summary.ToolCalls++
			summary.RetryCount += step.RetryCount
			if agentCapabilityIsExternal(step.CapabilityKey) {
				summary.ExternalCalls++
			}
			summary.EstimatedTokens += agentTextTokenEstimate(step.InputSummary)
			summary.EstimatedTokens += agentTextTokenEstimate(step.OutputSummary)
		}
		summary.EstimatedTokens += agentTextTokenEstimate(plan.Goal)
		summary.EstimatedTokens += agentTextTokenEstimate(plan.Summary)
	}
	for _, task := range tasks {
		summary.ScheduledTasks++
		summary.EstimatedTokens += agentTextTokenEstimate(task.Goal)
		for _, key := range task.AllowedCapabilities {
			if strings.TrimSpace(key) == "" {
				continue
			}
			summary.ToolCalls++
			if agentCapabilityIsExternal(key) {
				summary.ExternalCalls++
			}
		}
	}
	for _, audit := range audits {
		if strings.Contains(audit.EventType, "reply_") || strings.Contains(audit.EventType, "report") || strings.Contains(audit.EventType, "notification") {
			if audit.Status == "succeeded" || audit.Status == "failed" {
				summary.NotificationCount++
			}
		}
	}
	return summary
}

func buildAgentSLASummary(plans []domain.AgentPlan, tasks []domain.AgentScheduledTask, audits []domain.AgentAuditLog) AgentSLASummaryResponse {
	summary := AgentSLASummaryResponse{PlanCount: len(plans), ScheduledTaskCount: len(tasks)}
	totalPlanSeconds := 0.0
	timedPlans := 0
	for _, plan := range plans {
		switch plan.Status {
		case domain.AgentPlanStatusCompleted:
			summary.PlanSucceeded++
		case domain.AgentPlanStatusFailed, domain.AgentPlanStatusRejected, domain.AgentPlanStatusExpired:
			summary.PlanFailed++
		}
		if plan.CompletedAt != nil && !plan.CreatedAt.IsZero() {
			totalPlanSeconds += plan.CompletedAt.Sub(plan.CreatedAt).Seconds()
			timedPlans++
		}
		if metadataMap(plan.Metadata, "recovery") != nil {
			summary.RecoveryCount++
		}
		if metadataString(metadataMap(plan.Metadata, "handoff"), "status") == "required" {
			summary.HandoffCount++
		}
	}
	if timedPlans > 0 {
		summary.AveragePlanSeconds = roundAgentQualityScore(totalPlanSeconds / float64(timedPlans))
	}
	for _, task := range tasks {
		switch task.Status {
		case domain.AgentScheduledTaskStatusSucceeded:
			summary.ScheduledTaskSucceeded++
		case domain.AgentScheduledTaskStatusFailed, domain.AgentScheduledTaskStatusCanceled:
			summary.ScheduledTaskFailed++
		}
	}
	for _, audit := range audits {
		if strings.Contains(audit.EventType, "reply_sent") || (strings.Contains(audit.EventType, "report") && audit.Status == "succeeded") {
			summary.NotificationSentCount++
		}
		if strings.Contains(audit.EventType, "reply_failed") || (strings.Contains(audit.EventType, "report") && audit.Status == "failed") {
			summary.NotificationFailedCount++
		}
	}
	return summary
}

func buildAgentAlertSummary(plans []domain.AgentPlan, tasks []domain.AgentScheduledTask, audits []domain.AgentAuditLog) AgentAlertSummaryResponse {
	alerts := AgentAlertSummaryResponse{Reasons: []string{}}
	reasons := map[string]bool{}
	for _, plan := range plans {
		if plan.Status == domain.AgentPlanStatusFailed || plan.Status == domain.AgentPlanStatusRejected {
			alerts.Critical++
			reasons["plan_failed"] = true
		}
		if metadataString(metadataMap(plan.Metadata, "handoff"), "status") == "required" {
			alerts.Warning++
			reasons["handoff_required"] = true
		}
		quality := metadataMap(plan.Metadata, "result_quality")
		if quality != nil && metadataFloat(quality, "score") > 0 && metadataFloat(quality, "score") < 0.65 {
			alerts.Warning++
			reasons["low_quality"] = true
		}
		admission := metadataMap(plan.Metadata, "admission_policy")
		if metadataString(admission, "status") == "quota_exceeded" {
			alerts.Warning++
			reasons["quota_exceeded"] = true
		}
	}
	for _, task := range tasks {
		if task.Status == domain.AgentScheduledTaskStatusFailed {
			alerts.Critical++
			reasons["scheduled_task_failed"] = true
		}
		if strings.TrimSpace(task.LastError) != "" {
			alerts.Warning++
			reasons["scheduled_task_warning"] = true
		}
	}
	for _, audit := range audits {
		if strings.Contains(audit.EventType, "reply_failed") || strings.Contains(audit.EventType, "notification") && audit.Status == "failed" || strings.Contains(audit.EventType, "report") && audit.Status == "failed" {
			alerts.Critical++
			reasons["notification_failed"] = true
		}
		if strings.Contains(audit.EventType, "throttled") || audit.Status == "quota_exceeded" {
			alerts.Warning++
			reasons["admission_limited"] = true
		}
	}
	alerts.Total = alerts.Critical + alerts.Warning
	for reason := range reasons {
		alerts.Reasons = append(alerts.Reasons, reason)
	}
	sort.Strings(alerts.Reasons)
	return alerts
}

func buildAgentAlertPolicy(alerts AgentAlertSummaryResponse, preference domain.AgentNotificationPreference) AgentAlertPolicyResponse {
	preference = normalizeAgentPolicyPreference(preference)
	enabledReasons := []string{}
	mutedReasons := []string{}
	decisions := make([]AgentAlertPolicyDecisionResponse, 0, len(alerts.Reasons))
	for _, reason := range alerts.Reasons {
		enabled := agentAlertReasonEnabled(reason, preference)
		action := "audit_only"
		if enabled {
			action = "notify_and_audit"
			enabledReasons = append(enabledReasons, reason)
		} else {
			mutedReasons = append(mutedReasons, reason)
		}
		decisions = append(decisions, AgentAlertPolicyDecisionResponse{
			Reason:   reason,
			Severity: agentAlertReasonSeverity(reason),
			Enabled:  enabled,
			Action:   action,
		})
	}
	status := "inactive"
	if len(enabledReasons) > 0 {
		status = "active"
	} else if len(mutedReasons) > 0 {
		status = "muted"
	}
	return AgentAlertPolicyResponse{
		Status:         status,
		Summary:        fmt.Sprintf("%d alert reasons enabled, %d muted", len(enabledReasons), len(mutedReasons)),
		EnabledReasons: enabledReasons,
		MutedReasons:   mutedReasons,
		Decisions:      decisions,
	}
}

func agentAlertReasonEnabled(reason string, preference domain.AgentNotificationPreference) bool {
	switch reason {
	case "plan_failed", "scheduled_task_failed", "notification_failed":
		return preference.FailureNotificationsEnabled
	case "low_quality":
		return preference.QualityHandoffThreshold > 0
	case "handoff_required":
		return preference.HandoffOnFailure || preference.HandoffOnPermission || preference.HandoffOnBudget
	case "quota_exceeded", "admission_limited":
		return preference.DailyTaskQuota > 0 || preference.DailyExternalCallQuota > 0 || preference.DailyCapabilityCallQuota > 0
	case "scheduled_task_warning":
		return preference.ProcessNotificationsEnabled
	default:
		return true
	}
}

func agentAlertReasonSeverity(reason string) string {
	switch reason {
	case "plan_failed", "scheduled_task_failed", "notification_failed":
		return "critical"
	default:
		return "warning"
	}
}

func buildAgentCostTrend(plans []domain.AgentPlan, audits []domain.AgentAuditLog) []AgentCostTrendBucketResponse {
	buckets := map[string]*AgentCostTrendBucketResponse{}
	for _, plan := range plans {
		day := plan.CreatedAt.UTC().Format("2006-01-02")
		if plan.CreatedAt.IsZero() {
			day = plan.UpdatedAt.UTC().Format("2006-01-02")
		}
		if day == "0001-01-01" {
			continue
		}
		bucket := buckets[day]
		if bucket == nil {
			bucket = &AgentCostTrendBucketResponse{Date: day}
			buckets[day] = bucket
		}
		cost := metadataMap(plan.Metadata, "cost_summary")
		if cost != nil {
			bucket.ToolCalls += metadataNumber(cost, "tool_calls")
			bucket.ExternalCalls += metadataNumber(cost, "external_calls")
			bucket.EstimatedTokens += metadataNumber(cost, "estimated_tokens")
			bucket.RetryCount += metadataNumber(cost, "retry_count")
			bucket.NotificationCount += metadataNumber(cost, "notification_count")
			continue
		}
		for _, step := range plan.Steps {
			if strings.TrimSpace(step.CapabilityKey) == "" {
				continue
			}
			bucket.ToolCalls++
			bucket.RetryCount += step.RetryCount
			if agentCapabilityIsExternal(step.CapabilityKey) {
				bucket.ExternalCalls++
			}
			bucket.EstimatedTokens += agentTextTokenEstimate(step.InputSummary)
			bucket.EstimatedTokens += agentTextTokenEstimate(step.OutputSummary)
		}
	}
	for _, audit := range audits {
		if !(strings.Contains(audit.EventType, "reply_") || strings.Contains(audit.EventType, "report") || strings.Contains(audit.EventType, "notification")) {
			continue
		}
		day := audit.CreatedAt.UTC().Format("2006-01-02")
		if audit.CreatedAt.IsZero() {
			continue
		}
		bucket := buckets[day]
		if bucket == nil {
			bucket = &AgentCostTrendBucketResponse{Date: day}
			buckets[day] = bucket
		}
		bucket.NotificationCount++
	}
	days := make([]string, 0, len(buckets))
	for day := range buckets {
		days = append(days, day)
	}
	sort.Strings(days)
	if len(days) > 7 {
		days = days[len(days)-7:]
	}
	trend := make([]AgentCostTrendBucketResponse, 0, len(days))
	for _, day := range days {
		trend = append(trend, *buckets[day])
	}
	return trend
}
