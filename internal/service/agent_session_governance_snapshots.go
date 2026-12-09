package service

import (
	"context"
	"messagefeed/internal/domain"
	"time"
)

func (s *AgentSessionService) agentNotificationPreference(ctx context.Context, userID int64) domain.AgentNotificationPreference {
	if s == nil || s.repository == nil || userID < 1 {
		return defaultAgentNotificationPreference(userID, time.Time{})
	}
	type preferenceRepository interface {
		GetAgentNotificationPreference(context.Context, int64) (domain.AgentNotificationPreference, error)
	}
	store, ok := any(s.repository).(preferenceRepository)
	if !ok {
		return defaultAgentNotificationPreference(userID, s.now().UTC())
	}
	preference, err := store.GetAgentNotificationPreference(ctx, userID)
	if err != nil {
		return defaultAgentNotificationPreference(userID, s.now().UTC())
	}
	return normalizeAgentPolicyPreference(preference)
}
func (s *AgentSessionService) recordAgentFeedbackSLAReportSnapshot(ctx context.Context, userID int64, report AgentFeedbackSLAReportResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.feedback_sla_report_snapshot",
		Status:    report.Status,
		Message:   report.Summary,
		Metadata: domain.AgentJSON{
			"first_response_rate": report.FirstResponseRate,
			"resolve_rate":        report.ResolveRate,
			"timeout_count":       report.TimeoutCount,
			"waiting_user_count":  report.WaitingUserCount,
			"handoff_count":       report.HandoffCount,
			"report_audit_event":  report.ReportAuditEvent,
			"check_count":         len(report.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentAlertAutoRecoverySnapshot(ctx context.Context, userID int64, recovery AgentAlertAutoRecoveryResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.alert_auto_recovery_snapshot",
		Status:    recovery.Status,
		Message:   recovery.Summary,
		Metadata: domain.AgentJSON{
			"recovery_trigger":    recovery.RecoveryTrigger,
			"recovery_notice":     recovery.RecoveryNotice,
			"suppression_release": recovery.SuppressionRelease,
			"reopen_condition":    recovery.ReopenCondition,
			"handoff_state":       recovery.HandoffState,
			"audit_evidence":      recovery.AuditEvidence,
			"check_count":         len(recovery.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentOperationsEvidenceSnapshot(ctx context.Context, userID int64, evidence AgentOperationsEvidenceResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.operations_evidence_snapshot",
		Status:    evidence.Status,
		Message:   evidence.Summary,
		Metadata: domain.AgentJSON{
			"execution_record_status":  evidence.ExecutionRecordStatus,
			"approval_callback_status": evidence.ApprovalCallbackStatus,
			"sla_report_status":        evidence.SLAReportStatus,
			"auto_recovery_status":     evidence.AutoRecoveryStatus,
			"audit_status":             evidence.AuditStatus,
			"next_action":              evidence.NextAction,
			"check_count":              len(evidence.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentUnifiedProgressComponentSnapshot(ctx context.Context, userID int64, component AgentUnifiedProgressComponentResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.unified_progress_component_snapshot",
		Status:    component.Status,
		Message:   component.Summary,
		Metadata: domain.AgentJSON{
			"component_key":    component.ComponentKey,
			"web_status":       component.WebStatus,
			"wechat_status":    component.WeChatStatus,
			"event_cursor":     component.EventCursor,
			"refresh_strategy": component.RefreshStrategy,
			"audit_evidence":   component.AuditEvidence,
			"check_count":      len(component.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentEvidenceDetailPageSnapshot(ctx context.Context, userID int64, page AgentEvidenceDetailPageResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.evidence_detail_page_snapshot",
		Status:    page.Status,
		Message:   page.Summary,
		Metadata: domain.AgentJSON{
			"detail_entry":     page.DetailEntry,
			"record_count":     page.RecordCount,
			"audit_event":      page.AuditEvent,
			"replay_entry":     page.ReplayEntry,
			"visibility":       page.Visibility,
			"retention_policy": page.RetentionPolicy,
			"check_count":      len(page.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentCallbackReplayToolSnapshot(ctx context.Context, userID int64, tool AgentCallbackReplayToolResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.callback_replay_tool_snapshot",
		Status:    tool.Status,
		Message:   tool.Summary,
		Metadata: domain.AgentJSON{
			"callback_key":      tool.CallbackKey,
			"replay_entry":      tool.ReplayEntry,
			"signature_review":  tool.SignatureReview,
			"idempotency_guard": tool.IdempotencyGuard,
			"failure_fallback":  tool.FailureFallback,
			"audit_evidence":    tool.AuditEvidence,
			"check_count":       len(tool.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentRecoveryPolicyConfigSnapshot(ctx context.Context, userID int64, config AgentRecoveryPolicyConfigResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.recovery_policy_config_snapshot",
		Status:    config.Status,
		Message:   config.Summary,
		Metadata: domain.AgentJSON{
			"policy_key":         config.PolicyKey,
			"recovery_trigger":   config.RecoveryTrigger,
			"suppression_window": config.SuppressionWindow,
			"reopen_condition":   config.ReopenCondition,
			"handoff_state":      config.HandoffState,
			"default_policy":     config.DefaultPolicy,
			"check_count":        len(config.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentDualEndProgressEvidenceSnapshot(ctx context.Context, userID int64, evidence AgentDualEndProgressEvidenceResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.dual_end_progress_evidence_snapshot",
		Status:    evidence.Status,
		Message:   evidence.Summary,
		Metadata: domain.AgentJSON{
			"unified_progress_status": evidence.UnifiedProgressStatus,
			"evidence_detail_status":  evidence.EvidenceDetailStatus,
			"callback_replay_status":  evidence.CallbackReplayStatus,
			"recovery_policy_status":  evidence.RecoveryPolicyStatus,
			"audit_status":            evidence.AuditStatus,
			"next_action":             evidence.NextAction,
			"check_count":             len(evidence.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWeChatProgressCardSnapshot(ctx context.Context, userID int64, card AgentWeChatProgressCardResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.wechat_progress_card_snapshot",
		Status:    card.Status,
		Message:   card.Summary,
		Metadata: domain.AgentJSON{
			"card_key":         card.CardKey,
			"phase_status":     card.PhaseStatus,
			"progress_percent": card.ProgressPercent,
			"detail_entry":     card.DetailEntry,
			"actions":          card.Actions,
			"fallback_text":    card.FallbackText,
			"check_count":      len(card.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWebEvidenceInteractionSnapshot(ctx context.Context, userID int64, interaction AgentWebEvidenceInteractionResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.web_evidence_interaction_snapshot",
		Status:    interaction.Status,
		Message:   interaction.Summary,
		Metadata: domain.AgentJSON{
			"filters":        interaction.Filters,
			"expandable":     interaction.Expandable,
			"replay_entry":   interaction.ReplayEntry,
			"audit_display":  interaction.AuditDisplay,
			"retention_hint": interaction.RetentionHint,
			"visibility":     interaction.Visibility,
			"check_count":    len(interaction.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentCallbackReplayPermissionSnapshot(ctx context.Context, userID int64, permission AgentCallbackReplayPermissionResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.callback_replay_permission_snapshot",
		Status:    permission.Status,
		Message:   permission.Summary,
		Metadata: domain.AgentJSON{
			"permission_key":    permission.PermissionKey,
			"allowed_roles":     permission.AllowedRoles,
			"idempotency_guard": permission.IdempotencyGuard,
			"signature_review":  permission.SignatureReview,
			"failure_fallback":  permission.FailureFallback,
			"audit_event":       permission.AuditEvent,
			"check_count":       len(permission.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentRecoveryPolicyAuditSnapshot(ctx context.Context, userID int64, audit AgentRecoveryPolicyAuditResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.recovery_policy_audit_snapshot",
		Status:    audit.Status,
		Message:   audit.Summary,
		Metadata: domain.AgentJSON{
			"change_key":      audit.ChangeKey,
			"old_policy":      audit.OldPolicy,
			"new_policy":      audit.NewPolicy,
			"approval_status": audit.ApprovalStatus,
			"rollback_path":   audit.RollbackPath,
			"audit_evidence":  audit.AuditEvidence,
			"check_count":     len(audit.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentDualEndInteractionSnapshot(ctx context.Context, userID int64, interaction AgentDualEndInteractionResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.dual_end_interaction_snapshot",
		Status:    interaction.Status,
		Message:   interaction.Summary,
		Metadata: domain.AgentJSON{
			"wechat_progress_card_status":  interaction.WeChatProgressCardStatus,
			"web_evidence_status":          interaction.WebEvidenceStatus,
			"callback_permission_status":   interaction.CallbackPermissionStatus,
			"recovery_policy_audit_status": interaction.RecoveryPolicyAuditStatus,
			"audit_status":                 interaction.AuditStatus,
			"next_action":                  interaction.NextAction,
			"check_count":                  len(interaction.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWeChatTemplateRenderSnapshot(ctx context.Context, userID int64, render AgentWeChatTemplateRenderResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.wechat_template_render_snapshot",
		Status:    render.Status,
		Message:   render.Summary,
		Metadata: domain.AgentJSON{
			"template_key":  render.TemplateKey,
			"render_status": render.RenderStatus,
			"phase_fields":  render.PhaseFields,
			"button_fields": render.ButtonFields,
			"fallback_text": render.FallbackText,
			"send_entry":    render.SendEntry,
			"check_count":   len(render.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWebEvidenceRouteSnapshot(ctx context.Context, userID int64, route AgentWebEvidenceRouteResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.web_evidence_route_snapshot",
		Status:    route.Status,
		Message:   route.Summary,
		Metadata: domain.AgentJSON{
			"route_name":             route.RouteName,
			"path_params":            route.PathParams,
			"filter_params":          route.FilterParams,
			"permission_requirement": route.PermissionRequirement,
			"replay_entry":           route.ReplayEntry,
			"audit_display":          route.AuditDisplay,
			"check_count":            len(route.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentCallbackReplayApprovalSnapshot(ctx context.Context, userID int64, approval AgentCallbackReplayApprovalResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.callback_replay_approval_snapshot",
		Status:    approval.Status,
		Message:   approval.Summary,
		Metadata: domain.AgentJSON{
			"approval_key":    approval.ApprovalKey,
			"request_entry":   approval.RequestEntry,
			"approval_roles":  approval.ApprovalRoles,
			"approval_status": approval.ApprovalStatus,
			"execution_gate":  approval.ExecutionGate,
			"audit_event":     approval.AuditEvent,
			"check_count":     len(approval.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentRecoveryPolicyPersistSnapshot(ctx context.Context, userID int64, persist AgentRecoveryPolicyPersistResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.recovery_policy_persist_snapshot",
		Status:    persist.Status,
		Message:   persist.Summary,
		Metadata: domain.AgentJSON{
			"config_key":         persist.ConfigKey,
			"current_version":    persist.CurrentVersion,
			"pending_version":    persist.PendingVersion,
			"persistence_status": persist.PersistenceStatus,
			"rollback_version":   persist.RollbackVersion,
			"audit_evidence":     persist.AuditEvidence,
			"check_count":        len(persist.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentDualEndInteractionLaunchSnapshot(ctx context.Context, userID int64, launch AgentDualEndInteractionLaunchResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.dual_end_interaction_launch_snapshot",
		Status:    launch.Status,
		Message:   launch.Summary,
		Metadata: domain.AgentJSON{
			"wechat_template_render_status":      launch.WeChatTemplateRenderStatus,
			"web_evidence_route_status":          launch.WebEvidenceRouteStatus,
			"callback_replay_approval_status":    launch.CallbackReplayApprovalStatus,
			"recovery_policy_persistence_status": launch.RecoveryPolicyPersistenceStatus,
			"audit_status":                       launch.AuditStatus,
			"next_action":                        launch.NextAction,
			"check_count":                        len(launch.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWeChatTemplateSendSnapshot(ctx context.Context, userID int64, send AgentWeChatTemplateSendResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.wechat_template_send_snapshot",
		Status:    send.Status,
		Message:   send.Summary,
		Metadata: domain.AgentJSON{
			"message_type":  send.MessageType,
			"title":         send.Title,
			"phase_fields":  send.PhaseFields,
			"button_fields": send.ButtonFields,
			"fallback_text": send.FallbackText,
			"send_entry":    send.SendEntry,
			"send_result":   send.SendResult,
			"audit_event":   send.AuditEvent,
			"check_count":   len(send.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWebEvidenceDetailViewSnapshot(ctx context.Context, userID int64, view AgentWebEvidenceDetailViewResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.web_evidence_detail_view_snapshot",
		Status:    view.Status,
		Message:   view.Summary,
		Metadata: domain.AgentJSON{
			"route_name":      view.RouteName,
			"route_path":      view.RoutePath,
			"plan_param":      view.PlanParam,
			"record_param":    view.RecordParam,
			"record_source":   view.RecordSource,
			"filter_params":   view.FilterParams,
			"audit_events":    view.AuditEvents,
			"replay_entry":    view.ReplayEntry,
			"permission_hint": view.PermissionHint,
			"check_count":     len(view.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentCallbackReplayExecutionSnapshot(ctx context.Context, userID int64, execution AgentCallbackReplayExecutionResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.callback_replay_execution_snapshot",
		Status:    execution.Status,
		Message:   execution.Summary,
		Metadata: domain.AgentJSON{
			"request_entry":    execution.RequestEntry,
			"execute_entry":    execution.ExecuteEntry,
			"approval_status":  execution.ApprovalStatus,
			"execution_gate":   execution.ExecutionGate,
			"idempotency_key":  execution.IdempotencyKey,
			"audit_event":      execution.AuditEvent,
			"failure_fallback": execution.FailureFallback,
			"check_count":      len(execution.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentRecoveryPolicyVersionSnapshot(ctx context.Context, userID int64, version AgentRecoveryPolicyVersionResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.recovery_policy_version_snapshot",
		Status:    version.Status,
		Message:   version.Summary,
		Metadata: domain.AgentJSON{
			"policy_key":       version.PolicyKey,
			"current_version":  version.CurrentVersion,
			"pending_version":  version.PendingVersion,
			"rollback_version": version.RollbackVersion,
			"release_status":   version.ReleaseStatus,
			"config_source":    version.ConfigSource,
			"audit_event":      version.AuditEvent,
			"check_count":      len(version.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentDualEndRealInteractionSnapshot(ctx context.Context, userID int64, interaction AgentDualEndRealInteractionResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.dual_end_real_interaction_snapshot",
		Status:    interaction.Status,
		Message:   interaction.Summary,
		Metadata: domain.AgentJSON{
			"wechat_template_send_status":      interaction.WeChatTemplateSendStatus,
			"web_evidence_detail_status":       interaction.WebEvidenceDetailStatus,
			"callback_replay_execution_status": interaction.CallbackReplayExecutionStatus,
			"recovery_policy_version_status":   interaction.RecoveryPolicyVersionStatus,
			"audit_status":                     interaction.AuditStatus,
			"next_action":                      interaction.NextAction,
			"check_count":                      len(interaction.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWeChatTemplateIntegrationSnapshot(ctx context.Context, userID int64, integration AgentWeChatTemplateIntegrationResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.wechat_template_integration_snapshot",
		Status:    integration.Status,
		Message:   integration.Summary,
		Metadata: domain.AgentJSON{
			"send_path":           integration.SendPath,
			"template_status":     integration.TemplateStatus,
			"fallback_status":     integration.FallbackStatus,
			"degrade_strategy":    integration.DegradeStrategy,
			"message_id_readback": integration.MessageIDReadback,
			"audit_evidence":      integration.AuditEvidence,
			"check_count":         len(integration.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWebEvidenceInteractionDetailSnapshot(ctx context.Context, userID int64, detail AgentWebEvidenceInteractionDetailResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.web_evidence_interaction_detail_snapshot",
		Status:    detail.Status,
		Message:   detail.Summary,
		Metadata: domain.AgentJSON{
			"filter_mode":          detail.FilterMode,
			"expand_mode":          detail.ExpandMode,
			"audit_timeline":       detail.AuditTimeline,
			"replay_request_entry": detail.ReplayRequestEntry,
			"permission_hint":      detail.PermissionHint,
			"check_count":          len(detail.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentCallbackReplaySafetyAuditSnapshot(ctx context.Context, userID int64, audit AgentCallbackReplaySafetyAuditResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.callback_replay_safety_audit_snapshot",
		Status:    audit.Status,
		Message:   audit.Summary,
		Metadata: domain.AgentJSON{
			"idempotency_check": audit.IdempotencyCheck,
			"approval_check":    audit.ApprovalCheck,
			"signature_check":   audit.SignatureCheck,
			"execution_result":  audit.ExecutionResult,
			"failure_audit":     audit.FailureAudit,
			"check_count":       len(audit.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentRecoveryPolicyGrayReleaseSnapshot(ctx context.Context, userID int64, release AgentRecoveryPolicyGrayReleaseResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.recovery_policy_gray_release_snapshot",
		Status:    release.Status,
		Message:   release.Summary,
		Metadata: domain.AgentJSON{
			"gray_stage":         release.GrayStage,
			"release_percent":    release.ReleasePercent,
			"rollback_condition": release.RollbackCondition,
			"approval_status":    release.ApprovalStatus,
			"audit_evidence":     release.AuditEvidence,
			"check_count":        len(release.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentDualEndRunLoopSnapshot(ctx context.Context, userID int64, loop AgentDualEndRunLoopResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.dual_end_run_loop_snapshot",
		Status:    loop.Status,
		Message:   loop.Summary,
		Metadata: domain.AgentJSON{
			"wechat_template_integration_status": loop.WeChatTemplateIntegrationStatus,
			"web_evidence_interaction_status":    loop.WebEvidenceInteractionStatus,
			"callback_replay_safety_status":      loop.CallbackReplaySafetyStatus,
			"recovery_policy_gray_status":        loop.RecoveryPolicyGrayStatus,
			"audit_status":                       loop.AuditStatus,
			"next_action":                        loop.NextAction,
			"check_count":                        len(loop.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWeChatTemplatePilotSnapshot(ctx context.Context, userID int64, pilot AgentWeChatTemplatePilotResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.wechat_template_pilot_snapshot",
		Status:    pilot.Status,
		Message:   pilot.Summary,
		Metadata: domain.AgentJSON{
			"pilot_batch":       pilot.PilotBatch,
			"target_scope":      pilot.TargetScope,
			"template_status":   pilot.TemplateStatus,
			"fallback_hit":      pilot.FallbackHit,
			"message_id_status": pilot.MessageIDStatus,
			"audit_evidence":    pilot.AuditEvidence,
			"check_count":       len(pilot.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWebEvidenceUserActionSnapshot(ctx context.Context, userID int64, action AgentWebEvidenceUserActionResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.web_evidence_user_action_snapshot",
		Status:    action.Status,
		Message:   action.Summary,
		Metadata: domain.AgentJSON{
			"filter_action":     action.FilterAction,
			"expand_action":     action.ExpandAction,
			"timeline_action":   action.TimelineAction,
			"replay_request":    action.ReplayRequest,
			"permission_result": action.PermissionResult,
			"check_count":       len(action.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentCallbackReplayResultTraceSnapshot(ctx context.Context, userID int64, trace AgentCallbackReplayResultTraceResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.callback_replay_result_trace_snapshot",
		Status:    trace.Status,
		Message:   trace.Summary,
		Metadata: domain.AgentJSON{
			"execution_result":  trace.ExecutionResult,
			"idempotency_hit":   trace.IdempotencyHit,
			"approval_decision": trace.ApprovalDecision,
			"signature_result":  trace.SignatureResult,
			"failure_reason":    trace.FailureReason,
			"audit_record":      trace.AuditRecord,
			"check_count":       len(trace.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentRecoveryPolicyAutomationSnapshot(ctx context.Context, userID int64, automation AgentRecoveryPolicyAutomationResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.recovery_policy_automation_snapshot",
		Status:    automation.Status,
		Message:   automation.Summary,
		Metadata: domain.AgentJSON{
			"auto_advance":       automation.AutoAdvance,
			"pause_condition":    automation.PauseCondition,
			"rollback_condition": automation.RollbackCondition,
			"current_percent":    automation.CurrentPercent,
			"next_percent":       automation.NextPercent,
			"audit_evidence":     automation.AuditEvidence,
			"check_count":        len(automation.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentDualEndTaskClosureSnapshot(ctx context.Context, userID int64, closure AgentDualEndTaskClosureResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.dual_end_task_closure_snapshot",
		Status:    closure.Status,
		Message:   closure.Summary,
		Metadata: domain.AgentJSON{
			"wechat_pilot_status":          closure.WeChatPilotStatus,
			"web_evidence_action_status":   closure.WebEvidenceActionStatus,
			"callback_replay_trace_status": closure.CallbackReplayTraceStatus,
			"recovery_automation_status":   closure.RecoveryAutomationStatus,
			"audit_status":                 closure.AuditStatus,
			"next_action":                  closure.NextAction,
			"check_count":                  len(closure.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWeChatTemplatePilotMetricSnapshot(ctx context.Context, userID int64, metric AgentWeChatTemplatePilotMetricResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.wechat_template_pilot_metric_snapshot",
		Status:    metric.Status,
		Message:   metric.Summary,
		Metadata: domain.AgentJSON{
			"batch_id":          metric.BatchID,
			"target_user_scope": metric.TargetUserScope,
			"send_status":       metric.SendStatus,
			"fallback_count":    metric.FallbackCount,
			"message_id_status": metric.MessageIDStatus,
			"audit_ref":         metric.AuditRef,
			"check_count":       len(metric.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWebEvidenceOperationSnapshot(ctx context.Context, userID int64, operation AgentWebEvidenceOperationResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.web_evidence_operation_snapshot",
		Status:    operation.Status,
		Message:   operation.Summary,
		Metadata: domain.AgentJSON{
			"filter_entry":         operation.FilterEntry,
			"expand_entry":         operation.ExpandEntry,
			"timeline_entry":       operation.TimelineEntry,
			"replay_request_entry": operation.ReplayRequestEntry,
			"permission_gate":      operation.PermissionGate,
			"audit_event":          operation.AuditEvent,
			"operation_count":      operation.OperationCount,
			"check_count":          len(operation.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentCallbackReplayResultQuerySnapshot(ctx context.Context, userID int64, query AgentCallbackReplayResultQueryResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.callback_replay_result_query_snapshot",
		Status:    query.Status,
		Message:   query.Summary,
		Metadata: domain.AgentJSON{
			"query_entry":        query.QueryEntry,
			"execution_result":   query.ExecutionResult,
			"idempotency_result": query.IdempotencyResult,
			"approval_decision":  query.ApprovalDecision,
			"signature_result":   query.SignatureResult,
			"failure_reason":     query.FailureReason,
			"audit_ref":          query.AuditRef,
			"check_count":        len(query.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentRecoveryAutomationExecutionSnapshot(ctx context.Context, userID int64, execution AgentRecoveryAutomationExecutionResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.recovery_automation_execution_snapshot",
		Status:    execution.Status,
		Message:   execution.Summary,
		Metadata: domain.AgentJSON{
			"execution_mode":   execution.ExecutionMode,
			"current_percent":  execution.CurrentPercent,
			"next_percent":     execution.NextPercent,
			"advance_decision": execution.AdvanceDecision,
			"pause_gate":       execution.PauseGate,
			"rollback_gate":    execution.RollbackGate,
			"approval_gate":    execution.ApprovalGate,
			"audit_ref":        execution.AuditRef,
			"check_count":      len(execution.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentRealInteractionAutomationSnapshot(ctx context.Context, userID int64, automation AgentRealInteractionAutomationResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.real_interaction_automation_snapshot",
		Status:    automation.Status,
		Message:   automation.Summary,
		Metadata: domain.AgentJSON{
			"pilot_metric_status":       automation.PilotMetricStatus,
			"evidence_operation_status": automation.EvidenceOperationStatus,
			"replay_query_status":       automation.ReplayQueryStatus,
			"recovery_execution_status": automation.RecoveryExecutionStatus,
			"audit_status":              automation.AuditStatus,
			"next_action":               automation.NextAction,
			"check_count":               len(automation.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
func (s *AgentSessionService) recordAgentWeChatWebProgressLinkSnapshot(ctx context.Context, userID int64, link AgentWeChatWebProgressLinkResponse) {
	if s == nil || s.repository == nil || userID < 1 {
		return
	}
	_, _ = s.repository.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    userID,
		EventType: "agent.wechat_web_progress_link_snapshot",
		Status:    link.Status,
		Message:   link.Summary,
		Metadata: domain.AgentJSON{
			"progress_url":     link.ProgressURL,
			"url_source":       link.URLSource,
			"delivery_channel": link.DeliveryChannel,
			"template_status":  link.TemplateStatus,
			"fallback_status":  link.FallbackStatus,
			"browser_target":   link.BrowserTarget,
			"audit_ref":        link.AuditRef,
			"next_action":      link.NextAction,
			"check_count":      len(link.Checks),
		},
		CreatedAt: s.now().UTC(),
	})
}
