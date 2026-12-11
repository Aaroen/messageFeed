<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { Check, ExternalLink, RefreshCw, ShieldAlert, ShieldCheck, X } from '@lucide/vue'
import {
  approveAgentApproval,
  getAgentApproval,
  rejectAgentApproval,
  type AgentApprovalDetail,
} from '@/api/approvals'
import { formatAPIError } from '@/api/client'

const props = defineProps<{ token: string }>()

const approval = ref<AgentApprovalDetail | null>(null)
const loading = ref(false)
const deciding = ref<'approve' | 'reject' | ''>('')
const errorMessage = ref('')

const hiddenMetadataKeys = new Set([
  'x_action',
  'x_target_id',
  'x_account_id',
  'x_execution',
  'handle',
  'write_action',
  'write_execution',
  'write_message',
  '操作',
  'summary',
])

const keyLabels: Record<string, string> = {
  action: '操作',
  category: '分类',
  name: '名称',
  url: '地址',
  source_id: '订阅源',
  item_id: '文章',
  favorite: '收藏',
  title: '标题',
}

const isExpired = computed(() => {
  const detail = approval.value
  if (!detail) return false
  if (detail.status === 'expired') return true
  if (detail.status !== 'pending' || !detail.expires_at) return false
  const ms = new Date(detail.expires_at).getTime()
  return Number.isFinite(ms) && ms <= Date.now()
})

const canDecide = computed(() => approval.value?.status === 'pending' && !isExpired.value)

const summaryText = computed(() => {
  const meta = approval.value?.metadata || {}
  const op = typeof meta['操作'] === 'string' && meta['操作'].trim() ? meta['操作'].trim() : ''
  if (op) return op
  const sum = typeof meta.summary === 'string' && meta.summary.trim() ? meta.summary.trim() : ''
  if (sum) return sum
  if (meta.x_action) return 'X 平台操作确认'
  if (meta.write_action) return '订阅 / 收藏写入确认'
  return '操作确认'
})

const metadataRows = computed(() => {
  const meta = approval.value?.metadata || {}
  return Object.entries(meta)
    .filter(([key, value]) => !hiddenMetadataKeys.has(key) && value !== '' && value != null)
    .map(([key, value]) => ({
      key,
      label: keyLabels[key] || key,
      value: formatMetadataValue(value),
      mono: key === 'url' || key === 'action' || key === 'source_id' || key === 'item_id',
    }))
})

const stateKind = computed<'pending' | 'approved' | 'failed' | 'rejected' | 'expired'>(() => {
  const detail = approval.value
  if (!detail) return 'pending'
  if (isExpired.value) return 'expired'
  if (detail.status === 'rejected') return 'rejected'
  if (detail.status === 'approved') {
    if (detail.metadata?.write_execution === 'failed' || detail.metadata?.x_execution === 'failed') {
      return 'failed'
    }
    return 'approved'
  }
  return 'pending'
})

const badgeText = computed(() => {
  if (deciding.value === 'approve') return '执行中…'
  if (deciding.value === 'reject') return '拒绝中…'
  switch (stateKind.value) {
    case 'approved': return '已批准'
    case 'failed': return '执行失败'
    case 'rejected': return '已拒绝'
    case 'expired': return '已过期'
    default: return '待确认'
  }
})

const outcomeMessage = computed(() => {
  const detail = approval.value
  if (!detail) return ''
  if (detail.status === 'approved' && detail.metadata?.write_action) {
    const msg = typeof detail.metadata.write_message === 'string' ? detail.metadata.write_message.trim() : ''
    if (detail.metadata.write_execution === 'succeeded') {
      return msg ? `已批准 · ${msg}` : '已批准，写入操作已完成。'
    }
    if (detail.metadata.write_execution === 'failed') {
      return msg ? `已批准，但写入失败：${msg}` : '已批准，但写入操作未成功。'
    }
    return '已批准，写入结果待确认。'
  }
  if (detail.status === 'approved' && detail.metadata?.x_action) {
    if (detail.metadata.x_execution === 'succeeded') return '已批准，X 平台操作已完成。'
    if (detail.metadata.x_execution === 'failed') return '已批准，但 X 平台操作未完成。'
    return '已批准，执行结果待确认。'
  }
  if (detail.status === 'approved') return '已批准该操作。'
  if (detail.status === 'rejected') return '已拒绝本次操作，未做任何修改。'
  if (isExpired.value) return '该确认请求已过期，如需执行请重新发起。'
  return ''
})

const expiresLabel = computed(() => {
  const raw = approval.value?.expires_at
  if (!raw) return ''
  const dt = new Date(raw)
  if (!Number.isFinite(dt.getTime())) return ''
  return dt.toLocaleTimeString('zh-CN', { hour12: false })
})

function formatMetadataValue(value: unknown) {
  if (typeof value === 'string') return value
  if (typeof value === 'boolean') return value ? '是' : '否'
  if (typeof value === 'number') return String(value)
  if (value == null) return ''
  return JSON.stringify(value)
}

async function loadApproval() {
  if (!props.token) return
  loading.value = true
  errorMessage.value = ''
  try {
    approval.value = await getAgentApproval(props.token)
  } catch (cause) {
    errorMessage.value = formatAPIError(cause)
  } finally {
    loading.value = false
  }
}

async function decide(action: 'approve' | 'reject') {
  if (!props.token || !canDecide.value || deciding.value) return
  deciding.value = action
  errorMessage.value = ''
  try {
    approval.value =
      action === 'approve'
        ? await approveAgentApproval(props.token)
        : await rejectAgentApproval(props.token)
  } catch (cause) {
    errorMessage.value = formatAPIError(cause)
    await loadApproval()
  } finally {
    deciding.value = ''
  }
}

watch(() => props.token, () => {
  void loadApproval()
})

onMounted(() => {
  void loadApproval()
})
</script>

<template>
  <section class="inline-approval" :class="`is-${stateKind}`" aria-label="对话内操作确认">
    <header class="inline-approval-head">
      <div class="inline-approval-title">
        <span class="inline-approval-badge" :class="`is-${stateKind}`">
          <ShieldCheck v-if="stateKind === 'approved'" class="inline-approval-icon" aria-hidden="true" />
          <ShieldAlert v-else-if="stateKind === 'failed'" class="inline-approval-icon" aria-hidden="true" />
          <X v-else-if="stateKind === 'rejected'" class="inline-approval-icon" aria-hidden="true" />
          <span>{{ badgeText }}</span>
        </span>
        <strong class="inline-approval-summary">{{ loading && !approval ? '正在读取确认详情…' : summaryText }}</strong>
      </div>
      <div class="inline-approval-meta">
        <span v-if="expiresLabel && stateKind === 'pending'" class="inline-approval-expire">有效至 {{ expiresLabel }}</span>
        <button
          type="button"
          class="inline-approval-refresh"
          :disabled="loading || Boolean(deciding)"
          aria-label="刷新确认状态"
          title="刷新状态"
          @click="loadApproval"
        >
          <RefreshCw :class="{ 'is-spinning': loading }" aria-hidden="true" />
        </button>
      </div>
    </header>

    <p v-if="errorMessage" class="inline-approval-alert" role="alert">{{ errorMessage }}</p>

    <div v-if="metadataRows.length" class="inline-approval-grid">
      <div v-for="row in metadataRows" :key="row.key" class="inline-approval-kv">
        <span class="inline-approval-k">{{ row.label }}</span>
        <span class="inline-approval-v" :class="{ 'is-mono': row.mono }" :title="row.value">{{ row.value }}</span>
      </div>
    </div>

    <div v-if="outcomeMessage" class="inline-approval-outcome" :class="`is-${stateKind}`" role="status">
      <Check v-if="stateKind === 'approved'" class="inline-approval-icon" aria-hidden="true" />
      <span>{{ outcomeMessage }}</span>
    </div>

    <footer class="inline-approval-foot">
      <router-link :to="`/agent/approvals/${token}`" class="inline-approval-link" target="_blank" rel="noopener">
        <span>详情页</span>
        <ExternalLink aria-hidden="true" />
      </router-link>
      <div class="inline-approval-actions">
        <button
          type="button"
          class="inline-approval-btn is-reject"
          :disabled="!canDecide || Boolean(deciding)"
          @click="decide('reject')"
        >
          {{ deciding === 'reject' ? '拒绝中…' : '拒绝' }}
        </button>
        <button
          type="button"
          class="inline-approval-btn is-approve"
          :disabled="!canDecide || Boolean(deciding)"
          @click="decide('approve')"
        >
          {{ deciding === 'approve' ? '执行中…' : '批准并执行' }}
        </button>
      </div>
    </footer>
  </section>
</template>

<style scoped>
.inline-approval {
  margin: 10px 0 6px;
  border-radius: 10px;
  border: 1px solid var(--mf-border);
  background: color-mix(in oklab, var(--mf-surface) 92%, var(--mf-surface-muted));
  overflow: hidden;
  font-size: 13px;
}
.inline-approval.is-pending {
  border-color: color-mix(in srgb, #d29922 38%, var(--mf-border));
}
.inline-approval.is-approved {
  border-color: color-mix(in srgb, #3fb950 36%, var(--mf-border));
}
.inline-approval.is-failed {
  border-color: color-mix(in srgb, #f85149 40%, var(--mf-border));
}
.inline-approval.is-rejected,
.inline-approval.is-expired {
  opacity: 0.84;
}

.inline-approval-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 9px 12px;
  border-bottom: 1px solid color-mix(in oklab, var(--mf-border) 75%, transparent);
  background: color-mix(in oklab, var(--mf-surface-muted) 35%, transparent);
}
.inline-approval-title {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.inline-approval-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 550;
  flex-shrink: 0;
}
.inline-approval-badge.is-pending {
  background: rgba(210, 153, 34, 0.14);
  color: #e3b341;
}
.inline-approval-badge.is-approved {
  background: rgba(63, 185, 80, 0.14);
  color: #3fb950;
}
.inline-approval-badge.is-failed {
  background: rgba(248, 81, 73, 0.14);
  color: #f85149;
}
.inline-approval-badge.is-rejected,
.inline-approval-badge.is-expired {
  background: color-mix(in oklab, var(--mf-surface-muted) 80%, transparent);
  color: var(--mf-text-muted);
}
.inline-approval-icon {
  width: 12px;
  height: 12px;
  flex-shrink: 0;
}
.inline-approval-summary {
  font-size: 13px;
  font-weight: 550;
  color: var(--mf-text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.inline-approval-meta {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}
.inline-approval-expire {
  font-size: 11px;
  color: var(--mf-text-muted);
  font-variant-numeric: tabular-nums;
}
.inline-approval-refresh {
  display: grid;
  place-items: center;
  width: 24px;
  height: 24px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--mf-text-muted);
  cursor: pointer;
}
.inline-approval-refresh:hover:not(:disabled) {
  background: color-mix(in oklab, var(--mf-surface-muted) 70%, transparent);
  color: var(--mf-text);
}
.inline-approval-refresh svg {
  width: 13px;
  height: 13px;
}
.is-spinning {
  animation: approval-spin 0.9s linear infinite;
}
@keyframes approval-spin {
  to { transform: rotate(360deg); }
}

.inline-approval-alert {
  margin: 8px 12px 0;
  padding: 7px 10px;
  border-radius: 7px;
  background: rgba(248, 81, 73, 0.12);
  color: #f85149;
  font-size: 12px;
}

.inline-approval-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 6px 14px;
  padding: 10px 12px;
  font-size: 12px;
}
.inline-approval-kv {
  display: flex;
  align-items: baseline;
  gap: 8px;
  min-width: 0;
}
.inline-approval-k {
  color: var(--mf-text-muted);
  min-width: 40px;
  flex-shrink: 0;
}
.inline-approval-v {
  color: var(--mf-text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.inline-approval-v.is-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11.5px;
}

.inline-approval-outcome {
  margin: 0 12px 10px;
  padding: 7px 10px;
  border-radius: 7px;
  font-size: 12px;
  display: flex;
  align-items: center;
  gap: 6px;
  line-height: 1.5;
}
.inline-approval-outcome.is-approved {
  background: rgba(63, 185, 80, 0.12);
  color: #3fb950;
}
.inline-approval-outcome.is-failed {
  background: rgba(248, 81, 73, 0.12);
  color: #f85149;
}
.inline-approval-outcome.is-rejected,
.inline-approval-outcome.is-expired {
  background: color-mix(in oklab, var(--mf-surface-muted) 65%, transparent);
  color: var(--mf-text-muted);
}

.inline-approval-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 12px;
  border-top: 1px solid color-mix(in oklab, var(--mf-border) 75%, transparent);
  background: color-mix(in oklab, var(--mf-surface-muted) 24%, transparent);
}
.inline-approval-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11.5px;
  color: var(--mf-text-muted);
  text-decoration: none;
}
.inline-approval-link:hover {
  color: var(--mf-text);
}
.inline-approval-link svg {
  width: 12px;
  height: 12px;
}

.inline-approval-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}
.inline-approval-btn {
  padding: 5px 12px;
  border-radius: 7px;
  font-size: 12px;
  font-weight: 550;
  cursor: pointer;
  transition: opacity 0.14s, background 0.14s, border-color 0.14s;
}
.inline-approval-btn:disabled {
  opacity: 0.42;
  cursor: not-allowed;
}
.inline-approval-btn.is-reject {
  border: 1px solid var(--mf-border);
  background: transparent;
  color: var(--mf-text-muted);
}
.inline-approval-btn.is-reject:hover:not(:disabled) {
  color: var(--mf-text);
  background: color-mix(in oklab, var(--mf-surface-muted) 65%, transparent);
}
.inline-approval-btn.is-approve {
  border: 1px solid transparent;
  background: var(--mf-text);
  color: var(--mf-surface);
}
.inline-approval-btn.is-approve:hover:not(:disabled) {
  opacity: 0.9;
}
</style>
