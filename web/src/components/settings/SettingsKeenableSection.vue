<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { formatAPIError } from '@/api/client'
import {
  getKeenableSettings,
  updateKeenableSettings,
  type KeenableSettingsStatus,
  type KeenableSettingsUpdateInput,
  type KeenableTodayUsage,
} from '@/api/keenable'
import { formatTime } from './settingsFormat'

const emit = defineEmits<{
  error: [message: string]
}>()

const status = ref<KeenableSettingsStatus | null>(null)
const loading = ref(false)
const saving = ref(false)
const clearing = ref(false)
const sectionError = ref('')
const sectionMessage = ref('')
const apiKey = ref('')
// 用户手动操作过总开关后，不再被输入 Key 的自动开启逻辑覆盖。
const enabledTouched = ref(false)

const form = ref({
  enabled: false,
  rpsLimit: 2,
  dailyCallLimit: 100,
  enrichmentEnabled: false,
  enrichmentDailyLimit: 30,
  discoveryEnabled: false,
  discoveryKeywordsText: '',
  discoveryIntervalMinutes: 120,
  discoveryMaxResults: 5,
})

const emptyUsage: KeenableTodayUsage = {
  usage_date: '',
  total_calls: 0,
  search_calls: 0,
  fetch_calls: 0,
  enrichment_calls: 0,
  discovery_calls: 0,
  agent_calls: 0,
  credits_spent: 0,
}

const hasAPIKey = computed(() => Boolean(status.value?.has_api_key || status.value?.configured))
const maskedKey = computed(() => status.value?.api_key_hint?.trim() || '****')
const keyStatusLabel = computed(() => (hasAPIKey.value ? `已配置（${maskedKey.value}）` : '未配置'))
const usage = computed(() => status.value?.today_usage ?? emptyUsage)
const creditsLabel = computed(() => {
  const value = status.value?.credits_remaining
  if (value === null || value === undefined) return '未知'
  return Number.isFinite(value) ? value.toFixed(2) : String(value)
})
const creditsUpdatedLabel = computed(() => (status.value?.credits_updated_at ? formatTime(status.value.credits_updated_at) : '暂无记录'))
const lastDiscoveryLabel = computed(() => (status.value?.last_discovery_at ? formatTime(status.value.last_discovery_at) : '尚未执行'))
const backoffActive = computed(() => {
  const until = status.value?.backoff_until
  if (!until) return false
  const timestamp = Date.parse(until)
  return Number.isFinite(timestamp) && timestamp > Date.now()
})
const statusLabel = computed(() => {
  if (loading.value && !status.value) return '加载中'
  if (!status.value) return '暂不可用'
  if (!hasAPIKey.value) return '未配置（自动禁用）'
  if (!status.value.enabled) return '已配置（未启用）'
  if (backoffActive.value) return '退避中'
  if (status.value.credits_remaining !== null && status.value.credits_remaining !== undefined && status.value.credits_remaining <= 0) return '额度已用完'
  return '运行中'
})
const errorSummary = computed(() => {
  if (!status.value) return '暂无状态'
  if (backoffActive.value && status.value.backoff_until) {
    return `失败退避中，至 ${formatTime(status.value.backoff_until)}（连续失败 ${status.value.consecutive_failures} 次）`
  }
  if (status.value.last_error?.trim()) {
    return `最近错误：${status.value.last_error}`
  }
  return '运行正常，无失败退避'
})

function applyStatus(next: KeenableSettingsStatus) {
  status.value = next
  enabledTouched.value = false
  form.value = {
    enabled: next.enabled,
    rpsLimit: next.rps_limit ?? 2,
    dailyCallLimit: next.daily_call_limit ?? 100,
    enrichmentEnabled: next.enrichment_enabled,
    enrichmentDailyLimit: next.enrichment_daily_limit ?? 30,
    discoveryEnabled: next.discovery_enabled,
    discoveryKeywordsText: (next.discovery_keywords ?? []).join('\n'),
    discoveryIntervalMinutes: next.discovery_interval_minutes ?? 120,
    discoveryMaxResults: next.discovery_max_results ?? 5,
  }
  apiKey.value = ''
}

// 首次填写 Key 时默认开启总开关，用户手动关闭后保持用户选择。
watch(apiKey, (value) => {
  if (!enabledTouched.value && value.trim()) {
    form.value.enabled = true
  }
})

function onEnabledToggle() {
  enabledTouched.value = true
}

function parseKeywords(raw: string) {
  const seen = new Set<string>()
  const result: string[] = []
  for (const part of raw.split(/[\n,，]+/)) {
    const trimmed = part.trim()
    if (!trimmed) continue
    const key = trimmed.toLowerCase()
    if (seen.has(key)) continue
    seen.add(key)
    result.push(trimmed)
  }
  return result
}

function validateForm() {
  const rps = Number(form.value.rpsLimit)
  if (!Number.isInteger(rps) || rps < 1 || rps > 5) return 'RPS 上限必须为 1 到 5 的整数'
  const daily = Number(form.value.dailyCallLimit)
  if (!Number.isInteger(daily) || daily < 1 || daily > 1000000) return '每日调用上限必须为 1 到 1000000 的整数'
  const enrichment = Number(form.value.enrichmentDailyLimit)
  if (!Number.isInteger(enrichment) || enrichment < 0 || enrichment > 1000000) return '正文补全每日上限必须为 0 到 1000000 的整数'
  const interval = Number(form.value.discoveryIntervalMinutes)
  if (!Number.isInteger(interval) || interval < 1 || interval > 525600) return '主动发现间隔必须为大于 0 的整数分钟'
  const maxResults = Number(form.value.discoveryMaxResults)
  if (!Number.isInteger(maxResults) || maxResults < 1 || maxResults > 50) return '主动发现单次条数必须为 1 到 50 的整数'
  if (parseKeywords(form.value.discoveryKeywordsText).length > 50) return '主动发现关键词最多 50 个'
  return ''
}

async function refresh() {
  loading.value = true
  sectionError.value = ''
  try {
    applyStatus(await getKeenableSettings())
  } catch (error) {
    sectionError.value = formatAPIError(error)
    emit('error', sectionError.value)
  } finally {
    loading.value = false
  }
}

async function saveSettings() {
  if (saving.value) return
  sectionError.value = ''
  sectionMessage.value = ''
  const validationError = validateForm()
  if (validationError) {
    sectionError.value = validationError
    return
  }
  const newAPIKey = apiKey.value.trim()
  const payload: KeenableSettingsUpdateInput = {
    enabled: form.value.enabled,
    daily_call_limit: Number(form.value.dailyCallLimit),
    rps_limit: Number(form.value.rpsLimit),
    enrichment_enabled: form.value.enrichmentEnabled,
    enrichment_daily_limit: Number(form.value.enrichmentDailyLimit),
    discovery_enabled: form.value.discoveryEnabled,
    discovery_keywords: parseKeywords(form.value.discoveryKeywordsText),
    discovery_interval_minutes: Number(form.value.discoveryIntervalMinutes),
    discovery_max_results: Number(form.value.discoveryMaxResults),
  }
  if (newAPIKey) payload.api_key = newAPIKey
  saving.value = true
  try {
    const saved = await updateKeenableSettings(payload)
    applyStatus(saved)
    if (newAPIKey) {
      sectionMessage.value = saved.enabled ? 'Keenable 设置与 API Key 已保存并启用' : 'Keenable 设置与 API Key 已保存（当前未启用）'
    } else {
      sectionMessage.value = saved.enabled ? 'Keenable 设置已保存并启用' : 'Keenable 设置已保存（当前未启用）'
    }
  } catch (error) {
    sectionError.value = formatAPIError(error)
    emit('error', sectionError.value)
  } finally {
    saving.value = false
  }
}

async function clearKey() {
  if (clearing.value) return
  sectionError.value = ''
  sectionMessage.value = ''
  clearing.value = true
  try {
    applyStatus(await updateKeenableSettings({ clear_api_key: true }))
    sectionMessage.value = 'API Key 已清除，Keenable 功能已自动禁用'
  } catch (error) {
    sectionError.value = formatAPIError(error)
    emit('error', sectionError.value)
  } finally {
    clearing.value = false
  }
}

onMounted(() => {
  void refresh()
})

defineExpose({ refresh })
</script>

<template>
  <div class="settings-section-stack keenable-settings">
    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <h2 id="keenable-settings-heading" class="settings-panel__title">Keenable 搜索与正文补全</h2>
          <div class="settings-panel__meta" role="status">
            {{ loading && !status ? '正在读取配置' : `${keyStatusLabel} · ${statusLabel}` }}
          </div>
        </div>
      </div>

      <p class="settings-panel__meta">
        API Key 使用服务端 AES-256-GCM 加密保存，页面仅显示掩码且永不回显明文；未配置 Key 时 Keenable 自动禁用，不影响其他功能。超出每日上限、余额为 0、鉴权失败或遇到 429/5xx 时仅暂停当前用户的 Keenable 调用并进入退避，其他用户不受影响。
      </p>

      <div v-if="status && !status.can_save" class="settings-inline-alert settings-inline-alert--warning" role="alert">
        服务端尚未配置加密密钥，当前无法保存 Keenable 设置；请先配置服务端加密密钥。
      </div>

      <form class="settings-form-grid" method="put" action="/api/v1/keenable/settings" aria-labelledby="keenable-settings-heading" @submit.prevent="saveSettings">
        <label class="settings-field" for="keenable-api-key">
          <span>API Key</span>
          <input
            id="keenable-api-key"
            v-model.trim="apiKey"
            class="settings-input"
            name="api_key"
            type="password"
            autocomplete="off"
            maxlength="512"
            :placeholder="hasAPIKey ? '输入新的 API Key 以替换现有 Key' : '请输入 Keenable API Key'"
          />
          <span class="settings-panel__meta">当前状态：{{ hasAPIKey ? `已配置（${maskedKey}）` : '未配置' }}，保存后输入框会自动清空。</span>
        </label>

        <div class="settings-switch-list">
          <div class="settings-switch-item">
            <div class="settings-switch-item__copy">
              <strong>启用 Keenable</strong>
              <span>关闭后当前用户无法调用 Keenable 搜索、正文抓取、正文补全与主动发现</span>
            </div>
            <label class="settings-switch">
              <input id="keenable-enabled" v-model="form.enabled" type="checkbox" aria-label="启用 Keenable" @change="onEnabledToggle" />
              <span />
            </label>
          </div>
          <div class="settings-switch-item">
            <div class="settings-switch-item__copy">
              <strong>正文补全</strong>
              <span>为近期短正文条目抓取干净 Markdown 正文并回写本地条目</span>
            </div>
            <label class="settings-switch">
              <input id="keenable-enrichment-enabled" v-model="form.enrichmentEnabled" type="checkbox" aria-label="启用正文补全" />
              <span />
            </label>
          </div>
          <div class="settings-switch-item">
            <div class="settings-switch-item__copy">
              <strong>主动发现</strong>
              <span>按关键词定时搜索并写入当前用户专属的 Keenable 主动发现来源（默认关闭）</span>
            </div>
            <label class="settings-switch">
              <input id="keenable-discovery-enabled" v-model="form.discoveryEnabled" type="checkbox" aria-label="启用主动发现" />
              <span />
            </label>
          </div>
        </div>

        <div class="settings-quota-grid">
          <label class="settings-field" for="keenable-rps-limit">
            <span>RPS 上限（1-5）</span>
            <input id="keenable-rps-limit" v-model.number="form.rpsLimit" class="settings-input" name="rps_limit" type="number" min="1" max="5" step="1" />
          </label>
          <label class="settings-field" for="keenable-daily-call-limit">
            <span>每日总调用上限</span>
            <input id="keenable-daily-call-limit" v-model.number="form.dailyCallLimit" class="settings-input" name="daily_call_limit" type="number" min="1" max="1000000" step="1" />
          </label>
          <label class="settings-field" for="keenable-enrichment-daily-limit">
            <span>每日正文补全上限</span>
            <input id="keenable-enrichment-daily-limit" v-model.number="form.enrichmentDailyLimit" class="settings-input" name="enrichment_daily_limit" type="number" min="0" max="1000000" step="1" />
          </label>
        </div>

        <label class="settings-field" for="keenable-discovery-keywords">
          <span>主动发现关键词</span>
          <textarea
            id="keenable-discovery-keywords"
            v-model="form.discoveryKeywordsText"
            class="settings-textarea"
            name="discovery_keywords"
            rows="3"
            placeholder="每行一个关键词，或用逗号分隔，例如：AI, golang"
          />
          <span class="settings-panel__meta">关键词留空时主动发现直接跳过，不会产生额外调用；最多 50 个。</span>
        </label>

        <div class="settings-quota-grid">
          <label class="settings-field" for="keenable-discovery-interval">
            <span>主动发现间隔（分钟）</span>
            <input id="keenable-discovery-interval" v-model.number="form.discoveryIntervalMinutes" class="settings-input" name="discovery_interval_minutes" type="number" min="1" max="525600" step="1" />
          </label>
          <label class="settings-field" for="keenable-discovery-max-results">
            <span>主动发现单次条数（1-50）</span>
            <input id="keenable-discovery-max-results" v-model.number="form.discoveryMaxResults" class="settings-input" name="discovery_max_results" type="number" min="1" max="50" step="1" />
          </label>
        </div>

        <div class="settings-binding-row__actions">
          <button class="settings-action-button settings-action-button--primary" type="submit" :disabled="saving || clearing || status?.can_save === false">
            {{ saving ? '保存中…' : '保存设置' }}
          </button>
          <button
            class="settings-action-button settings-action-button--danger"
            type="button"
            data-testid="keenable-clear-key"
            :disabled="clearing || saving || !hasAPIKey || status?.can_save === false"
            @click="clearKey"
          >
            {{ clearing ? '清除中…' : '清除 Key' }}
          </button>
        </div>
      </form>

      <div v-if="sectionError" class="settings-inline-alert settings-inline-alert--error" role="alert">{{ sectionError }}</div>
      <div v-if="sectionMessage" class="settings-inline-alert settings-inline-alert--success" role="status">{{ sectionMessage }}</div>
    </section>

    <section class="settings-panel" aria-labelledby="keenable-usage-heading">
      <div class="settings-panel__header">
        <div>
          <h2 id="keenable-usage-heading" class="settings-panel__title">今日用量与运行状态</h2>
          <div class="settings-panel__meta">{{ status ? `统计日期 ${usage.usage_date || '今日'}` : '加载中' }}</div>
        </div>
      </div>

      <div class="settings-status-grid">
        <div class="settings-status-card">
          <div class="settings-status-card__top">
            <span class="settings-status-card__meta">今日已用 / 每日上限</span>
            <span
              class="settings-status-pill"
              :class="backoffActive ? '' : (status?.enabled && hasAPIKey ? 'settings-status-pill--ok' : 'settings-status-pill--neutral')"
            >
              {{ statusLabel }}
            </span>
          </div>
          <div class="settings-status-card__value">{{ usage.total_calls }} / {{ status?.daily_call_limit ?? 0 }}</div>
          <div class="settings-status-card__meta">
            搜索 {{ usage.search_calls }} · 抓取 {{ usage.fetch_calls }} · 正文补全 {{ usage.enrichment_calls }} · 发现 {{ usage.discovery_calls }} · Agent {{ usage.agent_calls }}
          </div>
        </div>

        <div class="settings-status-card">
          <div class="settings-status-card__top">
            <span class="settings-status-card__meta">Keenable 余额</span>
            <span class="settings-status-card__meta">{{ creditsUpdatedLabel }}</span>
          </div>
          <div class="settings-status-card__value">{{ creditsLabel }}</div>
          <div class="settings-status-card__meta">今日已消耗额度 {{ usage.credits_spent.toFixed(2) }}</div>
        </div>
      </div>

      <dl class="settings-description-list">
        <div>
          <dt>API Key</dt>
          <dd>{{ hasAPIKey ? `已配置（${maskedKey}）` : '未配置（功能自动禁用）' }}</dd>
        </div>
        <div>
          <dt>限流与配额</dt>
          <dd>每用户独立限流 {{ status?.rps_limit ?? 2 }} RPS（上限 5）；每日总调用 {{ status?.daily_call_limit ?? 100 }}；正文补全 {{ status?.enrichment_enabled ? '已开启' : '已关闭' }}（每日上限 {{ status?.enrichment_daily_limit ?? 30 }}）</dd>
        </div>
        <div>
          <dt>主动发现</dt>
          <dd>{{ status?.discovery_enabled ? '已开启' : '已关闭（默认）' }}；间隔 {{ status?.discovery_interval_minutes ?? 120 }} 分钟；单次 {{ status?.discovery_max_results ?? 5 }} 条；上次执行：{{ lastDiscoveryLabel }}</dd>
        </div>
        <div>
          <dt>退避与错误</dt>
          <dd>{{ errorSummary }}</dd>
        </div>
      </dl>
    </section>
  </div>
</template>
