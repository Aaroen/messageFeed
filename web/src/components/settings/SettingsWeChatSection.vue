<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { isAxiosError } from 'axios'
import type { CurrentAuth } from '@/api/auth'
import { formatAPIError } from '@/api/client'
import {
  clearMyWeChatLogin,
  getMyWeChatStatus,
  openMyWeChatBindWindow,
  pollMyWeChatLoginStatus,
  sendMyWeChatTestPush,
  startMyWeChatLogin,
  toggleMyWeChatEnabled,
  unbindMyWeChat,
  type WeChatLoginSessionResponse,
  type WeChatUserStatus,
} from '@/api/wechat'

const props = defineProps<{
  authStatus: CurrentAuth | null
  isOwner: boolean
}>()

const emit = defineEmits<{
  updated: []
  error: [message: string]
}>()

const status = ref<WeChatUserStatus | null>(null)
const loading = ref(false)
const actionBusy = ref(false)
const sectionError = ref('')
const sectionMessage = ref('')

const loginSession = ref<WeChatLoginSessionResponse | null>(null)
const loginPolling = ref(false)
const verifyCode = ref('')
const testMessage = ref('')
let pollTimer: ReturnType<typeof setTimeout> | null = null
let bindPollTimer: ReturnType<typeof setTimeout> | null = null
let disposed = false
let pollInFlight = false
let bindPollInFlight = false
let pollFailureCount = 0
const maxPollTransientFailures = 10

const statusLabel = computed(() => {
  switch (status.value?.status) {
    case 'active':
      return '已连接（在线）'
    case 'waiting_bind':
      return '已扫码，等待绑定微信'
    case 'waiting_scan':
      return '等待扫码确认'
    case 'expired':
      return '登录已过期，请重新扫码'
    case 'disabled':
      return '已停用'
    default:
      return '未配置'
  }
})

const loginStateHint = computed(() => {
  switch (loginSession.value?.state) {
    case 'wait':
      return '请使用个人微信扫描下方二维码。'
    case 'scaned':
    case 'scanned':
      return '已扫码，请在手机微信上点击“确认登录”。'
    case 'confirmed':
      return '微信登录已确认。'
    case 'expired':
      return '二维码已过期，请重新获取。'
    case 'canceled':
      return '已在微信端取消登录。'
    case 'timeout':
      return '扫码会话超时，请重新发起登录。'
    default:
      return ''
  }
})

function stopPollTimer() {
  if (pollTimer !== null) {
    clearTimeout(pollTimer)
    pollTimer = null
  }
  loginPolling.value = false
}

function isTransientPollError(error: unknown) {
  if (!isAxiosError(error)) return false
  if (error.code === 'ECONNABORTED' || error.code === 'ERR_NETWORK' || !error.response) return true
  return [408, 502, 503, 504].includes(error.response.status)
}

function isLoginSessionExpired() {
  const expiresAt = loginSession.value?.expires_at
  if (!expiresAt) return false
  const expiresAtMs = Date.parse(expiresAt)
  return Number.isFinite(expiresAtMs) && Date.now() >= expiresAtMs
}

function isWaitingForScan() {
  return Boolean(loginSession.value && ['wait', 'scaned', 'scanned'].includes(loginSession.value.state))
}

async function refresh() {
  loading.value = true
  sectionError.value = ''
  try {
    status.value = await getMyWeChatStatus()
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    loading.value = false
  }
}

function schedulePoll(delay = 2000) {
  stopPollTimer()
  if (disposed || !loginSession.value) return
  loginPolling.value = true
  pollTimer = setTimeout(() => {
    pollTimer = null
    void pollLoginOnce()
  }, delay)
}

async function pollLoginOnce() {
  if (disposed || !loginSession.value || pollInFlight) {
    if (!pollInFlight) loginPolling.value = false
    return
  }
  pollInFlight = true
  try {
    const res = await pollMyWeChatLoginStatus(verifyCode.value)
    if (disposed) return
    pollFailureCount = 0
    sectionError.value = ''
    loginSession.value = res
    if (res.state === 'confirmed') {
      loginPolling.value = false
      loginSession.value = null
      verifyCode.value = ''
      if (res.status_detail) {
        status.value = res.status_detail
      } else {
        await refresh()
      }
      sectionMessage.value = status.value?.external_user_id
        ? '微信登录已更新，原有微信绑定保持有效。'
        : '微信扫码成功，请在 10 分钟内用个人微信给机器人发送任意一条消息完成绑定。'
      emit('updated')
      return
    }
    if (['canceled', 'expired', 'timeout', 'error', 'idle'].includes(res.state)) {
      loginPolling.value = false
      if (res.error) {
        sectionError.value = res.error
      }
      return
    }
    schedulePoll()
  } catch (error) {
    if (disposed) return
    if (isTransientPollError(error)) {
      pollFailureCount += 1
      if (!isLoginSessionExpired() && pollFailureCount <= maxPollTransientFailures) {
        schedulePoll()
        return
      }
    }
    loginPolling.value = false
    sectionError.value = formatAPIError(error)
  } finally {
    pollInFlight = false
  }
}

function stopBindPollTimer() {
  if (bindPollTimer !== null) {
    clearTimeout(bindPollTimer)
    bindPollTimer = null
  }
}

function shouldPollBindCompletion() {
  const current = status.value
  return Boolean(current && current.status === 'waiting_bind' && current.bind_window_open && !current.external_user_id)
}

function scheduleBindPoll(delay = 3000) {
  stopBindPollTimer()
  if (disposed || !shouldPollBindCompletion()) return
  bindPollTimer = setTimeout(() => {
    bindPollTimer = null
    void pollBindStatusOnce()
  }, delay)
}

async function pollBindStatusOnce() {
  if (disposed || bindPollInFlight || !shouldPollBindCompletion()) return
  bindPollInFlight = true
  try {
    const next = await getMyWeChatStatus()
    if (disposed) return
    status.value = next
    if (next.external_user_id) {
      stopBindPollTimer()
      sectionError.value = ''
      sectionMessage.value = '个人微信绑定成功，现在可以直接对话和接收推送。'
      emit('updated')
      return
    }
    if (!shouldPollBindCompletion()) {
      stopBindPollTimer()
      return
    }
    scheduleBindPoll(3000)
  } catch (error) {
    if (disposed) return
    if (!isTransientPollError(error)) {
      sectionError.value = formatAPIError(error)
    }
    if (shouldPollBindCompletion()) {
      scheduleBindPoll(3000)
    } else {
      stopBindPollTimer()
    }
  } finally {
    bindPollInFlight = false
  }
}

function handleVisibilityChange() {
  if (disposed || document.visibilityState !== 'visible') return
  if (shouldPollBindCompletion() && !bindPollInFlight) scheduleBindPoll(0)
  if (!isWaitingForScan() || pollInFlight) return
  schedulePoll(0)
}

function handlePageHide() {
  stopPollTimer()
  stopBindPollTimer()
}

async function handleStartLogin() {
  if (actionBusy.value) return
  stopPollTimer()
  pollFailureCount = 0
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  verifyCode.value = ''
  try {
    loginSession.value = await startMyWeChatLogin()
    schedulePoll()
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    actionBusy.value = false
  }
}

async function handleToggleEnabled() {
  if (!status.value || actionBusy.value) return
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  try {
    const updated = await toggleMyWeChatEnabled(!status.value.enabled)
    status.value = updated
    sectionMessage.value = updated.enabled ? '个人微信 iLink 渠道已启用。' : '个人微信 iLink 渠道已停用，推送将自动回落到 Slack。'
    emit('updated')
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    actionBusy.value = false
  }
}

async function handleRebindWeChat() {
  if (actionBusy.value) return
  if (status.value?.external_user_id) {
    if (!window.confirm('确认解除当前微信绑定并打开新的 10 分钟绑定窗口？')) return
  }
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  try {
    if (status.value?.external_user_id) {
      status.value = await unbindMyWeChat()
    }
    status.value = await openMyWeChatBindWindow()
    sectionMessage.value = '已开启 10 分钟绑定窗口，请立刻用个人微信给机器人发任意一条消息完成绑定。'
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    actionBusy.value = false
  }
}

async function handleUnbindWeChat() {
  if (actionBusy.value) return
  if (!window.confirm('确认解绑当前微信账号？解绑后将停止通过个人微信接收对话与主动推送。')) return
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  try {
    status.value = await unbindMyWeChat()
    sectionMessage.value = '已解绑微信号，可重新打开绑定窗口完成绑定。'
    emit('updated')
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    actionBusy.value = false
  }
}

async function handleClearLogin() {
  if (actionBusy.value) return
  if (!window.confirm('确认清除个人微信登录凭证？清除后需重新扫码。')) return
  stopPollTimer()
  loginSession.value = null
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  try {
    status.value = await clearMyWeChatLogin()
    sectionMessage.value = '个人微信登录态已清除。'
    emit('updated')
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    actionBusy.value = false
  }
}

async function handleTestPush() {
  if (actionBusy.value) return
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  try {
    await sendMyWeChatTestPush(testMessage.value)
    testMessage.value = ''
    sectionMessage.value = '已向当前绑定的个人微信发送测试推送。'
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    actionBusy.value = false
  }
}

watch(shouldPollBindCompletion, (active) => {
  if (active) {
    scheduleBindPoll(3000)
  } else {
    stopBindPollTimer()
  }
})

onMounted(() => {
  document.addEventListener('visibilitychange', handleVisibilityChange)
  window.addEventListener('pagehide', handlePageHide)
  void refresh()
})
onUnmounted(() => {
  disposed = true
  document.removeEventListener('visibilitychange', handleVisibilityChange)
  window.removeEventListener('pagehide', handlePageHide)
  stopPollTimer()
  stopBindPollTimer()
})
defineExpose({ refresh })
</script>

<template>
  <div class="settings-section-stack wechat-settings">
    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <h2 class="settings-panel__title">个人微信 iLink</h2>
          <div class="settings-panel__meta" role="status">
            {{ loading ? '正在读取状态...' : `当前状态：${statusLabel}` }}
            <template v-if="status?.bot_id_masked"> · Bot {{ status.bot_id_masked }}</template>
            <template v-if="status?.last_poll_at"> · 最近轮询 {{ status.last_poll_at }}</template>
          </div>
        </div>
        <div class="settings-binding-row__actions">
          <button
            v-if="status?.configured"
            class="settings-action-button"
            type="button"
            :disabled="actionBusy"
            @click="handleToggleEnabled"
          >
            {{ status.enabled ? '停用渠道' : '启用渠道' }}
          </button>
          <button
            v-if="status?.can_save"
            class="settings-action-button settings-action-button--primary"
            type="button"
            :disabled="actionBusy"
            @click="handleStartLogin"
          >
            {{ loginPolling ? '等待扫码中...' : status?.configured ? '重新扫码登录' : '扫码登录微信' }}
          </button>
        </div>
      </div>

      <p v-if="status && !status.can_save" class="settings-panel__meta">
        服务端尚未配置 WECHAT_CONFIG_SECRET，无法加密保存微信登录凭证。
      </p>

      <div v-if="status?.warning" class="settings-inline-alert settings-inline-alert--warning" role="alert">
        {{ status.warning }}
      </div>
      <div v-if="status?.last_poll_error" class="settings-inline-alert settings-inline-alert--warning" role="alert">
        最近轮询状态：{{ status.last_poll_error }}
      </div>
      <div v-if="status?.last_send_error" class="settings-inline-alert settings-inline-alert--error" role="alert">
        发送通道异常（连续失败 {{ status.consecutive_send_failures ?? 0 }} 次）：{{ status.last_send_error }}
      </div>
      <div v-if="sectionError" class="settings-inline-alert settings-inline-alert--error" role="alert">
        {{ sectionError }}
      </div>
      <div v-if="sectionMessage" class="settings-inline-alert settings-inline-alert--success" role="status">
        {{ sectionMessage }}
      </div>

      <div v-if="loginSession?.qr_image_uri" class="wechat-qr-box">
        <img
          :src="loginSession.qr_image_uri"
          alt="微信 iLink 登录二维码"
          class="wechat-qr-image"
        />
        <div class="settings-panel__meta">{{ loginStateHint }}</div>
        <div v-if="loginSession.verify_url" class="settings-panel__meta">
          如需额外验证，请在微信内打开：<a :href="loginSession.verify_url" target="_blank" rel="noopener noreferrer">验证链接</a>
        </div>
        <label v-if="loginSession.need_code" class="settings-field" for="wechat-verify-code">
          <span>安全验证码</span>
          <input id="wechat-verify-code" v-model.trim="verifyCode" class="settings-input" type="text" maxlength="32" />
        </label>
      </div>

      <div v-if="status?.configured" class="settings-panel__meta wechat-meta-grid">
        <div>登录时间：{{ status.login_at || '—' }}</div>
        <div v-if="status.token_expires_at">过期时间：{{ status.token_expires_at }}</div>
        <div v-if="status.external_user_id">已绑定微信号：{{ status.external_user_id }}</div>
        <div v-if="status.configured">Context Token：{{ status.has_context_token ? '有效' : '待刷新' }}</div>
      </div>
    </section>

    <section v-if="status?.configured" class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <h2 class="settings-panel__title">微信绑定与推送测试</h2>
          <div class="settings-panel__meta">
            {{ status.external_user_id ? `已绑定微信号：${status.external_user_id}` : '尚未绑定个人微信号' }}
          </div>
        </div>
        <div class="settings-binding-row__actions">
          <button
            class="settings-action-button settings-action-button--primary"
            type="button"
            :disabled="actionBusy"
            @click="handleRebindWeChat"
          >
            {{ status.bind_window_open ? '刷新 10 分钟绑定窗' : '重新绑定/打开绑定窗口' }}
          </button>
          <button
            v-if="status.external_user_id"
            class="settings-action-button"
            type="button"
            :disabled="actionBusy"
            @click="handleUnbindWeChat"
          >
            解绑微信号
          </button>
          <button
            class="settings-action-button settings-action-button--danger"
            type="button"
            :disabled="actionBusy"
            @click="handleClearLogin"
          >
            清除登录态
          </button>
        </div>
      </div>

      <div v-if="status.bind_window_open" class="settings-inline-alert settings-inline-alert--success" role="status">
        绑定窗口已开启（截止 {{ status.bind_window_expires_at }}）：请在 10 分钟内用个人微信给机器人发送任意一条消息以完成绑定，绑定成功后自动关闭。
      </div>

      <form v-if="status.external_user_id" class="settings-form-grid" @submit.prevent="handleTestPush">
        <label class="settings-field" for="wechat-test-push">
          <span>测试推送内容（留空发默认连通性消息，仅发送到当前绑定微信）</span>
          <input
            id="wechat-test-push"
            v-model.trim="testMessage"
            class="settings-input"
            type="text"
            maxlength="400"
            placeholder="messageFeed 个人微信 iLink 测试推送"
          />
        </label>
        <div>
          <button class="settings-action-button settings-action-button--primary" type="submit" :disabled="actionBusy">
            发送测试推送
          </button>
        </div>
      </form>
    </section>
  </div>
</template>

<style scoped>
.wechat-qr-box {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 0;
}

.wechat-qr-image {
  width: 220px;
  height: 220px;
  padding: 10px;
  border: 1px solid var(--mf-border);
  background: #ffffff;
  border-radius: 14px;
  box-shadow: var(--mf-card-shadow);
  object-fit: contain;
}

.wechat-meta-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 16px;
}
</style>
