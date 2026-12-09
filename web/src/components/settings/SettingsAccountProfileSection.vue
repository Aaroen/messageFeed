<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { AdminConfigStatus } from '@/api/adminConfig'
import { logout, updateUserProfile, type CurrentAuth, type UserProfile } from '@/api/auth'
import { formatAPIError } from '@/api/client'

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

const displayTitle = computed(() =>
  profileForm.value.display_name?.trim() || props.authStatus?.user?.display_name?.trim() || props.authStatus?.user?.username || '未登录',
)
const avatarInitial = computed(() => displayTitle.value.slice(0, 1).toUpperCase() || 'U')
const roleLabel = computed(() => (props.authStatus?.user?.role === 'owner' ? '管理员 (Owner)' : props.authStatus?.user?.role || '普通成员'))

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
  <div class="settings-section-stack">
    <section class="settings-panel settings-account-hero">
      <div class="settings-account-hero__identity">
        <div class="settings-avatar" aria-hidden="true">{{ avatarInitial }}</div>
        <div class="settings-account-hero__info">
          <div class="settings-account-hero__name">{{ displayTitle }}</div>
          <div class="settings-account-hero__sub">@{{ authStatus?.user?.username || 'guest' }}</div>
          <div class="settings-account-badges">
            <span class="settings-badge settings-badge--role">{{ roleLabel }}</span>
            <span v-if="authStatus?.authenticated" class="settings-badge settings-badge--ok">
              <span class="settings-badge__dot" aria-hidden="true" />
              在线会话
            </span>
            <span v-if="authStatus?.user?.password_configured" class="settings-badge">已设置密码</span>
          </div>
        </div>
      </div>
      <button class="settings-action-button settings-action-button--danger" type="button" :disabled="logoutLoading" @click="logoutCurrentUser">
        {{ logoutLoading ? '退出中…' : '退出登录' }}
      </button>
    </section>

    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">基本资料</div>
          <div class="settings-panel__meta">展示名称、地区时区与免打扰时段设置</div>
        </div>
        <button class="settings-action-button settings-action-button--primary" type="button" :disabled="profileSaving" @click="saveProfile">
          {{ profileSaving ? '保存中…' : '保存资料' }}
        </button>
      </div>
      <div class="settings-form-grid settings-form-grid--split">
        <label class="settings-field"><span>显示名</span><input v-model="profileForm.display_name" class="settings-input" type="text" autocomplete="name" placeholder="你的称呼" /></label>
        <label class="settings-field"><span>邮箱</span><input v-model="profileForm.email" class="settings-input" type="email" autocomplete="email" placeholder="name@example.com" /></label>
        <label class="settings-field"><span>时区</span><input v-model="profileForm.timezone" class="settings-input" type="text" autocomplete="off" placeholder="Asia/Shanghai" /></label>
        <label class="settings-field"><span>语言</span><input v-model="profileForm.language" class="settings-input" type="text" autocomplete="off" placeholder="zh-CN" /></label>
        <label class="settings-field"><span>地区</span><input v-model="profileForm.region" class="settings-input" type="text" autocomplete="off" placeholder="例如：CN / JP" /></label>
        <label class="settings-field"><span>免打扰时间</span><input v-model="profileForm.notification_quiet_hours" class="settings-input" type="text" autocomplete="off" placeholder="例如：23:00-08:00" /></label>
      </div>
      <div v-if="profileSaveResult && !isOwner" class="settings-inline-alert settings-inline-alert--success">{{ profileSaveResult }}</div>
    </section>

    <section v-if="isOwner" class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <div class="settings-panel__title">个人画像与助理上下文</div>
          <div class="settings-panel__meta">帮助订阅推荐和 AI 助理理解你的偏好领域与表达方式</div>
        </div>
        <button class="settings-action-button settings-action-button--primary" type="button" :disabled="profileSaving" @click="saveProfile">
          {{ profileSaving ? '保存中…' : '保存画像' }}
        </button>
      </div>
      <div class="settings-form-grid settings-form-grid--split">
        <label class="settings-field"><span>回复风格</span><input v-model="profileForm.reply_style" class="settings-input" type="text" autocomplete="off" placeholder="plain_text_short" /></label>
        <label class="settings-field"><span>风险偏好</span><input v-model="profileForm.risk_preference" class="settings-input" type="text" autocomplete="off" placeholder="例如：稳健 / 平衡 / 进取" /></label>
      </div>
      <label class="settings-field"><span>个人简介</span><textarea v-model="profileForm.bio" class="settings-textarea" rows="3" placeholder="简要描述你的背景与日常信息需求" /></label>
      <div class="settings-form-grid settings-form-grid--split">
        <label class="settings-field"><span>关注主题</span><textarea v-model="focusTopicsText" class="settings-textarea" rows="2" placeholder="用逗号或换行分隔，如：AI、Go、Cloudflare" /></label>
        <label class="settings-field"><span>屏蔽主题</span><textarea v-model="blockedTopicsText" class="settings-textarea" rows="2" placeholder="希望过滤的话题关键词" /></label>
        <label class="settings-field"><span>关注市场</span><textarea v-model="marketFocusText" class="settings-textarea" rows="2" placeholder="如：美股、港股、A股" /></label>
        <label class="settings-field"><span>关注标的</span><textarea v-model="instrumentFocusText" class="settings-textarea" rows="2" placeholder="如：NVDA、TSM、BTC" /></label>
      </div>
      <label class="settings-field"><span>Agent 补充备注</span><textarea v-model="profileForm.agent_notes" class="settings-textarea" rows="3" placeholder="希望助理长期遵守的补充要求" /></label>
      <div v-if="profileSaveResult" class="settings-inline-alert settings-inline-alert--success">{{ profileSaveResult }}</div>
    </section>
  </div>
</template>
