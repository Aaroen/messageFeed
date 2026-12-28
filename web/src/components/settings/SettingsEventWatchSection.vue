<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ChevronDown, RefreshCw } from '@lucide/vue'
import {
  getAgentEventWatchSettings,
  updateAgentEventWatchSettings,
  type AgentEventWatchSettings,
} from '@/api/agent'
import { listAssistantModels, type AgentModel } from '@/api/agentModels'
import { formatAPIError } from '@/api/client'
import EventWatchRecordsList from '@/components/agent/EventWatchRecordsList.vue'

const settings = ref<AgentEventWatchSettings>({
  user_id: 0,
  enabled: true,
  mode: 'live',
  triage_threshold: 85,
  critical_threshold: 92,
  debounce_seconds: 240,
  freshness_hours: 24,
  daily_research_limit: 25,
  daily_push_limit: 10,
  cluster_cooldown_minutes: 210,
  allow_critical_break_quiet: true,
  allow_unverified_rumor_push: true,
  soft_tool_calls: 14,
  hard_tool_calls: 20,
  soft_duration_seconds: 210,
  hard_duration_seconds: 300,
  triage_model: '',
  research_model: '',
  verifier_model: '',
  target_channel: '',
  fallback_channel: '',
  watchlist_keywords: [],
  watchlist_source_ids: [],
  blocklist_keywords: [],
  blocklist_source_ids: [],
  today_research_count: 0,
  today_push_count: 0,
})

const watchlistText = ref('')
const blocklistText = ref('')
const models = ref<AgentModel[]>([])
const recordsRef = ref<{ refresh?: () => Promise<void> } | null>(null)
const loading = ref(false)
const saving = ref(false)
const message = ref('')
const errorMessage = ref('')

function splitKeywords(text: string): string[] {
  return text
    .split(/[,，\n]+/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function modelValueKey(m: AgentModel): string {
  return `${m.config_id}:${m.model}`
}

async function refresh() {
  loading.value = true
  errorMessage.value = ''
  try {
    const [cfg, modelList] = await Promise.all([
      getAgentEventWatchSettings(),
      listAssistantModels(false).catch(() => []),
    ])
    settings.value = cfg
    watchlistText.value = (cfg.watchlist_keywords ?? []).join(', ')
    blocklistText.value = (cfg.blocklist_keywords ?? []).join(', ')
    models.value = modelList
    await recordsRef.value?.refresh?.()
  } catch (error) {
    errorMessage.value = formatAPIError(error)
  } finally {
    loading.value = false
  }
}

async function save() {
  if (saving.value) return
  saving.value = true
  message.value = ''
  errorMessage.value = ''
  try {
    const updated = await updateAgentEventWatchSettings({
      ...settings.value,
      watchlist_keywords: splitKeywords(watchlistText.value),
      blocklist_keywords: splitKeywords(blocklistText.value),
    })
    settings.value = updated
    watchlistText.value = (updated.watchlist_keywords ?? []).join(', ')
    blocklistText.value = (updated.blocklist_keywords ?? []).join(', ')
    message.value = '主动研究配置已保存'
  } catch (error) {
    errorMessage.value = formatAPIError(error)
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
        <div class="settings-panel__title">主动研究配置</div>
        <div class="settings-panel__meta">
          新订阅事件经防抖聚类 → 轻量初筛 → 隔离深度核实（软/硬防循环护栏）→ 独立单向终审 → 按推送路由直推与主会话留痕。
          今日已用：研究 {{ settings.today_research_count }}/{{ settings.daily_research_limit }} · 推送 {{ settings.today_push_count }}/{{ settings.daily_push_limit }}
        </div>
      </div>
      <div class="settings-panel__actions">
        <button class="settings-action-button" type="button" aria-label="刷新主动研究配置" :disabled="loading" @click="refresh">
          <RefreshCw :class="{ 'is-spinning': loading }" aria-hidden="true" />
        </button>
        <button class="settings-action-button settings-action-button--primary" type="button" :disabled="saving" @click="save">
          {{ saving ? '保存中…' : '保存' }}
        </button>
      </div>
    </div>

    <div class="settings-switch-list">
      <div class="settings-switch-item">
        <div class="settings-switch-item__copy">
          <strong>启用事件边缘监测</strong>
          <span>仅对新入库且 24 小时内的事件聚类研判，自动跳过新源首次抓取历史文章</span>
        </div>
        <label class="settings-switch"><input v-model="settings.enabled" type="checkbox" /><span /></label>
      </div>
      <div class="settings-switch-item ew-mode-item">
        <div class="settings-switch-item__copy">
          <strong>运行模式</strong>
          <span>自动推送按配置渠道（默认继承全局）即时发送；影子观察仅打分研判落库不发消息</span>
        </div>
        <div class="settings-segments" role="group" aria-label="主动研究运行模式" data-horizontal-scroll>
          <button type="button" :aria-pressed="settings.mode === 'live'" @click="settings.mode = 'live'">自动推送</button>
          <button type="button" :aria-pressed="settings.mode === 'shadow'" @click="settings.mode = 'shadow'">影子观察</button>
        </div>
      </div>
      <div class="settings-switch-item">
        <div class="settings-switch-item__copy">
          <strong>极端一手突发突破静默时段</strong>
          <span>开启静默时段时，常规事件顺延到结束汇总；一手官方确认的极端突发允许立即推送</span>
        </div>
        <label class="settings-switch"><input v-model="settings.allow_critical_break_quiet" type="checkbox" /><span /></label>
      </div>
      <div class="settings-switch-item">
        <div class="settings-switch-item__copy">
          <strong>允许高热度未证实传闻先行快报</strong>
          <span>先行推送并标注 ⚠️ 尚未获一手证实，自动挂入复查队列，实锤或辟谣时补发后续卡片</span>
        </div>
        <label class="settings-switch"><input v-model="settings.allow_unverified_rumor_push" type="checkbox" /><span /></label>
      </div>
    </div>

    <div class="settings-quota-grid">
      <label class="settings-field">
        <span>初筛阈值 (0-100)</span>
        <input v-model.number="settings.triage_threshold" class="settings-input" type="number" min="0" max="100" />
      </label>
      <label class="settings-field">
        <span>极端突发阈值 (0-100)</span>
        <input v-model.number="settings.critical_threshold" class="settings-input" type="number" min="0" max="100" />
      </label>
      <label class="settings-field">
        <span>每日研究上限</span>
        <input v-model.number="settings.daily_research_limit" class="settings-input" type="number" min="0" max="200" />
      </label>
      <label class="settings-field">
        <span>每日突发推送上限</span>
        <input v-model.number="settings.daily_push_limit" class="settings-input" type="number" min="0" max="100" />
      </label>
      <label class="settings-field">
        <span>突发事件推送渠道</span>
        <select v-model="settings.target_channel" class="settings-input">
          <option value="">跟随全局默认推送渠道</option>
          <option value="slack">仅推 Slack</option>
          <option value="wechat_ilink">仅推个人微信 (iLink)</option>
          <option value="auto">自动选择可用渠道</option>
        </select>
      </label>
      <label class="settings-field">
        <span>事件推送兜底策略</span>
        <select v-model="settings.fallback_channel" class="settings-input">
          <option value="">跟随全局兜底策略</option>
          <option value="none">不自动兜底</option>
          <option value="slack">异常时回退 Slack</option>
          <option value="wechat_ilink">异常时回退个人微信</option>
        </select>
      </label>
      <label class="settings-field">
        <span>软工具上限（强制收口）</span>
        <input v-model.number="settings.soft_tool_calls" class="settings-input" type="number" min="1" max="60" />
      </label>
      <label class="settings-field">
        <span>软时长上限（秒）</span>
        <input v-model.number="settings.soft_duration_seconds" class="settings-input" type="number" min="30" max="600" />
      </label>
    </div>

    <div class="settings-quota-grid">
      <label class="settings-field">
        <span>初筛快模型（留空=默认）</span>
        <input v-model="settings.triage_model" class="settings-input" list="event-watch-models" placeholder="留空跟随默认模型" />
      </label>
      <label class="settings-field">
        <span>深度研究主力模型（留空=默认）</span>
        <input v-model="settings.research_model" class="settings-input" list="event-watch-models" placeholder="留空跟随默认模型" />
      </label>
      <label class="settings-field">
        <span>独立终审 Critic 模型（留空=默认）</span>
        <input v-model="settings.verifier_model" class="settings-input" list="event-watch-models" placeholder="留空跟随默认模型" />
      </label>
      <datalist id="event-watch-models">
        <option v-for="m in models" :key="modelValueKey(m)" :value="modelValueKey(m)">
          {{ m.provider_name }} / {{ m.display_name || m.model }}
        </option>
      </datalist>
    </div>

    <div class="settings-form-grid settings-form-grid--split">
      <label class="settings-field">
        <span>必盯关键词（逗号分隔，命中加权）</span>
        <input v-model="watchlistText" class="settings-input" type="text" placeholder="例如：NVDA, Claude, 出口管制" />
      </label>
      <label class="settings-field">
        <span>屏蔽关键词（逗号分隔，直接跳过）</span>
        <input v-model="blocklistText" class="settings-input" type="text" placeholder="例如：招聘, 广告, 优惠券" />
      </label>
    </div>

    <div v-if="message" class="settings-inline-alert settings-inline-alert--success">{{ message }}</div>
    <div v-if="errorMessage" class="settings-inline-alert settings-inline-alert--error">{{ errorMessage }}</div>

    <details class="settings-advanced-disclosure ew-disclosure">
      <summary class="settings-advanced-disclosure__summary">
        <div>
          <div class="settings-panel__title">近期事件核实记录</div>
        </div>
        <ChevronDown class="settings-advanced-disclosure__chevron" aria-hidden="true" />
      </summary>
      <div class="settings-advanced-disclosure__body">
        <EventWatchRecordsList
          ref="recordsRef"
          :limit="25"
          @message="message = $event"
          @error="errorMessage = $event"
        />
      </div>
    </details>
  </section>
</template>

<style scoped>
.ew-disclosure {
  padding-top: 4px;
  border-top: 1px solid var(--mf-border);
}

@media (max-width: 640px) {
  .ew-mode-item {
    flex-direction: column;
    align-items: flex-start;
    gap: 10px;
  }
}
</style>
