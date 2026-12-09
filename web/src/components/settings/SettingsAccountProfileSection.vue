<script setup lang="ts">
import { ref, watch } from 'vue'
import type { AdminConfigStatus } from '@/api/adminConfig'
import { logout, updateUserProfile, type CurrentAuth, type UserProfile } from '@/api/auth'
import { formatAPIError } from '@/api/client'
import { yesNo } from './settingsFormat'

const props = defineProps<{
  mode: 'account' | 'profile'
  authStatus: CurrentAuth | null
  configStatus: AdminConfigStatus | null
  isOwner: boolean
}>()

const emit = defineEmits<{
  updated: []
  error: [message: string]
}>()

const logoutLoading = ref(false)
const profileSaving = ref(false)
const profileSaveResult = ref('')
const profileForm = ref<UserProfile>({
  display_name: '',
  email: '',
  timezone: 'Asia/Shanghai',
  language: 'zh-CN',
  region: '',
  bio: '',
  focus_topics: [],
  blocked_topics: [],
  market_focus: [],
  instrument_focus: [],
  risk_preference: '',
  notification_quiet_hours: '',
  agent_notes: '',
  reply_style: 'plain_text_short',
  updated_at: '',
})
const focusTopicsText = ref('')
const blockedTopicsText = ref('')
const marketFocusText = ref('')
const instrumentFocusText = ref('')

function applyProfile(profile: UserProfile) {
  profileForm.value = {
    display_name: profile.display_name || '',
    email: profile.email || '',
    timezone: profile.timezone || 'Asia/Shanghai',
    language: profile.language || 'zh-CN',
    region: profile.region || '',
    bio: profile.bio || '',
    focus_topics: profile.focus_topics || [],
    blocked_topics: profile.blocked_topics || [],
    market_focus: profile.market_focus || [],
    instrument_focus: profile.instrument_focus || [],
    risk_preference: profile.risk_preference || '',
    notification_quiet_hours: profile.notification_quiet_hours || '',
    agent_notes: profile.agent_notes || '',
    reply_style: profile.reply_style || 'plain_text_short',
    updated_at: profile.updated_at,
  }
  focusTopicsText.value = profileForm.value.focus_topics.join('、')
  blockedTopicsText.value = profileForm.value.blocked_topics.join('、')
  marketFocusText.value = profileForm.value.market_focus.join('、')
  instrumentFocusText.value = profileForm.value.instrument_focus.join('、')
}

watch(() => props.authStatus?.profile, (profile) => {
  if (profile) applyProfile(profile)
}, { immediate: true })

function parseList(value: string) {
  return value.split(/[,\n，、]/).map((item) => item.trim()).filter(Boolean)
}

async function logoutCurrentUser() {
  logoutLoading.value = true
  emit('error', '')
  try {
    await logout()
    window.location.assign('/auth/login')
  } catch (error) {
    emit('error', formatAPIError(error))
  } finally {
    logoutLoading.value = false
  }
}

async function saveProfile() {
  profileSaving.value = true
  emit('error', '')
  profileSaveResult.value = ''
  try {
    const saved = await updateUserProfile({
      ...profileForm.value,
      focus_topics: parseList(focusTopicsText.value),
      blocked_topics: parseList(blockedTopicsText.value),
      market_focus: parseList(marketFocusText.value),
      instrument_focus: parseList(instrumentFocusText.value),
    })
    applyProfile(saved)
    profileSaveResult.value = '资料已更新'
    emit('updated')
  } catch (error) {
    emit('error', formatAPIError(error))
  } finally {
    profileSaving.value = false
  }
}
</script>

<template>
  <section v-if="mode === 'account'" class="settings-panel">
    <div class="settings-panel__header">
      <div>
        <div class="settings-panel__title">用户登录</div>
        <div class="settings-panel__meta">{{ authStatus?.authenticated ? 'session 已建立' : 'session 未建立' }}</div>
      </div>
      <button class="settings-action-button" type="button" :disabled="logoutLoading" @click="logoutCurrentUser">
        {{ logoutLoading ? '退出中' : '退出' }}
      </button>
    </div>
    <dl class="settings-description-list">
      <div><dt>账号</dt><dd>{{ authStatus?.user?.username || '未登录' }}</dd></div>
      <div><dt>角色</dt><dd>{{ authStatus?.user?.role || '未知' }}</dd></div>
      <div><dt>密码登录</dt><dd>{{ yesNo(authStatus?.login_enabled) }}</dd></div>
      <div><dt>数据库密码</dt><dd>{{ yesNo(authStatus?.user?.password_configured) }}</dd></div>
      <div v-if="configStatus">
        <dt>Cookie</dt>
        <dd>{{ configStatus.auth.session_cookie }} / {{ configStatus.auth.session_secure ? 'Secure' : 'Non-Secure' }}</dd>
      </div>
    </dl>
  </section>

  <section v-else class="settings-panel">
    <div class="settings-panel__header">
      <div>
        <div class="settings-panel__title">用户资料</div>
        <div class="settings-panel__meta">{{ isOwner ? '供通知和后续 Agent 上下文使用' : '基础账号信息' }}</div>
      </div>
      <button class="settings-action-button" type="button" :disabled="profileSaving" @click="saveProfile">
        {{ profileSaving ? '保存中' : '保存' }}
      </button>
    </div>
    <div class="settings-form-grid settings-form-grid--split">
      <label class="settings-field"><span>显示名</span><input v-model="profileForm.display_name" class="settings-input" type="text" autocomplete="name" /></label>
      <label class="settings-field"><span>邮箱</span><input v-model="profileForm.email" class="settings-input" type="email" autocomplete="email" /></label>
      <label class="settings-field"><span>时区</span><input v-model="profileForm.timezone" class="settings-input" type="text" autocomplete="off" /></label>
      <label class="settings-field"><span>语言</span><input v-model="profileForm.language" class="settings-input" type="text" autocomplete="off" /></label>
      <label class="settings-field"><span>地区</span><input v-model="profileForm.region" class="settings-input" type="text" autocomplete="off" /></label>
      <label v-if="isOwner" class="settings-field"><span>回复风格</span><input v-model="profileForm.reply_style" class="settings-input" type="text" autocomplete="off" /></label>
    </div>
    <label v-if="isOwner" class="settings-field"><span>个人画像</span><textarea v-model="profileForm.bio" class="settings-textarea" rows="3" /></label>
    <div v-if="isOwner" class="settings-form-grid settings-form-grid--split">
      <label class="settings-field"><span>关注主题</span><textarea v-model="focusTopicsText" class="settings-textarea" rows="2" /></label>
      <label class="settings-field"><span>屏蔽主题</span><textarea v-model="blockedTopicsText" class="settings-textarea" rows="2" /></label>
      <label class="settings-field"><span>关注市场</span><textarea v-model="marketFocusText" class="settings-textarea" rows="2" /></label>
      <label class="settings-field"><span>关注标的</span><textarea v-model="instrumentFocusText" class="settings-textarea" rows="2" /></label>
      <label class="settings-field"><span>风险偏好</span><input v-model="profileForm.risk_preference" class="settings-input" type="text" autocomplete="off" /></label>
      <label class="settings-field"><span>免打扰时间</span><input v-model="profileForm.notification_quiet_hours" class="settings-input" type="text" autocomplete="off" /></label>
    </div>
    <label v-if="isOwner" class="settings-field"><span>Agent 备注</span><textarea v-model="profileForm.agent_notes" class="settings-textarea" rows="3" /></label>
    <div v-if="profileSaveResult" class="settings-inline-alert settings-inline-alert--success">{{ profileSaveResult }}</div>
  </section>
</template>
