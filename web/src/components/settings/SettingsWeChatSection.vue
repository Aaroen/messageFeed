<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import type { CurrentAuth } from '@/api/auth'
import { formatAPIError } from '@/api/client'
import {
  approveWeChatContact,
  clearWeChatLogin,
  getWeChatSettings,
  openWeChatBindWindow,
  pollWeChatLoginStatus,
  revokeWeChatContact,
  sendWeChatTestPush,
  startWeChatLogin,
  toggleWeChatEnabled,
  unbindWeChatOwner,
  type WeChatLoginSessionResponse,
  type WeChatSettingsStatus,
} from '@/api/wechat'

const props = defineProps<{
  authStatus: CurrentAuth | null
  isOwner: boolean
}>()

const emit = defineEmits<{
  updated: []
  error: [message: string]
}>()

const status = ref<WeChatSettingsStatus | null>(null)
const loading = ref(false)
const actionBusy = ref(false)
const sectionError = ref('')
const sectionMessage = ref('')

const loginSession = ref<WeChatLoginSessionResponse | null>(null)
const loginPolling = ref(false)
const verifyCode = ref('')
const testMessage = ref('')
let pollTimer: ReturnType<typeof setTimeout> | null = null
let disposed = false

const statusLabel = computed(() => {
  switch (status.value?.status) {
    case 'active':
      return '在线（已绑定主人）'
    case 'waiting_bind':
      return '已扫码，等待绑定主人'
    case 'waiting_scan':
      return '等待扫码确认'
    case 'expired':
      return '登录凭证已过期，请重扫'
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

const roleLabel = (role: string) => {
  if (role === 'owner') return '主人（Owner）'
  if (role === 'allowed') return '白名单成员'
  return '待审批陌生来信'
}

function stopPollTimer() {
  if (pollTimer !== null) {
    clearTimeout(pollTimer)
    pollTimer = null
  }
  loginPolling.value = false
}

async function refresh() {
  if (!props.isOwner) return
  loading.value = true
  sectionError.value = ''
  try {
    status.value = await getWeChatSettings()
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    loading.value = false
  }
}

async function schedulePoll() {
  stopPollTimer()
  if (disposed || !loginSession.value) return
  loginPolling.value = true
  pollTimer = setTimeout(async () => {
    pollTimer = null
    if (disposed || !loginSession.value) {
      loginPolling.value = false
      return
    }
    try {
      const res = await pollWeChatLoginStatus(verifyCode.value)
      if (disposed) return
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
        sectionMessage.value = status.value?.owner_external_user_id
          ? '微信登录已更新，原有主人绑定保持有效。'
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
      void schedulePoll()
    } catch (error) {
      loginPolling.value = false
      sectionError.value = formatAPIError(error)
    }
  }, 2000)
}

async function handleStartLogin() {
  if (actionBusy.value) return
  stopPollTimer()
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  verifyCode.value = ''
  try {
    loginSession.value = await startWeChatLogin()
    void schedulePoll()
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
    const updated = await toggleWeChatEnabled(!status.value.enabled)
    status.value = updated
    sectionMessage.value = updated.enabled ? '个人微信 iLink 渠道已启用。' : '个人微信 iLink 渠道已停用，推送将自动回落到 Slack。'
    emit('updated')
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    actionBusy.value = false
  }
}

async function handleOpenBindWindow() {
  if (actionBusy.value) return
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  try {
    status.value = await openWeChatBindWindow()
    sectionMessage.value = '已开启 10 分钟主人绑定窗，请立刻用个人微信给机器人发任意消息。'
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    actionBusy.value = false
  }
}

async function handleUnbindOwner() {
  if (actionBusy.value) return
  if (!window.confirm('确认解绑当前微信主人账号？解绑后将停止接收其对话与主动推送。')) return
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  try {
    status.value = await unbindWeChatOwner()
    sectionMessage.value = '已解绑主人，可重新开启绑定窗。'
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
    status.value = await clearWeChatLogin()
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
    await sendWeChatTestPush(testMessage.value)
    testMessage.value = ''
    sectionMessage.value = '已向绑定主人发送个人微信测试推送。'
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    actionBusy.value = false
  }
}

async function handleApproveContact(externalUserID: string) {
  if (actionBusy.value) return
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  try {
    status.value = await approveWeChatContact(externalUserID, props.authStatus?.user?.id)
    sectionMessage.value = `已批准 ${externalUserID} 加入白名单。`
    emit('updated')
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    actionBusy.value = false
  }
}

async function handleRevokeContact(externalUserID: string) {
  if (actionBusy.value) return
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  try {
    status.value = await revokeWeChatContact(externalUserID)
    sectionMessage.value = `已移除联系人 ${externalUserID}。`
    emit('updated')
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    actionBusy.value = false
  }
}

onMounted(() => { void refresh() })
onUnmounted(() => {
  disposed = true
  stopPollTimer()
})
defineExpose({ refresh })
</script>

<template>
  <div class="settings-section-stack wechat-settings">
    <section v-if="isOwner" class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <h2 class="settings-panel__title">个人微信 iLink 渠道</h2>
          <div class="settings-panel__meta" role="status">
            {{ loading ? '正在读取状态...' : `当前状态：${statusLabel}` }}
            <template v-if="status?.bot_id_masked"> · Bot {{ status.bot_id_masked }}</template>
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
            {{ loginPolling ? '等待扫码中...' : status?.configured ? '重新扫码登录' : '扫码登录' }}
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
      <div v-if="sectionError" class="settings-inline-alert settings-inline-alert--warning" role="alert">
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
        <div>最近轮询：{{ status.last_poll_at || '—' }}</div>
        <div v-if="status.token_expires_at">过期时间：{{ status.token_expires_at }}</div>
      </div>
    </section>

    <section v-if="isOwner && status?.configured" class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <h2 class="settings-panel__title">主人绑定与主动推送测试</h2>
          <div class="settings-panel__meta">
            {{ status.owner_external_user_id ? `已绑定主人：${status.owner_external_user_id}` : '尚未绑定主人微信账号' }}
          </div>
        </div>
        <div class="settings-binding-row__actions">
          <button
            v-if="!status.owner_external_user_id"
            class="settings-action-button settings-action-button--primary"
            type="button"
            :disabled="actionBusy"
            @click="handleOpenBindWindow"
          >
            {{ status.bind_window_open ? '刷新 10 分钟绑定窗' : '重开 10 分钟绑定窗' }}
          </button>
          <button
            v-if="status.owner_external_user_id"
            class="settings-action-button"
            type="button"
            :disabled="actionBusy"
            @click="handleUnbindOwner"
          >
            解绑主人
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
        绑定窗口已开启（截止 {{ status.bind_window_expires_at }}）：请在 10 分钟内用个人微信给机器人发送任意一条消息以绑定主人，绑定成功后自动关闭。
      </div>

      <form v-if="status.owner_external_user_id" class="settings-form-grid" @submit.prevent="handleTestPush">
        <label class="settings-field" for="wechat-test-push">
          <span>测试推送内容（留空发默认连通性消息）</span>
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

    <section v-if="isOwner && status?.configured" class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <h2 class="settings-panel__title">白名单与待批陌生联系人</h2>
          <div class="settings-panel__meta">陌生人的消息仅做计数登记，不会回复或进入 Agent；仅可在此由管理员手动批准。</div>
        </div>
      </div>
      <div v-if="status.contacts.length" class="settings-bindings">
        <div v-for="contact in status.contacts" :key="contact.external_user_id" class="settings-binding-row">
          <div>
            <div class="settings-binding-row__title">{{ contact.external_user_id }}</div>
            <div class="settings-binding-row__meta">
              {{ roleLabel(contact.role) }} · 来信 {{ contact.seen_count }} 次 · Context Token：{{ contact.has_context_token ? '有效' : '待刷新' }} · 最近活跃 {{ contact.last_seen_at }}
            </div>
          </div>
          <div class="settings-binding-row__actions">
            <button
              v-if="contact.role === 'pending'"
              class="settings-action-button settings-action-button--primary"
              type="button"
              :disabled="actionBusy"
              @click="handleApproveContact(contact.external_user_id)"
            >
              批准加入白名单
            </button>
            <button
              v-if="contact.role !== 'owner'"
              class="settings-action-button settings-action-button--danger"
              type="button"
              :disabled="actionBusy"
              @click="handleRevokeContact(contact.external_user_id)"
            >
              {{ contact.role === 'pending' ? '忽略移除' : '撤销权限' }}
            </button>
          </div>
        </div>
      </div>
      <p v-else class="settings-panel__meta">暂无联系人或陌生来信记录。</p>
    </section>

    <section v-if="!isOwner" class="settings-panel">
      <p class="settings-panel__meta">个人微信 iLink 渠道仅限站点所有者（Owner）配置与管理。</p>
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
  background: #ffffff;
  border-radius: 12px;
  object-fit: contain;
}

.wechat-meta-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 16px;
}
</style>
