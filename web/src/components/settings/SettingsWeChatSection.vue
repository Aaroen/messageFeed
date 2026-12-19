<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { listUsers, type AdminUser, type CurrentAuth } from '@/api/auth'
import { formatAPIError } from '@/api/client'
import {
  approveWeChatContact,
  clearWeChatLogin,
  getMyWeChatBinding,
  getWeChatSettings,
  openWeChatBindWindow,
  pollWeChatLoginStatus,
  revokeWeChatContact,
  sendMyWeChatTestPush,
  sendWeChatTestPush,
  startMyWeChatBindCode,
  startWeChatLogin,
  toggleWeChatEnabled,
  unbindMyWeChat,
  unbindWeChatOwner,
  type WeChatLoginSessionResponse,
  type WeChatSettingsStatus,
  type WeChatUserBindingStatus,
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

const userBinding = ref<WeChatUserBindingStatus | null>(null)
const userLoading = ref(false)
const userActionBusy = ref(false)
const userError = ref('')
const userMessage = ref('')
const userTestMessage = ref('')
const adminUsers = ref<AdminUser[]>([])
const pendingTargets = ref<Record<string, number | null>>({})
let userBindPollTimer: ReturnType<typeof setTimeout> | null = null

const loginSession = ref<WeChatLoginSessionResponse | null>(null)
const loginPolling = ref(false)
const verifyCode = ref('')
const testMessage = ref('')
let pollTimer: ReturnType<typeof setTimeout> | null = null
let disposed = false

const activeUsers = computed(() => adminUsers.value.filter((user) => user.status === 'active'))

const userChannelOnline = computed(() => {
  const current = userBinding.value
  if (!current || !current.channel_configured || !current.channel_enabled) return false
  return !['expired', 'disabled', 'unconfigured'].includes(current.channel_status)
})

const userChannelLabel = computed(() => {
  switch (userBinding.value?.channel_status) {
    case 'active':
      return '在线'
    case 'waiting_bind':
      return '在线（等待绑定主人）'
    case 'waiting_scan':
      return '等待扫码确认'
    case 'expired':
      return '登录已过期'
    case 'disabled':
      return '已停用'
    default:
      return userBinding.value?.channel_configured ? '未启用' : '未配置'
  }
})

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

function userAccountLabel(userID: number) {
  const user = adminUsers.value.find((item) => item.id === userID)
  if (!user) return `#${userID}`
  return `${user.display_name || user.username} · ${user.username}`
}

function stopUserBindPoll() {
  if (userBindPollTimer !== null) {
    clearTimeout(userBindPollTimer)
    userBindPollTimer = null
  }
}

function scheduleUserBindPoll() {
  stopUserBindPoll()
  if (disposed || !userBinding.value?.bind_code || userBinding.value.bound) return
  userBindPollTimer = setTimeout(async () => {
    userBindPollTimer = null
    if (disposed) return
    try {
      const previous = userBinding.value
      const res = await getMyWeChatBinding()
      if (disposed) return
      userBinding.value = res
      if (res.bound) {
        stopUserBindPoll()
        if (previous && !previous.bound) {
          userMessage.value = '微信绑定成功，已自动切换为已绑定状态。'
        }
        return
      }
      if (res.bind_code) scheduleUserBindPoll()
    } catch (error) {
      userError.value = formatAPIError(error)
    }
  }, 3000)
}

function stopPollTimer() {
  if (pollTimer !== null) {
    clearTimeout(pollTimer)
    pollTimer = null
  }
  loginPolling.value = false
}

async function refresh() {
  userLoading.value = true
  userError.value = ''
  try {
    const binding = await getMyWeChatBinding()
    userBinding.value = binding
    if (binding.bind_code && !binding.bound) {
      scheduleUserBindPoll()
    } else {
      stopUserBindPoll()
    }
  } catch (error) {
    userError.value = formatAPIError(error)
  } finally {
    userLoading.value = false
  }
  if (!props.isOwner) {
    status.value = null
    return
  }
  loading.value = true
  sectionError.value = ''
  try {
    const [adminStatus, userList] = await Promise.all([getWeChatSettings(), listUsers()])
    status.value = adminStatus
    adminUsers.value = userList
    for (const contact of adminStatus.contacts ?? []) {
      if (contact.role === 'pending' && pendingTargets.value[contact.external_user_id] == null) {
        pendingTargets.value[contact.external_user_id] = props.authStatus?.user?.id ?? activeUsers.value[0]?.id ?? null
      }
    }
  } catch (error) {
    sectionError.value = formatAPIError(error)
  } finally {
    loading.value = false
  }
}

async function handleStartUserBindCode() {
  if (userActionBusy.value) return
  userActionBusy.value = true
  userError.value = ''
  userMessage.value = ''
  try {
    const binding = await startMyWeChatBindCode()
    userBinding.value = binding
    if (binding.bind_code) {
      userMessage.value = '已生成 10 分钟一次性绑定码，请用个人微信向站点机器人发送该绑定码完成绑定。'
      scheduleUserBindPoll()
    }
  } catch (error) {
    userError.value = formatAPIError(error)
  } finally {
    userActionBusy.value = false
  }
}

async function copyUserBindCode() {
  const code = userBinding.value?.bind_code
  if (!code) return
  try {
    await navigator.clipboard.writeText(code)
    userMessage.value = `已复制绑定码 ${code}`
  } catch {
    userError.value = '复制失败，请手动选择绑定码复制。'
  }
}

async function handleUnbindMyWeChat() {
  if (userActionBusy.value) return
  if (!window.confirm('确认解除当前账号的微信绑定？解除后将无法通过个人微信收发消息与推送。')) return
  userActionBusy.value = true
  userError.value = ''
  userMessage.value = ''
  try {
    const binding = await unbindMyWeChat()
    userBinding.value = binding
    stopUserBindPoll()
    userMessage.value = '已解除当前账号的微信绑定。'
    emit('updated')
  } catch (error) {
    userError.value = formatAPIError(error)
  } finally {
    userActionBusy.value = false
  }
}

async function handleUserTestPush() {
  if (userActionBusy.value) return
  userActionBusy.value = true
  userError.value = ''
  userMessage.value = ''
  try {
    await sendMyWeChatTestPush(userTestMessage.value)
    userTestMessage.value = ''
    userMessage.value = '已向当前绑定的个人微信发送测试推送。'
  } catch (error) {
    userError.value = formatAPIError(error)
  } finally {
    userActionBusy.value = false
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
  const targetUserID = pendingTargets.value[externalUserID] ?? props.authStatus?.user?.id
  if (!targetUserID) {
    sectionError.value = '请选择要绑定的目标账号。'
    return
  }
  actionBusy.value = true
  sectionError.value = ''
  sectionMessage.value = ''
  try {
    status.value = await approveWeChatContact(externalUserID, targetUserID)
    delete pendingTargets.value[externalUserID]
    sectionMessage.value = `已批准 ${externalUserID} 绑定到 ${userAccountLabel(targetUserID)}。`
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
  stopUserBindPoll()
})
defineExpose({ refresh })
</script>

<template>
  <div class="settings-section-stack wechat-settings">
    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <h2 class="settings-panel__title">我的微信绑定</h2>
          <div class="settings-panel__meta" role="status">
            {{ userLoading ? '正在读取绑定状态...' : `站点微信渠道：${userChannelLabel} · 当前账号：${userBinding?.bound ? '已绑定' : '未绑定'}` }}
          </div>
        </div>
      </div>

      <div v-if="userError" class="settings-inline-alert settings-inline-alert--warning" role="alert">{{ userError }}</div>
      <div v-if="userMessage" class="settings-inline-alert settings-inline-alert--success" role="status">{{ userMessage }}</div>

      <template v-if="userBinding?.bound">
        <div class="settings-panel__meta wechat-meta-grid">
          <div>已绑定微信号：{{ userBinding.external_user_id }}</div>
          <div>Context Token：{{ userBinding.has_context_token ? '有效' : '待刷新' }}</div>
          <div>最近活跃：{{ userBinding.last_seen_at || '—' }}</div>
        </div>
        <form class="settings-form-grid" @submit.prevent="handleUserTestPush">
          <label class="settings-field" for="wechat-user-test-push">
            <span>测试推送内容（留空发送默认连通性消息，仅发送到当前绑定微信）</span>
            <input
              id="wechat-user-test-push"
              v-model.trim="userTestMessage"
              class="settings-input"
              type="text"
              maxlength="400"
              placeholder="messageFeed 微信绑定测试推送"
            />
          </label>
          <div class="settings-binding-row__actions">
            <button class="settings-action-button settings-action-button--primary" type="submit" :disabled="userActionBusy">发送测试推送</button>
            <button class="settings-action-button settings-action-button--danger" type="button" :disabled="userActionBusy" @click="handleUnbindMyWeChat">解除绑定</button>
          </div>
        </form>
      </template>

      <template v-else-if="userChannelOnline">
        <div class="settings-binding-row__actions">
          <button
            class="settings-action-button settings-action-button--primary"
            type="button"
            :disabled="userActionBusy"
            @click="handleStartUserBindCode"
          >
            {{ userBinding?.bind_code ? '刷新绑定码' : '生成绑定码' }}
          </button>
        </div>
        <div v-if="userBinding?.bind_code" class="wechat-user-bind-code">
          <div class="settings-panel__meta">10 分钟一次性绑定码</div>
          <div class="wechat-bind-code-row">
            <strong class="wechat-bind-code">{{ userBinding.bind_code }}</strong>
            <button class="settings-action-button" type="button" @click="copyUserBindCode">一键复制</button>
          </div>
          <div class="settings-panel__meta">有效期至：{{ userBinding.bind_code_expires_at || '—' }}</div>
          <ol class="wechat-bind-steps">
            <li>打开个人微信，进入站点微信机器人对话。</li>
            <li>向机器人发送该绑定码（支持直接发送 MF-XXXXXX，或发送“绑定 MF-XXXXXX”）。</li>
            <li>收到机器人确认消息后即完成绑定，本页面会自动切换为已绑定态。</li>
          </ol>
        </div>
      </template>

      <p v-else class="settings-panel__meta">
        {{ isOwner ? '站点个人微信渠道尚未启用或登录已过期，请先在下方完成扫码登录并启用渠道。' : '站点管理员尚未启用个人微信渠道，启用后即可在此自助绑定' }}
      </p>
    </section>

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
              {{ roleLabel(contact.role) }}<template v-if="contact.role !== 'pending' && contact.user_id > 0"> · 绑定账号：{{ userAccountLabel(contact.user_id) }}</template> · 来信 {{ contact.seen_count }} 次 · Context Token：{{ contact.has_context_token ? '有效' : '待刷新' }} · 最近活跃 {{ contact.last_seen_at }}
            </div>
          </div>
          <div class="settings-binding-row__actions">
            <template v-if="contact.role === 'pending'">
              <select
                v-model="pendingTargets[contact.external_user_id]"
                class="settings-input"
                :aria-label="`${contact.external_user_id} 的绑定目标账号`"
              >
                <option :value="null" disabled>选择目标账号</option>
                <option v-for="user in activeUsers" :key="user.id" :value="user.id">
                  {{ user.display_name || user.username }} · {{ user.username }}
                </option>
              </select>
              <button
                class="settings-action-button settings-action-button--primary"
                type="button"
                :disabled="actionBusy"
                @click="handleApproveContact(contact.external_user_id)"
              >
                批准加入白名单
              </button>
            </template>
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
  </div>
</template>

<style scoped>
.wechat-user-bind-code {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  margin-top: 12px;
  padding: 14px;
  border: 1px solid rgba(37, 99, 235, 0.28);
  border-radius: 12px;
  background: rgba(37, 99, 235, 0.06);
}

.wechat-bind-code-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}

.wechat-bind-code {
  font-size: 24px;
  letter-spacing: 2px;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}

.wechat-bind-steps {
  margin: 0;
  padding-left: 20px;
  line-height: 1.7;
}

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
