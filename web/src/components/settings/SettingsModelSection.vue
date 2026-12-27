<script setup lang="ts">
import { onMounted, ref } from 'vue'
import AgentModelManager from '@/components/agent/AgentModelManager.vue'
import {
  createAgentLLMProviderConfig,
  listAgentLLMProviderConfigs,
  setDefaultAgentLLMProviderConfig,
  testAgentLLMProviderConfig,
  updateAgentLLMProviderConfig,
  type AgentLLMFallbackConfig,
  type AgentLLMProviderConfig,
  type AgentLLMProviderConfigInput,
  type AgentLLMProviderConfigTestResult,
} from '@/api/agent'
import { formatAPIError } from '@/api/client'
import { formatTime, protocolModeLabel } from './settingsFormat'

defineProps<{
  isOwner: boolean
}>()

const configs = ref<AgentLLMProviderConfig[]>([])
const fallbackConfig = ref<AgentLLMFallbackConfig | null>(null)
const loading = ref(false)
const saving = ref(false)
const testingID = ref<number | null>(null)
const editingID = ref<number | null>(null)
const actionID = ref<number | null>(null)
const resultMessage = ref('')
const resultError = ref('')
const testMessage = ref('')
const testResult = ref<AgentLLMProviderConfigTestResult | null>(null)
const form = ref({
  name: '',
  provider: 'openai_compatible',
  base_url: '',
  model: '',
  api_key: '',
  protocol_mode: 'auto' as AgentLLMProviderConfig['protocol_mode'],
  enabled: true,
  is_default: true,
  timeout_seconds: 600,
  max_retries: 6,
})

function resetForm() {
  const fb = fallbackConfig.value
  editingID.value = null
  form.value = {
    name: '',
    provider: fb?.provider || 'openai_compatible',
    base_url: fb?.base_url || '',
    model: fb?.model || '',
    api_key: '',
    protocol_mode: 'auto',
    enabled: true,
    is_default: configs.value.length === 0,
    timeout_seconds: 600,
    max_retries: 6,
  }
  testResult.value = null
  resultMessage.value = ''
  resultError.value = ''
}

function editConfig(config: AgentLLMProviderConfig) {
  editingID.value = config.id
  form.value = {
    name: config.name,
    provider: config.provider,
    base_url: config.base_url,
    model: config.model,
    api_key: '',
    protocol_mode: config.protocol_mode,
    enabled: config.enabled,
    is_default: config.is_default,
    timeout_seconds: config.timeout_seconds,
    max_retries: config.max_retries,
  }
  testResult.value = null
  resultMessage.value = ''
  resultError.value = ''
}

function buildPayload(includeBlankKey: boolean): AgentLLMProviderConfigInput {
  const f = form.value
  const payload: AgentLLMProviderConfigInput = {
    name: f.name.trim(),
    provider: f.provider.trim(),
    base_url: f.base_url.trim(),
    model: f.model.trim(),
    protocol_mode: f.protocol_mode,
    enabled: f.enabled,
    is_default: f.is_default,
    timeout_seconds: Number(f.timeout_seconds),
    max_retries: Number(f.max_retries),
  }
  const apiKey = f.api_key.trim()
  if (apiKey || includeBlankKey) payload.api_key = apiKey
  return payload
}

async function refresh() {
  loading.value = true
  resultError.value = ''
  try {
    const res = await listAgentLLMProviderConfigs()
    configs.value = res.configs
    fallbackConfig.value = res.fallback
    if (!editingID.value && !form.value.name.trim() && !form.value.api_key.trim()) {
      resetForm()
    }
  } catch (error) {
    resultError.value = formatAPIError(error)
  } finally {
    loading.value = false
  }
}

async function saveConfig() {
  saving.value = true
  resultMessage.value = ''
  resultError.value = ''
  testResult.value = null
  try {
    if (editingID.value) {
      await updateAgentLLMProviderConfig(editingID.value, buildPayload(false))
      resultMessage.value = '模型配置已更新'
    } else {
      await createAgentLLMProviderConfig(buildPayload(true))
      resultMessage.value = '模型配置已保存'
    }
    const successText = resultMessage.value
    resetForm()
    await refresh()
    resultMessage.value = successText
  } catch (error) {
    resultError.value = formatAPIError(error)
  } finally {
    saving.value = false
  }
}

async function setDefault(id: number) {
  actionID.value = id
  resultMessage.value = ''
  resultError.value = ''
  try {
    await setDefaultAgentLLMProviderConfig(id)
    resultMessage.value = '默认模型配置已切换'
    await refresh()
  } catch (error) {
    resultError.value = formatAPIError(error)
  } finally {
    actionID.value = null
  }
}

async function toggleEnabled(config: AgentLLMProviderConfig) {
  actionID.value = config.id
  resultMessage.value = ''
  resultError.value = ''
  try {
    await updateAgentLLMProviderConfig(config.id, { enabled: !config.enabled })
    resultMessage.value = config.enabled ? '模型配置已停用' : '模型配置已启用'
    await refresh()
  } catch (error) {
    resultError.value = formatAPIError(error)
  } finally {
    actionID.value = null
  }
}

async function testConfig(id: number) {
  testingID.value = id
  resultMessage.value = ''
  resultError.value = ''
  testResult.value = null
  try {
    testResult.value = await testAgentLLMProviderConfig(id, { message: testMessage.value })
  } catch (error) {
    resultError.value = formatAPIError(error)
  } finally {
    testingID.value = null
  }
}

onMounted(() => { void refresh() })
defineExpose({ refresh })
</script>

<template>
  <div class="settings-section-stack">
    <section class="settings-panel settings-panel--wide">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">模型配置</div>
          <div class="settings-panel__meta">{{ editingID ? `编辑配置 #${editingID}` : '新增当前用户的 Agent 模型供应商' }}</div>
        </div>
        <div class="settings-panel__actions">
          <button v-if="editingID" class="settings-action-button" type="button" @click="resetForm">取消编辑</button>
          <button class="settings-action-button settings-action-button--primary" type="button" :disabled="saving" @click="saveConfig">{{ saving ? '保存中…' : '保存' }}</button>
        </div>
      </div>
      <div class="settings-form-grid settings-form-grid--split">
        <label class="settings-field"><span>名称</span><input v-model="form.name" class="settings-input" type="text" autocomplete="off" /></label>
        <label class="settings-field"><span>Provider</span><input v-model="form.provider" class="settings-input" type="text" autocomplete="off" /></label>
        <label class="settings-field"><span>Base URL</span><input v-model="form.base_url" class="settings-input" type="url" autocomplete="off" /></label>
        <label class="settings-field"><span>Model</span><input v-model="form.model" class="settings-input" type="text" autocomplete="off" /></label>
        <label class="settings-field"><span>API Key</span><input v-model="form.api_key" class="settings-input" type="password" autocomplete="new-password" :placeholder="editingID ? '留空则保留原密钥' : ''" /></label>
        <label class="settings-field">
          <span>协议优先级</span>
          <select v-model="form.protocol_mode" class="settings-input">
            <option value="auto">自动</option>
            <option value="responses">Responses 优先</option>
            <option value="chat_completions">Chat Completions 优先</option>
          </select>
        </label>
        <label class="settings-field"><span>超时秒数</span><input v-model.number="form.timeout_seconds" class="settings-input" type="number" min="10" max="3600" /></label>
        <label class="settings-field"><span>最大重试</span><input v-model.number="form.max_retries" class="settings-input" type="number" min="1" max="50" /></label>
        <div class="settings-switch-row"><span>启用</span><label class="settings-switch"><input v-model="form.enabled" type="checkbox" /><span /></label></div>
        <div class="settings-switch-row"><span>设为默认</span><label class="settings-switch"><input v-model="form.is_default" type="checkbox" /><span /></label></div>
      </div>
      <div class="settings-binding-row__actions"><button class="settings-action-button" type="button" @click="resetForm">新建配置</button></div>
      <div v-if="resultMessage" class="settings-inline-alert settings-inline-alert--success">{{ resultMessage }}</div>
      <div v-if="resultError" class="settings-inline-alert settings-inline-alert--error">{{ resultError }}</div>
    </section>

    <section class="settings-panel settings-panel--wide">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">已保存配置</div>
          <div class="settings-panel__meta">{{ loading ? '加载中' : `${configs.length} 条配置` }}</div>
        </div>
        <button class="settings-action-button" type="button" :disabled="loading" @click="refresh">刷新</button>
      </div>
      <dl v-if="fallbackConfig" class="settings-description-list">
        <div><dt>环境兜底</dt><dd>{{ fallbackConfig.enabled ? '已配置' : '未配置' }}</dd></div>
        <div><dt>Provider</dt><dd>{{ fallbackConfig.provider || '无' }}</dd></div>
        <div><dt>Model</dt><dd>{{ fallbackConfig.model || '无' }}</dd></div>
        <div><dt>Base URL</dt><dd class="settings-mono">{{ fallbackConfig.base_url || '默认' }}</dd></div>
      </dl>
      <label class="settings-field"><span>测试消息</span><input v-model="testMessage" class="settings-input" type="text" autocomplete="off" placeholder="请回复 OK" /></label>
      <div class="settings-bindings">
        <div v-for="config in configs" :key="config.id" class="settings-binding-row">
          <div>
            <div class="settings-binding-row__title">
              {{ config.name }}
              <span v-if="config.is_default" class="settings-status-pill settings-status-pill--ok">默认</span>
              <span class="settings-status-pill" :class="config.enabled ? 'settings-status-pill--ok' : 'settings-status-pill--neutral'">{{ config.enabled ? '启用' : '停用' }}</span>
            </div>
            <div class="settings-binding-row__meta">{{ config.provider }} / {{ config.model }} / {{ protocolModeLabel(config.protocol_mode) }}</div>
            <div class="settings-binding-row__meta">{{ config.base_url || '默认 Base URL' }} / Key {{ config.api_key_hint || '未保存' }} / 最近 {{ formatTime(config.last_used_at) }}</div>
          </div>
          <div class="settings-binding-row__actions">
            <button class="settings-action-button" type="button" @click="editConfig(config)">编辑</button>
            <button class="settings-action-button" type="button" :disabled="config.is_default || actionID === config.id" @click="setDefault(config.id)">设默认</button>
            <button class="settings-action-button" type="button" :disabled="actionID === config.id" @click="toggleEnabled(config)">{{ config.enabled ? '停用' : '启用' }}</button>
            <button class="settings-action-button" type="button" :disabled="testingID === config.id" @click="testConfig(config.id)">{{ testingID === config.id ? '测试中' : '测试' }}</button>
          </div>
        </div>
        <div v-if="!configs.length" class="settings-panel__meta">{{ loading ? '加载中' : '暂无模型配置' }}</div>
      </div>
      <dl v-if="testResult" class="settings-description-list">
        <div><dt>测试结果</dt><dd>{{ testResult.status }} / {{ testResult.latency_ms }}ms</dd></div>
        <div><dt>模型</dt><dd>{{ testResult.provider }} / {{ testResult.model }}</dd></div>
        <div><dt>回复</dt><dd>{{ testResult.response_text }}</dd></div>
      </dl>
    </section>

    <AgentModelManager :configs="configs" :owner="isOwner" />
  </div>
</template>
