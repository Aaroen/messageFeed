<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { ChevronDown, Eraser, Globe } from '@lucide/vue'
import {
  createAgentProactiveRule,
  deleteAgentProactiveRule,
  getAgentNotificationPreference,
  listAgentProactiveRules,
  runAgentProactiveRuleNow,
  updateAgentNotificationPreference,
  updateAgentProactiveRule,
  type AgentNotificationPreference,
  type AgentProactiveRule,
  type AgentProactiveRun,
} from '@/api/agent'
import { formatAPIError } from '@/api/client'
import SettingsEventWatchSection from '@/components/settings/SettingsEventWatchSection.vue'
import { readSourceTimelinePreloadSetting, updateSourceTimelinePreloadSetting } from '@/composables/useReaderSettingsSync'
import { useAssistantStore } from '@/stores/assistant'

const props = withDefaults(defineProps<{ mode?: 'reading' | 'agent' }>(), { mode: 'reading' })

const assistant = useAssistantStore()
const primarySessionID = ref(0)
const eventWatchRef = ref<{ refresh?: () => Promise<void> | void } | null>(null)
const confirmClearContext = ref(false)
const clearingContext = ref(false)
const contextMessage = ref('')

const webSearchModes = [
  { value: 'auto' as const, label: '自动' },
  { value: 'on' as const, label: '强制开启' },
  { value: 'off' as const, label: '仅站内' },
]

async function loadPrimarySession() {
  try {
    if (!assistant.sessions.length) await assistant.loadSessions()
    primarySessionID.value = assistant.sessions.find((session) => session.is_primary)?.id || 0
  } catch (error) {
    contextMessage.value = formatAPIError(error)
  }
}

async function clearPrimaryContext() {
  if (!primarySessionID.value || clearingContext.value) return
  clearingContext.value = true
  contextMessage.value = ''
  try {
    await assistant.clearContext(primarySessionID.value)
    contextMessage.value = '主会话上下文已清空，聊天记录保留'
  } catch (error) {
    contextMessage.value = formatAPIError(error)
  } finally {
    clearingContext.value = false
    confirmClearContext.value = false
  }
}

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
  quiet_hours_enabled: false,
  quiet_hours_start: '23:00',
  quiet_hours_end: '08:00',
  quiet_hours_timezone: 'Asia/Shanghai',
  default_push_channel: 'auto',
  fallback_push_channel: 'none',
})
const capabilityPolicyText = ref('')
const loading = ref(false)
const saving = ref(false)
const resultMessage = ref('')

const proactiveRules = ref<AgentProactiveRule[]>([])
const proactiveRuns = ref<AgentProactiveRun[]>([])
const proactiveBusy = ref(false)
const proactiveMessage = ref('')
const proactiveError = ref('')
const newRuleForm = ref({
  preset: 'daily_digest' as 'daily_digest' | 'topic_watch',
  name: '每日精选日报',
  trigger_kind: 'schedule' as 'schedule' | 'event',
  schedule_cron: '0 8 * * *',
  timezone: 'Asia/Shanghai',
  target_channel: '',
  keywordsText: '',
  prompt_template: '',
  cooldown_minutes: 60,
})

function applyRulePreset(preset: 'daily_digest' | 'topic_watch') {
  newRuleForm.value.preset = preset
  if (preset === 'daily_digest') {
    newRuleForm.value.name = '每日精选日报'
    newRuleForm.value.trigger_kind = 'schedule'
    newRuleForm.value.schedule_cron = '0 8 * * *'
    newRuleForm.value.keywordsText = ''
  } else {
    newRuleForm.value.name = '重点主题盯盘'
    newRuleForm.value.trigger_kind = 'schedule'
    newRuleForm.value.schedule_cron = 'every:2h'
  }
}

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
    if (props.mode === 'reading') {
      const [pref, proactive] = await Promise.all([
        getAgentNotificationPreference(),
        listAgentProactiveRules().catch(() => ({ rules: [], recent_runs: [] })),
      ])
      agentNotificationPreference.value = pref
      capabilityPolicyText.value = formatCapabilityPolicy(pref.capability_policy)
      proactiveRules.value = proactive.rules ?? []
      proactiveRuns.value = proactive.recent_runs ?? []
    } else {
      const [pref] = await Promise.all([
        getAgentNotificationPreference(),
        eventWatchRef.value?.refresh?.(),
      ])
      agentNotificationPreference.value = pref
      capabilityPolicyText.value = formatCapabilityPolicy(pref.capability_policy)
    }
  } catch (error) {
    resultMessage.value = formatAPIError(error)
  } finally {
    loading.value = false
  }
}

async function createProactiveRule() {
  if (proactiveBusy.value || !newRuleForm.value.name.trim()) return
  proactiveBusy.value = true
  proactiveError.value = ''
  proactiveMessage.value = ''
  try {
    const keywords = newRuleForm.value.keywordsText
      .split(/[,，\s]+/)
      .map((item) => item.trim())
      .filter(Boolean)
    const ruleType = newRuleForm.value.preset
    await createAgentProactiveRule({
      name: newRuleForm.value.name.trim(),
      rule_type: ruleType,
      trigger_kind: newRuleForm.value.trigger_kind,
      skill_name: ruleType === 'daily_digest' ? 'daily-digest' : 'proactive-watch',
      schedule_cron: newRuleForm.value.trigger_kind === 'schedule' ? newRuleForm.value.schedule_cron.trim() : '',
      timezone: newRuleForm.value.timezone,
      target_channel: newRuleForm.value.target_channel.trim(),
      keywords,
      prompt_template: newRuleForm.value.prompt_template.trim(),
      cooldown_minutes: newRuleForm.value.cooldown_minutes,
    })
    proactiveMessage.value = '主动推送规则已创建'
    const listed = await listAgentProactiveRules()
    proactiveRules.value = listed.rules ?? []
    proactiveRuns.value = listed.recent_runs ?? []
  } catch (error) {
    proactiveError.value = formatAPIError(error)
  } finally {
    proactiveBusy.value = false
  }
}

async function toggleProactiveRule(rule: AgentProactiveRule) {
  if (proactiveBusy.value) return
  proactiveBusy.value = true
  proactiveError.value = ''
  try {
    const updated = await updateAgentProactiveRule(rule.id, { enabled: !rule.enabled })
    proactiveRules.value = proactiveRules.value.map((item) => (item.id === updated.id ? updated : item))
  } catch (error) {
    proactiveError.value = formatAPIError(error)
  } finally {
    proactiveBusy.value = false
  }
}

async function triggerProactiveRuleNow(rule: AgentProactiveRule) {
  if (proactiveBusy.value) return
  proactiveBusy.value = true
  proactiveError.value = ''
  proactiveMessage.value = ''
  try {
    const run = await runAgentProactiveRuleNow(rule.id)
    proactiveMessage.value = `「${rule.name}」执行完成：${run.status}${run.summary ? `（${run.summary.slice(0, 60)}）` : ''}`
    const listed = await listAgentProactiveRules()
    proactiveRules.value = listed.rules ?? []
    proactiveRuns.value = listed.recent_runs ?? []
  } catch (error) {
    proactiveError.value = formatAPIError(error)
  } finally {
    proactiveBusy.value = false
  }
}

async function removeProactiveRule(rule: AgentProactiveRule) {
  if (proactiveBusy.value) return
  proactiveBusy.value = true
  proactiveError.value = ''
  try {
    await deleteAgentProactiveRule(rule.id)
    proactiveRules.value = proactiveRules.value.filter((item) => item.id !== rule.id)
  } catch (error) {
    proactiveError.value = formatAPIError(error)
  } finally {
    proactiveBusy.value = false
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

watch(() => props.mode, (mode) => {
  if (mode === 'agent') void loadPrimarySession()
}, { immediate: true })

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
        <div class="settings-switch-item">
          <div class="settings-switch-item__copy">
            <strong>静默时段（免打扰）</strong>
            <span>默认关闭；开启后在该时段内不发送定时与主动提醒，自动顺延到结束时间</span>
          </div>
          <label class="settings-switch"><input v-model="agentNotificationPreference.quiet_hours_enabled" type="checkbox" /><span /></label>
        </div>
      </div>
      <div class="settings-quota-grid pref-section-gap">
        <label class="settings-field">
          <span>全局默认主动推送渠道</span>
          <select v-model="agentNotificationPreference.default_push_channel" class="settings-input">
            <option value="auto">自动选择（优先已就绪的 Slack，其次个人微信）</option>
            <option value="slack">Slack（全站统一推送到 Slack）</option>
            <option value="wechat_ilink">个人微信 (iLink)</option>
          </select>
        </label>
        <label class="settings-field">
          <span>主渠道异常时兜底策略</span>
          <select v-model="agentNotificationPreference.fallback_push_channel" class="settings-input">
            <option value="none">不自动兜底（保持延迟队列，避免串渠道）</option>
            <option value="slack">异常时自动回退到 Slack</option>
            <option value="wechat_ilink">异常时自动回退到个人微信</option>
          </select>
        </label>
      </div>
      <div v-if="agentNotificationPreference.quiet_hours_enabled" class="settings-quota-grid pref-section-gap">
        <label class="settings-field">
          <span>开始时间 (HH:MM)</span>
          <input v-model="agentNotificationPreference.quiet_hours_start" class="settings-input" type="text" placeholder="23:00" />
        </label>
        <label class="settings-field">
          <span>结束时间 (HH:MM)</span>
          <input v-model="agentNotificationPreference.quiet_hours_end" class="settings-input" type="text" placeholder="08:00" />
        </label>
        <label class="settings-field">
          <span>时区</span>
          <select v-model="agentNotificationPreference.quiet_hours_timezone" class="settings-input">
            <option value="Asia/Shanghai">Asia/Shanghai (UTC+8)</option>
            <option value="Asia/Tokyo">Asia/Tokyo (UTC+9)</option>
            <option value="UTC">UTC</option>
            <option value="America/Los_Angeles">America/Los_Angeles</option>
          </select>
        </label>
      </div>
      <div v-if="resultMessage" class="settings-inline-alert settings-inline-alert--success">{{ resultMessage }}</div>
    </section>

    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">主动定时与规则推送（微信 / Slack）</div>
          <div class="settings-panel__meta">配置每日早晚报与主题巡检，命中高价值动态时推送到目标渠道并同步记入网页主会话</div>
        </div>
        <button class="settings-action-button settings-action-button--primary" type="button" :disabled="proactiveBusy || !newRuleForm.name.trim()" @click="createProactiveRule">
          {{ proactiveBusy ? '处理中…' : '创建规则' }}
        </button>
      </div>
      <div class="settings-quota-grid">
        <label class="settings-field">
          <span>技能模板</span>
          <select :value="newRuleForm.preset" class="settings-input" @change="applyRulePreset(($event.target as HTMLSelectElement).value as 'daily_digest' | 'topic_watch')">
            <option value="daily_digest">每日精选日报 (daily-digest)</option>
            <option value="topic_watch">主题主动巡检 (proactive-watch)</option>
          </select>
        </label>
        <label class="settings-field">
          <span>规则名称</span>
          <input v-model="newRuleForm.name" class="settings-input" type="text" placeholder="每日精选日报" />
        </label>
        <label class="settings-field">
          <span>触发方式</span>
          <select v-model="newRuleForm.trigger_kind" class="settings-input">
            <option value="schedule">定时调度 (schedule)</option>
            <option value="event">关键词事件 (event)</option>
          </select>
        </label>
        <label v-if="newRuleForm.trigger_kind === 'schedule'" class="settings-field">
          <span>Cron 或间隔（如 0 8 * * * / every:2h）</span>
          <input v-model="newRuleForm.schedule_cron" class="settings-input" type="text" placeholder="0 8 * * *" />
        </label>
        <label v-else class="settings-field">
          <span>监控关键词（逗号或空格分隔）</span>
          <input v-model="newRuleForm.keywordsText" class="settings-input" type="text" placeholder="OpenAI, Claude, DeepSeek" />
        </label>
        <label class="settings-field">
          <span>时区</span>
          <select v-model="newRuleForm.timezone" class="settings-input">
            <option value="Asia/Shanghai">Asia/Shanghai (UTC+8)</option>
            <option value="Asia/Tokyo">Asia/Tokyo (UTC+9)</option>
            <option value="UTC">UTC</option>
          </select>
        </label>
        <label class="settings-field">
          <span>推送渠道</span>
          <select v-model="newRuleForm.target_channel" class="settings-input">
            <option value="">跟随全局默认渠道</option>
            <option value="slack">Slack</option>
            <option value="wechat_ilink">个人微信 (iLink)</option>
          </select>
        </label>
        <label class="settings-field">
          <span>补充说明（可选）</span>
          <input v-model="newRuleForm.prompt_template" class="settings-input" type="text" placeholder="例如：重点突出开源模型发布与工程实践" />
        </label>
      </div>
      <div v-if="proactiveMessage" class="settings-inline-alert settings-inline-alert--success">{{ proactiveMessage }}</div>
      <div v-if="proactiveError" class="settings-inline-alert settings-inline-alert--error">{{ proactiveError }}</div>

      <div v-if="proactiveRules.length > 0" class="settings-switch-list pref-section-gap">
        <div v-for="rule in proactiveRules" :key="rule.id" class="settings-switch-item proactive-rule-item">
          <div class="settings-switch-item__copy">
            <strong>{{ rule.name }} <small>({{ rule.skill_name }} · {{ rule.trigger_kind === 'event' ? `关键词: ${rule.keywords.join(', ')}` : rule.schedule_cron }})</small></strong>
            <span>渠道：{{ rule.target_channel || '跟随全局默认' }} · 状态：{{ rule.last_status || (rule.enabled ? '等待触发' : '已暂停') }}<template v-if="rule.next_run_at"> · 下次：{{ rule.next_run_at }}</template></span>
          </div>
          <div class="proactive-rule-actions">
            <button class="settings-action-button" type="button" :disabled="proactiveBusy" @click="triggerProactiveRuleNow(rule)">立即运行</button>
            <button class="settings-action-button settings-action-button--danger" type="button" :disabled="proactiveBusy" @click="removeProactiveRule(rule)">删除</button>
            <label class="settings-switch"><input :checked="rule.enabled" type="checkbox" :disabled="proactiveBusy" @change="toggleProactiveRule(rule)" /><span /></label>
          </div>
        </div>
      </div>

      <details v-if="proactiveRuns.length > 0" class="settings-advanced-disclosure pref-section-gap">
        <summary class="settings-advanced-disclosure__summary">
          <div>
            <div class="settings-panel__title">最近主动推送记录 ({{ proactiveRuns.length }})</div>
          </div>
          <ChevronDown class="settings-advanced-disclosure__chevron" aria-hidden="true" />
        </summary>
        <div class="settings-advanced-disclosure__body">
          <div v-for="run in proactiveRuns.slice(0, 8)" :key="run.id" class="proactive-run-row">
            <strong>#{{ run.rule_id }}</strong> · {{ run.status }} <span v-if="run.slack_channel">→ Slack {{ run.slack_channel }}</span>
            <span v-if="run.summary"> · {{ run.summary.slice(0, 120) }}</span>
          </div>
        </div>
      </details>
    </section>
  </div>

  <div v-else class="settings-section-stack">
    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">对话偏好与主会话</div>
          <div class="settings-panel__meta">助理发消息时的默认联网能力，以及主会话的模型上下文重置</div>
        </div>
      </div>
      <div class="settings-switch-list">
        <div class="settings-switch-item settings-chat-preference">
          <div class="settings-switch-item__copy">
            <strong><Globe aria-hidden="true" />默认联网能力</strong>
            <span>选择后立即生效，助理发消息时按此策略执行联网</span>
          </div>
          <div class="settings-segments" role="group" aria-label="默认联网能力" data-horizontal-scroll>
            <button v-for="mode in webSearchModes" :key="mode.value" type="button" :aria-pressed="assistant.webSearchMode === mode.value" @click="assistant.setWebSearchMode(mode.value)">{{ mode.label }}</button>
          </div>
        </div>
        <div class="settings-switch-item settings-chat-preference">
          <div class="settings-switch-item__copy">
            <strong><Eraser aria-hidden="true" />主会话上下文</strong>
            <span>清空模型携带的历史上下文，主会话聊天记录保留</span>
          </div>
          <div class="settings-chat-actions">
            <template v-if="confirmClearContext">
              <button class="settings-action-button" type="button" @click="confirmClearContext = false">取消</button>
              <button class="settings-action-button settings-action-button--danger" type="button" :disabled="clearingContext" @click="clearPrimaryContext">{{ clearingContext ? '清空中…' : '确认清空' }}</button>
            </template>
            <button v-else class="settings-action-button" type="button" :disabled="!primarySessionID || clearingContext" @click="confirmClearContext = true">清空主会话上下文</button>
          </div>
        </div>
      </div>
      <div v-if="contextMessage" class="settings-inline-alert settings-inline-alert--success">{{ contextMessage }}</div>
    </section>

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

    <SettingsEventWatchSection ref="eventWatchRef" />
  </div>
</template>

<style scoped>
.pref-section-gap { margin-top: 4px; }
.settings-switch-item__copy strong { display: inline-flex; align-items: center; gap: 5px; flex-wrap: wrap; }
.settings-switch-item__copy strong svg { width: 13px; height: 13px; color: var(--mf-text-muted); }
.settings-chat-actions { display: flex; flex: none; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
.proactive-rule-actions { display: flex; align-items: center; flex: none; flex-wrap: wrap; gap: 8px; }
.proactive-run-row { font-size: 13px; line-height: 1.5; padding: 4px 0; color: var(--mf-text); overflow-wrap: anywhere; }

@media (max-width: 640px) {
  .settings-chat-preference,
  .proactive-rule-item {
    flex-direction: column;
    align-items: stretch;
    gap: 10px;
  }

  .settings-chat-actions,
  .proactive-rule-actions {
    justify-content: flex-start;
  }

  .settings-segments {
    align-self: flex-start;
  }
}
</style>
