<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { changePassword, deactivateAccount, listSessions, revokeSession, type CurrentAuth, type UserSession } from '@/api/auth'
import { formatAPIError } from '@/api/client'
import { formatTime } from './settingsFormat'

defineProps<{
  authStatus: CurrentAuth | null
}>()

const emit = defineEmits<{
  updated: []
  error: [message: string]
}>()

const currentPassword = ref('')
const newPassword = ref('')
const passwordChanging = ref(false)
const passwordChangeResult = ref('')
const deletePassword = ref('')
const confirmingAccountDelete = ref(false)
const accountDeleting = ref(false)
const accountDeleteResult = ref('')
const sessions = ref<UserSession[]>([])
const sessionsLoading = ref(false)
const sessionRevokingID = ref<number | null>(null)

async function loadSessions() {
  sessionsLoading.value = true
  try {
    sessions.value = await listSessions()
  } catch (error) {
    emit('error', formatAPIError(error))
  } finally {
    sessionsLoading.value = false
  }
}

async function changeCurrentPassword() {
  passwordChanging.value = true
  emit('error', '')
  passwordChangeResult.value = ''
  try {
    await changePassword({ current_password: currentPassword.value, new_password: newPassword.value })
    currentPassword.value = ''
    newPassword.value = ''
    passwordChangeResult.value = '密码已更新'
    emit('updated')
  } catch (error) {
    emit('error', formatAPIError(error))
  } finally {
    passwordChanging.value = false
  }
}

async function revokeUserSession(id: number, current: boolean) {
  sessionRevokingID.value = id
  emit('error', '')
  try {
    await revokeSession(id)
    if (current) {
      window.location.assign('/auth/login')
      return
    }
    await loadSessions()
  } catch (error) {
    emit('error', formatAPIError(error))
  } finally {
    sessionRevokingID.value = null
  }
}

async function deleteCurrentAccount() {
  accountDeleting.value = true
  emit('error', '')
  accountDeleteResult.value = ''
  try {
    await deactivateAccount({ current_password: deletePassword.value })
    accountDeleteResult.value = '账号已注销'
    window.location.assign('/auth/login')
  } catch (error) {
    emit('error', formatAPIError(error))
  } finally {
    accountDeleting.value = false
  }
}

onMounted(() => { void loadSessions() })
defineExpose({ refresh: loadSessions })
</script>

<template>
  <div class="settings-section-stack">
    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">账号密码</div>
          <div class="settings-panel__meta">更新当前登录账号的数据库密码</div>
        </div>
        <button class="settings-action-button settings-action-button--primary" type="button" :disabled="passwordChanging || !currentPassword || !newPassword" @click="changeCurrentPassword">
          {{ passwordChanging ? '更新中…' : '更新密码' }}
        </button>
      </div>
      <div class="settings-form-grid settings-form-grid--split">
        <label class="settings-field"><span>当前密码</span><input v-model="currentPassword" class="settings-input" type="password" autocomplete="current-password" /></label>
        <label class="settings-field"><span>新密码</span><input v-model="newPassword" class="settings-input" type="password" minlength="6" autocomplete="new-password" /></label>
      </div>
      <div v-if="passwordChangeResult" class="settings-inline-alert settings-inline-alert--success">{{ passwordChangeResult }}</div>
    </section>

    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">登录会话</div>
          <div class="settings-panel__meta">{{ sessionsLoading ? '加载中' : `${sessions.length} 个有效会话` }}</div>
        </div>
        <button class="settings-action-button" type="button" :disabled="sessionsLoading" @click="loadSessions">刷新</button>
      </div>
      <div class="settings-bindings">
        <div v-for="session in sessions" :key="session.id" class="settings-binding-row">
          <div>
            <div class="settings-binding-row__title">
              {{ session.current ? '当前会话' : `会话 ${session.id}` }}
              <span v-if="session.current" class="settings-status-pill settings-status-pill--ok">在线</span>
            </div>
            <div class="settings-binding-row__meta">{{ session.ip_address || '无 IP' }} / 最近 {{ formatTime(session.last_seen_at) }}</div>
          </div>
          <button class="settings-action-button settings-action-button--danger" type="button" :disabled="sessionRevokingID === session.id" @click="revokeUserSession(session.id, session.current)">
            {{ sessionRevokingID === session.id ? '撤销中' : '撤销' }}
          </button>
        </div>
        <div v-if="!sessions.length" class="settings-panel__meta">暂无有效会话</div>
      </div>
    </section>

    <section v-if="authStatus?.user?.role !== 'owner'" class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">账号注销</div>
          <div class="settings-panel__meta">注销后账号会被软删除并立即退出所有设备会话</div>
        </div>
        <div class="settings-panel__actions">
          <template v-if="confirmingAccountDelete">
            <button class="settings-action-button" type="button" :disabled="accountDeleting" @click="confirmingAccountDelete = false">
              取消
            </button>
            <button class="settings-action-button settings-action-button--danger" type="button" :disabled="accountDeleting || !deletePassword" @click="deleteCurrentAccount">
              {{ accountDeleting ? '注销中…' : '确认注销账号' }}
            </button>
          </template>
          <button v-else class="settings-action-button settings-action-button--danger" type="button" :disabled="accountDeleting || !deletePassword" @click="confirmingAccountDelete = true">
            注销账号
          </button>
        </div>
      </div>
      <label class="settings-field"><span>当前密码</span><input v-model="deletePassword" class="settings-input" type="password" autocomplete="current-password" /></label>
      <div v-if="confirmingAccountDelete" class="settings-inline-alert settings-inline-alert--warning" role="alert">
        请再次确认：注销后所有有效会话会立即失效，如需恢复需联系管理员操作。
      </div>
      <div v-if="accountDeleteResult" class="settings-inline-alert settings-inline-alert--success">{{ accountDeleteResult }}</div>
    </section>
  </div>
</template>
