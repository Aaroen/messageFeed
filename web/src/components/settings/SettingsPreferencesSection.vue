<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ChevronDown } from '@lucide/vue'
import { getAgentNotificationPreference, updateAgentNotificationPreference, type AgentNotificationPreference } from '@/api/agent'
import { formatAPIError } from '@/api/client'
import { readSourceTimelinePreloadSetting, updateSourceTimelinePreloadSetting } from '@/composables/useReaderSettingsSync'

withDefaults(defineProps<{ mode?: 'reading' | 'agent' }>(), { mode: 'reading' })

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
  <div v-if="mode === 'reading'" class="settings-section-stack">
    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">阅读体验</div>
          <div class="settings-panel__meta">调整阅读器预加载与翻页交互行为</div>
        </div>
      </div>
      <div class="settings-switch-list">
        <div class="settings-switch-item">
          <div class="settings-switch-item__copy">
            <strong>源时间线预加载</strong>
            <span>详情页左右滑动时提前准备对应来源内容，减少切页等待</span>
          </div>
          <label class="settings-switch">
            <input v-model="sourceTimelinePreload" type="checkbox" @change="updateSourceTimelinePreloadSetting(sourceTimelinePreload)" />
            <span />
          </label>
        </div>
      </div>
    </section>

    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">Agent 消息提醒</div>
          <div class="settings-panel__meta">{{ loading ? '加载中…' : '控制后台任务和异步执行时的通知触发时机' }}</div>
        </div>
        <button class="settings-action-button settings-action-button--primary" type="button" :disabled="saving" @click="save">
          {{ saving ? '保存中…' : '保存' }}
        </button>
      </div>
      <div class="settings-switch-list">
        <div class="settings-switch-item">
          <div class="settings-switch-item__copy">
            <strong>过程通知</strong>
            <span>长耗时任务执行期间按阶段推送进度摘要</span>
          </div>
          <label class="settings-switch"><input v-model="agentNotificationPreference.process_notifications_enabled" type="checkbox" /><span /></label>
        </div>
        <div class="settings-switch-item">
          <div class="settings-switch-item__copy">
            <strong>最终汇报</strong>
            <span>任务完成并整理好结论后推送最终结果</span>
          </div>
          <label class="settings-switch"><input v-model="agentNotificationPreference.final_reports_enabled" type="checkbox" /><span /></label>
        </div>
        <div class="settings-switch-item">
          <div class="settings-switch-item__copy">
            <strong>失败通知</strong>
            <span>任务发生异常中断时及时发送告警说明</span>
          </div>
          <label class="settings-switch"><input v-model="agentNotificationPreference.failure_notifications_enabled" type="checkbox" /><span /></label>
        </div>
        <div class="settings-switch-item">
          <div class="settings-switch-item__copy">
            <strong>恢复通知</strong>
            <span>故障自动恢复或重试成功后发送状态恢复提示</span>
          </div>
          <label class="settings-switch"><input v-model="agentNotificationPreference.recovery_notifications_enabled" type="checkbox" /><span /></label>
        </div>
      </div>
      <div v-if="resultMessage" class="settings-inline-alert settings-inline-alert--success">{{ resultMessage }}</div>
    </section>
  </div>

  <div v-else class="settings-section-stack">
    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">并发与每日配额</div>
          <div class="settings-panel__meta">{{ loading ? '加载中…' : '限制单用户后台并发规模与每日外部调用预算' }}</div>
        </div>
        <button class="settings-action-button settings-action-button--primary" type="button" :disabled="saving" @click="save">
          {{ saving ? '保存中…' : '保存策略' }}
        </button>
      </div>
      <div class="settings-quota-grid">
        <label class="settings-field">
          <span>最大并发任务 <small>(1–20)</small></span>
          <input v-model.number="agentNotificationPreference.max_concurrent_tasks" class="settings-input" type="number" min="1" max="20" />
        </label>
        <label class="settings-field">
          <span>最大排队任务 <small>(1–200)</small></span>
          <input v-model.number="agentNotificationPreference.max_queued_tasks" class="settings-input" type="number" min="1" max="200" />
        </label>
        <label class="settings-field">
          <span>低质量接管阈值 <small>(0.1–1.0)</small></span>
          <input v-model.number="agentNotificationPreference.quality_handoff_threshold" class="settings-input" type="number" min="0.1" max="1" step="0.05" />
        </label>
        <label class="settings-field">
          <span>每日任务配额 <small>(次/天)</small></span>
          <input v-model.number="agentNotificationPreference.daily_task_quota" class="settings-input" type="number" min="1" max="10000" />
        </label>
        <label class="settings-field">
          <span>每日外部访问 <small>(次/天)</small></span>
          <input v-model.number="agentNotificationPreference.daily_external_call_quota" class="settings-input" type="number" min="1" max="100000" />
        </label>
        <label class="settings-field">
          <span>每日能力调用 <small>(次/天)</small></span>
          <input v-model.number="agentNotificationPreference.daily_capability_call_quota" class="settings-input" type="number" min="1" max="100000" />
        </label>
      </div>
      <div v-if="resultMessage" class="settings-inline-alert settings-inline-alert--success">{{ resultMessage }}</div>
    </section>

    <details class="settings-panel settings-advanced-disclosure">
      <summary class="settings-advanced-disclosure__summary">
        <div>
          <div class="settings-panel__title">高级接管与能力策略</div>
          <div class="settings-panel__meta">配置自动恢复、异常人工接管以及精细化工具权限规则</div>
        </div>
        <ChevronDown class="settings-advanced-disclosure__chevron" aria-hidden="true" />
      </summary>
      <div class="settings-advanced-disclosure__body">
        <div class="settings-switch-list">
          <div class="settings-switch-item">
            <div class="settings-switch-item__copy">
              <strong>自动恢复</strong>
              <span>允许调度器在瞬态错误后自动重试任务</span>
            </div>
            <label class="settings-switch"><input v-model="agentNotificationPreference.auto_recovery_enabled" type="checkbox" /><span /></label>
          </div>
          <div class="settings-switch-item">
            <div class="settings-switch-item__copy">
              <strong>失败接管</strong>
              <span>连续执行失败时转由人工介入确认</span>
            </div>
            <label class="settings-switch"><input v-model="agentNotificationPreference.handoff_on_failure" type="checkbox" /><span /></label>
          </div>
          <div class="settings-switch-item">
            <div class="settings-switch-item__copy">
              <strong>权限接管</strong>
              <span>命中受限能力时暂停并请求授权确认</span>
            </div>
            <label class="settings-switch"><input v-model="agentNotificationPreference.handoff_on_permission" type="checkbox" /><span /></label>
          </div>
          <div class="settings-switch-item">
            <div class="settings-switch-item__copy">
              <strong>预算接管</strong>
              <span>达到工具或步数预算上限时转入接管提示</span>
            </div>
            <label class="settings-switch"><input v-model="agentNotificationPreference.handoff_on_budget" type="checkbox" /><span /></label>
          </div>
        </div>
        <label class="settings-field">
          <span>Capability 策略（每行一条 `capability=allow|confirm|reject`）</span>
          <textarea v-model="capabilityPolicyText" class="settings-textarea settings-mono" rows="5" placeholder="web.search=allow&#10;repo.*=reject" />
        </label>
      </div>
    </details>
  </div>
</template>
