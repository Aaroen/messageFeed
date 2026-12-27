<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { testAdminLLM, type AdminConfigStatus, type AdminLLMTestResult } from '@/api/adminConfig'
import { createInvite, deactivateUser, deleteInvite, listInvites, listUsers, restoreUser, type AdminUser, type CurrentAuth, type InviteCode } from '@/api/auth'
import { formatAPIError } from '@/api/client'
import { formatRatio, formatTime, statusLabel, userMeta, userStatusLabel, yesNo } from './settingsFormat'

const props = defineProps<{
  section: 'overview' | 'invites' | 'users' | 'runtime' | 'tests'
  authStatus: CurrentAuth | null
  configStatus: AdminConfigStatus | null
  configLoading: boolean
  configError: string
}>()

const emit = defineEmits<{
  refreshConfig: []
  error: [message: string]
}>()

const users = ref<AdminUser[]>([])
const usersLoading = ref(false)
const userDeletingID = ref<number | null>(null)
const userRestoringID = ref<number | null>(null)
const invites = ref<InviteCode[]>([])
const invitesLoading = ref(false)
const inviteCreating = ref(false)
const inviteDeletingID = ref<number | null>(null)
const inviteTTLSeconds = ref(604800)
const generatedInviteCode = ref('')
const inviteCopyResult = ref('')
const llmTestMessage = ref('')
const llmTesting = ref(false)
const llmTestResult = ref<AdminLLMTestResult | null>(null)
const llmTestError = ref('')
let inviteCopyTimer: number | undefined

const statusCards = computed(() => {
  const status = props.configStatus
  const auth = props.authStatus
  return [
    { title: '登录', ready: Boolean(auth?.authenticated), value: auth?.user?.username || '未登录', meta: auth?.user ? `${auth.user.role} / ${auth.user.status}` : 'session 未建立' },
    { title: 'AI 提供商', ready: Boolean(status?.llm.enabled && status.llm.client_ready), value: status?.llm.provider || '未配置', meta: status?.llm.model || '未配置模型' },
    { title: '数据库', ready: Boolean(status?.database.configured), value: status?.database.configured ? '已配置' : '未配置', meta: status?.runtime.deployment_mode || 'unknown' },
    { title: '观测', ready: Boolean(status), value: status?.observability.trace_enabled ? 'Trace 已启用' : '指标可用', meta: status?.observability.trace_enabled ? `采样 ${status.observability.trace_sample_ratio}` : 'Prometheus / Grafana' },
    {
      title: 'Agent 观测',
      ready: Boolean(status?.observability.agent.ready),
      value: status?.observability.agent.ready ? '表结构可用' : '待检查',
      meta: status?.observability.agent.ready
        ? `pending ${status.observability.agent.pending_embedding_jobs} / failed ${status.observability.agent.failed_embedding_jobs}`
        : status?.observability.agent.error_message || '数据库状态未加载',
    },
  ]
})

async function loadInvites() {
  invitesLoading.value = true
  try { invites.value = await listInvites() }
  catch (error) { emit('error', formatAPIError(error)) }
  finally { invitesLoading.value = false }
}

async function createInviteCode() {
  inviteCreating.value = true
  emit('error', '')
  generatedInviteCode.value = ''
  inviteCopyResult.value = ''
  try {
    const result = await createInvite({ role: 'user', ttl_seconds: inviteTTLSeconds.value })
    generatedInviteCode.value = result.code
    await loadInvites()
  } catch (error) { emit('error', formatAPIError(error)) }
  finally { inviteCreating.value = false }
}

async function copyGeneratedInviteCode() {
  const code = generatedInviteCode.value.trim()
  if (!code) return
  try { await navigator.clipboard.writeText(code); inviteCopyResult.value = '已复制' }
  catch { inviteCopyResult.value = '复制失败' }
  if (inviteCopyTimer) window.clearTimeout(inviteCopyTimer)
  inviteCopyTimer = window.setTimeout(() => { inviteCopyResult.value = '' }, 1800)
}

async function deleteInviteCode(id: number) {
  inviteDeletingID.value = id
  emit('error', '')
  try { await deleteInvite(id); await loadInvites() }
  catch (error) { emit('error', formatAPIError(error)) }
  finally { inviteDeletingID.value = null }
}

async function loadUsers() {
  usersLoading.value = true
  try { users.value = await listUsers() }
  catch (error) { emit('error', formatAPIError(error)) }
  finally { usersLoading.value = false }
}

async function deleteUser(id: number) {
  userDeletingID.value = id
  emit('error', '')
  try {
    const deleted = await deactivateUser(id)
    users.value = users.value.map((u) => (u.id === deleted.id ? deleted : u))
  } catch (error) { emit('error', formatAPIError(error)) }
  finally { userDeletingID.value = null }
}

async function restoreDeletedUser(id: number) {
  userRestoringID.value = id
  emit('error', '')
  try {
    const restored = await restoreUser(id)
    users.value = users.value.map((u) => (u.id === restored.id ? restored : u))
  } catch (error) { emit('error', formatAPIError(error)) }
  finally { userRestoringID.value = null }
}

async function runLLMTest() {
  llmTesting.value = true
  llmTestError.value = ''
  llmTestResult.value = null
  try { llmTestResult.value = await testAdminLLM(llmTestMessage.value) }
  catch (error) { llmTestError.value = formatAPIError(error) }
  finally { llmTesting.value = false }
}

async function refresh() {
  if (props.section === 'invites') await loadInvites()
  else if (props.section === 'users') await loadUsers()
}

onMounted(() => { void refresh() })
watch(() => props.section, () => { void refresh() })
onBeforeUnmount(() => { if (inviteCopyTimer) window.clearTimeout(inviteCopyTimer) })
defineExpose({ refresh })
</script>

<template>
  <section v-if="section === 'overview'" class="settings-panel settings-panel--wide">
    <div class="settings-panel__header">
      <div>
        <div class="settings-panel__title">系统配置</div>
        <div class="settings-panel__meta">{{ configStatus ? `更新于 ${formatTime(configStatus.updated_at)}` : '尚未加载' }}</div>
      </div>
      <button class="settings-action-button" type="button" :disabled="configLoading" @click="emit('refreshConfig')">{{ configLoading ? '刷新中' : '刷新' }}</button>
    </div>
    <div v-if="configError" class="settings-inline-alert settings-inline-alert--warning">{{ configError }}</div>
    <div class="settings-status-grid">
      <div v-for="card in statusCards" :key="card.title" class="settings-status-card">
        <div class="settings-status-card__top">
          <span>{{ card.title }}</span>
          <span class="settings-status-pill" :class="{ 'settings-status-pill--ok': card.ready }">{{ statusLabel(card.ready) }}</span>
        </div>
        <div class="settings-status-card__value">{{ card.value }}</div>
        <div class="settings-status-card__meta">{{ card.meta }}</div>
      </div>
    </div>
  </section>

  <section v-else-if="section === 'invites'" class="settings-panel">
    <div class="settings-panel__header">
      <div>
        <div class="settings-panel__title">邀请码</div>
        <div class="settings-panel__meta">生成后只显示一次明文邀请码</div>
      </div>
      <button class="settings-action-button settings-action-button--primary" type="button" :disabled="inviteCreating" @click="createInviteCode">{{ inviteCreating ? '生成中…' : '生成邀请码' }}</button>
    </div>
    <div class="settings-form-grid">
      <label class="settings-field"><span>有效期秒数</span><input v-model.number="inviteTTLSeconds" class="settings-input" type="number" min="60" /></label>
    </div>
    <button v-if="generatedInviteCode" class="settings-copy-alert" type="button" @click="copyGeneratedInviteCode">
      <span class="settings-copy-alert__code">{{ generatedInviteCode }}</span>
      <span>{{ inviteCopyResult || '点击复制' }}</span>
    </button>
    <div class="settings-bindings">
      <div v-for="invite in invites" :key="invite.id" class="settings-binding-row">
        <div>
          <div class="settings-binding-row__title">{{ invite.status }} / {{ invite.use_count }} / {{ invite.max_uses }}</div>
          <div class="settings-binding-row__meta">{{ invite.role }} / 过期 {{ formatTime(invite.expires_at) }}</div>
        </div>
        <button class="settings-action-button settings-action-button--danger" type="button" :disabled="inviteDeletingID === invite.id" @click="deleteInviteCode(invite.id)">{{ inviteDeletingID === invite.id ? '删除中…' : '删除' }}</button>
      </div>
      <div v-if="!invites.length" class="settings-panel__meta">{{ invitesLoading ? '加载中' : '暂无邀请码' }}</div>
    </div>
  </section>

  <section v-else-if="section === 'users'" class="settings-panel">
    <div class="settings-panel__header">
      <div>
        <div class="settings-panel__title">用户列表</div>
        <div class="settings-panel__meta">{{ usersLoading ? '加载中' : `${users.length} 个用户` }}</div>
      </div>
      <button class="settings-action-button" type="button" :disabled="usersLoading" @click="loadUsers">刷新</button>
    </div>
    <div class="settings-bindings">
      <div v-for="user in users" :key="user.id" class="settings-binding-row">
        <div>
          <div class="settings-binding-row__title">{{ user.username }} / {{ userStatusLabel(user.status) }}</div>
          <div class="settings-binding-row__meta">{{ userMeta(user) }}</div>
        </div>
        <button v-if="user.role !== 'owner' && user.status !== 'deleted'" class="settings-action-button settings-action-button--danger" type="button" :disabled="userDeletingID === user.id" @click="deleteUser(user.id)">{{ userDeletingID === user.id ? '删除中' : '删除' }}</button>
        <button v-else-if="user.role !== 'owner' && user.restorable" class="settings-action-button" type="button" :disabled="userRestoringID === user.id" @click="restoreDeletedUser(user.id)">{{ userRestoringID === user.id ? '恢复中' : '恢复' }}</button>
      </div>
      <div v-if="!users.length" class="settings-panel__meta">暂无用户</div>
    </div>
  </section>

  <div v-else-if="section === 'runtime' && configStatus" class="settings-config-grid">
    <section class="settings-panel">
      <div class="settings-panel__title">AI 提供商</div>
      <dl class="settings-description-list">
        <div><dt>Provider</dt><dd>{{ configStatus.llm.provider || '未配置' }}</dd></div>
        <div><dt>Model</dt><dd>{{ configStatus.llm.model || '未配置' }}</dd></div>
        <div><dt>Base URL</dt><dd class="settings-mono">{{ configStatus.llm.base_url || '默认' }}</dd></div>
        <div><dt>API Key</dt><dd>{{ yesNo(configStatus.llm.api_key_present) }}</dd></div>
      </dl>
    </section>
    <section class="settings-panel">
      <div class="settings-panel__title">运行端点</div>
      <dl class="settings-description-list">
        <div><dt>健康</dt><dd class="settings-mono">{{ configStatus.endpoints.health }}</dd></div>
        <div><dt>就绪</dt><dd class="settings-mono">{{ configStatus.endpoints.readiness }}</dd></div>
        <div><dt>指标</dt><dd class="settings-mono">{{ configStatus.endpoints.metrics }}</dd></div>
        <div><dt>Grafana</dt><dd class="settings-mono">{{ configStatus.observability.grafana_url }}</dd></div>
      </dl>
    </section>
    <section class="settings-panel">
      <div class="settings-panel__title">Agent 观测</div>
      <dl class="settings-description-list">
        <div><dt>状态</dt><dd>{{ configStatus.observability.agent.ready ? '可用' : '不可用' }}</dd></div>
        <div><dt>Trace 事件</dt><dd>{{ configStatus.observability.agent.trace_event_rows }}</dd></div>
        <div><dt>Recall Trace</dt><dd>{{ configStatus.observability.agent.recall_trace_rows }}</dd></div>
        <div><dt>Embedding Trace</dt><dd>{{ configStatus.observability.agent.embedding_trace_rows }}</dd></div>
        <div><dt>Memory Topic</dt><dd>{{ configStatus.observability.agent.memory_topic_rows }}</dd></div>
        <div><dt>Memory Chunk</dt><dd>{{ configStatus.observability.agent.memory_chunk_rows }} / ready {{ configStatus.observability.agent.memory_chunk_ready_rows }} / {{ formatRatio(configStatus.observability.agent.memory_chunk_embedding_coverage_ratio) }}</dd></div>
        <div><dt>Embedding Job</dt><dd>pending {{ configStatus.observability.agent.pending_embedding_jobs }} / running {{ configStatus.observability.agent.running_embedding_jobs }} / failed {{ configStatus.observability.agent.failed_embedding_jobs }}</dd></div>
        <div><dt>Worker</dt><dd>{{ configStatus.observability.agent.embedding_worker_configured ? '已配置' : '未配置' }} / 模型 {{ yesNo(configStatus.observability.agent.embedding_model_configured) }}</dd></div>
        <div><dt>最近 Job</dt><dd>{{ formatTime(configStatus.observability.agent.last_embedding_job_updated_at) }}</dd></div>
        <div v-if="configStatus.observability.agent.last_embedding_error"><dt>最近错误</dt><dd>{{ configStatus.observability.agent.last_embedding_error }}</dd></div>
        <div v-if="configStatus.observability.agent.error_message"><dt>检查错误</dt><dd>{{ configStatus.observability.agent.error_message }}</dd></div>
      </dl>
    </section>
    <section class="settings-panel">
      <div class="settings-panel__title">Agent 指标</div>
      <div class="settings-bindings">
        <div v-for="metric in configStatus.observability.metrics" :key="metric.name" class="settings-binding-row">
          <div>
            <div class="settings-binding-row__title settings-mono">{{ metric.name }}</div>
            <div class="settings-binding-row__meta">{{ metric.purpose }}</div>
          </div>
        </div>
      </div>
    </section>
    <section class="settings-panel">
      <div class="settings-panel__title">环境项</div>
      <div class="settings-requirements">
        <div v-for="group in configStatus.requirements" :key="group.name" class="settings-requirements__group">
          <div class="settings-requirements__name">{{ group.name }}</div>
          <div class="settings-requirements__items">
            <span v-for="item in group.items" :key="item.key" class="settings-requirement-chip" :class="{ 'settings-requirement-chip--ok': item.configured }">
              {{ item.key }} {{ item.configured ? '已配置' : '缺失' }}
            </span>
          </div>
        </div>
      </div>
    </section>
  </div>

  <div v-else-if="section === 'tests'" class="settings-config-grid">
    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">AI 调用测试</div>
          <div class="settings-panel__meta">Provider 与模型配置验证</div>
        </div>
        <button class="settings-action-button settings-action-button--primary" type="button" :disabled="llmTesting || !configStatus?.llm.client_ready" @click="runLLMTest">{{ llmTesting ? '测试中…' : '发起测试' }}</button>
      </div>
      <textarea v-model="llmTestMessage" class="settings-textarea" rows="3" placeholder="请回复 OK" />
      <div v-if="llmTestError" class="settings-inline-alert settings-inline-alert--error">{{ llmTestError }}</div>
      <dl v-if="llmTestResult" class="settings-description-list">
        <div><dt>结果</dt><dd>{{ llmTestResult.status }} / {{ llmTestResult.latency_ms }}ms</dd></div>
        <div><dt>回复</dt><dd>{{ llmTestResult.response_text }}</dd></div>
      </dl>
    </section>
  </div>
</template>
