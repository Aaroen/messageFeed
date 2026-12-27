import { apiClient } from '@/api/client'

interface APIEnvelope<T> {
  data: T
}

export interface AgentExternalAccount {
  id: number
  provider: string
  corp_id: string
  agent_id: string
  external_user_id: string
  display_name: string
  binding_status: string
  active_agent_session_id: number
  updated_at: string
}

export interface AgentSessionStats {
  transcript_count: number
  archive_index_count: number
  recall_count: number
  first_transcript_at?: string
  last_transcript_at?: string
}

export interface AgentSession {
  id: number
  external_account_id: number
  provider: string
  channel_session_key: string
  status: string
  title: string
  is_primary: boolean
  active_for_account: boolean
  context_initialized_at?: string
  context_rebuild_started_at?: string
  context_rebuild_finished_at?: string
  context_version: number
  transcript_count_indexed: number
  stats: AgentSessionStats
  started_at: string
  last_active_at: string
  created_at: string
  updated_at: string
}

export interface AgentSessionListResult {
  accounts: AgentExternalAccount[]
  sessions: AgentSession[]
}

export interface AgentTranscriptEntry {
  id: number
  turn_id: number
  role: string
  content: string
  created_at: string
}

export interface AgentContextBreakdownItem {
  id: string
  name: string
  category: 'system' | 'tools' | 'skills' | 'results' | 'history' | string
  tokens: number
  count: number
  tag?: string
  snippet?: string
}

export interface AgentCompactionInfo {
  tokens_before: number
  tokens_after: number
}

export interface AgentTurnUsageStep {
  id?: number
  user_id?: number
  session_id?: number
  turn_id?: number
  run_id?: number
  step_index: number
  label: string
  model_provider: string
  model: string
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  reasoning_tokens: number
  total_tokens: number
  cost_total: number
  cost_total_from_provider?: boolean
  context_tokens: number
  context_window: number
  context_percent: number
  cache_hit_ratio: number
  ttft_ms: number
  ttct_ms: number
  thinking_ms: number
  tool_ms: number
  total_ms: number
  tokens_per_sec: number
  context_breakdown?: AgentContextBreakdownItem[]
  cache_miss_reason?: string
  message_entry_id?: string
  response_id?: string
  created_at?: string
}

export interface AgentTurnUsageSummary {
  step_count: number
  total_input_tokens: number
  total_output_tokens: number
  total_cache_read_tokens: number
  total_cache_write_tokens: number
  total_reasoning_tokens: number
  total_tokens: number
  total_cost: number
  peak_context_tokens: number
  context_window: number
  context_percent: number
  cache_hit_ratio: number
  ttft_ms: number
  ttct_ms: number
  thinking_ms: number
  tool_ms: number
  total_ms: number
  tokens_per_sec: number
  compaction?: AgentCompactionInfo
}

export interface AgentTurnUsageDetail {
  turn_id: number
  session_id: number
  session_title?: string
  model_provider?: string
  model?: string
  input_text?: string
  created_at?: string
  summary?: AgentTurnUsageSummary
  steps: AgentTurnUsageStep[]
}

export interface AgentUsageStatsTurnItem {
  turn_id: number
  session_id: number
  session_title: string
  model_provider: string
  model: string
  input_text: string
  created_at: string
  summary: AgentTurnUsageSummary
}

export interface AgentUsageStats {
  range: string
  model_filter: string
  turn_count: number
  step_count: number
  avg_ttft_ms: number
  avg_ttct_ms: number
  avg_tokens_per_sec: number
  overall_cache_hit_ratio: number
  total_input_tokens: number
  total_output_tokens: number
  total_cache_read_tokens: number
  total_cache_write_tokens: number
  total_tokens: number
  compaction_count: number
  available_models: string[]
  recent_turns: AgentUsageStatsTurnItem[]
}

export interface AgentTurn {
  id: number
  session_id: number
  inbound_message_id: number
  status: string
  input_text: string
  output_text: string
  images?: AgentImageRef[]
  model_provider?: string
  model?: string
  model_config_id?: number
  cancel_requested?: boolean
  cancel_reason?: string
  error_message: string
  delivery_status?: string
  delivery_error?: string
  usage_summary?: AgentTurnUsageSummary
  started_at: string
  finished_at?: string
  created_at: string
  updated_at: string
}

export interface AgentRun {
  id: number
  parent_run_id: number
  session_id: number
  turn_id: number
  role: string
  status: string
  task_packet: Record<string, unknown>
  capability_scope: string[]
  model_key: string
  context_budget: Record<string, unknown>
  context_trace_ref: string
  result_ref: string
  error_message: string
  trace_id: string
  started_at: string
  completed_at?: string
  created_at: string
  updated_at: string
  context_traces?: AgentRunContextTrace[]
  observations?: AgentObservation[]
  artifacts?: AgentArtifact[]
  child_runs?: AgentRun[]
}

export interface AgentRunContextTrace {
  id: number
  run_id: number
  trace_kind: string
  prompt_version: string
  model_key: string
  content: Record<string, unknown>
  content_hash: string
  redaction_status: string
  token_estimate: number
  created_at: string
}

export interface AgentObservation {
  id: number
  run_id: number
  capability_key: string
  input_summary: string
  output_summary: string
  status: string
  error: string
  artifact_refs: string[]
  created_at: string
}

export interface AgentArtifact {
  id: number
  run_id: number
  artifact_type: string
  content_ref: string
  summary: string
  source_refs: string[]
  content_hash: string
  created_at: string
}

export interface AgentPlanStep {
  id: number
  plan_id: number
  step_order: number
  status: string
  capability_key: string
  capability_scope: string[]
  title: string
  input_summary: string
  output_summary: string
  expected_output: string
  failure_strategy: string
  executor_run_id: number
  observation_ref: string
  artifact_refs: string[]
  error_message: string
  retry_count: number
  max_retries: number
  last_retry_at?: string
  retry_reason: string
  retry_metadata: Record<string, unknown>
  started_at?: string
  completed_at?: string
  created_at: string
  updated_at: string
}

export interface AgentPlanApproval {
  id: number
  plan_id?: number
  channel: string
  status: string
  expires_at: string
  decided_at?: string
  metadata: Record<string, unknown>
  created_at: string
  updated_at: string
}

export interface AgentPlan {
  id: number
  user_id: number
  session_id: number
  turn_id: number
  controller_run_id: number
  status: string
  goal: string
  summary: string
  impact_summary: string
  risk_level: string
  confirmation_policy: string
  allowed_scopes: string[]
  dedupe_key: string
  policy_decision: string
  policy_reason: string
  expires_at?: string
  approved_at?: string
  rejected_at?: string
  completed_at?: string
  failed_at?: string
  error_message: string
  metadata: Record<string, unknown>
  created_at: string
  updated_at: string
  steps?: AgentPlanStep[]
  approvals?: AgentPlanApproval[]
}

export interface AgentScheduledTask {
  id: number
  user_id: number
  session_id: number
  turn_id: number
  plan_id: number
  source_run_id: number
  status: string
  task_type: string
  goal: string
  target_channel: string
  target_ref: string
  scheduled_at: string
  deliver_at?: string
  freshness_policy: string
  allowed_capabilities: string[]
  model_policy: Record<string, unknown>
  failure_policy: Record<string, unknown>
  payload: Record<string, unknown>
  attempt_count: number
  max_attempts: number
  last_error: string
  next_run_at?: string
  completed_at?: string
  created_at: string
  updated_at: string
}

export interface AgentProgressPhase {
  key: string
  title: string
  status: string
  summary: string
  updated_at?: string
}

export interface AgentProgressEvent {
  id: string
  kind: string
  source?: string
  title: string
  status: string
  summary: string
  ref?: string
  created_at?: string
}

export interface AgentProgressSnapshot {
  subject_type: string
  subject_id: number
  status: string
  summary: string
  next_action: string
  version: number
  event_cursor: string
  updated_at: string
  refreshed_at: string
  plan?: AgentPlan
  runs: AgentRun[]
  scheduled_tasks: AgentScheduledTask[]
  phases: AgentProgressPhase[]
  recent_events: AgentProgressEvent[]
}

export interface AgentTraceQuery {
  request_id?: string
  trace_id?: string
  turn_id?: number
  run_id?: number
  plan_id?: number
  job_id?: string
  limit: number
}

export interface AgentTraceEvent {
  id: number
  request_id?: string
  trace_id?: string
  span_id?: string
  user_id?: number
  session_id?: number
  turn_id?: number
  plan_id?: number
  run_id?: number
  parent_run_id?: number
  step_id?: number
  event_kind: string
  event_name: string
  status: string
  started_at: string
  finished_at?: string
  duration_ms: number
  model_key?: string
  capability_key?: string
  tool_name?: string
  job_id?: string
  artifact_refs?: string[]
  source_refs?: string[]
  input_summary?: string
  output_summary?: string
  error_code?: string
  error_message?: string
  metadata?: Record<string, unknown>
  created_at: string
}

export interface AgentRecallTrace {
  id: number
  request_id?: string
  trace_id?: string
  user_id?: number
  session_id?: number
  turn_id?: number
  run_id?: number
  plan_id?: number
  mode: string
  query_text?: string
  needs_history_recall: boolean
  history_query_plan?: Record<string, unknown>
  fulltext_attempted: boolean
  fulltext_count: number
  fulltext_ms: number
  embedding_attempted: boolean
  embedding_model?: string
  embedding_dimension?: number
  embedding_ms: number
  embedding_status?: string
  embedding_error?: string
  vector_attempted: boolean
  vector_candidate_count: number
  vector_ms: number
  relation_attempted: boolean
  relation_count: number
  relation_ms: number
  final_hit_count: number
  final_sources?: Record<string, unknown>
  fallback_reason?: string
  total_ms: number
  status: string
  error_message?: string
  created_at: string
}

export interface AgentEmbeddingTrace {
  id: number
  job_id?: string
  request_id?: string
  trace_id?: string
  user_id?: number
  canonical_ref: string
  embedding_model?: string
  embedding_dimension?: number
  input_chars: number
  content_hash?: string
  status: string
  duration_ms: number
  error_message?: string
  retry_count: number
  metadata?: Record<string, unknown>
  created_at: string
}

export interface AgentTraceBundle {
  query: AgentTraceQuery
  events: AgentTraceEvent[]
  recall_traces: AgentRecallTrace[]
  embedding_traces: AgentEmbeddingTrace[]
  generated_at: string
}

export interface AgentPlanRetryResult {
  plan_id: number
  queued: number
  skipped: number
  exhausted: number
  steps: AgentPlanStep[]
}

export interface AgentPlanStopRuntime {
  plan_id: number
  turn_id: number
  active_process_found: boolean
  cancel_signaled: boolean
  stop_confirmed: boolean
  confirmation: string
  waited_millis: number
}

export interface AgentPlanStopResult {
  plan: AgentPlan
  runtime: AgentPlanStopRuntime
}

export interface AgentTaskResult {
  session: AgentSession
  turn: AgentTurn
  plan: AgentPlan
  reply: string
  progress_url: string
  duplicate: boolean
  processing_async: boolean
}

export interface AgentTaskSummary {
  id: string
  kind: string
  session_id: number
  turn_id: number
  plan_id: number
  scheduled_task_id: number
  status: string
  goal: string
  summary: string
  permission_status: string
  budget_status: string
  quality_status: string
  handoff_status: string
  observability: string
  latest_progress: string
  next_action: string
  progress_url: string
  updated_at: string
}

export interface AgentTaskListResult {
  tasks: AgentTaskSummary[]
}

export interface AgentNotificationPreference {
  process_notifications_enabled: boolean
  final_reports_enabled: boolean
  failure_notifications_enabled: boolean
  recovery_notifications_enabled: boolean
  max_concurrent_tasks: number
  max_queued_tasks: number
  auto_recovery_enabled: boolean
  quality_handoff_threshold: number
  handoff_on_failure: boolean
  handoff_on_permission: boolean
  handoff_on_budget: boolean
  capability_policy: Record<string, string>
  daily_task_quota: number
  daily_external_call_quota: number
  daily_capability_call_quota: number
  quiet_hours_enabled: boolean
  quiet_hours_start: string
  quiet_hours_end: string
  quiet_hours_timezone: string
  default_push_channel?: 'auto' | 'slack' | 'wechat_ilink'
  fallback_push_channel?: 'none' | 'slack' | 'wechat_ilink'
  updated_at?: string
}

export interface AgentProactiveRule {
  id: number
  name: string
  rule_type: 'daily_digest' | 'topic_watch' | 'custom_prompt'
  trigger_kind: 'schedule' | 'event'
  skill_name: 'daily-digest' | 'proactive-watch'
  schedule_cron: string
  timezone: string
  prompt_template: string
  keywords: string[]
  target_channel: string
  cooldown_minutes: number
  enabled: boolean
  next_run_at?: string
  last_run_at?: string
  last_pushed_at?: string
  last_status?: string
  last_summary?: string
  created_at?: string
  updated_at?: string
}

export interface AgentProactiveRun {
  id: number
  rule_id: number
  trigger_kind: string
  status: string
  turn_id?: number
  slack_channel?: string
  slack_ts?: string
  summary?: string
  error_message?: string
  created_at?: string
  completed_at?: string
}

export interface AgentProactiveListResult {
  rules: AgentProactiveRule[]
  recent_runs: AgentProactiveRun[]
}

export interface CreateAgentProactiveRuleInput {
  name: string
  rule_type?: 'daily_digest' | 'topic_watch' | 'custom_prompt'
  trigger_kind?: 'schedule' | 'event'
  skill_name?: 'daily-digest' | 'proactive-watch'
  schedule_cron?: string
  timezone?: string
  prompt_template?: string
  keywords?: string[]
  target_channel?: string
  cooldown_minutes?: number
  enabled?: boolean
}

export interface AgentLLMFallbackConfig {
  enabled: boolean
  provider?: string
  model?: string
  base_url?: string
  api_key_present: boolean
}

export interface AgentLLMProviderConfig {
  id: number
  name: string
  provider: string
  base_url: string
  model: string
  api_key_hint: string
  api_key_present: boolean
  protocol_mode: 'auto' | 'responses' | 'chat_completions'
  enabled: boolean
  is_default: boolean
  timeout_seconds: number
  max_retries: number
  last_used_at?: string
  created_at: string
  updated_at: string
}

export interface AgentLLMProviderConfigListResult {
  configs: AgentLLMProviderConfig[]
  fallback: AgentLLMFallbackConfig
}

export interface AgentLLMProviderConfigInput {
  name?: string
  provider?: string
  base_url?: string
  model?: string
  api_key?: string
  protocol_mode?: 'auto' | 'responses' | 'chat_completions'
  enabled?: boolean
  is_default?: boolean
  timeout_seconds?: number
  max_retries?: number
}

export interface AgentLLMProviderConfigTestResult {
  status: string
  provider: string
  model: string
  latency_ms: number
  response_text: string
  checked_at: string
}

export async function listAgentSessions() {
  const response = await apiClient.get<APIEnvelope<AgentSessionListResult>>('/api/v1/agent/sessions')
  return response.data.data
}

export async function createAgentSession(input: { external_account_id: number; title: string }) {
  const response = await apiClient.post<APIEnvelope<AgentSession>>('/api/v1/agent/sessions', input)
  return response.data.data
}

export async function selectAgentSession(id: number) {
  const response = await apiClient.post<APIEnvelope<AgentExternalAccount>>(`/api/v1/agent/sessions/${id}/select`)
  return response.data.data
}

export type WebSearchMode = 'auto' | 'on' | 'off'

export interface AgentImageRef {
  name: string
  mime_type: string
  size_bytes: number
  url: string
}

export interface AgentImagePayload {
  data: string
  mime_type: string
  name?: string
}

export interface AgentContextItemInput {
  id?: number
  title?: string
  source_name?: string
  url?: string
  summary?: string
}

export async function createAgentTask(input: { message: string; session_id?: number; channel?: string; model_config_id?: number; model?: string; reasoning_effort?: string; context_item?: AgentContextItemInput; web_search_mode?: WebSearchMode; images?: AgentImagePayload[] }) {
  const response = await apiClient.post<APIEnvelope<AgentTaskResult>>('/api/v1/agent/tasks', input, { timeout: 180000 })
  return response.data.data
}

export async function listAgentTasks(input: { limit?: number } = {}) {
  const response = await apiClient.get<APIEnvelope<AgentTaskListResult>>('/api/v1/agent/tasks', {
    params: input,
  })
  return response.data.data
}

export async function rebuildAgentSessionContext(id: number) {
  const response = await apiClient.post<APIEnvelope<AgentSessionStats>>(`/api/v1/agent/sessions/${id}/rebuild-context`)
  return response.data.data
}

export async function clearAgentSessionContext(id: number) {
  const response = await apiClient.delete<APIEnvelope<AgentSessionStats>>(`/api/v1/agent/sessions/${id}/context`)
  return response.data.data
}

export async function deleteAgentSession(id: number, input: { current_password: string }) {
  const response = await apiClient.delete<APIEnvelope<{ deleted: boolean }>>(`/api/v1/agent/sessions/${id}`, {
    data: input,
  })
  return response.data.data
}

export async function listAgentTranscripts(id: number, input: { before_entry_id?: number; limit?: number } = {}) {  const response = await apiClient.get<APIEnvelope<{ entries: AgentTranscriptEntry[] }>>(
    `/api/v1/agent/sessions/${id}/transcripts`,
    { params: input },
  )
  return response.data.data.entries
}

export async function getAgentProgress(input: {
  plan_id?: number
  turn_id?: number
  run_id?: number
  scheduled_task_id?: number
}) {
  const response = await apiClient.get<APIEnvelope<{ progress: AgentProgressSnapshot }>>('/api/v1/agent/progress', {
    params: input,
  })
  return response.data.data.progress
}

export async function getAgentTraceBundle(input: {
  request_id?: string
  turn_id?: number
  run_id?: number
  plan_id?: number
  job_id?: string
  limit?: number
}) {
  const params = input.limit && input.limit > 0 ? { limit: input.limit } : undefined
  let path = ''
  if (input.request_id) {
    path = `/api/v1/agent/traces/requests/${encodeURIComponent(input.request_id)}`
  } else if (input.plan_id && input.plan_id > 0) {
    path = `/api/v1/agent/traces/plans/${input.plan_id}`
  } else if (input.turn_id && input.turn_id > 0) {
    path = `/api/v1/agent/traces/turns/${input.turn_id}`
  } else if (input.run_id && input.run_id > 0) {
    path = `/api/v1/agent/traces/runs/${input.run_id}`
  } else if (input.job_id) {
    path = `/api/v1/agent/traces/embedding-jobs/${encodeURIComponent(input.job_id)}`
  } else {
    return {
      query: { limit: input.limit || 0 },
      events: [],
      recall_traces: [],
      embedding_traces: [],
      generated_at: '',
    } satisfies AgentTraceBundle
  }
  const response = await apiClient.get<APIEnvelope<AgentTraceBundle>>(path, { params })
  return response.data.data
}

export function agentProgressStreamURL(input: {
  plan_id?: number
  turn_id?: number
  run_id?: number
  scheduled_task_id?: number
}) {
  const params = new URLSearchParams()
  if (input.plan_id && input.plan_id > 0) {
    params.set('plan_id', String(input.plan_id))
  }
  if (input.turn_id && input.turn_id > 0) {
    params.set('turn_id', String(input.turn_id))
  }
  if (input.run_id && input.run_id > 0) {
    params.set('run_id', String(input.run_id))
  }
  if (input.scheduled_task_id && input.scheduled_task_id > 0) {
    params.set('scheduled_task_id', String(input.scheduled_task_id))
  }
  const query = params.toString()
  return query ? `/api/v1/agent/progress/stream?${query}` : ''
}

export async function getAgentNotificationPreference() {
  const response = await apiClient.get<APIEnvelope<AgentNotificationPreference>>('/api/v1/agent/notification-preferences')
  return response.data.data
}

export async function updateAgentNotificationPreference(input: Partial<AgentNotificationPreference>) {
  const response = await apiClient.patch<APIEnvelope<AgentNotificationPreference>>(
    '/api/v1/agent/notification-preferences',
    input,
  )
  return response.data.data
}

export async function listAgentProactiveRules() {
  const response = await apiClient.get<APIEnvelope<AgentProactiveListResult>>('/api/v1/agent/proactive-rules')
  return response.data.data
}

export async function createAgentProactiveRule(input: CreateAgentProactiveRuleInput) {
  const response = await apiClient.post<APIEnvelope<AgentProactiveRule>>('/api/v1/agent/proactive-rules', input)
  return response.data.data
}

export async function updateAgentProactiveRule(id: number, input: Partial<CreateAgentProactiveRuleInput>) {
  const response = await apiClient.patch<APIEnvelope<AgentProactiveRule>>(`/api/v1/agent/proactive-rules/${id}`, input)
  return response.data.data
}

export async function deleteAgentProactiveRule(id: number) {
  const response = await apiClient.delete<APIEnvelope<{ deleted_rule_id: number }>>(`/api/v1/agent/proactive-rules/${id}`)
  return response.data.data
}

export async function runAgentProactiveRuleNow(id: number) {
  const response = await apiClient.post<APIEnvelope<AgentProactiveRun>>(`/api/v1/agent/proactive-rules/${id}/run`)
  return response.data.data
}

export async function listAgentLLMProviderConfigs() {
  const response = await apiClient.get<APIEnvelope<AgentLLMProviderConfigListResult>>('/api/v1/agent/llm-provider-configs')
  return response.data.data
}

export async function createAgentLLMProviderConfig(input: AgentLLMProviderConfigInput) {
  const response = await apiClient.post<APIEnvelope<AgentLLMProviderConfig>>('/api/v1/agent/llm-provider-configs', input)
  return response.data.data
}

export async function updateAgentLLMProviderConfig(id: number, input: AgentLLMProviderConfigInput) {
  const response = await apiClient.patch<APIEnvelope<AgentLLMProviderConfig>>(
    `/api/v1/agent/llm-provider-configs/${id}`,
    input,
  )
  return response.data.data
}

export async function setDefaultAgentLLMProviderConfig(id: number) {
  const response = await apiClient.post<APIEnvelope<AgentLLMProviderConfig>>(
    `/api/v1/agent/llm-provider-configs/${id}/default`,
  )
  return response.data.data
}

export async function testAgentLLMProviderConfig(id: number, input: { message?: string } = {}) {
  const response = await apiClient.post<APIEnvelope<AgentLLMProviderConfigTestResult>>(
    `/api/v1/agent/llm-provider-configs/${id}/test`,
    input,
    { timeout: 120000 },
  )
  return response.data.data
}

export async function retryAgentPlanStep(planID: number, stepID: number, input: { reason?: string } = {}) {
  const response = await apiClient.post<APIEnvelope<{ plan_id: number; step: AgentPlanStep }>>(
    `/api/v1/agent/plans/${planID}/steps/${stepID}/retry`,
    input,
  )
  return response.data.data
}

export async function retryAgentPlan(planID: number, input: { reason?: string } = {}) {
  const response = await apiClient.post<APIEnvelope<AgentPlanRetryResult>>(
    `/api/v1/agent/plans/${planID}/retry`,
    input,
  )
  return response.data.data
}

export async function stopAgentPlan(planID: number, input: { reason?: string } = {}) {
  const response = await apiClient.post<APIEnvelope<AgentPlanStopResult>>(
    `/api/v1/agent/plans/${planID}/stop`,
    input,
  )
  return response.data.data
}

export async function getAgentTurnUsage(turnID: number) {
  const response = await apiClient.get<APIEnvelope<AgentTurnUsageDetail>>(
    `/api/v1/agent/turns/${turnID}/usage`,
  )
  return response.data.data
}

export async function getAgentUsageStats(input: { range?: '24h' | '7d' | '30d'; model?: string } = {}) {
  const response = await apiClient.get<APIEnvelope<AgentUsageStats>>(
    '/api/v1/agent/usage/stats',
    { params: input },
  )
  return response.data.data
}

export interface AgentMemoryBlock {
  id: number
  memory_kind: string
  title: string
  content: string
  summary: string
  evidence_refs: string[]
  confidence: number
  importance: number
  status: string
  version: number
  created_at: string
  updated_at: string
}

export interface AgentMemoryBlockListResult {
  memories: AgentMemoryBlock[]
}

export async function listAgentMemories(input: { query?: string; limit?: number; offset?: number } = {}) {
  const response = await apiClient.get<APIEnvelope<AgentMemoryBlockListResult>>('/api/v1/agent/memories', {
    params: input,
  })
  return response.data.data.memories
}

export async function createAgentMemory(input: {
  memory_kind?: string
  title?: string
  content: string
  importance?: number
}) {
  const response = await apiClient.post<APIEnvelope<AgentMemoryBlock>>('/api/v1/agent/memories', input)
  return response.data.data
}

export async function deleteAgentMemory(id: number) {
  const response = await apiClient.delete<APIEnvelope<{ deleted_memory_id: number }>>(
    `/api/v1/agent/memories/${id}`,
  )
  return response.data.data
}

export interface AgentEventWatchSettings {
  user_id: number
  enabled: boolean
  mode: 'live' | 'shadow'
  triage_threshold: number
  critical_threshold: number
  debounce_seconds: number
  freshness_hours: number
  daily_research_limit: number
  daily_push_limit: number
  cluster_cooldown_minutes: number
  allow_critical_break_quiet: boolean
  allow_unverified_rumor_push: boolean
  soft_tool_calls: number
  hard_tool_calls: number
  soft_duration_seconds: number
  hard_duration_seconds: number
  triage_model: string
  research_model: string
  verifier_model: string
  target_channel?: string
  fallback_channel?: string
  watchlist_keywords: string[]
  watchlist_source_ids: number[]
  blocklist_keywords: string[]
  blocklist_source_ids: number[]
  today_research_count: number
  today_push_count: number
  updated_at?: string
}

export interface AgentEventCluster {
  id: number
  canonical_title: string
  primary_item_id: number
  primary_source_id: number
  primary_source_name: string
  primary_url: string
  source_tier: string
  item_count: number
  source_count: number
  hard_score: number
  triage_score: number
  triage_reason?: string
  status: string
  verdict?: string
  urgency: string
  verification_status: string
  confidence: number
  pushed_count: number
  push_title?: string
  push_markdown?: string
  primary_brief?: string
  evidence_urls: string[]
  critic_decision?: string
  critic_reason?: string
  drop_reason?: string
  watch_reason?: string
  recheck_count: number
  max_rechecks: number
  debounce_until?: string
  next_recheck_at?: string
  deferred_until?: string
  deferred_since?: string
  delivery_channel?: string
  last_delivery_error?: string
  last_pushed_at?: string
  published_at?: string
  created_at?: string
  updated_at?: string
}

export interface AgentEventResearchRun {
  id: number
  cluster_id: number
  run_kind: string
  triage_model?: string
  research_model?: string
  verifier_model?: string
  triage_score: number
  tool_calls_count: number
  wrap_up_triggered: boolean
  duration_ms: number
  research_verdict?: string
  critic_decision?: string
  critic_reason?: string
  final_action?: string
  report_markdown?: string
  evidence_snapshot: string[]
  error_message?: string
  created_at?: string
  completed_at?: string
}

export interface AgentEventClusterDetail {
  cluster: AgentEventCluster
  runs: AgentEventResearchRun[]
}

export async function getAgentEventWatchSettings() {
  const response = await apiClient.get<APIEnvelope<AgentEventWatchSettings>>('/api/v1/agent/event-watch/settings')
  return response.data.data
}

export async function updateAgentEventWatchSettings(input: Partial<AgentEventWatchSettings>) {
  const response = await apiClient.patch<APIEnvelope<AgentEventWatchSettings>>('/api/v1/agent/event-watch/settings', input)
  return response.data.data
}

export async function listAgentEventClusters(input: { status?: string; limit?: number } = {}) {
  const response = await apiClient.get<APIEnvelope<AgentEventCluster[]>>('/api/v1/agent/event-watch/clusters', {
    params: input,
  })
  return response.data.data
}

export async function getAgentEventClusterDetail(clusterID: number) {
  const response = await apiClient.get<APIEnvelope<AgentEventClusterDetail>>(`/api/v1/agent/event-watch/clusters/${clusterID}`)
  return response.data.data
}

export async function triggerAgentEventClusterResearch(clusterID: number) {
  const response = await apiClient.post<APIEnvelope<AgentEventCluster>>(`/api/v1/agent/event-watch/clusters/${clusterID}/research`)
  return response.data.data
}

export async function redeliverAgentEventCluster(clusterID: number) {
  const response = await apiClient.post<APIEnvelope<AgentEventCluster>>(`/api/v1/agent/event-watch/clusters/${clusterID}/redeliver`)
  return response.data.data
}
