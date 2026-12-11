<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ChevronRight } from '@lucide/vue'
import { getAgentActivity, type AgentActivity, type AgentStreamItem } from '@/api/assistant'
import { formatAPIError } from '@/api/client'
import {
  assistantErrorMessage,
  flattenRuns,
  formatCompactDuration,
  isActiveStatus,
  isReasoningStreamItem,
  readableActivityText,
  runLabel,
  runRoleLabel,
  statusLabel,
} from '@/utils/assistant'
import AgentMarkdown from './AgentMarkdown.vue'

const props = defineProps<{
  runs: AgentActivity[]
  items: AgentStreamItem[]
  status: string
  replying: boolean
  startedAt?: string
  completedAt?: string
}>()

const traceOpen = ref(false)
const thoughtOpen = ref(true)
const groupOpen = ref(true)
const expandedRunIDs = ref<Record<number, boolean>>({})
const detailCache = ref<Record<number, AgentActivity>>({})
const loadingRunIDs = ref<Record<number, boolean>>({})
const errorRunIDs = ref<Record<number, string>>({})
const nowMs = ref(Date.now())
let ticker: ReturnType<typeof setInterval> | null = null

const privateStages = ['evaluation', 'memory_classification', 'repair', 'rerank', 'feedback']

const activities = computed(() =>
  props.runs.filter((run) => ['model', 'tool'].includes(run.kind) && !privateStages.includes(run.stage ?? '')),
)

const activityTree = computed(() => flattenRuns(activities.value))

const reasoning = computed(() =>
  props.items
    .filter((item) => isReasoningStreamItem(item) && item.content && !privateStages.includes(item.stage))
    .map((item) => readableActivityText(item.content))
    .filter(Boolean)
    .join('\n\n'),
)

const isRunning = computed(() => isActiveStatus(props.status))

function startTicker() {
  if (ticker) return
  nowMs.value = Date.now()
  ticker = setInterval(() => {
    nowMs.value = Date.now()
  }, 1000)
}

function stopTicker() {
  if (!ticker) return
  clearInterval(ticker)
  ticker = null
}

watch(
  isRunning,
  (active) => {
    if (active) startTicker()
    else stopTicker()
  },
  { immediate: true },
)

onBeforeUnmount(stopTicker)

const elapsedText = computed(() => {
  let earliestStart = props.startedAt || ''
  let earliestMs = earliestStart ? new Date(earliestStart).getTime() : Infinity
  if (!Number.isFinite(earliestMs)) earliestMs = Infinity

  let latestEnd = props.completedAt || ''
  let latestMs = latestEnd ? new Date(latestEnd).getTime() : -Infinity
  if (!Number.isFinite(latestMs)) latestMs = -Infinity

  let hasActiveRun = isRunning.value
  for (const run of activities.value) {
    const startMs = new Date(run.started_at).getTime()
    if (Number.isFinite(startMs) && startMs < earliestMs) {
      earliestMs = startMs
      earliestStart = run.started_at
    }
    if (isActiveStatus(run.status) || !run.completed_at) {
      hasActiveRun = true
      continue
    }
    const endMs = new Date(run.completed_at).getTime()
    if (Number.isFinite(endMs) && endMs > latestMs) {
      latestMs = endMs
      latestEnd = run.completed_at
    }
  }
  if (!earliestStart) return ''
  return formatCompactDuration(earliestStart, hasActiveRun || !latestEnd ? undefined : latestEnd, nowMs.value)
})

const triggerLabel = computed(() => {
  const dur = elapsedText.value
  if (isRunning.value) {
    return dur ? `已工作 ${dur}` : '正在处理'
  }
  return dur ? `已用时 ${dur}` : '查看执行过程'
})

const stepSummary = computed(() => {
  const total = activities.value.length
  if (!total && reasoning.value) return '含思考过程'
  if (!total) return ''
  const done = activities.value.filter((run) => !isActiveStatus(run.status)).length
  return isRunning.value ? `${done}/${total} 步骤` : `${total} 步骤`
})

function stepVerb(run: AgentActivity) {
  if (run.kind === 'tool') return isActiveStatus(run.status) ? 'Running' : 'Ran'
  if (run.kind === 'model') return 'Model'
  return runRoleLabel(run)
}

function stepTag(run: AgentActivity) {
  if (run.kind === 'tool') return 'tool'
  if (run.kind === 'model') return 'llm'
  return run.kind
}

function runDuration(run: AgentActivity) {
  return formatCompactDuration(run.started_at, isActiveStatus(run.status) ? undefined : run.completed_at, nowMs.value)
}

function runResults(run: AgentActivity) {
  const source = detailCache.value[run.id] || run
  return (source.results || []).map(readableActivityText).filter(Boolean)
}

async function fetchRunDetail(id: number) {
  loadingRunIDs.value = { ...loadingRunIDs.value, [id]: true }
  errorRunIDs.value = { ...errorRunIDs.value, [id]: '' }
  try {
    const result = await getAgentActivity(id)
    detailCache.value = { ...detailCache.value, [id]: result }
  } catch (cause) {
    errorRunIDs.value = { ...errorRunIDs.value, [id]: formatAPIError(cause) }
  } finally {
    loadingRunIDs.value = { ...loadingRunIDs.value, [id]: false }
  }
}

function toggleStep(run: AgentActivity) {
  const next = !expandedRunIDs.value[run.id]
  expandedRunIDs.value = { ...expandedRunIDs.value, [run.id]: next }
  if (next && !detailCache.value[run.id] && !loadingRunIDs.value[run.id]) {
    void fetchRunDetail(run.id)
  }
}

watch(
  () => props.runs.map((run) => `${run.id}:${run.updated_at}`).join('|'),
  () => {
    if (!traceOpen.value) return
    for (const run of activities.value) {
      if (expandedRunIDs.value[run.id] && detailCache.value[run.id] && detailCache.value[run.id].updated_at !== run.updated_at) {
        void fetchRunDetail(run.id)
      }
    }
  },
)
</script>

<template>
  <div v-if="reasoning || activities.length" class="agy-trace" aria-label="任务执行过程">
    <button
      type="button"
      class="agy-trace-trigger"
      :aria-expanded="traceOpen"
      @click="traceOpen = !traceOpen"
    >
      <span v-if="isRunning" class="agy-pulse" aria-hidden="true" />
      <span class="agy-trigger-text">{{ triggerLabel }}</span>
      <span v-if="stepSummary" class="agy-step-pill">· {{ stepSummary }}</span>
      <ChevronRight class="agy-chevron" :class="{ 'is-open': traceOpen }" aria-hidden="true" />
    </button>

    <div v-if="traceOpen" class="agy-trace-body">
      <div v-if="reasoning" class="agy-step-row">
        <button
          type="button"
          class="agy-step-head"
          :aria-expanded="thoughtOpen"
          @click="thoughtOpen = !thoughtOpen"
        >
          <span class="agy-tag is-think">思考</span>
          <span class="agy-verb">模型推理过程</span>
          <ChevronRight class="agy-chevron" :class="{ 'is-open': thoughtOpen }" aria-hidden="true" />
        </button>
        <div v-if="thoughtOpen" class="agy-detail-box is-thought">
          <p class="agy-thought-text">{{ reasoning }}</p>
        </div>
      </div>

      <template v-if="activityTree.length">
        <button
          type="button"
          class="agy-group-trigger"
          :aria-expanded="groupOpen"
          @click="groupOpen = !groupOpen"
        >
          <span>调用工具与执行（{{ activityTree.length }} 项）</span>
          <ChevronRight class="agy-chevron" :class="{ 'is-open': groupOpen }" aria-hidden="true" />
        </button>

        <div v-if="groupOpen" class="agy-group-items">
          <div
            v-for="entry in activityTree"
            :key="entry.run.id"
            class="agy-step-row"
            :style="{ paddingLeft: `${Math.min(entry.depth, 4) * 12}px` }"
          >
            <button
              type="button"
              class="agy-step-head"
              :aria-expanded="Boolean(expandedRunIDs[entry.run.id])"
              @click="toggleStep(entry.run)"
            >
              <span class="agy-verb">{{ stepVerb(entry.run) }}</span>
              <span class="agy-tag">{{ stepTag(entry.run) }}</span>
              <span class="agy-target">{{ runLabel(entry.run) }}</span>
              <span v-if="runDuration(entry.run)" class="agy-dur">{{ runDuration(entry.run) }}</span>
              <span v-if="entry.run.status !== 'succeeded'" class="agy-status" :class="`is-${entry.run.status}`">{{ statusLabel(entry.run.status) }}</span>
              <ChevronRight class="agy-chevron" :class="{ 'is-open': Boolean(expandedRunIDs[entry.run.id]) }" aria-hidden="true" />
            </button>

            <div v-if="expandedRunIDs[entry.run.id]" class="agy-detail-box">
              <div class="agy-detail-meta">
                <span>{{ runRoleLabel(entry.run) }}</span>
                <span>·</span>
                <span>{{ statusLabel((detailCache[entry.run.id] || entry.run).status) }}</span>
                <template v-if="runDuration(entry.run)">
                  <span>·</span>
                  <span>{{ runDuration(entry.run) }}</span>
                </template>
              </div>
              <p v-if="loadingRunIDs[entry.run.id]" class="agy-detail-muted" role="status">正在读取执行详情…</p>
              <p v-else-if="errorRunIDs[entry.run.id]" class="agy-detail-error" role="alert">{{ assistantErrorMessage(errorRunIDs[entry.run.id]) }}</p>
              <div v-else-if="runResults(entry.run).length" class="agy-detail-results">
                <AgentMarkdown v-for="(result, idx) in runResults(entry.run)" :key="idx" :content="result" />
              </div>
              <p v-else class="agy-detail-muted">无额外输出内容。</p>
            </div>
          </div>
        </div>
      </template>
    </div>
  </div>
</template>

<style scoped>
.agy-trace {
  margin: 0 0 12px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.agy-trace-trigger {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  align-self: flex-start;
  padding: 2px 6px 2px 0;
  border: 0;
  background: transparent;
  color: var(--mf-text-muted);
  font: inherit;
  font-size: 12.5px;
  cursor: pointer;
  transition: color 0.14s ease;
}
.agy-trace-trigger:hover {
  color: var(--mf-text);
}

.agy-pulse {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--mf-primary, #58a6ff);
  animation: agy-pulse 1.6s ease-in-out infinite;
  flex-shrink: 0;
}
@keyframes agy-pulse {
  0%, 100% { opacity: 1; transform: scale(1); }
  50% { opacity: 0.4; transform: scale(0.85); }
}

.agy-trigger-text {
  font-variant-numeric: tabular-nums;
}
.agy-step-pill {
  font-size: 11.5px;
  opacity: 0.78;
  font-variant-numeric: tabular-nums;
}

.agy-chevron {
  width: 13px;
  height: 13px;
  opacity: 0.7;
  flex-shrink: 0;
  transition: transform 0.14s ease;
}
.agy-chevron.is-open {
  transform: rotate(90deg);
}

.agy-trace-body {
  margin-left: 5px;
  padding: 3px 0 4px 13px;
  border-left: 1px solid color-mix(in oklab, var(--mf-border) 90%, transparent);
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.agy-group-trigger {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  align-self: flex-start;
  padding: 2px 0;
  border: 0;
  background: transparent;
  color: var(--mf-text-muted);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.agy-group-trigger:hover {
  color: var(--mf-text);
}

.agy-group-items {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding-left: 6px;
}

.agy-step-row {
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.agy-step-head {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  align-self: flex-start;
  padding: 2px 4px 2px 0;
  border: 0;
  background: transparent;
  color: var(--mf-text-muted);
  font: inherit;
  font-size: 12px;
  text-align: left;
  cursor: pointer;
  transition: color 0.14s ease;
}
.agy-step-head:hover {
  color: var(--mf-text);
}

.agy-verb {
  opacity: 0.78;
}
.agy-tag {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 10px;
  padding: 0 5px;
  border-radius: 4px;
  background: color-mix(in srgb, var(--mf-primary, #58a6ff) 14%, transparent);
  color: var(--mf-primary-strong, #79c0ff);
}
.agy-tag.is-think {
  background: rgba(210, 153, 34, 0.14);
  color: #e3b341;
}
.agy-target {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11.5px;
  color: var(--mf-text);
  overflow-wrap: anywhere;
}
.agy-dur {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  opacity: 0.65;
  font-variant-numeric: tabular-nums;
}
.agy-status {
  font-size: 11px;
  opacity: 0.75;
}
.agy-status.is-failed {
  color: #f85149;
  opacity: 1;
}

.agy-detail-box {
  border-radius: 8px;
  border: 1px solid color-mix(in oklab, var(--mf-border) 85%, transparent);
  background: color-mix(in oklab, var(--mf-surface-muted) 52%, var(--mf-surface));
  padding: 8px 11px;
  font-size: 12px;
  line-height: 1.6;
  max-height: 320px;
  overflow: auto;
  overscroll-behavior: contain;
}
.agy-detail-box.is-thought {
  color: var(--mf-text-muted);
}
.agy-thought-text {
  margin: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.agy-detail-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  color: var(--mf-text-muted);
  margin-bottom: 6px;
}
.agy-detail-results {
  font-size: 12px;
}
.agy-detail-muted {
  margin: 0;
  color: var(--mf-text-muted);
  font-size: 12px;
}
.agy-detail-error {
  margin: 0;
  color: #f85149;
  font-size: 12px;
}

@media (prefers-reduced-motion: reduce) {
  .agy-pulse { animation: none; }
  .agy-chevron { transition: none; }
}
</style>
