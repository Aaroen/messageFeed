<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { CheckCircle2, Clock, XCircle } from '@lucide/vue'
import { getAgentActivity, type AgentActivity, type AgentStreamItem } from '@/api/assistant'
import { formatAPIError } from '@/api/client'
import { formatDuration, isActiveStatus, readableActivityText, runLabel, statusLabel } from '@/utils/assistant'
import AgentActivityDisclosure from './AgentActivityDisclosure.vue'
import AgentReasoningStream from './AgentReasoningStream.vue'
import AgentRunDetails from './AgentRunDetails.vue'

const props = defineProps<{ runs: AgentActivity[]; items: AgentStreamItem[]; status: string; replying: boolean }>()
const executionOpen = ref(false)
const selectedID = ref(0)
const detail = ref<AgentActivity | null>(null)
const loading = ref(false)
const error = ref('')
let version = 0
const privateStages = ['evaluation', 'memory_classification', 'repair', 'rerank', 'feedback']
const activities = computed(() => props.runs.filter((run) => ['model', 'tool'].includes(run.kind) && !privateStages.includes(run.stage ?? '')))
const progressSteps = computed(() => {
  const stepRuns = props.runs.filter((run) => !privateStages.includes(run.stage ?? '') && (run.kind === 'tool' || run.kind === 'subagent' || Boolean(run.stage)))
  return stepRuns.slice(-6)
})
const reasoning = computed(() => props.items
  .filter((item) => item.kind === 'reasoning' && item.content && !privateStages.includes(item.stage))
  .map((item) => readableActivityText(item.content)).filter(Boolean).join('\n\n'))

async function select(id: number) {
  const currentVersion = ++version
  selectedID.value = id
  detail.value = null
  error.value = ''
  loading.value = true
  try {
    const result = await getAgentActivity(id)
    if (version === currentVersion) detail.value = result
  } catch (cause) { if (version === currentVersion) error.value = formatAPIError(cause) }
  finally { if (version === currentVersion) loading.value = false }
}

watch(() => props.runs.find((run) => run.id === selectedID.value)?.updated_at, (updated) => {
  if (executionOpen.value && detail.value && updated !== detail.value.updated_at) void select(selectedID.value)
})
</script>

<template>
  <div v-if="reasoning || activities.length || progressSteps.length" class="turn-activity" aria-label="回复活动">
    <div v-if="progressSteps.length" class="turn-progress-strip" role="list" aria-label="执行步骤">
      <div
        v-for="step in progressSteps"
        :key="step.id"
        class="turn-progress-pill"
        :class="{ active: isActiveStatus(step.status), failed: step.status === 'failed' }"
        role="listitem"
        :title="`${runLabel(step)} · ${statusLabel(step.status)}`"
      >
        <Clock v-if="isActiveStatus(step.status)" class="turn-progress-icon spinning" aria-hidden="true" />
        <CheckCircle2 v-else-if="step.status === 'succeeded' || step.status === 'completed'" class="turn-progress-icon ok" aria-hidden="true" />
        <XCircle v-else class="turn-progress-icon bad" aria-hidden="true" />
        <span class="turn-progress-label">{{ runLabel(step) }}</span>
        <span class="turn-progress-time">{{ formatDuration(step.started_at, step.completed_at) }}</span>
      </div>
    </div>
    <AgentReasoningStream v-if="reasoning" :content="reasoning" :active="isActiveStatus(status) && !replying" />
    <AgentActivityDisclosure v-if="activities.length" kind="execution" :meta="`${activities.length} 项活动`" @toggle-open="executionOpen = $event">
      <AgentRunDetails v-if="executionOpen" :runs="activities" :selected-i-d="selectedID" :detail="detail" :loading="loading" :error="error" @select="select" />
    </AgentActivityDisclosure>
  </div>
</template>

<style scoped>
.turn-activity { margin: 0 0 17px; }
.turn-progress-strip {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 8px;
}
.turn-progress-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid var(--mf-border);
  background: color-mix(in oklab, var(--mf-surface-muted) 60%, var(--mf-surface));
  color: var(--mf-text-muted);
  font-size: 12px;
  line-height: 1.4;
}
.turn-progress-pill.active {
  border-color: var(--mf-accent-border);
  background: var(--mf-accent-soft);
  color: var(--mf-primary-strong);
}
.turn-progress-pill.failed {
  border-color: var(--mf-danger-border);
  background: var(--mf-danger-bg);
  color: var(--mf-danger);
}
.turn-progress-icon { width: 13px; height: 13px; flex: none; }
.turn-progress-icon.ok { color: var(--mf-success); }
.turn-progress-icon.bad { color: var(--mf-danger); }
.turn-progress-time { opacity: 0.78; font-variant-numeric: tabular-nums; }
.turn-progress-label { max-width: 180px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
