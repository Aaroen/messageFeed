<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  getAgentEventClusterDetail,
  listAgentEventClusters,
  redeliverAgentEventCluster,
  triggerAgentEventClusterResearch,
  type AgentEventCluster,
  type AgentEventClusterDetail,
} from '@/api/agent'
import { formatAPIError } from '@/api/client'

const props = withDefaults(defineProps<{
  limit?: number
  showInlineAlerts?: boolean
}>(), {
  limit: 25,
  showInlineAlerts: false,
})

const emit = defineEmits<{
  message: [text: string]
  error: [text: string]
  loaded: [count: number]
}>()

const loading = ref(false)
const localMessage = ref('')
const localError = ref('')
const statusFilter = ref<'all' | 'pushed' | 'watch' | 'deferred_channel' | 'expired' | 'dropped' | 'shadow_logged'>('all')
const clusters = ref<AgentEventCluster[]>([])
const expandedClusterID = ref<number>(0)
const clusterDetails = ref<Record<number, AgentEventClusterDetail>>({})

const statusFilters: Array<{ value: typeof statusFilter.value; label: string }> = [
  { value: 'all', label: '全部' },
  { value: 'pushed', label: '已推送' },
  { value: 'watch', label: '观望复查' },
  { value: 'deferred_channel', label: '待重推' },
  { value: 'expired', label: '已归档' },
  { value: 'dropped', label: '已丢弃' },
  { value: 'shadow_logged', label: '影子观察' },
]

function statusLabel(status: string): string {
  switch (status) {
    case 'pushed':
      return '已推送'
    case 'watch':
      return '观望复查'
    case 'shadow_logged':
      return '影子观察'
    case 'dropped':
      return '已丢弃'
    case 'deferred_quiet':
      return '静默待汇总'
    case 'deferred_channel':
      return '待重推（通道异常）'
    case 'expired':
      return '推送超时已归档'
    case 'collecting':
      return '防抖聚集中'
    case 'triaged':
      return '已过初筛待研究'
    case 'ready':
      return '排队核实中'
    case 'researching':
      return '核实研究中'
    case 'failed':
      return '执行失败'
    default:
      return status
  }
}

function verificationLabel(v: string): string {
  switch (v) {
    case 'firsthand_confirmed':
      return '✅ 官方确认'
    case 'corroborated':
      return '🔍 多源交叉证实'
    case 'debunked':
      return '❌ 辟谣更正'
    default:
      return '⚠️ 尚未证实'
  }
}

function channelDisplayName(channel?: string): string {
  switch ((channel || '').trim().toLowerCase()) {
    case 'slack':
      return 'Slack'
    case 'wechat_ilink':
      return '个人微信'
    default:
      return channel || ''
  }
}

function formatTime(value?: string): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  return date.toLocaleString('zh-CN', { hour12: false })
}

function reportMessage(text: string) {
  localMessage.value = text
  emit('message', text)
}

function reportError(text: string) {
  localError.value = text
  emit('error', text)
}

async function refresh() {
  loading.value = true
  localError.value = ''
  try {
    clusters.value = await listAgentEventClusters({
      status: statusFilter.value === 'all' ? '' : statusFilter.value,
      limit: props.limit,
    })
    emit('loaded', clusters.value.length)
  } catch (error) {
    reportError(formatAPIError(error))
  } finally {
    loading.value = false
  }
}

async function selectFilter(next: typeof statusFilter.value) {
  statusFilter.value = next
  await refresh()
}

async function toggleDetail(clusterID: number) {
  if (expandedClusterID.value === clusterID) {
    expandedClusterID.value = 0
    return
  }
  expandedClusterID.value = clusterID
  if (!clusterDetails.value[clusterID]) {
    try {
      const detail = await getAgentEventClusterDetail(clusterID)
      clusterDetails.value[clusterID] = detail
    } catch (error) {
      reportError(formatAPIError(error))
    }
  }
}

async function recheckCluster(cluster: AgentEventCluster) {
  reportError('')
  reportMessage('')
  try {
    await triggerAgentEventClusterResearch(cluster.id)
    reportMessage(`已将「${cluster.push_title || cluster.canonical_title}」加入立即核实队列`)
    await refresh()
  } catch (error) {
    reportError(formatAPIError(error))
  }
}

async function redeliverCluster(cluster: AgentEventCluster) {
  reportError('')
  reportMessage('')
  try {
    await redeliverAgentEventCluster(cluster.id)
    reportMessage(`已将「${cluster.push_title || cluster.canonical_title}」重新推送到当前目标渠道`)
    await refresh()
  } catch (error) {
    reportError(formatAPIError(error))
  }
}

onMounted(() => { void refresh() })
defineExpose({ refresh, loading })
</script>

<template>
  <div class="ew-records">
    <div v-if="showInlineAlerts && localMessage" class="ew-alert ew-alert--success">{{ localMessage }}</div>
    <div v-if="showInlineAlerts && localError" class="ew-alert ew-alert--error">{{ localError }}</div>

    <div class="ew-filter-bar" role="group" aria-label="事件状态筛选" data-horizontal-scroll>
      <button
        v-for="item in statusFilters"
        :key="item.value"
        type="button"
        class="ew-filter-pill"
        :aria-pressed="statusFilter === item.value"
        @click="selectFilter(item.value)"
      >
        {{ item.label }}
      </button>
    </div>

    <div v-if="loading && clusters.length === 0" class="ew-empty">正在加载主动研究记录…</div>
    <div v-else-if="clusters.length === 0" class="ew-empty">暂无符合条件的主动研究记录</div>
    <div v-else class="ew-cluster-list">
      <div v-for="c in clusters" :key="c.id" class="ew-cluster-item">
        <div class="ew-cluster-row">
          <div class="ew-cluster-copy">
            <div class="ew-cluster-title">
              {{ c.push_title || c.canonical_title }}
            </div>
            <div class="ew-cluster-meta">
              {{ statusLabel(c.status) }}<span v-if="c.delivery_channel"> ({{ channelDisplayName(c.delivery_channel) }})</span>
              · {{ verificationLabel(c.verification_status) }}
              · 初筛 {{ c.triage_score }} 分 · {{ c.source_count }} 源/{{ c.item_count }} 篇
              <span v-if="c.critic_decision"> · 终审 {{ c.critic_decision }}</span>
              <span v-if="formatTime(c.updated_at || c.created_at)"> · {{ formatTime(c.updated_at || c.created_at) }}</span>
            </div>
            <div v-if="c.last_delivery_error" class="ew-cluster-reason">投递异常：{{ c.last_delivery_error }}</div>
            <div v-else-if="c.drop_reason" class="ew-cluster-reason">丢弃原因：{{ c.drop_reason }}</div>
            <div v-else-if="c.watch_reason" class="ew-cluster-reason">观望原因：{{ c.watch_reason }}</div>
          </div>
          <div class="ew-cluster-actions">
            <button class="ew-btn" type="button" @click="toggleDetail(c.id)">
              {{ expandedClusterID === c.id ? '收起' : '研报' }}
            </button>
            <button
              v-if="c.push_markdown && (c.status === 'deferred_channel' || c.status === 'expired')"
              class="ew-btn ew-btn--primary"
              type="button"
              @click="redeliverCluster(c)"
            >
              立即重推
            </button>
            <button class="ew-btn" type="button" @click="recheckCluster(c)">重新核实</button>
          </div>
        </div>

        <div v-if="expandedClusterID === c.id && clusterDetails[c.id]" class="ew-cluster-detail">
          <div v-if="clusterDetails[c.id].cluster.primary_brief" class="ew-cluster-detail__block">
            <strong>简报摘要：</strong>{{ clusterDetails[c.id].cluster.primary_brief }}
          </div>
          <div v-if="clusterDetails[c.id].runs.length > 0 && clusterDetails[c.id].runs[0].report_markdown" class="ew-cluster-detail__block ew-cluster-detail__report">
            <strong>核实笔记（工具 {{ clusterDetails[c.id].runs[0].tool_calls_count }} 次<span v-if="clusterDetails[c.id].runs[0].wrap_up_triggered"> · 已触发软收口</span>）：</strong>
            <div class="ew-cluster-detail__markdown">{{ clusterDetails[c.id].runs[0].report_markdown }}</div>
          </div>
          <div v-if="clusterDetails[c.id].cluster.evidence_urls?.length" class="ew-cluster-detail__links">
            <strong>可信链接：</strong>
            <div v-for="url in clusterDetails[c.id].cluster.evidence_urls" :key="url">
              <a :href="url" target="_blank" rel="noopener noreferrer">{{ url }}</a>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.ew-records {
  display: grid;
  gap: 12px;
  min-width: 0;
}

.ew-alert {
  padding: 10px 12px;
  border-radius: 10px;
  font-size: 13px;
  line-height: 1.45;
}

.ew-alert--success {
  border: 1px solid var(--mf-success-border);
  background: var(--mf-success-bg);
  color: var(--mf-success);
}

.ew-alert--error {
  border: 1px solid var(--mf-error-border);
  background: var(--mf-error-bg);
  color: var(--mf-error);
}

.ew-filter-bar {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
  justify-self: start;
  padding: 4px;
  border: 1px solid var(--mf-border);
  border-radius: 999px;
  background: var(--mf-surface-muted);
  max-width: 100%;
}

.ew-filter-pill {
  padding: 6px 12px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: var(--mf-text-muted);
  font: inherit;
  font-size: 12.5px;
  font-weight: 560;
  cursor: pointer;
  white-space: nowrap;
  transition: background 140ms ease, color 140ms ease;
}

.ew-filter-pill:hover {
  color: var(--mf-text);
}

.ew-filter-pill[aria-pressed='true'] {
  background: var(--mf-accent);
  color: var(--mf-on-accent);
  font-weight: 640;
}

.ew-empty {
  color: var(--mf-text-muted);
  font-size: 13px;
  padding: 8px 2px;
}

.ew-cluster-list {
  display: grid;
  gap: 10px;
}

.ew-cluster-item {
  padding: 13px 14px;
  border: 1px solid var(--mf-border);
  border-radius: 12px;
  background: var(--mf-page);
}

.ew-cluster-row {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 12px;
}

.ew-cluster-copy {
  min-width: 0;
  flex: 1;
}

.ew-cluster-title {
  color: var(--mf-text);
  font-size: 14px;
  font-weight: 650;
  line-height: 1.45;
  overflow-wrap: anywhere;
}

.ew-cluster-meta {
  margin-top: 4px;
  color: var(--mf-text-muted);
  font-size: 12px;
  line-height: 1.45;
}

.ew-cluster-reason {
  margin-top: 4px;
  color: var(--mf-text-muted);
  font-size: 12px;
  opacity: 0.88;
  overflow-wrap: anywhere;
}

.ew-cluster-actions {
  display: flex;
  gap: 6px;
  flex: none;
  flex-wrap: wrap;
}

.ew-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 6px 12px;
  border: 1px solid var(--mf-border);
  border-radius: 9px;
  background: var(--mf-surface);
  color: var(--mf-text);
  font: inherit;
  font-size: 12.5px;
  font-weight: 580;
  cursor: pointer;
  white-space: nowrap;
  transition: border-color 140ms ease, background 140ms ease;
}

.ew-btn:hover {
  border-color: var(--mf-border-strong);
  background: var(--mf-surface-muted);
}

.ew-btn--primary {
  border-color: var(--mf-accent);
  background: var(--mf-accent);
  color: var(--mf-on-accent);
}

.ew-btn--primary:hover {
  opacity: 0.92;
  background: var(--mf-accent);
}

.ew-cluster-detail {
  display: grid;
  gap: 8px;
  margin-top: 10px;
  padding: 12px;
  border: 1px solid var(--mf-border);
  border-radius: 10px;
  background: var(--mf-surface);
  color: var(--mf-text);
  font-size: 12.5px;
  line-height: 1.65;
}

.ew-cluster-detail__report {
  white-space: pre-wrap;
}

.ew-cluster-detail__markdown {
  margin-top: 4px;
}

.ew-cluster-detail__links a {
  color: var(--mf-primary-strong);
  word-break: break-all;
}

@media (max-width: 640px) {
  .ew-filter-bar {
    border-radius: 14px;
    padding: 4px;
    gap: 3px;
  }

  .ew-cluster-row {
    flex-direction: column;
    align-items: stretch;
  }

  .ew-cluster-actions {
    justify-content: flex-start;
  }
}
</style>
