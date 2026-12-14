package service

import (
	"context"
	"messagefeed/internal/domain"
	"time"
)

type AgentMemoryCandidateResponse struct {
	ID            int64    `json:"id"`
	SessionID     int64    `json:"session_id,omitempty"`
	TurnID        int64    `json:"turn_id,omitempty"`
	MemoryKind    string   `json:"memory_kind"`
	CandidateText string   `json:"candidate_text"`
	Summary       string   `json:"summary"`
	EvidenceRefs  []string `json:"evidence_refs"`
	SourceRefs    []string `json:"source_refs"`
	Confidence    float64  `json:"confidence"`
	Importance    int      `json:"importance"`
	RiskLevel     string   `json:"risk_level"`
	Status        string   `json:"status"`
	ProposedBy    string   `json:"proposed_by"`
	MemoryBlockID int64    `json:"memory_block_id,omitempty"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
}
type AgentMemoryCandidateListResult struct {
	Candidates []AgentMemoryCandidateResponse `json:"candidates"`
}
type AgentMemoryCandidateDecisionInput struct {
	Reason string
}
type AgentMemoryCandidateDecisionResult struct {
	Candidate *AgentMemoryCandidateResponse `json:"candidate,omitempty"`
	Memory    *AgentMemoryBlockResponse     `json:"memory,omitempty"`
}
type AgentMemoryBlockListResult struct {
	Memories []AgentMemoryBlockResponse `json:"memories"`
}

type AgentMemoryBlockCreateInput struct {
	MemoryKind string `json:"memory_kind"`
	Title      string `json:"title"`
	Content    string `json:"content"`
	Importance int    `json:"importance"`
}

type AgentMemoryBlockResponse struct {
	ID           int64    `json:"id"`
	MemoryKind   string   `json:"memory_kind"`
	Title        string   `json:"title"`
	Content      string   `json:"content"`
	Summary      string   `json:"summary"`
	EvidenceRefs []string `json:"evidence_refs"`
	Confidence   float64  `json:"confidence"`
	Importance   int      `json:"importance"`
	Status       string   `json:"status"`
	Version      int      `json:"version"`
	CreatedAt    string   `json:"created_at"`
	UpdatedAt    string   `json:"updated_at"`
}
type AgentFactIndexBackfillInput struct {
	Limit int `json:"limit"`
}
type AgentFactIndexBackfillResult struct {
	ProcessedCount int    `json:"processed_count"`
	FailedCount    int    `json:"failed_count"`
	StartedAt      string `json:"started_at"`
	FinishedAt     string `json:"finished_at"`
	Status         string `json:"status"`
}
type AgentFactIndexStatsResult struct {
	UserID                int64            `json:"user_id"`
	FactIndexCount        int64            `json:"fact_index_count"`
	ReadyCount            int64            `json:"ready_count"`
	PendingCount          int64            `json:"pending_count"`
	FailedCount           int64            `json:"failed_count"`
	ArchivedCount         int64            `json:"archived_count"`
	EmbeddingCount        int64            `json:"embedding_count"`
	ReadyEmbeddingCount   int64            `json:"ready_embedding_count"`
	FailedEmbeddingCount  int64            `json:"failed_embedding_count"`
	EmbeddingCoverage     float64          `json:"embedding_coverage"`
	MemoryChunkCount      int64            `json:"memory_chunk_count"`
	MemoryChunkReadyCount int64            `json:"memory_chunk_ready_count"`
	MemoryChunkCoverage   float64          `json:"memory_chunk_embedding_coverage"`
	PendingEmbeddingJobs  int64            `json:"pending_embedding_job_count"`
	FailedEmbeddingJobs   int64            `json:"failed_embedding_job_count"`
	StaleEmbeddingCount   int64            `json:"stale_embedding_count"`
	LastEmbeddingError    string           `json:"last_embedding_error,omitempty"`
	LastIndexedAt         string           `json:"last_indexed_at,omitempty"`
	LastEmbeddedAt        string           `json:"last_embedded_at,omitempty"`
	ByFactType            map[string]int64 `json:"by_fact_type"`
	ByMemoryKind          map[string]int64 `json:"by_memory_kind"`
}
type AgentFactRecallPreviewInput struct {
	Mode         string   `json:"mode"`
	Query        string   `json:"query"`
	SessionID    int64    `json:"session_id"`
	TurnID       int64    `json:"turn_id"`
	FactTypes    []string `json:"fact_types"`
	MemoryKinds  []string `json:"memory_kinds"`
	Limit        int      `json:"limit"`
	MaxRiskLevel string   `json:"max_risk_level"`
}
type AgentFactRecallPreviewResult struct {
	Plan        AgentFactRecallPlanResponse   `json:"plan"`
	Hits        []AgentFactRecallHitResponse  `json:"hits"`
	Projections []AgentFactProjectionResponse `json:"projections"`
	Diagnostics AgentFactRecallDiagnostics    `json:"diagnostics"`
	GeneratedAt string                        `json:"generated_at"`
}
type AgentTraceQuery struct {
	RequestID string
	TraceID   string
	TurnID    int64
	RunID     int64
	PlanID    int64
	JobID     string
	Limit     int
}
type AgentTraceBundleResult struct {
	Query           AgentTraceQueryResponse       `json:"query"`
	Events          []AgentTraceEventResponse     `json:"events"`
	RecallTraces    []AgentRecallTraceResponse    `json:"recall_traces"`
	EmbeddingTraces []AgentEmbeddingTraceResponse `json:"embedding_traces"`
	GeneratedAt     string                        `json:"generated_at"`
}
type AgentTraceQueryResponse struct {
	RequestID string `json:"request_id,omitempty"`
	TraceID   string `json:"trace_id,omitempty"`
	TurnID    int64  `json:"turn_id,omitempty"`
	RunID     int64  `json:"run_id,omitempty"`
	PlanID    int64  `json:"plan_id,omitempty"`
	JobID     string `json:"job_id,omitempty"`
	Limit     int    `json:"limit"`
}
type AgentTraceEventResponse struct {
	ID            int64            `json:"id"`
	RequestID     string           `json:"request_id,omitempty"`
	TraceID       string           `json:"trace_id,omitempty"`
	SpanID        string           `json:"span_id,omitempty"`
	UserID        int64            `json:"user_id,omitempty"`
	SessionID     int64            `json:"session_id,omitempty"`
	TurnID        int64            `json:"turn_id,omitempty"`
	PlanID        int64            `json:"plan_id,omitempty"`
	RunID         int64            `json:"run_id,omitempty"`
	ParentRunID   int64            `json:"parent_run_id,omitempty"`
	StepID        int64            `json:"step_id,omitempty"`
	EventKind     string           `json:"event_kind"`
	EventName     string           `json:"event_name"`
	Status        string           `json:"status"`
	StartedAt     string           `json:"started_at"`
	FinishedAt    string           `json:"finished_at,omitempty"`
	DurationMS    int64            `json:"duration_ms"`
	ModelKey      string           `json:"model_key,omitempty"`
	CapabilityKey string           `json:"capability_key,omitempty"`
	ToolName      string           `json:"tool_name,omitempty"`
	JobID         string           `json:"job_id,omitempty"`
	ArtifactRefs  []string         `json:"artifact_refs,omitempty"`
	SourceRefs    []string         `json:"source_refs,omitempty"`
	InputSummary  string           `json:"input_summary,omitempty"`
	OutputSummary string           `json:"output_summary,omitempty"`
	ErrorCode     string           `json:"error_code,omitempty"`
	ErrorMessage  string           `json:"error_message,omitempty"`
	Metadata      domain.AgentJSON `json:"metadata,omitempty"`
	CreatedAt     string           `json:"created_at"`
}
type AgentRecallTraceResponse struct {
	ID                   int64            `json:"id"`
	RequestID            string           `json:"request_id,omitempty"`
	TraceID              string           `json:"trace_id,omitempty"`
	UserID               int64            `json:"user_id,omitempty"`
	SessionID            int64            `json:"session_id,omitempty"`
	TurnID               int64            `json:"turn_id,omitempty"`
	RunID                int64            `json:"run_id,omitempty"`
	PlanID               int64            `json:"plan_id,omitempty"`
	Mode                 string           `json:"mode"`
	QueryText            string           `json:"query_text,omitempty"`
	NeedsHistoryRecall   bool             `json:"needs_history_recall"`
	HistoryQueryPlan     domain.AgentJSON `json:"history_query_plan,omitempty"`
	FullTextAttempted    bool             `json:"fulltext_attempted"`
	FullTextCount        int              `json:"fulltext_count"`
	FullTextMS           int64            `json:"fulltext_ms"`
	EmbeddingAttempted   bool             `json:"embedding_attempted"`
	EmbeddingModel       string           `json:"embedding_model,omitempty"`
	EmbeddingDimension   int              `json:"embedding_dimension,omitempty"`
	EmbeddingMS          int64            `json:"embedding_ms"`
	EmbeddingStatus      string           `json:"embedding_status,omitempty"`
	EmbeddingError       string           `json:"embedding_error,omitempty"`
	VectorAttempted      bool             `json:"vector_attempted"`
	VectorCandidateCount int              `json:"vector_candidate_count"`
	VectorMS             int64            `json:"vector_ms"`
	RelationAttempted    bool             `json:"relation_attempted"`
	RelationCount        int              `json:"relation_count"`
	RelationMS           int64            `json:"relation_ms"`
	FinalHitCount        int              `json:"final_hit_count"`
	FinalSources         domain.AgentJSON `json:"final_sources,omitempty"`
	FallbackReason       string           `json:"fallback_reason,omitempty"`
	TotalMS              int64            `json:"total_ms"`
	Status               string           `json:"status"`
	ErrorMessage         string           `json:"error_message,omitempty"`
	CreatedAt            string           `json:"created_at"`
}
type AgentEmbeddingTraceResponse struct {
	ID                 int64            `json:"id"`
	JobID              string           `json:"job_id,omitempty"`
	RequestID          string           `json:"request_id,omitempty"`
	TraceID            string           `json:"trace_id,omitempty"`
	UserID             int64            `json:"user_id,omitempty"`
	CanonicalRef       string           `json:"canonical_ref"`
	EmbeddingModel     string           `json:"embedding_model,omitempty"`
	EmbeddingDimension int              `json:"embedding_dimension,omitempty"`
	InputChars         int              `json:"input_chars"`
	ContentHash        string           `json:"content_hash,omitempty"`
	Status             string           `json:"status"`
	DurationMS         int64            `json:"duration_ms"`
	ErrorMessage       string           `json:"error_message,omitempty"`
	RetryCount         int              `json:"retry_count"`
	Metadata           domain.AgentJSON `json:"metadata,omitempty"`
	CreatedAt          string           `json:"created_at"`
}
type AgentFactRecallDiagnostics struct {
	VectorAttempted         bool   `json:"vector_attempted"`
	QueryEmbeddingStatus    string `json:"query_embedding_status"`
	QueryEmbeddingModel     string `json:"query_embedding_model,omitempty"`
	QueryEmbeddingDimension int    `json:"query_embedding_dimension,omitempty"`
	QueryEmbeddingCount     int    `json:"query_embedding_count,omitempty"`
	VectorCandidateCount    int    `json:"vector_candidate_count"`
	VectorError             string `json:"vector_error,omitempty"`
}
type AgentFactRecallPlanResponse struct {
	Mode         string   `json:"mode"`
	Query        string   `json:"query"`
	UserID       int64    `json:"user_id"`
	SessionID    int64    `json:"session_id,omitempty"`
	TurnID       int64    `json:"turn_id,omitempty"`
	FactTypes    []string `json:"fact_types"`
	MemoryKinds  []string `json:"memory_kinds"`
	Limit        int      `json:"limit"`
	MaxRiskLevel string   `json:"max_risk_level"`
}
type AgentFactRecallHitResponse struct {
	CanonicalRef    string   `json:"canonical_ref"`
	FactType        string   `json:"fact_type"`
	FactID          int64    `json:"fact_id"`
	MemoryKind      string   `json:"memory_kind"`
	StructuredScore float64  `json:"structured_score"`
	FullTextScore   float64  `json:"fulltext_score"`
	VectorScore     float64  `json:"vector_score"`
	ImportanceScore float64  `json:"importance_score"`
	RecencyScore    float64  `json:"recency_score"`
	RelationScore   float64  `json:"relation_score"`
	FinalScore      float64  `json:"final_score"`
	HitSources      []string `json:"hit_sources"`
	Reason          string   `json:"reason"`
	Summary         string   `json:"summary"`
	RiskLevel       string   `json:"risk_level"`
	UpdatedAt       string   `json:"updated_at"`
}
type AgentFactProjectionResponse struct {
	CanonicalRef  string           `json:"canonical_ref"`
	FactType      string           `json:"fact_type"`
	FactID        int64            `json:"fact_id"`
	Title         string           `json:"title"`
	Text          string           `json:"text"`
	TokenEstimate int              `json:"token_estimate"`
	TrustLevel    string           `json:"trust_level"`
	SourceRefs    []string         `json:"source_refs"`
	Metadata      domain.AgentJSON `json:"metadata"`
	CreatedAt     string           `json:"created_at"`
}
type AgentSessionListResult struct {
	Accounts []AgentExternalAccountResponse `json:"accounts"`
	Sessions []AgentSessionResponse         `json:"sessions"`
}
type AgentExternalAccountResponse struct {
	ID                   int64  `json:"id"`
	Provider             string `json:"provider"`
	CorpID               string `json:"corp_id"`
	AgentID              string `json:"agent_id"`
	ExternalUserID       string `json:"external_user_id"`
	DisplayName          string `json:"display_name"`
	BindingStatus        string `json:"binding_status"`
	ActiveAgentSessionID int64  `json:"active_agent_session_id"`
	UpdatedAt            string `json:"updated_at"`
}
type AgentSessionResponse struct {
	ID                       int64             `json:"id"`
	ExternalAccountID        int64             `json:"external_account_id"`
	Provider                 string            `json:"provider"`
	ChannelSessionKey        string            `json:"channel_session_key"`
	Status                   string            `json:"status"`
	Title                    string            `json:"title"`
	IsPrimary                bool              `json:"is_primary"`
	ActiveForAccount         bool              `json:"active_for_account"`
	ContextInitializedAt     string            `json:"context_initialized_at,omitempty"`
	ContextRebuildStartedAt  string            `json:"context_rebuild_started_at,omitempty"`
	ContextRebuildFinishedAt string            `json:"context_rebuild_finished_at,omitempty"`
	ContextVersion           int64             `json:"context_version"`
	TranscriptCountIndexed   int64             `json:"transcript_count_indexed"`
	Stats                    AgentSessionStats `json:"stats"`
	StartedAt                string            `json:"started_at"`
	LastActiveAt             string            `json:"last_active_at"`
	CreatedAt                string            `json:"created_at"`
	UpdatedAt                string            `json:"updated_at"`
}
type AgentSessionStats struct {
	TranscriptCount   int64  `json:"transcript_count"`
	ArchiveIndexCount int64  `json:"archive_index_count"`
	RecallCount       int64  `json:"recall_count"`
	FirstTranscriptAt string `json:"first_transcript_at,omitempty"`
	LastTranscriptAt  string `json:"last_transcript_at,omitempty"`
}
type AgentTranscriptListResult struct {
	Entries []AgentTranscriptEntryResponse `json:"entries"`
}
type AgentTranscriptEntryResponse struct {
	ID        int64  `json:"id"`
	TurnID    int64  `json:"turn_id"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at"`
}
type AgentRunListResult struct {
	Runs []AgentRunResponse `json:"runs"`
}
type AgentRunDetailResult struct {
	Run AgentRunResponse `json:"run"`
}
type AgentPlanListResult struct {
	Plans []AgentPlanResponse `json:"plans"`
}
type AgentPlanDetailResult struct {
	Plan AgentPlanResponse `json:"plan"`
}
type AgentDeploymentVerificationResponse struct {
	Status  string                         `json:"status"`
	Summary string                         `json:"summary"`
	Checks  []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentDeploymentCheckResponse struct {
	Key     string `json:"key"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
}
type AgentProductionDrillResponse struct {
	Status      string                         `json:"status"`
	Summary     string                         `json:"summary"`
	Source      string                         `json:"source"`
	GeneratedAt string                         `json:"generated_at"`
	Checks      []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatComponentSetResponse struct {
	Mode    string                      `json:"mode"`
	Summary string                      `json:"summary"`
	Actions []AgentWeChatActionResponse `json:"actions"`
}
type AgentWeChatActionResponse struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	URL      string `json:"url"`
	Fallback string `json:"fallback"`
}
type AgentLoadTestSummaryResponse struct {
	Status  string                         `json:"status"`
	Summary string                         `json:"summary"`
	Metrics AgentLoadTestMetricsResponse   `json:"metrics"`
	Checks  []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentLoadTestMetricsResponse struct {
	Users            int `json:"users"`
	WebTasks         int `json:"web_tasks"`
	WeChatTasks      int `json:"wechat_tasks"`
	ScheduledTasks   int `json:"scheduled_tasks"`
	RecoveryEvents   int `json:"recovery_events"`
	AdmissionLimited int `json:"admission_limited"`
	QuotaLimited     int `json:"quota_limited"`
	ProgressEvents   int `json:"progress_events"`
}
type AgentWeChatCallbackReadinessResponse struct {
	Status  string                         `json:"status"`
	Summary string                         `json:"summary"`
	Checks  []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWriteSandboxResponse struct {
	Status        string                         `json:"status"`
	Summary       string                         `json:"summary"`
	DefaultAction string                         `json:"default_action"`
	Checks        []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentE2EAcceptanceResponse struct {
	Status  string                         `json:"status"`
	Summary string                         `json:"summary"`
	Checks  []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentRealIntegrationResponse struct {
	Status     string                         `json:"status"`
	Summary    string                         `json:"summary"`
	Risks      []string                       `json:"risks"`
	Blockers   []string                       `json:"blockers"`
	NextAction string                         `json:"next_action"`
	Checks     []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatNativeActionSetResponse struct {
	Mode    string                            `json:"mode"`
	Summary string                            `json:"summary"`
	Actions []AgentWeChatNativeActionResponse `json:"actions"`
}
type AgentWeChatNativeActionResponse struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Style    string `json:"style"`
	URL      string `json:"url"`
	Fallback string `json:"fallback"`
}
type AgentWriteLeastPrivilegeResponse struct {
	Status            string                         `json:"status"`
	Summary           string                         `json:"summary"`
	DefaultAction     string                         `json:"default_action"`
	AllowedCandidates []string                       `json:"allowed_candidates"`
	DeniedPatterns    []string                       `json:"denied_patterns"`
	Checks            []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOpsAcceptanceResponse struct {
	Status  string                         `json:"status"`
	Summary string                         `json:"summary"`
	Checks  []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatNativePayloadResponse struct {
	Status       string                            `json:"status"`
	Summary      string                            `json:"summary"`
	MessageType  string                            `json:"message_type"`
	FallbackText string                            `json:"fallback_text"`
	Buttons      []AgentWeChatNativeButtonResponse `json:"buttons"`
	Payload      domain.AgentJSON                  `json:"payload"`
}
type AgentWeChatNativeButtonResponse struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Style    string `json:"style"`
	URL      string `json:"url"`
	Fallback string `json:"fallback"`
}
type AgentWriteGrayPolicyResponse struct {
	Status           string                         `json:"status"`
	Summary          string                         `json:"summary"`
	Candidates       []string                       `json:"candidates"`
	AllowedUserScope string                         `json:"allowed_user_scope"`
	RequiresApproval bool                           `json:"requires_approval"`
	RequiresBudget   bool                           `json:"requires_budget"`
	RequiresAudit    bool                           `json:"requires_audit"`
	RollbackTriggers []string                       `json:"rollback_triggers"`
	Checks           []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentAlertChannelResponse struct {
	Status   string                            `json:"status"`
	Summary  string                            `json:"summary"`
	Channels []AgentAlertChannelTargetResponse `json:"channels"`
}
type AgentAlertChannelTargetResponse struct {
	Key      string   `json:"key"`
	Status   string   `json:"status"`
	Reasons  []string `json:"reasons"`
	Fallback string   `json:"fallback"`
}
type AgentLaunchDrillRecordResponse struct {
	BatchID     string                         `json:"batch_id"`
	Status      string                         `json:"status"`
	Summary     string                         `json:"summary"`
	TriggeredBy string                         `json:"triggered_by"`
	Result      string                         `json:"result"`
	Risks       []string                       `json:"risks"`
	Blockers    []string                       `json:"blockers"`
	NextAction  string                         `json:"next_action"`
	Checks      []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatNativeIntegrationResponse struct {
	Status     string                         `json:"status"`
	Summary    string                         `json:"summary"`
	Risks      []string                       `json:"risks"`
	Blockers   []string                       `json:"blockers"`
	NextAction string                         `json:"next_action"`
	Checks     []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWriteReplayResponse struct {
	Status           string                         `json:"status"`
	Summary          string                         `json:"summary"`
	Candidates       []string                       `json:"candidates"`
	ApprovalStatus   string                         `json:"approval_status"`
	BudgetStatus     string                         `json:"budget_status"`
	PermissionStatus string                         `json:"permission_status"`
	ExecutionStatus  string                         `json:"execution_status"`
	AuditStatus      string                         `json:"audit_status"`
	RollbackTriggers []string                       `json:"rollback_triggers"`
	Checks           []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentLaunchApprovalResponse struct {
	Status       string                         `json:"status"`
	Summary      string                         `json:"summary"`
	RequestID    string                         `json:"request_id"`
	ReviewState  string                         `json:"review_state"`
	Approved     int                            `json:"approved"`
	Rejected     int                            `json:"rejected"`
	Expired      int                            `json:"expired"`
	HandoffPath  string                         `json:"handoff_path"`
	RollbackPath string                         `json:"rollback_path"`
	Checks       []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentDailyReportResponse struct {
	Date               string                         `json:"date"`
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	TaskCount          int                            `json:"task_count"`
	SuccessRate        float64                        `json:"success_rate"`
	FailureCount       int                            `json:"failure_count"`
	AlertCount         int                            `json:"alert_count"`
	EstimatedTokens    int                            `json:"estimated_tokens"`
	TrendBuckets       int                            `json:"trend_buckets"`
	HandoffCount       int                            `json:"handoff_count"`
	RecoveryCount      int                            `json:"recovery_count"`
	NotificationCount  int                            `json:"notification_count"`
	NotificationFailed int                            `json:"notification_failed"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentPreprodAcceptanceResponse struct {
	Status     string                         `json:"status"`
	Summary    string                         `json:"summary"`
	Risks      []string                       `json:"risks"`
	Blockers   []string                       `json:"blockers"`
	NextAction string                         `json:"next_action"`
	Checks     []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentButtonLoopResponse struct {
	Status       string                            `json:"status"`
	Summary      string                            `json:"summary"`
	FallbackText string                            `json:"fallback_text"`
	Actions      []AgentWeChatNativeButtonResponse `json:"actions"`
	Checks       []AgentDeploymentCheckResponse    `json:"checks"`
}
type AgentWriteExecuteResponse struct {
	Status           string                         `json:"status"`
	Summary          string                         `json:"summary"`
	Candidates       []string                       `json:"candidates"`
	DefaultAction    string                         `json:"default_action"`
	ApprovalStatus   string                         `json:"approval_status"`
	BudgetStatus     string                         `json:"budget_status"`
	PermissionStatus string                         `json:"permission_status"`
	ExecutionStatus  string                         `json:"execution_status"`
	AuditStatus      string                         `json:"audit_status"`
	RollbackTriggers []string                       `json:"rollback_triggers"`
	Checks           []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentDailyPersistResponse struct {
	Status    string                         `json:"status"`
	Summary   string                         `json:"summary"`
	RecordKey string                         `json:"record_key"`
	Source    string                         `json:"source"`
	Retained  bool                           `json:"retained"`
	Checks    []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentPostLaunchMonitorResponse struct {
	Status  string                         `json:"status"`
	Summary string                         `json:"summary"`
	Checks  []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentReleaseApprovalResponse struct {
	Status        string                         `json:"status"`
	Summary       string                         `json:"summary"`
	RequestID     string                         `json:"request_id"`
	ReviewState   string                         `json:"review_state"`
	Executable    bool                           `json:"executable"`
	Approved      int                            `json:"approved"`
	Rejected      int                            `json:"rejected"`
	Expired       int                            `json:"expired"`
	DecisionPath  string                         `json:"decision_path"`
	RejectionPath string                         `json:"rejection_path"`
	RollbackPath  string                         `json:"rollback_path"`
	AuditEvent    string                         `json:"audit_event"`
	Checks        []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentButtonCallbackActionResponse struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Handler  string `json:"handler"`
	URL      string `json:"url"`
	Fallback string `json:"fallback"`
	Status   string `json:"status"`
}
type AgentButtonCallbackResponse struct {
	Status       string                              `json:"status"`
	Summary      string                              `json:"summary"`
	FallbackText string                              `json:"fallback_text"`
	Actions      []AgentButtonCallbackActionResponse `json:"actions"`
	Checks       []AgentDeploymentCheckResponse      `json:"checks"`
}
type AgentWriteAuditReviewResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	Candidates         []string                       `json:"candidates"`
	ApprovalEvidence   string                         `json:"approval_evidence"`
	BudgetEvidence     string                         `json:"budget_evidence"`
	PermissionEvidence string                         `json:"permission_evidence"`
	ExecutionEvidence  string                         `json:"execution_evidence"`
	FailureEvidence    string                         `json:"failure_evidence"`
	RollbackEvidence   string                         `json:"rollback_evidence"`
	HandoffEvidence    string                         `json:"handoff_evidence"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentDailySendResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	RecordKey          string                         `json:"record_key"`
	ScheduleStatus     string                         `json:"schedule_status"`
	DeliveryStatus     string                         `json:"delivery_status"`
	RetryStatus        string                         `json:"retry_status"`
	WeChatReportStatus string                         `json:"wechat_report_status"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentMonitorAlertDrillResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	TriggerStatus      string                         `json:"trigger_status"`
	NotificationStatus string                         `json:"notification_status"`
	HandoffStatus      string                         `json:"handoff_status"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentButtonDirectControlResponse struct {
	Status   string                              `json:"status"`
	Summary  string                              `json:"summary"`
	Executed int                                 `json:"executed"`
	Skipped  int                                 `json:"skipped"`
	Actions  []AgentButtonCallbackActionResponse `json:"actions"`
	Checks   []AgentDeploymentCheckResponse      `json:"checks"`
}
type AgentWeChatE2EAcceptanceResponse struct {
	Status  string                         `json:"status"`
	Summary string                         `json:"summary"`
	Checks  []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentReleaseWindowReadinessResponse struct {
	Status      string                         `json:"status"`
	Summary     string                         `json:"summary"`
	WindowState string                         `json:"window_state"`
	Checks      []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWriteGrayExpansionResponse struct {
	Status        string                         `json:"status"`
	Summary       string                         `json:"summary"`
	Candidates    []string                       `json:"candidates"`
	DefaultAction string                         `json:"default_action"`
	Checks        []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentExternalMonitorIntegrationResponse struct {
	Status      string                         `json:"status"`
	Summary     string                         `json:"summary"`
	Metrics     []string                       `json:"metrics"`
	AlertEvents []string                       `json:"alert_events"`
	Channels    []string                       `json:"channels"`
	Checks      []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentReleaseWindowExecutionResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	WindowState        string                         `json:"window_state"`
	ExecutionState     string                         `json:"execution_state"`
	ApprovalStatus     string                         `json:"approval_status"`
	FailureExitStatus  string                         `json:"failure_exit_status"`
	RollbackStatus     string                         `json:"rollback_status"`
	NotificationStatus string                         `json:"notification_status"`
	AuditEvent         string                         `json:"audit_event"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentExternalMonitorRuntimeResponse struct {
	Status                    string                         `json:"status"`
	Summary                   string                         `json:"summary"`
	HealthStatus              string                         `json:"health_status"`
	SLAStatus                 string                         `json:"sla_status"`
	ErrorStatus               string                         `json:"error_status"`
	CostStatus                string                         `json:"cost_status"`
	QueueStatus               string                         `json:"queue_status"`
	WorkerStatus              string                         `json:"worker_status"`
	NotificationFailureStatus string                         `json:"notification_failure_status"`
	ButtonControlStatus       string                         `json:"button_control_status"`
	DailySendStatus           string                         `json:"daily_send_status"`
	Metrics                   []string                       `json:"metrics"`
	AlertEvents               []string                       `json:"alert_events"`
	Channels                  []string                       `json:"channels"`
	Checks                    []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWriteGrayReviewResponse struct {
	Status         string                         `json:"status"`
	Summary        string                         `json:"summary"`
	Candidates     []string                       `json:"candidates"`
	DefaultAction  string                         `json:"default_action"`
	Decision       string                         `json:"decision"`
	NextAction     string                         `json:"next_action"`
	DeniedPatterns []string                       `json:"denied_patterns"`
	Checks         []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatAcceptanceReviewResponse struct {
	Status                string                         `json:"status"`
	Summary               string                         `json:"summary"`
	EntryStatus           string                         `json:"entry_status"`
	ProgressStatus        string                         `json:"progress_status"`
	ButtonControlStatus   string                         `json:"button_control_status"`
	WebSyncStatus         string                         `json:"web_sync_status"`
	FinalReportStatus     string                         `json:"final_report_status"`
	FailureFallbackStatus string                         `json:"failure_fallback_status"`
	NextAction            string                         `json:"next_action"`
	Checks                []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOperationsDailyClosureResponse struct {
	Status              string                         `json:"status"`
	Summary             string                         `json:"summary"`
	ReportStatus        string                         `json:"report_status"`
	MonitorStatus       string                         `json:"monitor_status"`
	ButtonControlStatus string                         `json:"button_control_status"`
	ReleaseWindowStatus string                         `json:"release_window_status"`
	AuditStatus         string                         `json:"audit_status"`
	Checks              []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentProductionReleaseResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	BatchID            string                         `json:"batch_id"`
	ApprovalSource     string                         `json:"approval_source"`
	PrecheckStatus     string                         `json:"precheck_status"`
	ExecutionStatus    string                         `json:"execution_status"`
	RollbackGateStatus string                         `json:"rollback_gate_status"`
	NotificationStatus string                         `json:"notification_status"`
	AuditEvent         string                         `json:"audit_event"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentExternalMonitorConfigResponse struct {
	Status         string                         `json:"status"`
	Summary        string                         `json:"summary"`
	PlatformStatus string                         `json:"platform_status"`
	MetricNames    []string                       `json:"metric_names"`
	EventNames     []string                       `json:"event_names"`
	AlertChannels  []string                       `json:"alert_channels"`
	DailyChannels  []string                       `json:"daily_channels"`
	Checks         []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWriteRampResponse struct {
	Status        string                         `json:"status"`
	Summary       string                         `json:"summary"`
	Candidates    []string                       `json:"candidates"`
	RampPercent   int                            `json:"ramp_percent"`
	DefaultAction string                         `json:"default_action"`
	Decision      string                         `json:"decision"`
	ApprovalGate  string                         `json:"approval_gate"`
	BudgetGate    string                         `json:"budget_gate"`
	AuditGate     string                         `json:"audit_gate"`
	RollbackGate  string                         `json:"rollback_gate"`
	Checks        []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatSignoffResponse struct {
	Status                   string                         `json:"status"`
	Summary                  string                         `json:"summary"`
	SignoffState             string                         `json:"signoff_state"`
	EntryConfirmed           string                         `json:"entry_confirmed"`
	ProgressConfirmed        string                         `json:"progress_confirmed"`
	ButtonControlConfirmed   string                         `json:"button_control_confirmed"`
	WebSyncConfirmed         string                         `json:"web_sync_confirmed"`
	FinalReportConfirmed     string                         `json:"final_report_confirmed"`
	FailureFallbackConfirmed string                         `json:"failure_fallback_confirmed"`
	AuditEvent               string                         `json:"audit_event"`
	Checks                   []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOperationsHandoffResponse struct {
	Status              string                         `json:"status"`
	Summary             string                         `json:"summary"`
	ReleaseStatus       string                         `json:"release_status"`
	MonitorConfigStatus string                         `json:"monitor_config_status"`
	WriteRampStatus     string                         `json:"write_ramp_status"`
	WeChatSignoffStatus string                         `json:"wechat_signoff_status"`
	AuditStatus         string                         `json:"audit_status"`
	NextAction          string                         `json:"next_action"`
	Checks              []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentProductionExecutionResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	BatchID            string                         `json:"batch_id"`
	Executor           string                         `json:"executor"`
	ExecutionStatus    string                         `json:"execution_status"`
	RollbackGateStatus string                         `json:"rollback_gate_status"`
	FailureExitStatus  string                         `json:"failure_exit_status"`
	NotificationStatus string                         `json:"notification_status"`
	AuditEvent         string                         `json:"audit_event"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentMonitorIntegrationResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	MetricWriteStatus  string                         `json:"metric_write_status"`
	EventWriteStatus   string                         `json:"event_write_status"`
	AlertChannelStatus string                         `json:"alert_channel_status"`
	DailyChannelStatus string                         `json:"daily_channel_status"`
	IntegrationResult  string                         `json:"integration_result"`
	MetricNames        []string                       `json:"metric_names"`
	EventNames         []string                       `json:"event_names"`
	Channels           []string                       `json:"channels"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWriteRampPolicyResponse struct {
	Status            string                         `json:"status"`
	Summary           string                         `json:"summary"`
	Candidates        []string                       `json:"candidates"`
	RampPercent       int                            `json:"ramp_percent"`
	UserScope         string                         `json:"user_scope"`
	ApprovalGate      string                         `json:"approval_gate"`
	BudgetGate        string                         `json:"budget_gate"`
	AuditGate         string                         `json:"audit_gate"`
	RollbackThreshold string                         `json:"rollback_threshold"`
	DefaultAction     string                         `json:"default_action"`
	Checks            []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatFinalReportResponse struct {
	Status                 string                         `json:"status"`
	Summary                string                         `json:"summary"`
	CompletionNoticeStatus string                         `json:"completion_notice_status"`
	FinalReportEntry       string                         `json:"final_report_entry"`
	FailureSummary         string                         `json:"failure_summary"`
	DeliveryStatus         string                         `json:"delivery_status"`
	TemplateStatus         string                         `json:"template_status"`
	TextStatus             string                         `json:"text_status"`
	ProgressURL            string                         `json:"progress_url"`
	NextAction             string                         `json:"next_action"`
	AuditEvent             string                         `json:"audit_event"`
	Checks                 []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentLaunchRuntimeOverviewResponse struct {
	Status                    string                         `json:"status"`
	Summary                   string                         `json:"summary"`
	ProductionExecutionStatus string                         `json:"production_execution_status"`
	MonitorIntegrationStatus  string                         `json:"monitor_integration_status"`
	WriteRampPolicyStatus     string                         `json:"write_ramp_policy_status"`
	WeChatFinalReportStatus   string                         `json:"wechat_final_report_status"`
	AuditStatus               string                         `json:"audit_status"`
	NextAction                string                         `json:"next_action"`
	Checks                    []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentRuntimeParametersResponse struct {
	Status              string                         `json:"status"`
	Summary             string                         `json:"summary"`
	RampPercent         int                            `json:"ramp_percent"`
	UserScope           string                         `json:"user_scope"`
	NotificationChannel string                         `json:"notification_channel"`
	MonitorChannel      string                         `json:"monitor_channel"`
	ApprovalGate        string                         `json:"approval_gate"`
	BudgetGate          string                         `json:"budget_gate"`
	RollbackThreshold   string                         `json:"rollback_threshold"`
	Checks              []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentMonitorReadbackResponse struct {
	Status           string                         `json:"status"`
	Summary          string                         `json:"summary"`
	MetricReadStatus string                         `json:"metric_read_status"`
	EventReadStatus  string                         `json:"event_read_status"`
	AlertStatus      string                         `json:"alert_status"`
	DailyStatus      string                         `json:"daily_status"`
	FreshnessStatus  string                         `json:"freshness_status"`
	MetricNames      []string                       `json:"metric_names"`
	EventNames       []string                       `json:"event_names"`
	Checks           []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWriteRampRecommendationResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	CurrentPercent     int                            `json:"current_percent"`
	RecommendedPercent int                            `json:"recommended_percent"`
	Candidates         []string                       `json:"candidates"`
	LimitConditions    []string                       `json:"limit_conditions"`
	RollbackConditions []string                       `json:"rollback_conditions"`
	DefaultAction      string                         `json:"default_action"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatUserFeedbackResponse struct {
	Status              string                         `json:"status"`
	Summary             string                         `json:"summary"`
	CompletionFeedback  string                         `json:"completion_feedback"`
	FailureFeedback     string                         `json:"failure_feedback"`
	ButtonFeedback      string                         `json:"button_feedback"`
	WebTrackingFeedback string                         `json:"web_tracking_feedback"`
	NextAction          string                         `json:"next_action"`
	Checks              []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOperationsRuntimeClosureResponse struct {
	Status                        string                         `json:"status"`
	Summary                       string                         `json:"summary"`
	RuntimeParameterStatus        string                         `json:"runtime_parameter_status"`
	MonitorReadbackStatus         string                         `json:"monitor_readback_status"`
	WriteRampRecommendationStatus string                         `json:"write_ramp_recommendation_status"`
	WeChatUserFeedbackStatus      string                         `json:"wechat_user_feedback_status"`
	AuditStatus                   string                         `json:"audit_status"`
	NextAction                    string                         `json:"next_action"`
	Checks                        []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOpsPanelConfigResponse struct {
	Status                 string                         `json:"status"`
	Summary                string                         `json:"summary"`
	ParameterGroup         string                         `json:"parameter_group"`
	DisplayItems           []string                       `json:"display_items"`
	RefreshIntervalSeconds int                            `json:"refresh_interval_seconds"`
	AlertEntry             string                         `json:"alert_entry"`
	WriteRampEntry         string                         `json:"write_ramp_entry"`
	WeChatFeedbackEntry    string                         `json:"wechat_feedback_entry"`
	Checks                 []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentMonitorAutoReportResponse struct {
	Status              string                         `json:"status"`
	Summary             string                         `json:"summary"`
	AnomalyStatus       string                         `json:"anomaly_status"`
	WeChatSendStatus    string                         `json:"wechat_send_status"`
	WebVisibilityStatus string                         `json:"web_visibility_status"`
	DailyLinkStatus     string                         `json:"daily_link_status"`
	AuditEvent          string                         `json:"audit_event"`
	Checks              []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWriteRampStageResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	CurrentStage       string                         `json:"current_stage"`
	NextStage          string                         `json:"next_stage"`
	EntryConditions    []string                       `json:"entry_conditions"`
	ExitConditions     []string                       `json:"exit_conditions"`
	RollbackConditions []string                       `json:"rollback_conditions"`
	DefaultAction      string                         `json:"default_action"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatFeedbackLoopResponse struct {
	Status          string                         `json:"status"`
	Summary         string                         `json:"summary"`
	CompletionState string                         `json:"completion_state"`
	FailureState    string                         `json:"failure_state"`
	ButtonState     string                         `json:"button_state"`
	WebTraceState   string                         `json:"web_trace_state"`
	ProcessingState string                         `json:"processing_state"`
	NextAction      string                         `json:"next_action"`
	Checks          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOperationsClosedLoopResponse struct {
	Status               string                         `json:"status"`
	Summary              string                         `json:"summary"`
	OpsPanelStatus       string                         `json:"ops_panel_status"`
	MonitorReportStatus  string                         `json:"monitor_report_status"`
	WriteRampStageStatus string                         `json:"write_ramp_stage_status"`
	FeedbackLoopStatus   string                         `json:"feedback_loop_status"`
	AuditStatus          string                         `json:"audit_status"`
	NextAction           string                         `json:"next_action"`
	Checks               []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOpsDashboardInteractionResponse struct {
	Status          string                         `json:"status"`
	Summary         string                         `json:"summary"`
	Actions         []string                       `json:"actions"`
	RefreshStrategy string                         `json:"refresh_strategy"`
	Filters         []string                       `json:"filters"`
	Links           []string                       `json:"links"`
	AuditEvent      string                         `json:"audit_event"`
	Checks          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentAlertDedupeEscalationResponse struct {
	Status              string                         `json:"status"`
	Summary             string                         `json:"summary"`
	DedupeKey           string                         `json:"dedupe_key"`
	DedupeWindowSeconds int                            `json:"dedupe_window_seconds"`
	EscalationCondition string                         `json:"escalation_condition"`
	WeChatNotifyStatus  string                         `json:"wechat_notify_status"`
	WebVisibilityStatus string                         `json:"web_visibility_status"`
	Checks              []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWriteStageRecordResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	CurrentStage       string                         `json:"current_stage"`
	TargetStage        string                         `json:"target_stage"`
	PromotionReason    string                         `json:"promotion_reason"`
	Blockers           []string                       `json:"blockers"`
	RollbackConditions []string                       `json:"rollback_conditions"`
	DefaultAction      string                         `json:"default_action"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatFeedbackTicketResponse struct {
	Status          string                         `json:"status"`
	Summary         string                         `json:"summary"`
	TicketType      string                         `json:"ticket_type"`
	ProcessingState string                         `json:"processing_state"`
	OwnerEntry      string                         `json:"owner_entry"`
	UserNextAction  string                         `json:"user_next_action"`
	AuditEvent      string                         `json:"audit_event"`
	Checks          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOperationsHandlingResponse struct {
	Status                string                         `json:"status"`
	Summary               string                         `json:"summary"`
	DashboardStatus       string                         `json:"dashboard_status"`
	AlertEscalationStatus string                         `json:"alert_escalation_status"`
	WriteStageStatus      string                         `json:"write_stage_status"`
	FeedbackTicketStatus  string                         `json:"feedback_ticket_status"`
	AuditStatus           string                         `json:"audit_status"`
	NextAction            string                         `json:"next_action"`
	Checks                []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOpsActionItemResponse struct {
	Key                  string `json:"key"`
	Label                string `json:"label"`
	HandlerEntry         string `json:"handler_entry"`
	PermissionConstraint string `json:"permission_constraint"`
	IdempotencyKey       string `json:"idempotency_key"`
	AuditEvent           string `json:"audit_event"`
}
type AgentOpsActionDefinitionResponse struct {
	Status  string                         `json:"status"`
	Summary string                         `json:"summary"`
	Actions []AgentOpsActionItemResponse   `json:"actions"`
	Checks  []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentAlertEscalationPolicyResponse struct {
	Status               string                         `json:"status"`
	Summary              string                         `json:"summary"`
	EscalationLevel      string                         `json:"escalation_level"`
	NotificationChannels []string                       `json:"notification_channels"`
	RepeatSuppression    string                         `json:"repeat_suppression"`
	Recipients           []string                       `json:"recipients"`
	RecoveryNoticeStatus string                         `json:"recovery_notice_status"`
	AuditEvidence        string                         `json:"audit_evidence"`
	Checks               []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWriteStageApprovalResponse struct {
	Status            string                         `json:"status"`
	Summary           string                         `json:"summary"`
	ApprovalStatus    string                         `json:"approval_status"`
	ApprovalSource    string                         `json:"approval_source"`
	TargetStage       string                         `json:"target_stage"`
	AuthorizedScope   string                         `json:"authorized_scope"`
	RollbackThreshold string                         `json:"rollback_threshold"`
	DefaultAction     string                         `json:"default_action"`
	Checks            []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentFeedbackTicketLifecycleResponse struct {
	Status           string                         `json:"status"`
	Summary          string                         `json:"summary"`
	CreatedState     string                         `json:"created_state"`
	AssignedState    string                         `json:"assigned_state"`
	ProcessingState  string                         `json:"processing_state"`
	WaitingUserState string                         `json:"waiting_user_state"`
	ClosedState      string                         `json:"closed_state"`
	HandoffState     string                         `json:"handoff_state"`
	Checks           []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOperationsActionClosureResponse struct {
	Status                string                         `json:"status"`
	Summary               string                         `json:"summary"`
	OpsActionStatus       string                         `json:"ops_action_status"`
	AlertEscalationStatus string                         `json:"alert_escalation_status"`
	WriteApprovalStatus   string                         `json:"write_approval_status"`
	TicketLifecycleStatus string                         `json:"ticket_lifecycle_status"`
	AuditStatus           string                         `json:"audit_status"`
	NextAction            string                         `json:"next_action"`
	Checks                []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOpsAPIExecutionItemResponse struct {
	ActionKey         string `json:"action_key"`
	ExecutionEntry    string `json:"execution_entry"`
	ExecutionStatus   string `json:"execution_status"`
	PermissionCheck   string `json:"permission_check"`
	IdempotencyResult string `json:"idempotency_result"`
	AuditEvent        string `json:"audit_event"`
}
type AgentOpsAPIExecutionResponse struct {
	Status     string                             `json:"status"`
	Summary    string                             `json:"summary"`
	Executions []AgentOpsAPIExecutionItemResponse `json:"executions"`
	Checks     []AgentDeploymentCheckResponse     `json:"checks"`
}
type AgentAlertEscalationReceiptResponse struct {
	Status               string                         `json:"status"`
	Summary              string                         `json:"summary"`
	NotificationChannels []string                       `json:"notification_channels"`
	Recipients           []string                       `json:"recipients"`
	DeliveryStatus       string                         `json:"delivery_status"`
	SuppressionResult    string                         `json:"suppression_result"`
	RecoveryNoticeStatus string                         `json:"recovery_notice_status"`
	HandoffEntry         string                         `json:"handoff_entry"`
	Checks               []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWriteApprovalButtonItemResponse struct {
	ButtonKey         string `json:"button_key"`
	Channel           string `json:"channel"`
	ApprovalStatus    string `json:"approval_status"`
	PermissionScope   string `json:"permission_scope"`
	RollbackThreshold string `json:"rollback_threshold"`
	RejectionPath     string `json:"rejection_path"`
	AuditEvidence     string `json:"audit_evidence"`
}
type AgentWriteApprovalButtonResponse struct {
	Status  string                                 `json:"status"`
	Summary string                                 `json:"summary"`
	Buttons []AgentWriteApprovalButtonItemResponse `json:"buttons"`
	Checks  []AgentDeploymentCheckResponse         `json:"checks"`
}
type AgentFeedbackTicketSLAResponse struct {
	Status               string                         `json:"status"`
	Summary              string                         `json:"summary"`
	FirstResponseSeconds int                            `json:"first_response_seconds"`
	ResolveSeconds       int                            `json:"resolve_seconds"`
	TimeoutEscalation    string                         `json:"timeout_escalation"`
	WaitingUserStatus    string                         `json:"waiting_user_status"`
	CloseCondition       string                         `json:"close_condition"`
	HandoffPath          string                         `json:"handoff_path"`
	Checks               []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOperationsExecutionResponse struct {
	Status                    string                         `json:"status"`
	Summary                   string                         `json:"summary"`
	OpsAPIExecutionStatus     string                         `json:"ops_api_execution_status"`
	AlertReceiptStatus        string                         `json:"alert_receipt_status"`
	WriteApprovalButtonStatus string                         `json:"write_approval_button_status"`
	FeedbackSLAStatus         string                         `json:"feedback_sla_status"`
	AuditStatus               string                         `json:"audit_status"`
	NextAction                string                         `json:"next_action"`
	Checks                    []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOpsExecutionRecordItemResponse struct {
	RecordKey         string `json:"record_key"`
	ActionKey         string `json:"action_key"`
	ExecutionStatus   string `json:"execution_status"`
	IdempotencyStatus string `json:"idempotency_status"`
	AuditEvent        string `json:"audit_event"`
	ReplayEntry       string `json:"replay_entry"`
}
type AgentOpsExecutionRecordResponse struct {
	Status  string                                `json:"status"`
	Summary string                                `json:"summary"`
	Records []AgentOpsExecutionRecordItemResponse `json:"records"`
	Checks  []AgentDeploymentCheckResponse        `json:"checks"`
}
type AgentWeChatApprovalCallbackResponse struct {
	Status       string                         `json:"status"`
	Summary      string                         `json:"summary"`
	CallbackKey  string                         `json:"callback_key"`
	Source       string                         `json:"source"`
	Decision     string                         `json:"decision"`
	Signature    string                         `json:"signature"`
	StorageState string                         `json:"storage_state"`
	FallbackPath string                         `json:"fallback_path"`
	Checks       []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentFeedbackSLAReportResponse struct {
	Status            string                         `json:"status"`
	Summary           string                         `json:"summary"`
	FirstResponseRate float64                        `json:"first_response_rate"`
	ResolveRate       float64                        `json:"resolve_rate"`
	TimeoutCount      int                            `json:"timeout_count"`
	WaitingUserCount  int                            `json:"waiting_user_count"`
	HandoffCount      int                            `json:"handoff_count"`
	ReportAuditEvent  string                         `json:"report_audit_event"`
	Checks            []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentAlertAutoRecoveryResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	RecoveryTrigger    string                         `json:"recovery_trigger"`
	RecoveryNotice     string                         `json:"recovery_notice"`
	SuppressionRelease string                         `json:"suppression_release"`
	ReopenCondition    string                         `json:"reopen_condition"`
	HandoffState       string                         `json:"handoff_state"`
	AuditEvidence      string                         `json:"audit_evidence"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentOperationsEvidenceResponse struct {
	Status                 string                         `json:"status"`
	Summary                string                         `json:"summary"`
	ExecutionRecordStatus  string                         `json:"execution_record_status"`
	ApprovalCallbackStatus string                         `json:"approval_callback_status"`
	SLAReportStatus        string                         `json:"sla_report_status"`
	AutoRecoveryStatus     string                         `json:"auto_recovery_status"`
	AuditStatus            string                         `json:"audit_status"`
	NextAction             string                         `json:"next_action"`
	Checks                 []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentUnifiedProgressComponentResponse struct {
	Status          string                         `json:"status"`
	Summary         string                         `json:"summary"`
	ComponentKey    string                         `json:"component_key"`
	WebStatus       string                         `json:"web_status"`
	WeChatStatus    string                         `json:"wechat_status"`
	EventCursor     string                         `json:"event_cursor"`
	RefreshStrategy string                         `json:"refresh_strategy"`
	AuditEvidence   string                         `json:"audit_evidence"`
	Checks          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentEvidenceDetailPageResponse struct {
	Status          string                         `json:"status"`
	Summary         string                         `json:"summary"`
	DetailEntry     string                         `json:"detail_entry"`
	RecordCount     int                            `json:"record_count"`
	AuditEvent      string                         `json:"audit_event"`
	ReplayEntry     string                         `json:"replay_entry"`
	Visibility      string                         `json:"visibility"`
	RetentionPolicy string                         `json:"retention_policy"`
	Checks          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentCallbackReplayToolResponse struct {
	Status           string                         `json:"status"`
	Summary          string                         `json:"summary"`
	CallbackKey      string                         `json:"callback_key"`
	ReplayEntry      string                         `json:"replay_entry"`
	SignatureReview  string                         `json:"signature_review"`
	IdempotencyGuard string                         `json:"idempotency_guard"`
	FailureFallback  string                         `json:"failure_fallback"`
	AuditEvidence    string                         `json:"audit_evidence"`
	Checks           []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentRecoveryPolicyConfigResponse struct {
	Status            string                         `json:"status"`
	Summary           string                         `json:"summary"`
	PolicyKey         string                         `json:"policy_key"`
	RecoveryTrigger   string                         `json:"recovery_trigger"`
	SuppressionWindow string                         `json:"suppression_window"`
	ReopenCondition   string                         `json:"reopen_condition"`
	HandoffState      string                         `json:"handoff_state"`
	DefaultPolicy     string                         `json:"default_policy"`
	Checks            []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentDualEndProgressEvidenceResponse struct {
	Status                string                         `json:"status"`
	Summary               string                         `json:"summary"`
	UnifiedProgressStatus string                         `json:"unified_progress_status"`
	EvidenceDetailStatus  string                         `json:"evidence_detail_status"`
	CallbackReplayStatus  string                         `json:"callback_replay_status"`
	RecoveryPolicyStatus  string                         `json:"recovery_policy_status"`
	AuditStatus           string                         `json:"audit_status"`
	NextAction            string                         `json:"next_action"`
	Checks                []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatProgressCardResponse struct {
	Status          string                              `json:"status"`
	Summary         string                              `json:"summary"`
	CardKey         string                              `json:"card_key"`
	PhaseStatus     string                              `json:"phase_status"`
	ProgressPercent int                                 `json:"progress_percent"`
	DetailEntry     string                              `json:"detail_entry"`
	Actions         []AgentButtonCallbackActionResponse `json:"actions"`
	FallbackText    string                              `json:"fallback_text"`
	Checks          []AgentDeploymentCheckResponse      `json:"checks"`
}
type AgentWebEvidenceInteractionResponse struct {
	Status        string                         `json:"status"`
	Summary       string                         `json:"summary"`
	Filters       []string                       `json:"filters"`
	Expandable    string                         `json:"expandable"`
	ReplayEntry   string                         `json:"replay_entry"`
	AuditDisplay  string                         `json:"audit_display"`
	RetentionHint string                         `json:"retention_hint"`
	Visibility    string                         `json:"visibility"`
	Checks        []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentCallbackReplayPermissionResponse struct {
	Status           string                         `json:"status"`
	Summary          string                         `json:"summary"`
	PermissionKey    string                         `json:"permission_key"`
	AllowedRoles     []string                       `json:"allowed_roles"`
	IdempotencyGuard string                         `json:"idempotency_guard"`
	SignatureReview  string                         `json:"signature_review"`
	FailureFallback  string                         `json:"failure_fallback"`
	AuditEvent       string                         `json:"audit_event"`
	Checks           []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentRecoveryPolicyAuditResponse struct {
	Status         string                         `json:"status"`
	Summary        string                         `json:"summary"`
	ChangeKey      string                         `json:"change_key"`
	OldPolicy      string                         `json:"old_policy"`
	NewPolicy      string                         `json:"new_policy"`
	ApprovalStatus string                         `json:"approval_status"`
	RollbackPath   string                         `json:"rollback_path"`
	AuditEvidence  string                         `json:"audit_evidence"`
	Checks         []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentDualEndInteractionResponse struct {
	Status                    string                         `json:"status"`
	Summary                   string                         `json:"summary"`
	WeChatProgressCardStatus  string                         `json:"wechat_progress_card_status"`
	WebEvidenceStatus         string                         `json:"web_evidence_status"`
	CallbackPermissionStatus  string                         `json:"callback_permission_status"`
	RecoveryPolicyAuditStatus string                         `json:"recovery_policy_audit_status"`
	AuditStatus               string                         `json:"audit_status"`
	NextAction                string                         `json:"next_action"`
	Checks                    []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatTemplateRenderResponse struct {
	Status       string                         `json:"status"`
	Summary      string                         `json:"summary"`
	TemplateKey  string                         `json:"template_key"`
	RenderStatus string                         `json:"render_status"`
	PhaseFields  []string                       `json:"phase_fields"`
	ButtonFields []string                       `json:"button_fields"`
	FallbackText string                         `json:"fallback_text"`
	SendEntry    string                         `json:"send_entry"`
	Checks       []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWebEvidenceRouteResponse struct {
	Status                string                         `json:"status"`
	Summary               string                         `json:"summary"`
	RouteName             string                         `json:"route_name"`
	PathParams            []string                       `json:"path_params"`
	FilterParams          []string                       `json:"filter_params"`
	PermissionRequirement string                         `json:"permission_requirement"`
	ReplayEntry           string                         `json:"replay_entry"`
	AuditDisplay          string                         `json:"audit_display"`
	Checks                []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentCallbackReplayApprovalResponse struct {
	Status         string                         `json:"status"`
	Summary        string                         `json:"summary"`
	ApprovalKey    string                         `json:"approval_key"`
	RequestEntry   string                         `json:"request_entry"`
	ApprovalRoles  []string                       `json:"approval_roles"`
	ApprovalStatus string                         `json:"approval_status"`
	ExecutionGate  string                         `json:"execution_gate"`
	AuditEvent     string                         `json:"audit_event"`
	Checks         []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentRecoveryPolicyPersistResponse struct {
	Status            string                         `json:"status"`
	Summary           string                         `json:"summary"`
	ConfigKey         string                         `json:"config_key"`
	CurrentVersion    string                         `json:"current_version"`
	PendingVersion    string                         `json:"pending_version"`
	PersistenceStatus string                         `json:"persistence_status"`
	RollbackVersion   string                         `json:"rollback_version"`
	AuditEvidence     string                         `json:"audit_evidence"`
	Checks            []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentDualEndInteractionLaunchResponse struct {
	Status                          string                         `json:"status"`
	Summary                         string                         `json:"summary"`
	WeChatTemplateRenderStatus      string                         `json:"wechat_template_render_status"`
	WebEvidenceRouteStatus          string                         `json:"web_evidence_route_status"`
	CallbackReplayApprovalStatus    string                         `json:"callback_replay_approval_status"`
	RecoveryPolicyPersistenceStatus string                         `json:"recovery_policy_persistence_status"`
	AuditStatus                     string                         `json:"audit_status"`
	NextAction                      string                         `json:"next_action"`
	Checks                          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatTemplateSendResponse struct {
	Status       string                         `json:"status"`
	Summary      string                         `json:"summary"`
	MessageType  string                         `json:"message_type"`
	Title        string                         `json:"title"`
	PhaseFields  []string                       `json:"phase_fields"`
	ButtonFields []string                       `json:"button_fields"`
	FallbackText string                         `json:"fallback_text"`
	SendEntry    string                         `json:"send_entry"`
	SendResult   string                         `json:"send_result"`
	AuditEvent   string                         `json:"audit_event"`
	Checks       []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWebEvidenceDetailViewResponse struct {
	Status         string                         `json:"status"`
	Summary        string                         `json:"summary"`
	RouteName      string                         `json:"route_name"`
	RoutePath      string                         `json:"route_path"`
	PlanParam      string                         `json:"plan_param"`
	RecordParam    string                         `json:"record_param"`
	RecordSource   string                         `json:"record_source"`
	FilterParams   []string                       `json:"filter_params"`
	AuditEvents    []string                       `json:"audit_events"`
	ReplayEntry    string                         `json:"replay_entry"`
	PermissionHint string                         `json:"permission_hint"`
	Checks         []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentCallbackReplayExecutionResponse struct {
	Status          string                         `json:"status"`
	Summary         string                         `json:"summary"`
	RequestEntry    string                         `json:"request_entry"`
	ExecuteEntry    string                         `json:"execute_entry"`
	ApprovalStatus  string                         `json:"approval_status"`
	ExecutionGate   string                         `json:"execution_gate"`
	IdempotencyKey  string                         `json:"idempotency_key"`
	AuditEvent      string                         `json:"audit_event"`
	FailureFallback string                         `json:"failure_fallback"`
	Checks          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentRecoveryPolicyVersionResponse struct {
	Status          string                         `json:"status"`
	Summary         string                         `json:"summary"`
	PolicyKey       string                         `json:"policy_key"`
	CurrentVersion  string                         `json:"current_version"`
	PendingVersion  string                         `json:"pending_version"`
	RollbackVersion string                         `json:"rollback_version"`
	ReleaseStatus   string                         `json:"release_status"`
	ConfigSource    string                         `json:"config_source"`
	AuditEvent      string                         `json:"audit_event"`
	Checks          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentDualEndRealInteractionResponse struct {
	Status                        string                         `json:"status"`
	Summary                       string                         `json:"summary"`
	WeChatTemplateSendStatus      string                         `json:"wechat_template_send_status"`
	WebEvidenceDetailStatus       string                         `json:"web_evidence_detail_status"`
	CallbackReplayExecutionStatus string                         `json:"callback_replay_execution_status"`
	RecoveryPolicyVersionStatus   string                         `json:"recovery_policy_version_status"`
	AuditStatus                   string                         `json:"audit_status"`
	NextAction                    string                         `json:"next_action"`
	Checks                        []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatTemplateIntegrationResponse struct {
	Status            string                         `json:"status"`
	Summary           string                         `json:"summary"`
	SendPath          string                         `json:"send_path"`
	TemplateStatus    string                         `json:"template_status"`
	FallbackStatus    string                         `json:"fallback_status"`
	DegradeStrategy   string                         `json:"degrade_strategy"`
	MessageIDReadback string                         `json:"message_id_readback"`
	AuditEvidence     string                         `json:"audit_evidence"`
	Checks            []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWebEvidenceInteractionDetailResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	FilterMode         string                         `json:"filter_mode"`
	ExpandMode         string                         `json:"expand_mode"`
	AuditTimeline      string                         `json:"audit_timeline"`
	ReplayRequestEntry string                         `json:"replay_request_entry"`
	PermissionHint     string                         `json:"permission_hint"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentCallbackReplaySafetyAuditResponse struct {
	Status           string                         `json:"status"`
	Summary          string                         `json:"summary"`
	IdempotencyCheck string                         `json:"idempotency_check"`
	ApprovalCheck    string                         `json:"approval_check"`
	SignatureCheck   string                         `json:"signature_check"`
	ExecutionResult  string                         `json:"execution_result"`
	FailureAudit     string                         `json:"failure_audit"`
	Checks           []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentRecoveryPolicyGrayReleaseResponse struct {
	Status            string                         `json:"status"`
	Summary           string                         `json:"summary"`
	GrayStage         string                         `json:"gray_stage"`
	ReleasePercent    int                            `json:"release_percent"`
	RollbackCondition string                         `json:"rollback_condition"`
	ApprovalStatus    string                         `json:"approval_status"`
	AuditEvidence     string                         `json:"audit_evidence"`
	Checks            []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentDualEndRunLoopResponse struct {
	Status                          string                         `json:"status"`
	Summary                         string                         `json:"summary"`
	WeChatTemplateIntegrationStatus string                         `json:"wechat_template_integration_status"`
	WebEvidenceInteractionStatus    string                         `json:"web_evidence_interaction_status"`
	CallbackReplaySafetyStatus      string                         `json:"callback_replay_safety_status"`
	RecoveryPolicyGrayStatus        string                         `json:"recovery_policy_gray_status"`
	AuditStatus                     string                         `json:"audit_status"`
	NextAction                      string                         `json:"next_action"`
	Checks                          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatTemplatePilotResponse struct {
	Status          string                         `json:"status"`
	Summary         string                         `json:"summary"`
	PilotBatch      string                         `json:"pilot_batch"`
	TargetScope     string                         `json:"target_scope"`
	TemplateStatus  string                         `json:"template_status"`
	FallbackHit     string                         `json:"fallback_hit"`
	MessageIDStatus string                         `json:"message_id_status"`
	AuditEvidence   string                         `json:"audit_evidence"`
	Checks          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWebEvidenceUserActionResponse struct {
	Status           string                         `json:"status"`
	Summary          string                         `json:"summary"`
	FilterAction     string                         `json:"filter_action"`
	ExpandAction     string                         `json:"expand_action"`
	TimelineAction   string                         `json:"timeline_action"`
	ReplayRequest    string                         `json:"replay_request"`
	PermissionResult string                         `json:"permission_result"`
	Checks           []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentCallbackReplayResultTraceResponse struct {
	Status           string                         `json:"status"`
	Summary          string                         `json:"summary"`
	ExecutionResult  string                         `json:"execution_result"`
	IdempotencyHit   string                         `json:"idempotency_hit"`
	ApprovalDecision string                         `json:"approval_decision"`
	SignatureResult  string                         `json:"signature_result"`
	FailureReason    string                         `json:"failure_reason"`
	AuditRecord      string                         `json:"audit_record"`
	Checks           []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentRecoveryPolicyAutomationResponse struct {
	Status            string                         `json:"status"`
	Summary           string                         `json:"summary"`
	AutoAdvance       string                         `json:"auto_advance"`
	PauseCondition    string                         `json:"pause_condition"`
	RollbackCondition string                         `json:"rollback_condition"`
	CurrentPercent    int                            `json:"current_percent"`
	NextPercent       int                            `json:"next_percent"`
	AuditEvidence     string                         `json:"audit_evidence"`
	Checks            []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentDualEndTaskClosureResponse struct {
	Status                    string                         `json:"status"`
	Summary                   string                         `json:"summary"`
	WeChatPilotStatus         string                         `json:"wechat_pilot_status"`
	WebEvidenceActionStatus   string                         `json:"web_evidence_action_status"`
	CallbackReplayTraceStatus string                         `json:"callback_replay_trace_status"`
	RecoveryAutomationStatus  string                         `json:"recovery_automation_status"`
	AuditStatus               string                         `json:"audit_status"`
	NextAction                string                         `json:"next_action"`
	Checks                    []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatTemplatePilotMetricResponse struct {
	Status          string                         `json:"status"`
	Summary         string                         `json:"summary"`
	BatchID         string                         `json:"batch_id"`
	TargetUserScope string                         `json:"target_user_scope"`
	SendStatus      string                         `json:"send_status"`
	FallbackCount   int                            `json:"fallback_count"`
	MessageIDStatus string                         `json:"message_id_status"`
	AuditRef        string                         `json:"audit_ref"`
	Checks          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWebEvidenceOperationResponse struct {
	Status             string                         `json:"status"`
	Summary            string                         `json:"summary"`
	FilterEntry        string                         `json:"filter_entry"`
	ExpandEntry        string                         `json:"expand_entry"`
	TimelineEntry      string                         `json:"timeline_entry"`
	ReplayRequestEntry string                         `json:"replay_request_entry"`
	PermissionGate     string                         `json:"permission_gate"`
	AuditEvent         string                         `json:"audit_event"`
	OperationCount     int                            `json:"operation_count"`
	Checks             []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentCallbackReplayResultQueryResponse struct {
	Status            string                         `json:"status"`
	Summary           string                         `json:"summary"`
	QueryEntry        string                         `json:"query_entry"`
	ExecutionResult   string                         `json:"execution_result"`
	IdempotencyResult string                         `json:"idempotency_result"`
	ApprovalDecision  string                         `json:"approval_decision"`
	SignatureResult   string                         `json:"signature_result"`
	FailureReason     string                         `json:"failure_reason"`
	AuditRef          string                         `json:"audit_ref"`
	Checks            []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentRecoveryAutomationExecutionResponse struct {
	Status          string                         `json:"status"`
	Summary         string                         `json:"summary"`
	ExecutionMode   string                         `json:"execution_mode"`
	CurrentPercent  int                            `json:"current_percent"`
	NextPercent     int                            `json:"next_percent"`
	AdvanceDecision string                         `json:"advance_decision"`
	PauseGate       string                         `json:"pause_gate"`
	RollbackGate    string                         `json:"rollback_gate"`
	ApprovalGate    string                         `json:"approval_gate"`
	AuditRef        string                         `json:"audit_ref"`
	Checks          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentRealInteractionAutomationResponse struct {
	Status                  string                         `json:"status"`
	Summary                 string                         `json:"summary"`
	PilotMetricStatus       string                         `json:"pilot_metric_status"`
	EvidenceOperationStatus string                         `json:"evidence_operation_status"`
	ReplayQueryStatus       string                         `json:"replay_query_status"`
	RecoveryExecutionStatus string                         `json:"recovery_execution_status"`
	AuditStatus             string                         `json:"audit_status"`
	NextAction              string                         `json:"next_action"`
	Checks                  []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentWeChatWebProgressLinkResponse struct {
	Status          string                         `json:"status"`
	Summary         string                         `json:"summary"`
	ProgressURL     string                         `json:"progress_url"`
	URLSource       string                         `json:"url_source"`
	DeliveryChannel string                         `json:"delivery_channel"`
	TemplateStatus  string                         `json:"template_status"`
	FallbackStatus  string                         `json:"fallback_status"`
	BrowserTarget   string                         `json:"browser_target"`
	AuditRef        string                         `json:"audit_ref"`
	NextAction      string                         `json:"next_action"`
	Checks          []AgentDeploymentCheckResponse `json:"checks"`
}
type AgentCallbackReplayInput struct {
	PlanID      int64  `json:"plan_id"`
	CallbackKey string `json:"callback_key"`
	ReplayEntry string `json:"replay_entry"`
	Reason      string `json:"reason"`
	Approved    bool   `json:"approved"`
}
type AgentCallbackReplayAPIResult struct {
	ReplayExecution AgentCallbackReplayExecutionResponse `json:"replay_execution"`
	AuditEvent      string                               `json:"audit_event"`
}
type CancelAgentScheduledTaskResult struct {
	Task AgentScheduledTaskResponse `json:"task"`
}
type AgentProgressQuery struct {
	PlanID          int64
	TurnID          int64
	RunID           int64
	ScheduledTaskID int64
}
type AgentProgressResult struct {
	Progress AgentProgressSnapshot `json:"progress"`
}
type AgentProgressSnapshot struct {
	SubjectType    string                       `json:"subject_type"`
	SubjectID      int64                        `json:"subject_id"`
	Status         string                       `json:"status"`
	Summary        string                       `json:"summary"`
	NextAction     string                       `json:"next_action"`
	Version        int64                        `json:"version"`
	EventCursor    string                       `json:"event_cursor"`
	UpdatedAt      string                       `json:"updated_at"`
	RefreshedAt    string                       `json:"refreshed_at"`
	Plan           *AgentPlanResponse           `json:"plan,omitempty"`
	Runs           []AgentRunResponse           `json:"runs"`
	ScheduledTasks []AgentScheduledTaskResponse `json:"scheduled_tasks"`
	Phases         []AgentProgressPhaseResponse `json:"phases"`
	RecentEvents   []AgentProgressEventResponse `json:"recent_events"`
}
type AgentProgressPhaseResponse struct {
	Key       string `json:"key"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Summary   string `json:"summary"`
	UpdatedAt string `json:"updated_at,omitempty"`
}
type AgentProgressEventResponse struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Source    string `json:"source,omitempty"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Summary   string `json:"summary"`
	Ref       string `json:"ref,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}
type AgentScheduledTaskResponse struct {
	ID                  int64            `json:"id"`
	UserID              int64            `json:"user_id"`
	SessionID           int64            `json:"session_id"`
	TurnID              int64            `json:"turn_id"`
	PlanID              int64            `json:"plan_id"`
	SourceRunID         int64            `json:"source_run_id"`
	Status              string           `json:"status"`
	TaskType            string           `json:"task_type"`
	Goal                string           `json:"goal"`
	TargetChannel       string           `json:"target_channel"`
	TargetRef           string           `json:"target_ref"`
	ScheduledAt         string           `json:"scheduled_at"`
	DeliverAt           string           `json:"deliver_at,omitempty"`
	FreshnessPolicy     string           `json:"freshness_policy"`
	AllowedCapabilities []string         `json:"allowed_capabilities"`
	ModelPolicy         domain.AgentJSON `json:"model_policy"`
	FailurePolicy       domain.AgentJSON `json:"failure_policy"`
	Payload             domain.AgentJSON `json:"payload"`
	AttemptCount        int              `json:"attempt_count"`
	MaxAttempts         int              `json:"max_attempts"`
	LastError           string           `json:"last_error"`
	NextRunAt           string           `json:"next_run_at,omitempty"`
	CompletedAt         string           `json:"completed_at,omitempty"`
	CreatedAt           string           `json:"created_at"`
	UpdatedAt           string           `json:"updated_at"`
}
type AgentRunResponse struct {
	ID              int64                          `json:"id"`
	ParentRunID     int64                          `json:"parent_run_id"`
	SessionID       int64                          `json:"session_id"`
	TurnID          int64                          `json:"turn_id"`
	Role            string                         `json:"role"`
	Status          string                         `json:"status"`
	TaskPacket      domain.AgentJSON               `json:"task_packet"`
	CapabilityScope []string                       `json:"capability_scope"`
	ModelKey        string                         `json:"model_key"`
	ContextBudget   domain.AgentJSON               `json:"context_budget"`
	ContextTraceRef string                         `json:"context_trace_ref"`
	ResultRef       string                         `json:"result_ref"`
	ErrorMessage    string                         `json:"error_message"`
	TraceID         string                         `json:"trace_id"`
	StartedAt       string                         `json:"started_at"`
	CompletedAt     string                         `json:"completed_at,omitempty"`
	CreatedAt       string                         `json:"created_at"`
	UpdatedAt       string                         `json:"updated_at"`
	ContextTraces   []AgentRunContextTraceResponse `json:"context_traces,omitempty"`
	Observations    []AgentObservationResponse     `json:"observations,omitempty"`
	Artifacts       []AgentArtifactResponse        `json:"artifacts,omitempty"`
	ChildRuns       []AgentRunResponse             `json:"child_runs,omitempty"`
}
type AgentRunContextTraceResponse struct {
	ID              int64            `json:"id"`
	RunID           int64            `json:"run_id"`
	TraceKind       string           `json:"trace_kind"`
	PromptVersion   string           `json:"prompt_version"`
	ModelKey        string           `json:"model_key"`
	Content         domain.AgentJSON `json:"content"`
	ContentHash     string           `json:"content_hash"`
	RedactionStatus string           `json:"redaction_status"`
	TokenEstimate   int              `json:"token_estimate"`
	CreatedAt       string           `json:"created_at"`
}
type AgentObservationResponse struct {
	ID            int64    `json:"id"`
	RunID         int64    `json:"run_id"`
	CapabilityKey string   `json:"capability_key"`
	InputSummary  string   `json:"input_summary"`
	OutputSummary string   `json:"output_summary"`
	Status        string   `json:"status"`
	Error         string   `json:"error"`
	ArtifactRefs  []string `json:"artifact_refs"`
	CreatedAt     string   `json:"created_at"`
}
type AgentArtifactResponse struct {
	ID           int64    `json:"id"`
	RunID        int64    `json:"run_id"`
	ArtifactType string   `json:"artifact_type"`
	ContentRef   string   `json:"content_ref"`
	Summary      string   `json:"summary"`
	SourceRefs   []string `json:"source_refs"`
	ContentHash  string   `json:"content_hash"`
	CreatedAt    string   `json:"created_at"`
}
type AgentPlanResponse struct {
	ID                 int64                       `json:"id"`
	UserID             int64                       `json:"user_id"`
	SessionID          int64                       `json:"session_id"`
	TurnID             int64                       `json:"turn_id"`
	ControllerRunID    int64                       `json:"controller_run_id"`
	Status             string                      `json:"status"`
	Goal               string                      `json:"goal"`
	Summary            string                      `json:"summary"`
	ImpactSummary      string                      `json:"impact_summary"`
	RiskLevel          string                      `json:"risk_level"`
	ConfirmationPolicy string                      `json:"confirmation_policy"`
	AllowedScopes      []string                    `json:"allowed_scopes"`
	DedupeKey          string                      `json:"dedupe_key"`
	PolicyDecision     string                      `json:"policy_decision"`
	PolicyReason       string                      `json:"policy_reason"`
	ExpiresAt          string                      `json:"expires_at,omitempty"`
	ApprovedAt         string                      `json:"approved_at,omitempty"`
	RejectedAt         string                      `json:"rejected_at,omitempty"`
	CompletedAt        string                      `json:"completed_at,omitempty"`
	FailedAt           string                      `json:"failed_at,omitempty"`
	ErrorMessage       string                      `json:"error_message"`
	Metadata           domain.AgentJSON            `json:"metadata"`
	CreatedAt          string                      `json:"created_at"`
	UpdatedAt          string                      `json:"updated_at"`
	Steps              []AgentPlanStepResponse     `json:"steps,omitempty"`
	Approvals          []AgentPlanApprovalResponse `json:"approvals,omitempty"`
}
type AgentPlanStepResponse struct {
	ID              int64            `json:"id"`
	PlanID          int64            `json:"plan_id"`
	StepOrder       int              `json:"step_order"`
	Status          string           `json:"status"`
	CapabilityKey   string           `json:"capability_key"`
	CapabilityScope []string         `json:"capability_scope"`
	Title           string           `json:"title"`
	InputSummary    string           `json:"input_summary"`
	OutputSummary   string           `json:"output_summary"`
	ExpectedOutput  string           `json:"expected_output"`
	FailureStrategy string           `json:"failure_strategy"`
	ExecutorRunID   int64            `json:"executor_run_id"`
	ObservationRef  string           `json:"observation_ref"`
	ArtifactRefs    []string         `json:"artifact_refs"`
	ErrorMessage    string           `json:"error_message"`
	RetryCount      int              `json:"retry_count"`
	MaxRetries      int              `json:"max_retries"`
	LastRetryAt     string           `json:"last_retry_at,omitempty"`
	RetryReason     string           `json:"retry_reason"`
	RetryMetadata   domain.AgentJSON `json:"retry_metadata"`
	StartedAt       string           `json:"started_at,omitempty"`
	CompletedAt     string           `json:"completed_at,omitempty"`
	CreatedAt       string           `json:"created_at"`
	UpdatedAt       string           `json:"updated_at"`
}
type AgentPlanApprovalResponse struct {
	ID        int64            `json:"id"`
	PlanID    *int64           `json:"plan_id,omitempty"`
	Channel   string           `json:"channel"`
	Status    string           `json:"status"`
	ExpiresAt string           `json:"expires_at"`
	DecidedAt string           `json:"decided_at,omitempty"`
	Metadata  domain.AgentJSON `json:"metadata"`
	CreatedAt string           `json:"created_at"`
	UpdatedAt string           `json:"updated_at"`
}
type agentFactIndexOperationsRepository interface {
	BackfillAgentFactArchiveIndex(ctx context.Context, limit int) (domain.AgentFactBackfillResult, error)
	GetAgentFactIndexStats(ctx context.Context, userID int64) (domain.AgentFactIndexStats, error)
}
type agentProgressEvent struct {
	response AgentProgressEventResponse
	at       time.Time
}
