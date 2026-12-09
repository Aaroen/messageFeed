package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
	"sort"
	"strings"
	"time"
)

type AgentSessionRepository interface {
	ListAgentSessions(ctx context.Context, userID int64) ([]domain.AgentSession, error)
	GetAgentSession(ctx context.Context, userID int64, sessionID int64) (domain.AgentSession, error)
	CreateAgentSession(ctx context.Context, session domain.AgentSession) (domain.AgentSession, error)
	ListExternalAccounts(ctx context.Context, userID int64) ([]domain.ExternalAccount, error)
	GetExternalAccount(ctx context.Context, userID int64, accountID int64) (domain.ExternalAccount, error)
	SetExternalAccountActiveSession(ctx context.Context, userID int64, externalAccountID int64, sessionID int64) (domain.ExternalAccount, error)
	GetAgentSessionStats(ctx context.Context, userID int64, sessionID int64) (domain.AgentSessionStats, error)
	ClearAgentSessionContext(ctx context.Context, userID int64, sessionID int64, now time.Time) (domain.AgentSessionStats, error)
	RebuildAgentSessionContext(ctx context.Context, userID int64, sessionID int64, now time.Time) (domain.AgentSessionStats, error)
	DeleteAgentSession(ctx context.Context, userID int64, sessionID int64) error
	ListRecentTranscriptEntries(ctx context.Context, options domain.AgentTranscriptListOptions) ([]domain.AgentTranscriptEntry, error)
	ListAgentRunsByTurn(ctx context.Context, userID int64, turnID int64) ([]domain.AgentRun, error)
	GetAgentRunDetail(ctx context.Context, userID int64, runID int64) (domain.AgentRun, error)
	ListAgentPlans(ctx context.Context, userID int64, sessionID int64, turnID int64, limit int) ([]domain.AgentPlan, error)
	GetAgentPlan(ctx context.Context, userID int64, planID int64) (domain.AgentPlan, error)
	GetAgentScheduledTask(ctx context.Context, userID int64, taskID int64) (domain.AgentScheduledTask, error)
	ListAgentScheduledTasks(ctx context.Context, options domain.AgentScheduledTaskListOptions) ([]domain.AgentScheduledTask, error)
	UpdateAgentScheduledTask(ctx context.Context, task domain.AgentScheduledTask) (domain.AgentScheduledTask, error)
	CreateAuditLog(ctx context.Context, log domain.AgentAuditLog) (domain.AgentAuditLog, error)
	ListAgentScheduledTasksByRefs(ctx context.Context, userID int64, planID int64, turnID int64, runID int64, limit int) ([]domain.AgentScheduledTask, error)
	ListAuditLogsByRefs(ctx context.Context, options domain.AgentAuditLogListOptions) ([]domain.AgentAuditLog, error)
	ListAgentMemoryCandidates(ctx context.Context, userID int64, status domain.AgentMemoryCandidateStatus, limit int) ([]domain.AgentMemoryCandidate, error)
	UpdateAgentMemoryCandidateStatus(ctx context.Context, userID int64, candidateID int64, status domain.AgentMemoryCandidateStatus, reason string, now time.Time) (domain.AgentMemoryCandidate, error)
	ApplyAgentMemoryCandidate(ctx context.Context, userID int64, candidateID int64, now time.Time) (domain.AgentMemoryBlock, error)
	ListAgentTraceEvents(ctx context.Context, options domain.AgentTraceEventListOptions) ([]domain.AgentTraceEvent, error)
	ListAgentRecallTraces(ctx context.Context, options domain.AgentRecallTraceListOptions) ([]domain.AgentRecallTrace, error)
	ListAgentEmbeddingTraces(ctx context.Context, options domain.AgentEmbeddingTraceListOptions) ([]domain.AgentEmbeddingTrace, error)
}
type AgentSessionService struct {
	repository     AgentSessionRepository
	embedding      llm.EmbeddingClient
	embeddingModel string
	now            func() time.Time
}
type AgentSessionServiceOption func(*AgentSessionService)

func WithAgentSessionNow(now func() time.Time) AgentSessionServiceOption {
	return func(service *AgentSessionService) {
		if now != nil {
			service.now = now
		}
	}
}
func WithAgentSessionEmbeddingClient(client llm.EmbeddingClient, model string) AgentSessionServiceOption {
	return func(service *AgentSessionService) {
		service.embedding = client
		service.embeddingModel = strings.TrimSpace(model)
	}
}
func NewAgentSessionService(repository AgentSessionRepository, options ...AgentSessionServiceOption) *AgentSessionService {
	service := &AgentSessionService{repository: repository, now: time.Now}
	for _, option := range options {
		option(service)
	}
	return service
}
func (s *AgentSessionService) ListTasks(ctx context.Context, auth CurrentAuth, limit int) (AgentTaskListResult, error) {
	if s == nil || s.repository == nil {
		return AgentTaskListResult{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_tasks_unavailable", "agent task service is unavailable", "service.agent_session.tasks", false, nil)
	}
	if !auth.Authenticated || auth.User.ID < 1 {
		return AgentTaskListResult{}, fmt.Errorf("%w: authenticated user is required", domain.ErrInvalidInput)
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}
	plans, err := s.repository.ListAgentPlans(ctx, auth.User.ID, 0, 0, limit)
	if err != nil {
		return AgentTaskListResult{}, err
	}
	scheduledTasks, err := s.repository.ListAgentScheduledTasks(ctx, domain.AgentScheduledTaskListOptions{UserID: auth.User.ID, Limit: limit})
	if err != nil {
		return AgentTaskListResult{}, err
	}
	items := make([]AgentTaskSummaryResponse, 0, len(plans)+len(scheduledTasks))
	for _, plan := range plans {
		items = append(items, agentTaskSummaryFromPlan(plan))
	}
	for _, task := range scheduledTasks {
		items = append(items, agentTaskSummaryFromScheduledTask(task))
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].UpdatedAt > items[j].UpdatedAt
	})
	if len(items) > limit {
		items = items[:limit]
	}
	auditLogs, _ := s.repository.ListAuditLogsByRefs(ctx, domain.AgentAuditLogListOptions{UserID: auth.User.ID, Limit: 100})
	preference := s.agentNotificationPreference(ctx, auth.User.ID)
	alerts := buildAgentAlertSummary(plans, scheduledTasks, auditLogs)
	alertPolicy := buildAgentAlertPolicy(alerts, preference)
	sla := buildAgentSLASummary(plans, scheduledTasks, auditLogs)
	cost := buildAgentTaskCostSummary(plans, scheduledTasks, auditLogs)
	deployment := buildAgentDeploymentVerification(plans)
	trendSnapshot := buildAgentTrendSnapshot(plans, scheduledTasks, auditLogs)
	drill := buildAgentProductionDrill(deployment, auditLogs, s.now().UTC())
	wechatComponents := buildAgentWeChatComponentSet(plans, scheduledTasks)
	loadTest := buildAgentLoadTestSummary(plans, scheduledTasks, auditLogs)
	wechatCallback := buildAgentWeChatCallbackReadiness(auditLogs, wechatComponents)
	writeSandbox := buildAgentWriteSandbox(plans, auditLogs)
	e2e := buildAgentE2EAcceptance(plans, scheduledTasks, auditLogs, wechatComponents)
	realIntegration := buildAgentRealIntegrationReadiness(deployment, wechatCallback, drill, alertPolicy, auditLogs)
	wechatNative := buildAgentWeChatNativeActions(wechatComponents)
	writeLeastPrivilege := buildAgentWriteLeastPrivilege(writeSandbox, plans, auditLogs)
	opsAcceptance := buildAgentOpsAcceptance(deployment, drill, alerts, alertPolicy, trendSnapshot, loadTest, wechatCallback, writeLeastPrivilege)
	wechatNativePayload := buildAgentWeChatNativePayload(wechatNative)
	writeGray := buildAgentWriteGrayPolicy(writeLeastPrivilege, alertPolicy)
	alertChannel := buildAgentAlertChannel(alerts, alertPolicy, wechatComponents, wechatNativePayload)
	launchDrill := buildAgentLaunchDrillRecord(opsAcceptance, realIntegration, writeGray, alertChannel, s.now().UTC())
	wechatNativeIntegration := buildAgentWeChatNativeIntegration(wechatNativePayload, launchDrill)
	writeReplay := buildAgentWriteReplay(writeGray, writeLeastPrivilege, plans, auditLogs)
	launchApproval := buildAgentLaunchApproval(launchDrill, plans, auditLogs)
	dailyReport := buildAgentDailyReport(plans, scheduledTasks, auditLogs, alerts, trendSnapshot, s.now().UTC())
	preprod := buildAgentPreprodAcceptance(deployment, realIntegration, opsAcceptance, alertChannel)
	buttonLoop := buildAgentButtonLoop(wechatNativePayload, wechatNativeIntegration)
	writeExecute := buildAgentWriteExecute(writeReplay, writeLeastPrivilege)
	dailyPersist := buildAgentDailyPersist(dailyReport, s.now().UTC())
	postLaunchMonitor := buildAgentPostLaunchMonitor(deployment, sla, alerts, cost, trendSnapshot, scheduledTasks)
	releaseApproval := buildAgentReleaseApprovalExecution(launchApproval, auditLogs)
	buttonCallback := buildAgentButtonCallback(buttonLoop, wechatCallback, auditLogs)
	writeAudit := buildAgentWriteAuditReview(writeExecute, plans, auditLogs)
	dailySend := buildAgentDailySend(dailyPersist, dailyReport, scheduledTasks, auditLogs)
	monitorAlert := buildAgentMonitorAlertDrill(postLaunchMonitor, alertChannel, alerts, sla, auditLogs)
	buttonDirectControl := buildAgentButtonDirectControl(buttonCallback, auditLogs)
	wechatE2E := buildAgentWeChatE2EAcceptance(wechatCallback, buttonDirectControl, dailySend, buttonLoop, auditLogs)
	releaseWindow := buildAgentReleaseWindowReadiness(preprod, releaseApproval, monitorAlert, dailySend, auditLogs)
	writeGrayExpansion := buildAgentWriteGrayExpansion(writeGray, writeAudit)
	externalMonitor := buildAgentExternalMonitorIntegration(monitorAlert, alertChannel)
	releaseWindowExecution := buildAgentReleaseWindowExecution(releaseWindow, releaseApproval, monitorAlert, dailySend, auditLogs)
	externalMonitorRuntime := buildAgentExternalMonitorRuntime(externalMonitor, monitorAlert, dailySend, buttonDirectControl)
	writeGrayReview := buildAgentWriteGrayReview(writeGrayExpansion, writeLeastPrivilege, writeAudit)
	wechatAcceptanceReview := buildAgentWeChatAcceptanceReview(wechatE2E, buttonDirectControl, dailySend, buttonLoop, auditLogs)
	operationsDailyClosure := buildAgentOperationsDailyClosure(dailySend, monitorAlert, buttonDirectControl, releaseWindowExecution, auditLogs)
	productionRelease := buildAgentProductionRelease(releaseWindowExecution, releaseApproval, preprod, dailySend, auditLogs)
	externalMonitorConfig := buildAgentExternalMonitorConfig(externalMonitorRuntime, dailySend)
	writeRamp := buildAgentWriteRamp(writeGrayReview)
	wechatSignoff := buildAgentWeChatSignoff(wechatAcceptanceReview)
	operationsHandoff := buildAgentOperationsHandoff(productionRelease, externalMonitorConfig, writeRamp, wechatSignoff, auditLogs)
	productionExecution := buildAgentProductionExecution(productionRelease, operationsHandoff, auditLogs)
	monitorIntegration := buildAgentMonitorIntegration(externalMonitorConfig, externalMonitorRuntime)
	writeRampPolicy := buildAgentWriteRampPolicy(writeRamp)
	wechatFinalReport := buildAgentWeChatFinalReport(wechatSignoff, dailySend, dailyReport, auditLogs)
	launchRuntimeOverview := buildAgentLaunchRuntimeOverview(productionExecution, monitorIntegration, writeRampPolicy, wechatFinalReport, auditLogs)
	runtimeParameters := buildAgentRuntimeParameters(writeRampPolicy, monitorIntegration, wechatFinalReport)
	monitorReadback := buildAgentMonitorReadback(monitorIntegration, wechatFinalReport, s.now().UTC())
	writeRampRecommendation := buildAgentWriteRampRecommendation(writeRampPolicy, monitorReadback)
	wechatUserFeedback := buildAgentWeChatUserFeedback(wechatFinalReport, wechatSignoff, buttonDirectControl)
	operationsRuntimeClosure := buildAgentOperationsRuntimeClosure(runtimeParameters, monitorReadback, writeRampRecommendation, wechatUserFeedback, auditLogs)
	opsPanelConfig := buildAgentOpsPanelConfig(runtimeParameters, monitorReadback, writeRampRecommendation, wechatUserFeedback)
	monitorAutoReport := buildAgentMonitorAutoReport(monitorReadback, wechatFinalReport, wechatUserFeedback, auditLogs)
	writeRampStage := buildAgentWriteRampStage(writeRampRecommendation)
	wechatFeedbackLoop := buildAgentWeChatFeedbackLoop(wechatUserFeedback, wechatFinalReport, buttonDirectControl)
	operationsClosedLoop := buildAgentOperationsClosedLoop(opsPanelConfig, monitorAutoReport, writeRampStage, wechatFeedbackLoop, auditLogs)
	opsDashboardInteraction := buildAgentOpsDashboardInteraction(opsPanelConfig, operationsClosedLoop)
	alertDedupeEscalation := buildAgentAlertDedupeEscalation(monitorAutoReport, monitorReadback)
	writeStageRecord := buildAgentWriteStageRecord(writeRampStage, writeRampRecommendation)
	wechatFeedbackTicket := buildAgentWeChatFeedbackTicket(wechatFeedbackLoop)
	operationsHandling := buildAgentOperationsHandling(opsDashboardInteraction, alertDedupeEscalation, writeStageRecord, wechatFeedbackTicket, auditLogs)
	opsActionDefinition := buildAgentOpsActionDefinition(opsDashboardInteraction, operationsHandling)
	alertEscalationPolicy := buildAgentAlertEscalationPolicy(alertDedupeEscalation, alertChannel)
	writeStageApproval := buildAgentWriteStageApproval(writeStageRecord, writeRampPolicy, releaseApproval)
	feedbackTicketLifecycle := buildAgentFeedbackTicketLifecycle(wechatFeedbackTicket, wechatFeedbackLoop)
	operationsActionClosure := buildAgentOperationsActionClosure(opsActionDefinition, alertEscalationPolicy, writeStageApproval, feedbackTicketLifecycle, auditLogs)
	opsAPIExecution := buildAgentOpsAPIExecution(opsActionDefinition, operationsActionClosure)
	alertEscalationReceipt := buildAgentAlertEscalationReceipt(alertEscalationPolicy)
	writeApprovalButton := buildAgentWriteApprovalButton(writeStageApproval)
	feedbackTicketSLA := buildAgentFeedbackTicketSLA(feedbackTicketLifecycle)
	operationsExecution := buildAgentOperationsExecution(opsAPIExecution, alertEscalationReceipt, writeApprovalButton, feedbackTicketSLA, auditLogs)
	opsExecutionRecord := buildAgentOpsExecutionRecord(opsAPIExecution)
	wechatApprovalCallback := buildAgentWeChatApprovalCallback(writeApprovalButton)
	feedbackSLAReport := buildAgentFeedbackSLAReport(feedbackTicketSLA)
	alertAutoRecovery := buildAgentAlertAutoRecovery(alertEscalationReceipt)
	operationsEvidence := buildAgentOperationsEvidence(opsExecutionRecord, wechatApprovalCallback, feedbackSLAReport, alertAutoRecovery, auditLogs)
	unifiedProgressComponent := buildAgentUnifiedProgressComponent(items, operationsEvidence)
	evidenceDetailPage := buildAgentEvidenceDetailPage(opsExecutionRecord, operationsEvidence)
	callbackReplayTool := buildAgentCallbackReplayTool(wechatApprovalCallback)
	recoveryPolicyConfig := buildAgentRecoveryPolicyConfig(alertAutoRecovery)
	dualEndProgressEvidence := buildAgentDualEndProgressEvidence(unifiedProgressComponent, evidenceDetailPage, callbackReplayTool, recoveryPolicyConfig, auditLogs)
	wechatProgressCard := buildAgentWeChatProgressCard(unifiedProgressComponent, evidenceDetailPage)
	webEvidenceInteraction := buildAgentWebEvidenceInteraction(evidenceDetailPage)
	callbackReplayPermission := buildAgentCallbackReplayPermission(callbackReplayTool)
	recoveryPolicyAudit := buildAgentRecoveryPolicyAudit(recoveryPolicyConfig)
	dualEndInteraction := buildAgentDualEndInteraction(wechatProgressCard, webEvidenceInteraction, callbackReplayPermission, recoveryPolicyAudit, auditLogs)
	wechatTemplateRender := buildAgentWeChatTemplateRender(wechatProgressCard)
	webEvidenceRoute := buildAgentWebEvidenceRoute(webEvidenceInteraction)
	callbackReplayApproval := buildAgentCallbackReplayApproval(callbackReplayPermission)
	recoveryPolicyPersist := buildAgentRecoveryPolicyPersist(recoveryPolicyAudit)
	dualEndInteractionLaunch := buildAgentDualEndInteractionLaunch(wechatTemplateRender, webEvidenceRoute, callbackReplayApproval, recoveryPolicyPersist, auditLogs)
	wechatTemplateSend := buildAgentWeChatTemplateSend(wechatTemplateRender)
	webEvidenceDetailView := buildAgentWebEvidenceDetailView(webEvidenceRoute)
	callbackReplayExecution := buildAgentCallbackReplayExecution(callbackReplayApproval)
	recoveryPolicyVersion := buildAgentRecoveryPolicyVersion(recoveryPolicyPersist)
	dualEndRealInteraction := buildAgentDualEndRealInteraction(wechatTemplateSend, webEvidenceDetailView, callbackReplayExecution, recoveryPolicyVersion, auditLogs)
	wechatTemplateIntegration := buildAgentWeChatTemplateIntegration(wechatTemplateSend)
	webEvidenceInteractionDetail := buildAgentWebEvidenceInteractionDetail(webEvidenceDetailView)
	callbackReplaySafetyAudit := buildAgentCallbackReplaySafetyAudit(callbackReplayExecution)
	recoveryPolicyGrayRelease := buildAgentRecoveryPolicyGrayRelease(recoveryPolicyVersion)
	dualEndRunLoop := buildAgentDualEndRunLoop(wechatTemplateIntegration, webEvidenceInteractionDetail, callbackReplaySafetyAudit, recoveryPolicyGrayRelease, auditLogs)
	wechatTemplatePilot := buildAgentWeChatTemplatePilot(wechatTemplateIntegration, s.now().UTC())
	webEvidenceUserAction := buildAgentWebEvidenceUserAction(webEvidenceInteractionDetail)
	callbackReplayResultTrace := buildAgentCallbackReplayResultTrace(callbackReplaySafetyAudit)
	recoveryPolicyAutomation := buildAgentRecoveryPolicyAutomation(recoveryPolicyGrayRelease)
	dualEndTaskClosure := buildAgentDualEndTaskClosure(wechatTemplatePilot, webEvidenceUserAction, callbackReplayResultTrace, recoveryPolicyAutomation, auditLogs)
	wechatTemplatePilotMetric := buildAgentWeChatTemplatePilotMetric(wechatTemplatePilot, auditLogs)
	webEvidenceOperation := buildAgentWebEvidenceOperation(webEvidenceUserAction, auditLogs)
	callbackReplayResultQuery := buildAgentCallbackReplayResultQuery(callbackReplayResultTrace, auditLogs)
	recoveryAutomationExecution := buildAgentRecoveryAutomationExecution(recoveryPolicyAutomation, auditLogs)
	realInteractionAutomation := buildAgentRealInteractionAutomation(wechatTemplatePilotMetric, webEvidenceOperation, callbackReplayResultQuery, recoveryAutomationExecution, auditLogs)
	wechatWebProgressLink := buildAgentWeChatWebProgressLink(items, wechatTemplateSend, realInteractionAutomation, auditLogs)
	s.recordAgentProductionDrillSnapshot(ctx, auth.User.ID, drill, trendSnapshot)
	s.recordAgentAlertPolicyDecision(ctx, auth.User.ID, alertPolicy, alerts)
	s.recordAgentWriteSandboxSnapshot(ctx, auth.User.ID, writeSandbox)
	s.recordAgentE2EAcceptanceSnapshot(ctx, auth.User.ID, e2e, loadTest, wechatCallback)
	s.recordAgentRealIntegrationSnapshot(ctx, auth.User.ID, realIntegration)
	s.recordAgentOpsAcceptanceSnapshot(ctx, auth.User.ID, opsAcceptance, writeLeastPrivilege)
	s.recordAgentWriteGraySnapshot(ctx, auth.User.ID, writeGray)
	s.recordAgentAlertChannelSnapshot(ctx, auth.User.ID, alertChannel)
	s.recordAgentLaunchDrillRecord(ctx, auth.User.ID, launchDrill)
	s.recordAgentWeChatNativeIntegrationSnapshot(ctx, auth.User.ID, wechatNativeIntegration)
	s.recordAgentWriteReplaySnapshot(ctx, auth.User.ID, writeReplay)
	s.recordAgentLaunchApprovalSnapshot(ctx, auth.User.ID, launchApproval)
	s.recordAgentDailyReportSnapshot(ctx, auth.User.ID, dailyReport)
	s.recordAgentPreprodAcceptanceSnapshot(ctx, auth.User.ID, preprod)
	s.recordAgentButtonLoopSnapshot(ctx, auth.User.ID, buttonLoop)
	s.recordAgentWriteExecuteSnapshot(ctx, auth.User.ID, writeExecute)
	s.recordAgentDailyPersistSnapshot(ctx, auth.User.ID, dailyPersist)
	s.recordAgentPostLaunchMonitorSnapshot(ctx, auth.User.ID, postLaunchMonitor)
	s.recordAgentReleaseApprovalSnapshot(ctx, auth.User.ID, releaseApproval)
	s.recordAgentButtonCallbackSnapshot(ctx, auth.User.ID, buttonCallback)
	s.recordAgentWriteAuditReviewSnapshot(ctx, auth.User.ID, writeAudit)
	s.recordAgentDailySendSnapshot(ctx, auth.User.ID, dailySend)
	s.recordAgentMonitorAlertDrillSnapshot(ctx, auth.User.ID, monitorAlert)
	s.recordAgentButtonDirectControlSnapshot(ctx, auth.User.ID, buttonDirectControl)
	s.recordAgentWeChatE2EAcceptanceSnapshot(ctx, auth.User.ID, wechatE2E)
	s.recordAgentReleaseWindowReadinessSnapshot(ctx, auth.User.ID, releaseWindow)
	s.recordAgentWriteGrayExpansionSnapshot(ctx, auth.User.ID, writeGrayExpansion)
	s.recordAgentExternalMonitorIntegrationSnapshot(ctx, auth.User.ID, externalMonitor)
	s.recordAgentReleaseWindowExecutionSnapshot(ctx, auth.User.ID, releaseWindowExecution)
	s.recordAgentExternalMonitorRuntimeSnapshot(ctx, auth.User.ID, externalMonitorRuntime)
	s.recordAgentWriteGrayReviewSnapshot(ctx, auth.User.ID, writeGrayReview)
	s.recordAgentWeChatAcceptanceReviewSnapshot(ctx, auth.User.ID, wechatAcceptanceReview)
	s.recordAgentOperationsDailyClosureSnapshot(ctx, auth.User.ID, operationsDailyClosure)
	s.recordAgentProductionReleaseSnapshot(ctx, auth.User.ID, productionRelease)
	s.recordAgentExternalMonitorConfigSnapshot(ctx, auth.User.ID, externalMonitorConfig)
	s.recordAgentWriteRampSnapshot(ctx, auth.User.ID, writeRamp)
	s.recordAgentWeChatSignoffSnapshot(ctx, auth.User.ID, wechatSignoff)
	s.recordAgentOperationsHandoffSnapshot(ctx, auth.User.ID, operationsHandoff)
	s.recordAgentProductionExecutionSnapshot(ctx, auth.User.ID, productionExecution)
	s.recordAgentMonitorIntegrationSnapshot(ctx, auth.User.ID, monitorIntegration)
	s.recordAgentWriteRampPolicySnapshot(ctx, auth.User.ID, writeRampPolicy)
	s.recordAgentWeChatFinalReportSnapshot(ctx, auth.User.ID, wechatFinalReport)
	s.recordAgentLaunchRuntimeOverviewSnapshot(ctx, auth.User.ID, launchRuntimeOverview)
	s.recordAgentRuntimeParametersSnapshot(ctx, auth.User.ID, runtimeParameters)
	s.recordAgentMonitorReadbackSnapshot(ctx, auth.User.ID, monitorReadback)
	s.recordAgentWriteRampRecommendationSnapshot(ctx, auth.User.ID, writeRampRecommendation)
	s.recordAgentWeChatUserFeedbackSnapshot(ctx, auth.User.ID, wechatUserFeedback)
	s.recordAgentOperationsRuntimeClosureSnapshot(ctx, auth.User.ID, operationsRuntimeClosure)
	s.recordAgentOpsPanelConfigSnapshot(ctx, auth.User.ID, opsPanelConfig)
	s.recordAgentMonitorAutoReportSnapshot(ctx, auth.User.ID, monitorAutoReport)
	s.recordAgentWriteRampStageSnapshot(ctx, auth.User.ID, writeRampStage)
	s.recordAgentWeChatFeedbackLoopSnapshot(ctx, auth.User.ID, wechatFeedbackLoop)
	s.recordAgentOperationsClosedLoopSnapshot(ctx, auth.User.ID, operationsClosedLoop)
	s.recordAgentOpsDashboardInteractionSnapshot(ctx, auth.User.ID, opsDashboardInteraction)
	s.recordAgentAlertDedupeEscalationSnapshot(ctx, auth.User.ID, alertDedupeEscalation)
	s.recordAgentWriteStageRecordSnapshot(ctx, auth.User.ID, writeStageRecord)
	s.recordAgentWeChatFeedbackTicketSnapshot(ctx, auth.User.ID, wechatFeedbackTicket)
	s.recordAgentOperationsHandlingSnapshot(ctx, auth.User.ID, operationsHandling)
	s.recordAgentOpsActionDefinitionSnapshot(ctx, auth.User.ID, opsActionDefinition)
	s.recordAgentAlertEscalationPolicySnapshot(ctx, auth.User.ID, alertEscalationPolicy)
	s.recordAgentWriteStageApprovalSnapshot(ctx, auth.User.ID, writeStageApproval)
	s.recordAgentFeedbackTicketLifecycleSnapshot(ctx, auth.User.ID, feedbackTicketLifecycle)
	s.recordAgentOperationsActionClosureSnapshot(ctx, auth.User.ID, operationsActionClosure)
	s.recordAgentOpsAPIExecutionSnapshot(ctx, auth.User.ID, opsAPIExecution)
	s.recordAgentAlertEscalationReceiptSnapshot(ctx, auth.User.ID, alertEscalationReceipt)
	s.recordAgentWriteApprovalButtonSnapshot(ctx, auth.User.ID, writeApprovalButton)
	s.recordAgentFeedbackTicketSLASnapshot(ctx, auth.User.ID, feedbackTicketSLA)
	s.recordAgentOperationsExecutionSnapshot(ctx, auth.User.ID, operationsExecution)
	s.recordAgentOpsExecutionRecordSnapshot(ctx, auth.User.ID, opsExecutionRecord)
	s.recordAgentWeChatApprovalCallbackSnapshot(ctx, auth.User.ID, wechatApprovalCallback)
	s.recordAgentFeedbackSLAReportSnapshot(ctx, auth.User.ID, feedbackSLAReport)
	s.recordAgentAlertAutoRecoverySnapshot(ctx, auth.User.ID, alertAutoRecovery)
	s.recordAgentOperationsEvidenceSnapshot(ctx, auth.User.ID, operationsEvidence)
	s.recordAgentUnifiedProgressComponentSnapshot(ctx, auth.User.ID, unifiedProgressComponent)
	s.recordAgentEvidenceDetailPageSnapshot(ctx, auth.User.ID, evidenceDetailPage)
	s.recordAgentCallbackReplayToolSnapshot(ctx, auth.User.ID, callbackReplayTool)
	s.recordAgentRecoveryPolicyConfigSnapshot(ctx, auth.User.ID, recoveryPolicyConfig)
	s.recordAgentDualEndProgressEvidenceSnapshot(ctx, auth.User.ID, dualEndProgressEvidence)
	s.recordAgentWeChatProgressCardSnapshot(ctx, auth.User.ID, wechatProgressCard)
	s.recordAgentWebEvidenceInteractionSnapshot(ctx, auth.User.ID, webEvidenceInteraction)
	s.recordAgentCallbackReplayPermissionSnapshot(ctx, auth.User.ID, callbackReplayPermission)
	s.recordAgentRecoveryPolicyAuditSnapshot(ctx, auth.User.ID, recoveryPolicyAudit)
	s.recordAgentDualEndInteractionSnapshot(ctx, auth.User.ID, dualEndInteraction)
	s.recordAgentWeChatTemplateRenderSnapshot(ctx, auth.User.ID, wechatTemplateRender)
	s.recordAgentWebEvidenceRouteSnapshot(ctx, auth.User.ID, webEvidenceRoute)
	s.recordAgentCallbackReplayApprovalSnapshot(ctx, auth.User.ID, callbackReplayApproval)
	s.recordAgentRecoveryPolicyPersistSnapshot(ctx, auth.User.ID, recoveryPolicyPersist)
	s.recordAgentDualEndInteractionLaunchSnapshot(ctx, auth.User.ID, dualEndInteractionLaunch)
	s.recordAgentWeChatTemplateSendSnapshot(ctx, auth.User.ID, wechatTemplateSend)
	s.recordAgentWebEvidenceDetailViewSnapshot(ctx, auth.User.ID, webEvidenceDetailView)
	s.recordAgentCallbackReplayExecutionSnapshot(ctx, auth.User.ID, callbackReplayExecution)
	s.recordAgentRecoveryPolicyVersionSnapshot(ctx, auth.User.ID, recoveryPolicyVersion)
	s.recordAgentDualEndRealInteractionSnapshot(ctx, auth.User.ID, dualEndRealInteraction)
	s.recordAgentWeChatTemplateIntegrationSnapshot(ctx, auth.User.ID, wechatTemplateIntegration)
	s.recordAgentWebEvidenceInteractionDetailSnapshot(ctx, auth.User.ID, webEvidenceInteractionDetail)
	s.recordAgentCallbackReplaySafetyAuditSnapshot(ctx, auth.User.ID, callbackReplaySafetyAudit)
	s.recordAgentRecoveryPolicyGrayReleaseSnapshot(ctx, auth.User.ID, recoveryPolicyGrayRelease)
	s.recordAgentDualEndRunLoopSnapshot(ctx, auth.User.ID, dualEndRunLoop)
	s.recordAgentWeChatTemplatePilotSnapshot(ctx, auth.User.ID, wechatTemplatePilot)
	s.recordAgentWebEvidenceUserActionSnapshot(ctx, auth.User.ID, webEvidenceUserAction)
	s.recordAgentCallbackReplayResultTraceSnapshot(ctx, auth.User.ID, callbackReplayResultTrace)
	s.recordAgentRecoveryPolicyAutomationSnapshot(ctx, auth.User.ID, recoveryPolicyAutomation)
	s.recordAgentDualEndTaskClosureSnapshot(ctx, auth.User.ID, dualEndTaskClosure)
	s.recordAgentWeChatTemplatePilotMetricSnapshot(ctx, auth.User.ID, wechatTemplatePilotMetric)
	s.recordAgentWebEvidenceOperationSnapshot(ctx, auth.User.ID, webEvidenceOperation)
	s.recordAgentCallbackReplayResultQuerySnapshot(ctx, auth.User.ID, callbackReplayResultQuery)
	s.recordAgentRecoveryAutomationExecutionSnapshot(ctx, auth.User.ID, recoveryAutomationExecution)
	s.recordAgentRealInteractionAutomationSnapshot(ctx, auth.User.ID, realInteractionAutomation)
	s.recordAgentWeChatWebProgressLinkSnapshot(ctx, auth.User.ID, wechatWebProgressLink)
	return AgentTaskListResult{
		Tasks:                        items,
		SLA:                          sla,
		Cost:                         cost,
		Alerts:                       alerts,
		AlertPolicy:                  alertPolicy,
		CostTrend:                    buildAgentCostTrend(plans, auditLogs),
		TrendSnapshot:                trendSnapshot,
		Deployment:                   deployment,
		Drill:                        drill,
		WeChatComponents:             wechatComponents,
		LoadTest:                     loadTest,
		WeChatCallback:               wechatCallback,
		WriteSandbox:                 writeSandbox,
		E2E:                          e2e,
		RealIntegration:              realIntegration,
		WeChatNative:                 wechatNative,
		WriteLeastPrivilege:          writeLeastPrivilege,
		OpsAcceptance:                opsAcceptance,
		WeChatNativePayload:          wechatNativePayload,
		WriteGray:                    writeGray,
		AlertChannel:                 alertChannel,
		LaunchDrill:                  launchDrill,
		WeChatNativeIntegration:      wechatNativeIntegration,
		WriteReplay:                  writeReplay,
		LaunchApproval:               launchApproval,
		DailyReport:                  dailyReport,
		Preprod:                      preprod,
		ButtonLoop:                   buttonLoop,
		WriteExecute:                 writeExecute,
		DailyPersist:                 dailyPersist,
		PostLaunchMonitor:            postLaunchMonitor,
		ReleaseApproval:              releaseApproval,
		ButtonCallback:               buttonCallback,
		WriteAudit:                   writeAudit,
		DailySend:                    dailySend,
		MonitorAlert:                 monitorAlert,
		ButtonDirectControl:          buttonDirectControl,
		WeChatE2E:                    wechatE2E,
		ReleaseWindow:                releaseWindow,
		WriteGrayExpansion:           writeGrayExpansion,
		ExternalMonitor:              externalMonitor,
		ReleaseWindowExecution:       releaseWindowExecution,
		ExternalMonitorRuntime:       externalMonitorRuntime,
		WriteGrayReview:              writeGrayReview,
		WeChatAcceptanceReview:       wechatAcceptanceReview,
		OperationsDailyClosure:       operationsDailyClosure,
		ProductionRelease:            productionRelease,
		ExternalMonitorConfig:        externalMonitorConfig,
		WriteRamp:                    writeRamp,
		WeChatSignoff:                wechatSignoff,
		OperationsHandoff:            operationsHandoff,
		ProductionExecution:          productionExecution,
		MonitorIntegration:           monitorIntegration,
		WriteRampPolicy:              writeRampPolicy,
		WeChatFinalReport:            wechatFinalReport,
		LaunchRuntimeOverview:        launchRuntimeOverview,
		RuntimeParameters:            runtimeParameters,
		MonitorReadback:              monitorReadback,
		WriteRampRecommendation:      writeRampRecommendation,
		WeChatUserFeedback:           wechatUserFeedback,
		OperationsRuntimeClosure:     operationsRuntimeClosure,
		OpsPanelConfig:               opsPanelConfig,
		MonitorAutoReport:            monitorAutoReport,
		WriteRampStage:               writeRampStage,
		WeChatFeedbackLoop:           wechatFeedbackLoop,
		OperationsClosedLoop:         operationsClosedLoop,
		OpsDashboardInteraction:      opsDashboardInteraction,
		AlertDedupeEscalation:        alertDedupeEscalation,
		WriteStageRecord:             writeStageRecord,
		WeChatFeedbackTicket:         wechatFeedbackTicket,
		OperationsHandling:           operationsHandling,
		OpsActionDefinition:          opsActionDefinition,
		AlertEscalationPolicy:        alertEscalationPolicy,
		WriteStageApproval:           writeStageApproval,
		FeedbackTicketLifecycle:      feedbackTicketLifecycle,
		OperationsActionClosure:      operationsActionClosure,
		OpsAPIExecution:              opsAPIExecution,
		AlertEscalationReceipt:       alertEscalationReceipt,
		WriteApprovalButton:          writeApprovalButton,
		FeedbackTicketSLA:            feedbackTicketSLA,
		OperationsExecution:          operationsExecution,
		OpsExecutionRecord:           opsExecutionRecord,
		WeChatApprovalCallback:       wechatApprovalCallback,
		FeedbackSLAReport:            feedbackSLAReport,
		AlertAutoRecovery:            alertAutoRecovery,
		OperationsEvidence:           operationsEvidence,
		UnifiedProgressComponent:     unifiedProgressComponent,
		EvidenceDetailPage:           evidenceDetailPage,
		CallbackReplayTool:           callbackReplayTool,
		RecoveryPolicyConfig:         recoveryPolicyConfig,
		DualEndProgressEvidence:      dualEndProgressEvidence,
		WeChatProgressCard:           wechatProgressCard,
		WebEvidenceInteraction:       webEvidenceInteraction,
		CallbackReplayPermission:     callbackReplayPermission,
		RecoveryPolicyAudit:          recoveryPolicyAudit,
		DualEndInteraction:           dualEndInteraction,
		WeChatTemplateRender:         wechatTemplateRender,
		WebEvidenceRoute:             webEvidenceRoute,
		CallbackReplayApproval:       callbackReplayApproval,
		RecoveryPolicyPersist:        recoveryPolicyPersist,
		DualEndInteractionLaunch:     dualEndInteractionLaunch,
		WeChatTemplateSend:           wechatTemplateSend,
		WebEvidenceDetailView:        webEvidenceDetailView,
		CallbackReplayExecution:      callbackReplayExecution,
		RecoveryPolicyVersion:        recoveryPolicyVersion,
		DualEndRealInteraction:       dualEndRealInteraction,
		WeChatTemplateIntegration:    wechatTemplateIntegration,
		WebEvidenceInteractionDetail: webEvidenceInteractionDetail,
		CallbackReplaySafetyAudit:    callbackReplaySafetyAudit,
		RecoveryPolicyGrayRelease:    recoveryPolicyGrayRelease,
		DualEndRunLoop:               dualEndRunLoop,
		WeChatTemplatePilot:          wechatTemplatePilot,
		WebEvidenceUserAction:        webEvidenceUserAction,
		CallbackReplayResultTrace:    callbackReplayResultTrace,
		RecoveryPolicyAutomation:     recoveryPolicyAutomation,
		DualEndTaskClosure:           dualEndTaskClosure,
		WeChatTemplatePilotMetric:    wechatTemplatePilotMetric,
		WebEvidenceOperation:         webEvidenceOperation,
		CallbackReplayResultQuery:    callbackReplayResultQuery,
		RecoveryAutomationExecution:  recoveryAutomationExecution,
		RealInteractionAutomation:    realInteractionAutomation,
		WeChatWebProgressLink:        wechatWebProgressLink,
		Report:                       buildAgentTaskReport(plans, scheduledTasks),
	}, nil
}
func manualAgentSessionKey(account domain.ExternalAccount) string {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return fmt.Sprintf("%s:%s:%s:manual:%d", account.CorpID, account.AgentID, account.ExternalUserID, time.Now().UnixNano())
	}
	return fmt.Sprintf("%s:%s:%s:manual:%s", account.CorpID, account.AgentID, account.ExternalUserID, hex.EncodeToString(random[:]))
}
func agentExternalAccountResponse(account domain.ExternalAccount) AgentExternalAccountResponse {
	return AgentExternalAccountResponse{
		ID:                   account.ID,
		Provider:             account.Provider,
		CorpID:               account.CorpID,
		AgentID:              account.AgentID,
		ExternalUserID:       account.ExternalUserID,
		DisplayName:          account.DisplayName,
		BindingStatus:        string(account.BindingStatus),
		ActiveAgentSessionID: account.ActiveAgentSessionID,
		UpdatedAt:            formatOptionalTime(&account.UpdatedAt),
	}
}
func agentSessionResponse(session domain.AgentSession, stats domain.AgentSessionStats, active bool) AgentSessionResponse {
	return AgentSessionResponse{
		ID:                       session.ID,
		ExternalAccountID:        session.ExternalAccountID,
		Provider:                 session.Provider,
		ChannelSessionKey:        session.ChannelSessionKey,
		Status:                   string(session.Status),
		Title:                    session.Title,
		ActiveForAccount:         active,
		ContextInitializedAt:     formatOptionalTime(session.ContextInitializedAt),
		ContextRebuildStartedAt:  formatOptionalTime(session.ContextRebuildStartedAt),
		ContextRebuildFinishedAt: formatOptionalTime(session.ContextRebuildFinishedAt),
		ContextVersion:           session.ContextVersion,
		TranscriptCountIndexed:   session.TranscriptCountIndexed,
		Stats:                    agentSessionStats(stats),
		StartedAt:                formatOptionalTime(&session.StartedAt),
		LastActiveAt:             formatOptionalTime(&session.LastActiveAt),
		CreatedAt:                formatOptionalTime(&session.CreatedAt),
		UpdatedAt:                formatOptionalTime(&session.UpdatedAt),
	}
}
func agentSessionStats(stats domain.AgentSessionStats) AgentSessionStats {
	return AgentSessionStats{
		TranscriptCount:   stats.TranscriptCount,
		ArchiveIndexCount: stats.ArchiveIndexCount,
		RecallCount:       stats.RecallCount,
		FirstTranscriptAt: formatOptionalTime(stats.FirstTranscriptAt),
		LastTranscriptAt:  formatOptionalTime(stats.LastTranscriptAt),
	}
}
func agentRunResponse(run domain.AgentRun, includeDetail bool) AgentRunResponse {
	response := AgentRunResponse{
		ID:              run.ID,
		ParentRunID:     run.ParentRunID,
		SessionID:       run.SessionID,
		TurnID:          run.TurnID,
		Role:            string(run.Role),
		Status:          string(run.Status),
		TaskPacket:      run.TaskPacket,
		CapabilityScope: append([]string(nil), run.CapabilityScope...),
		ModelKey:        run.ModelKey,
		ContextBudget:   run.ContextBudget,
		ContextTraceRef: run.ContextTraceRef,
		ResultRef:       run.ResultRef,
		ErrorMessage:    run.ErrorMessage,
		TraceID:         run.TraceID,
		StartedAt:       formatOptionalTime(&run.StartedAt),
		CompletedAt:     formatOptionalTime(run.CompletedAt),
		CreatedAt:       formatOptionalTime(&run.CreatedAt),
		UpdatedAt:       formatOptionalTime(&run.UpdatedAt),
	}
	if !includeDetail {
		return response
	}
	for _, trace := range run.ContextTraces {
		response.ContextTraces = append(response.ContextTraces, AgentRunContextTraceResponse{
			ID:              trace.ID,
			RunID:           trace.RunID,
			TraceKind:       trace.TraceKind,
			PromptVersion:   trace.PromptVersion,
			ModelKey:        trace.ModelKey,
			Content:         agentPublicTraceContent(trace.Content),
			ContentHash:     trace.ContentHash,
			RedactionStatus: trace.RedactionStatus,
			TokenEstimate:   trace.TokenEstimate,
			CreatedAt:       formatOptionalTime(&trace.CreatedAt),
		})
	}
	for _, observation := range run.Observations {
		response.Observations = append(response.Observations, AgentObservationResponse{
			ID:            observation.ID,
			RunID:         observation.RunID,
			CapabilityKey: observation.CapabilityKey,
			InputSummary:  observation.InputSummary,
			OutputSummary: observation.OutputSummary,
			Status:        observation.Status,
			Error:         observation.Error,
			ArtifactRefs:  append([]string(nil), observation.ArtifactRefs...),
			CreatedAt:     formatOptionalTime(&observation.CreatedAt),
		})
	}
	for _, artifact := range run.Artifacts {
		response.Artifacts = append(response.Artifacts, AgentArtifactResponse{
			ID:           artifact.ID,
			RunID:        artifact.RunID,
			ArtifactType: artifact.ArtifactType,
			ContentRef:   artifact.ContentRef,
			Summary:      artifact.Summary,
			SourceRefs:   append([]string(nil), artifact.SourceRefs...),
			ContentHash:  artifact.ContentHash,
			CreatedAt:    formatOptionalTime(&artifact.CreatedAt),
		})
	}
	for _, child := range run.ChildRuns {
		response.ChildRuns = append(response.ChildRuns, agentRunResponse(child, false))
	}
	return response
}
func agentPlanResponse(plan domain.AgentPlan, includeDetail bool) AgentPlanResponse {
	response := AgentPlanResponse{
		ID:                 plan.ID,
		UserID:             plan.UserID,
		SessionID:          plan.SessionID,
		TurnID:             plan.TurnID,
		ControllerRunID:    plan.ControllerRunID,
		Status:             string(plan.Status),
		Goal:               plan.Goal,
		Summary:            plan.Summary,
		ImpactSummary:      plan.ImpactSummary,
		RiskLevel:          plan.RiskLevel,
		ConfirmationPolicy: plan.ConfirmationPolicy,
		AllowedScopes:      append([]string(nil), plan.AllowedScopes...),
		DedupeKey:          plan.DedupeKey,
		PolicyDecision:     plan.PolicyDecision,
		PolicyReason:       plan.PolicyReason,
		ExpiresAt:          formatOptionalTime(plan.ExpiresAt),
		ApprovedAt:         formatOptionalTime(plan.ApprovedAt),
		RejectedAt:         formatOptionalTime(plan.RejectedAt),
		CompletedAt:        formatOptionalTime(plan.CompletedAt),
		FailedAt:           formatOptionalTime(plan.FailedAt),
		ErrorMessage:       plan.ErrorMessage,
		Metadata:           cloneApprovalMetadata(plan.Metadata),
		CreatedAt:          formatOptionalTime(&plan.CreatedAt),
		UpdatedAt:          formatOptionalTime(&plan.UpdatedAt),
	}
	if !includeDetail {
		return response
	}
	for _, step := range plan.Steps {
		response.Steps = append(response.Steps, AgentPlanStepResponse{
			ID:              step.ID,
			PlanID:          step.PlanID,
			StepOrder:       step.StepOrder,
			Status:          string(step.Status),
			CapabilityKey:   step.CapabilityKey,
			CapabilityScope: append([]string(nil), step.CapabilityScope...),
			Title:           step.Title,
			InputSummary:    step.InputSummary,
			OutputSummary:   step.OutputSummary,
			ExpectedOutput:  step.ExpectedOutput,
			FailureStrategy: step.FailureStrategy,
			ExecutorRunID:   step.ExecutorRunID,
			ObservationRef:  step.ObservationRef,
			ArtifactRefs:    append([]string(nil), step.ArtifactRefs...),
			ErrorMessage:    step.ErrorMessage,
			RetryCount:      step.RetryCount,
			MaxRetries:      step.MaxRetries,
			LastRetryAt:     formatOptionalTime(step.LastRetryAt),
			RetryReason:     step.RetryReason,
			RetryMetadata:   cloneApprovalMetadata(step.RetryMetadata),
			StartedAt:       formatOptionalTime(step.StartedAt),
			CompletedAt:     formatOptionalTime(step.CompletedAt),
			CreatedAt:       formatOptionalTime(&step.CreatedAt),
			UpdatedAt:       formatOptionalTime(&step.UpdatedAt),
		})
	}
	for _, approval := range plan.Approvals {
		response.Approvals = append(response.Approvals, AgentPlanApprovalResponse{
			ID:        approval.ID,
			PlanID:    approval.PlanID,
			Channel:   approval.Channel,
			Status:    string(approval.Status),
			ExpiresAt: formatOptionalTime(&approval.ExpiresAt),
			DecidedAt: formatOptionalTime(approval.DecidedAt),
			Metadata:  cloneApprovalMetadata(approval.Metadata),
			CreatedAt: formatOptionalTime(&approval.CreatedAt),
			UpdatedAt: formatOptionalTime(&approval.UpdatedAt),
		})
	}
	return response
}
func planPermissionStatus(plan domain.AgentPlan) string {
	if plan.PolicyDecision != "" {
		return plan.PolicyDecision
	}
	governance := metadataMap(plan.Metadata, "permission_governance")
	if metadataBool(governance, "requires_confirmation") {
		return "prompt"
	}
	if metadataBool(governance, "has_state_change") {
		return "prompt"
	}
	return "allow"
}
func planBudgetStatus(plan domain.AgentPlan) string {
	governance := metadataMap(plan.Metadata, "budget_governance")
	status := metadataString(governance, "status")
	if status == "" {
		return "unknown"
	}
	return status
}
func planPermissionSummary(plan domain.AgentPlan) string {
	governance := metadataMap(plan.Metadata, "permission_governance")
	parts := make([]string, 0, 4)
	if metadataBool(governance, "has_external_access") {
		parts = append(parts, "包含外部只读访问")
	}
	if metadataBool(governance, "has_state_change") {
		parts = append(parts, "包含状态变更能力")
	}
	if metadataBool(governance, "requires_confirmation") {
		parts = append(parts, "需要用户确认")
	}
	if len(parts) == 0 {
		parts = append(parts, "只读本地能力可直接执行")
	}
	return strings.Join(parts, "；")
}
func planBudgetSummary(plan domain.AgentPlan) string {
	governance := metadataMap(plan.Metadata, "budget_governance")
	if governance == nil {
		return "暂无预算摘要"
	}
	toolCalls := metadataNumber(governance, "tool_calls")
	toolBudget := metadataNumber(governance, "tool_call_budget")
	externalCalls := metadataNumber(governance, "external_calls")
	externalBudget := metadataNumber(governance, "external_call_budget")
	degradation := metadataString(governance, "degradation_strategy")
	summary := fmt.Sprintf("工具 %d/%d，联网 %d/%d", toolCalls, toolBudget, externalCalls, externalBudget)
	if degradation != "" {
		summary += "；降级：" + degradation
	}
	return summary
}
func metadataMap(metadata domain.AgentJSON, key string) map[string]any {
	raw := metadata[key]
	if typed, ok := raw.(map[string]any); ok {
		return typed
	}
	if typed, ok := raw.(domain.AgentJSON); ok {
		return map[string]any(typed)
	}
	return nil
}
func metadataString(metadata map[string]any, key string) string {
	if metadata == nil {
		return ""
	}
	value, _ := metadata[key].(string)
	return strings.TrimSpace(value)
}
func metadataBool(metadata map[string]any, key string) bool {
	if metadata == nil {
		return false
	}
	value, _ := metadata[key].(bool)
	return value
}
func metadataNumber(metadata map[string]any, key string) int {
	if metadata == nil {
		return 0
	}
	switch value := metadata[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	default:
		return 0
	}
}
func formatOptionalTime(value *time.Time) string {
	if value == nil || value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}
func agentMemoryCandidateResponse(candidate domain.AgentMemoryCandidate) AgentMemoryCandidateResponse {
	return AgentMemoryCandidateResponse{
		ID:            candidate.ID,
		SessionID:     candidate.SessionID,
		TurnID:        candidate.TurnID,
		MemoryKind:    string(candidate.MemoryKind),
		CandidateText: candidate.CandidateText,
		Summary:       candidate.Summary,
		EvidenceRefs:  append([]string(nil), candidate.EvidenceRefs...),
		SourceRefs:    append([]string(nil), candidate.SourceRefs...),
		Confidence:    candidate.Confidence,
		Importance:    candidate.Importance,
		RiskLevel:     string(candidate.RiskLevel),
		Status:        string(candidate.Status),
		ProposedBy:    candidate.ProposedBy,
		MemoryBlockID: candidate.MemoryBlockID,
		CreatedAt:     candidate.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:     candidate.UpdatedAt.UTC().Format(time.RFC3339),
	}
}
func agentMemoryBlockResponse(block domain.AgentMemoryBlock) AgentMemoryBlockResponse {
	return AgentMemoryBlockResponse{
		ID:           block.ID,
		MemoryKind:   string(block.MemoryKind),
		Title:        block.Title,
		Content:      block.Content,
		Summary:      block.Summary,
		EvidenceRefs: append([]string(nil), block.EvidenceRefs...),
		Confidence:   block.Confidence,
		Importance:   block.Importance,
		Status:       string(block.Status),
		Version:      block.Version,
		CreatedAt:    block.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:    block.UpdatedAt.UTC().Format(time.RFC3339),
	}
}
func agentFactIndexStatsResult(stats domain.AgentFactIndexStats) AgentFactIndexStatsResult {
	return AgentFactIndexStatsResult{
		UserID:                stats.UserID,
		FactIndexCount:        stats.FactIndexCount,
		ReadyCount:            stats.ReadyCount,
		PendingCount:          stats.PendingCount,
		FailedCount:           stats.FailedCount,
		ArchivedCount:         stats.ArchivedCount,
		EmbeddingCount:        stats.EmbeddingCount,
		ReadyEmbeddingCount:   stats.ReadyEmbeddingCount,
		FailedEmbeddingCount:  stats.FailedEmbeddingCount,
		EmbeddingCoverage:     stats.EmbeddingCoverage,
		MemoryChunkCount:      stats.MemoryChunkCount,
		MemoryChunkReadyCount: stats.MemoryChunkReadyCount,
		MemoryChunkCoverage:   stats.MemoryChunkCoverage,
		PendingEmbeddingJobs:  stats.PendingEmbeddingJobs,
		FailedEmbeddingJobs:   stats.FailedEmbeddingJobs,
		StaleEmbeddingCount:   stats.StaleEmbeddingCount,
		LastEmbeddingError:    stats.LastEmbeddingError,
		LastIndexedAt:         formatOptionalTime(stats.LastIndexedAt),
		LastEmbeddedAt:        formatOptionalTime(stats.LastEmbeddedAt),
		ByFactType:            cloneInt64Map(stats.ByFactType),
		ByMemoryKind:          cloneInt64Map(stats.ByMemoryKind),
	}
}
func agentFactRecallPreviewResult(result domain.AgentFactRecallResult) AgentFactRecallPreviewResult {
	output := AgentFactRecallPreviewResult{
		Plan:        agentFactRecallPlanResponse(result.Plan),
		Hits:        make([]AgentFactRecallHitResponse, 0, len(result.Hits)),
		Projections: make([]AgentFactProjectionResponse, 0, len(result.Projections)),
		Diagnostics: agentFactRecallDiagnostics(result.Diagnostics),
		GeneratedAt: formatOptionalTime(&result.GeneratedAt),
	}
	for _, hit := range result.Hits {
		output.Hits = append(output.Hits, agentFactRecallHitResponse(hit))
	}
	for _, projection := range result.Projections {
		output.Projections = append(output.Projections, agentFactProjectionResponse(projection))
	}
	return output
}
func agentTraceQueryResponse(query AgentTraceQuery) AgentTraceQueryResponse {
	return AgentTraceQueryResponse{
		RequestID: query.RequestID,
		TraceID:   query.TraceID,
		TurnID:    query.TurnID,
		RunID:     query.RunID,
		PlanID:    query.PlanID,
		JobID:     query.JobID,
		Limit:     query.Limit,
	}
}
func agentTraceEventResponses(events []domain.AgentTraceEvent) []AgentTraceEventResponse {
	output := make([]AgentTraceEventResponse, 0, len(events))
	for _, event := range events {
		output = append(output, agentTraceEventResponse(event))
	}
	return output
}
func agentTraceEventResponse(event domain.AgentTraceEvent) AgentTraceEventResponse {
	return AgentTraceEventResponse{
		ID:            event.ID,
		RequestID:     event.RequestID,
		TraceID:       event.TraceID,
		SpanID:        event.SpanID,
		UserID:        event.UserID,
		SessionID:     event.SessionID,
		TurnID:        event.TurnID,
		PlanID:        event.PlanID,
		RunID:         event.RunID,
		ParentRunID:   event.ParentRunID,
		StepID:        event.StepID,
		EventKind:     string(event.EventKind),
		EventName:     event.EventName,
		Status:        string(event.Status),
		StartedAt:     formatOptionalTime(&event.StartedAt),
		FinishedAt:    formatOptionalTime(event.FinishedAt),
		DurationMS:    event.DurationMS,
		ModelKey:      event.ModelKey,
		CapabilityKey: event.CapabilityKey,
		ToolName:      event.ToolName,
		JobID:         event.JobID,
		ArtifactRefs:  append([]string(nil), event.ArtifactRefs...),
		SourceRefs:    append([]string(nil), event.SourceRefs...),
		InputSummary:  event.InputSummary,
		OutputSummary: event.OutputSummary,
		ErrorCode:     event.ErrorCode,
		ErrorMessage:  event.ErrorMessage,
		Metadata:      cloneAgentJSON(event.Metadata),
		CreatedAt:     formatOptionalTime(&event.CreatedAt),
	}
}
func agentRecallTraceResponses(traces []domain.AgentRecallTrace) []AgentRecallTraceResponse {
	output := make([]AgentRecallTraceResponse, 0, len(traces))
	for _, trace := range traces {
		output = append(output, agentRecallTraceResponse(trace))
	}
	return output
}
func agentRecallTraceResponse(trace domain.AgentRecallTrace) AgentRecallTraceResponse {
	return AgentRecallTraceResponse{
		ID:                   trace.ID,
		RequestID:            trace.RequestID,
		TraceID:              trace.TraceID,
		UserID:               trace.UserID,
		SessionID:            trace.SessionID,
		TurnID:               trace.TurnID,
		RunID:                trace.RunID,
		PlanID:               trace.PlanID,
		Mode:                 string(trace.Mode),
		QueryText:            trace.QueryText,
		NeedsHistoryRecall:   trace.NeedsHistoryRecall,
		HistoryQueryPlan:     cloneAgentJSON(trace.HistoryQueryPlan),
		FullTextAttempted:    trace.FullTextAttempted,
		FullTextCount:        trace.FullTextCount,
		FullTextMS:           trace.FullTextMS,
		EmbeddingAttempted:   trace.EmbeddingAttempted,
		EmbeddingModel:       trace.EmbeddingModel,
		EmbeddingDimension:   trace.EmbeddingDimension,
		EmbeddingMS:          trace.EmbeddingMS,
		EmbeddingStatus:      trace.EmbeddingStatus,
		EmbeddingError:       trace.EmbeddingError,
		VectorAttempted:      trace.VectorAttempted,
		VectorCandidateCount: trace.VectorCandidateCount,
		VectorMS:             trace.VectorMS,
		RelationAttempted:    trace.RelationAttempted,
		RelationCount:        trace.RelationCount,
		RelationMS:           trace.RelationMS,
		FinalHitCount:        trace.FinalHitCount,
		FinalSources:         cloneAgentJSON(trace.FinalSources),
		FallbackReason:       trace.FallbackReason,
		TotalMS:              trace.TotalMS,
		Status:               string(trace.Status),
		ErrorMessage:         trace.ErrorMessage,
		CreatedAt:            formatOptionalTime(&trace.CreatedAt),
	}
}
func agentEmbeddingTraceResponses(traces []domain.AgentEmbeddingTrace) []AgentEmbeddingTraceResponse {
	output := make([]AgentEmbeddingTraceResponse, 0, len(traces))
	for _, trace := range traces {
		output = append(output, agentEmbeddingTraceResponse(trace))
	}
	return output
}
func agentEmbeddingTraceResponse(trace domain.AgentEmbeddingTrace) AgentEmbeddingTraceResponse {
	return AgentEmbeddingTraceResponse{
		ID:                 trace.ID,
		JobID:              trace.JobID,
		RequestID:          trace.RequestID,
		TraceID:            trace.TraceID,
		UserID:             trace.UserID,
		CanonicalRef:       trace.CanonicalRef,
		EmbeddingModel:     trace.EmbeddingModel,
		EmbeddingDimension: trace.EmbeddingDimension,
		InputChars:         trace.InputChars,
		ContentHash:        trace.ContentHash,
		Status:             string(trace.Status),
		DurationMS:         trace.DurationMS,
		ErrorMessage:       trace.ErrorMessage,
		RetryCount:         trace.RetryCount,
		Metadata:           cloneAgentJSON(trace.Metadata),
		CreatedAt:          formatOptionalTime(&trace.CreatedAt),
	}
}
func agentFactRecallDiagnostics(diagnostics domain.AgentFactRecallDiagnostics) AgentFactRecallDiagnostics {
	return AgentFactRecallDiagnostics{
		VectorAttempted:         diagnostics.VectorAttempted,
		QueryEmbeddingStatus:    diagnostics.QueryEmbeddingStatus,
		QueryEmbeddingModel:     diagnostics.QueryEmbeddingModel,
		QueryEmbeddingDimension: diagnostics.QueryEmbeddingDimension,
		QueryEmbeddingCount:     diagnostics.QueryEmbeddingCount,
		VectorCandidateCount:    diagnostics.VectorCandidateCount,
		VectorError:             diagnostics.VectorError,
	}
}
func agentFactRecallPlanResponse(plan domain.AgentFactRecallPlan) AgentFactRecallPlanResponse {
	return AgentFactRecallPlanResponse{
		Mode:         string(plan.Mode),
		Query:        plan.Query,
		UserID:       plan.UserID,
		SessionID:    plan.SessionID,
		TurnID:       plan.TurnID,
		FactTypes:    agentFactTypeStringSlice(plan.FactTypes),
		MemoryKinds:  agentMemoryKindStringSlice(plan.MemoryKinds),
		Limit:        plan.Limit,
		MaxRiskLevel: string(plan.MaxRiskLevel),
	}
}
func agentFactRecallHitResponse(hit domain.AgentFactRecallHit) AgentFactRecallHitResponse {
	return AgentFactRecallHitResponse{
		CanonicalRef:    hit.CanonicalRef,
		FactType:        string(hit.Fact.FactType),
		FactID:          hit.Fact.FactID,
		MemoryKind:      string(hit.Fact.MemoryKind),
		StructuredScore: hit.StructuredScore,
		FullTextScore:   hit.FullTextScore,
		VectorScore:     hit.VectorScore,
		ImportanceScore: hit.ImportanceScore,
		RecencyScore:    hit.RecencyScore,
		RelationScore:   hit.RelationScore,
		FinalScore:      hit.FinalScore,
		HitSources:      append([]string(nil), hit.HitSources...),
		Reason:          hit.Reason,
		Summary:         hit.Fact.SummaryForIndex,
		RiskLevel:       string(hit.Fact.RiskLevel),
		UpdatedAt:       formatOptionalTime(&hit.Fact.UpdatedAt),
	}
}
func agentFactProjectionResponse(projection domain.AgentFactProjection) AgentFactProjectionResponse {
	return AgentFactProjectionResponse{
		CanonicalRef:  projection.CanonicalRef,
		FactType:      string(projection.SourceFact.FactType),
		FactID:        projection.SourceFact.FactID,
		Title:         projection.SourceFact.Title,
		Text:          projection.Text,
		TokenEstimate: projection.TokenEstimate,
		TrustLevel:    projection.TrustLevel,
		SourceRefs:    append([]string(nil), projection.SourceFact.SourceRefs...),
		Metadata:      cloneAgentJSON(projection.SourceFact.Metadata),
		CreatedAt:     formatOptionalTime(&projection.SourceFact.CreatedAt),
	}
}
func parseAgentFactTypeStrings(values []string) ([]domain.AgentFactType, error) {
	output := make([]domain.AgentFactType, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		factType := domain.AgentFactType(value)
		if !factType.Valid() {
			return nil, fmt.Errorf("%w: invalid fact type %q", domain.ErrInvalidInput, value)
		}
		output = append(output, factType)
	}
	return output, nil
}
func parseAgentMemoryKindStrings(values []string) ([]domain.AgentMemoryKind, error) {
	output := make([]domain.AgentMemoryKind, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		kind := domain.AgentMemoryKind(value)
		if !kind.Valid() {
			return nil, fmt.Errorf("%w: invalid memory kind %q", domain.ErrInvalidInput, value)
		}
		output = append(output, kind)
	}
	return output, nil
}
func agentFactTypeStringSlice(values []domain.AgentFactType) []string {
	output := make([]string, 0, len(values))
	for _, value := range values {
		output = append(output, string(value))
	}
	return output
}
func agentMemoryKindStringSlice(values []domain.AgentMemoryKind) []string {
	output := make([]string, 0, len(values))
	for _, value := range values {
		output = append(output, string(value))
	}
	return output
}
func cloneInt64Map(values map[string]int64) map[string]int64 {
	output := map[string]int64{}
	for key, value := range values {
		output[key] = value
	}
	return output
}
func cloneAgentJSON(values domain.AgentJSON) domain.AgentJSON {
	output := domain.AgentJSON{}
	for key, value := range values {
		output[key] = value
	}
	return output
}
