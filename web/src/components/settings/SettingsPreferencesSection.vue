<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { getAgentNotificationPreference, updateAgentNotificationPreference, type AgentNotificationPreference } from '@/api/agent'
import { formatAPIError } from '@/api/client'
import { readSourceTimelinePreloadSetting, updateSourceTimelinePreloadSetting } from '@/composables/useReaderSettingsSync'

const sourceTimelinePreload = ref(true)
const agentNotificationPreference = ref<AgentNotificationPreference>({
  process_notifications_enabled: true,
  final_reports_enabled: true,
  failure_notifications_enabled: true,
  recovery_notifications_enabled: true,
  max_concurrent_tasks: 2,
  max_queued_tasks: 20,
  auto_recovery_enabled: true,
  quality_handoff_threshold: 0.65,
  handoff_on_failure: true,
  handoff_on_permission: true,
  handoff_on_budget: true,
  capability_policy: {},
  daily_task_quota: 50,
  daily_external_call_quota: 200,
  daily_capability_call_quota: 500,
})
const capabilityPolicyText = ref('')
const loading = ref(false)
const saving = ref(false)
const resultMessage = ref('')

function formatCapabilityPolicy(policy: Record<string, string> | undefined) {
  if (!policy) return ''
  return Object.entries(policy).sort(([l], [r]) => l.localeCompare(r)).map(([k, v]) => `${k}=${v}`).join('\n')
}

function parseCapabilityPolicy(text: string) {
  const policy: Record<string, string> = {}
  text.split('\n').map((line) => line.trim()).filter(Boolean).forEach((line) => {
    const sep = line.includes('=') ? '=' : ':'
    const [rawKey, rawValue] = line.split(sep, 2)
    const key = rawKey?.trim()
    const value = rawValue?.trim()
    if (key && value) policy[key] = value
  })
  return policy
}

async function refresh() {
  sourceTimelinePreload.value = readSourceTimelinePreloadSetting()
  loading.value = true
  resultMessage.value = ''
  try {
    agentNotificationPreference.value = await getAgentNotificationPreference()
    capabilityPolicyText.value = formatCapabilityPolicy(agentNotificationPreference.value.capability_policy)
  } catch (error) {
    resultMessage.value = formatAPIError(error)
  } finally {
    loading.value = false
  }
}

async function save() {
  saving.value = true
  resultMessage.value = ''
  try {
    agentNotificationPreference.value = await updateAgentNotificationPreference({
      ...agentNotificationPreference.value,
      capability_policy: parseCapabilityPolicy(capabilityPolicyText.value),
    })
    capabilityPolicyText.value = formatCapabilityPolicy(agentNotificationPreference.value.capability_policy)
    resultMessage.value = 'Agent 通知偏好已保存'
  } catch (error) {
    resultMessage.value = formatAPIError(error)
  } finally {
    saving.value = false
  }
}

onMounted(() => { void refresh() })
defineExpose({ refresh })
</script>

<template>
  <section class="settings-panel">
    <div class="settings-panel__header">
      <div>
        <div class="settings-panel__title">源时间线预加载</div>
        <div class="settings-panel__meta">详情页左右滑动时提前准备对应来源内容</div>
      </div>
      <label class="settings-switch">
        <input v-model="sourceTimelinePreload" type="checkbox" @change="updateSourceTimelinePreloadSetting(sourceTimelinePreload)" />
        <span />
      </label>
    </div>
    <div class="settings-panel__header">
      <div>
        <div class="settings-panel__title">Agent 通知</div>
        <div class="settings-panel__meta">{{ loading ? '加载中' : 'Agent 过程通知与最终汇报' }}</div>
      </div>
      <button class="settings-action-button" type="button" :disabled="saving" @click="save">{{ saving ? '保存中' : '保存' }}</button>
    </div>
    <div class="settings-form-grid">
      <div class="settings-switch-row"><span>过程通知</span><label class="settings-switch"><input v-model="agentNotificationPreference.process_notifications_enabled" type="checkbox" /><span /></label></div>
      <div class="settings-switch-row"><span>最终汇报</span><label class="settings-switch"><input v-model="agentNotificationPreference.final_reports_enabled" type="checkbox" /><span /></label></div>
      <div class="settings-switch-row"><span>失败通知</span><label class="settings-switch"><input v-model="agentNotificationPreference.failure_notifications_enabled" type="checkbox" /><span /></label></div>
      <div class="settings-switch-row"><span>恢复通知</span><label class="settings-switch"><input v-model="agentNotificationPreference.recovery_notifications_enabled" type="checkbox" /><span /></label></div>
      <label class="settings-field"><span>最大并发任务</span><input v-model.number="agentNotificationPreference.max_concurrent_tasks" type="number" min="1" max="20" /></label>
      <label class="settings-field"><span>最大排队任务</span><input v-model.number="agentNotificationPreference.max_queued_tasks" type="number" min="1" max="200" /></label>
      <label class="settings-field"><span>低质量接管阈值</span><input v-model.number="agentNotificationPreference.quality_handoff_threshold" type="number" min="0.1" max="1" step="0.05" /></label>
      <label class="settings-field"><span>每日任务配额</span><input v-model.number="agentNotificationPreference.daily_task_quota" type="number" min="1" max="10000" /></label>
      <label class="settings-field"><span>每日外部访问配额</span><input v-model.number="agentNotificationPreference.daily_external_call_quota" type="number" min="1" max="100000" /></label>
      <label class="settings-field"><span>每日能力调用配额</span><input v-model.number="agentNotificationPreference.daily_capability_call_quota" type="number" min="1" max="100000" /></label>
      <div class="settings-switch-row"><span>自动恢复</span><label class="settings-switch"><input v-model="agentNotificationPreference.auto_recovery_enabled" type="checkbox" /><span /></label></div>
      <div class="settings-switch-row"><span>失败接管</span><label class="settings-switch"><input v-model="agentNotificationPreference.handoff_on_failure" type="checkbox" /><span /></label></div>
      <div class="settings-switch-row"><span>权限接管</span><label class="settings-switch"><input v-model="agentNotificationPreference.handoff_on_permission" type="checkbox" /><span /></label></div>
      <div class="settings-switch-row"><span>预算接管</span><label class="settings-switch"><input v-model="agentNotificationPreference.handoff_on_budget" type="checkbox" /><span /></label></div>
      <label class="settings-field settings-field--wide">
        <span>Capability 策略</span>
        <textarea v-model="capabilityPolicyText" class="settings-textarea" rows="5" placeholder="web.search=confirm&#10;repo.*=reject" />
      </label>
    </div>
    <div v-if="resultMessage" class="settings-inline-alert">{{ resultMessage }}</div>
  </section>
</template>
