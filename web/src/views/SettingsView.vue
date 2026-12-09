<script setup lang="ts">
import { computed, defineAsyncComponent, inject, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { getAdminConfigStatus, type AdminConfigStatus } from '@/api/adminConfig'
import { getCurrentAuth, type CurrentAuth } from '@/api/auth'
import { formatAPIError } from '@/api/client'
import { appPushRouteKey } from '@/composables/useAppNavigationActions'

const SettingsAccountProfileSection = defineAsyncComponent(() => import('@/components/settings/SettingsAccountProfileSection.vue'))
const SettingsSecuritySection = defineAsyncComponent(() => import('@/components/settings/SettingsSecuritySection.vue'))
const SettingsSlackSection = defineAsyncComponent(() => import('@/components/settings/SettingsSlackSection.vue'))
const SettingsPreferencesSection = defineAsyncComponent(() => import('@/components/settings/SettingsPreferencesSection.vue'))
const SettingsModelSection = defineAsyncComponent(() => import('@/components/settings/SettingsModelSection.vue'))
const SettingsAdminSection = defineAsyncComponent(() => import('@/components/settings/SettingsAdminSection.vue'))
const SettingsContextSection = defineAsyncComponent(() => import('@/components/settings/SettingsContextSection.vue'))

const route = useRoute()
const router = useRouter()
const pushRoute = inject(appPushRouteKey)!
const authStatus = ref<CurrentAuth | null>(null)
const authLoading = ref(false)
const authError = ref('')
const configStatus = ref<AdminConfigStatus | null>(null)
const configLoading = ref(false)
const configError = ref('')
const activeSectionRef = ref<{ refresh?: () => Promise<void> | void } | null>(null)

const isOwner = computed(() => authStatus.value?.user?.role === 'owner')
const notificationChannels = [{ id: 'slack', title: 'Slack', path: '/settings/notifications/slack' }]
const activeSettingsSection = computed(() => typeof route.meta.settingsSection === 'string' ? route.meta.settingsSection : 'account')
const activeSettingsPanel = computed(() => activeSettingsSection.value === 'notifications' ? 'slack' : activeSettingsSection.value)

const settingsSections = computed(() => {
  const sections = [
    { id: 'account', title: '账户', meta: '登录状态' },
    { id: 'profile', title: '资料', meta: isOwner.value ? '用户画像' : '基础信息' },
    { id: 'security', title: '安全', meta: '密码与会话' },
    { id: 'notifications', title: '即时通知', meta: '通知渠道与账号绑定' },
    { id: 'preferences', title: '偏好', meta: '阅读行为' },
    { id: 'model', title: '模型配置', meta: 'Agent 供应商' },
  ]
  if (!isOwner.value) return sections
  return [
    ...sections,
    { id: 'overview', title: '系统概览', meta: '运行状态' },
    { id: 'invites', title: '邀请码', meta: '注册入口' },
    { id: 'users', title: '用户管理', meta: '账号列表' },
    { id: 'runtime', title: '运行配置', meta: '环境与端点' },
    { id: 'tests', title: '连通性测试', meta: 'AI 连通性' },
    { id: 'context', title: '上下文', meta: 'Agent 边界' },
  ]
})

const activeSectionTitle = computed(() => settingsSections.value.find((s) => s.id === activeSettingsSection.value)?.title || '设置')
const activeSectionMeta = computed(() => settingsSections.value.find((s) => s.id === activeSettingsSection.value)?.meta || '')
const isAdminPanel = computed(() => ['overview', 'invites', 'users', 'runtime', 'tests'].includes(activeSettingsPanel.value))

function openNotificationChannel(event: MouseEvent, path: string) {
  if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  event.preventDefault()
  void pushRoute(path)
}

async function loadAdminConfig() {
  configLoading.value = true
  configError.value = ''
  try { configStatus.value = await getAdminConfigStatus() }
  catch (error) { configError.value = formatAPIError(error) }
  finally { configLoading.value = false }
}

async function loadAuthStatus() {
  authLoading.value = true
  authError.value = ''
  try {
    authStatus.value = await getCurrentAuth()
    if (authStatus.value.authenticated && !settingsSections.value.some((s) => s.id === activeSettingsSection.value)) {
      void router.replace('/settings/account')
    }
  } catch (error) {
    authError.value = formatAPIError(error)
  } finally {
    authLoading.value = false
  }
}

async function refreshPage() {
  await loadAuthStatus()
  if (isOwner.value && ['overview', 'runtime', 'tests'].includes(activeSettingsPanel.value)) {
    await loadAdminConfig()
  } else if (!isOwner.value) {
    configStatus.value = null
    configError.value = ''
  }
  await activeSectionRef.value?.refresh?.()
}

onMounted(() => { void refreshPage().catch(() => undefined) })
watch(activeSettingsPanel, () => { void refreshPage().catch(() => undefined) })
defineExpose({ refreshPage })
</script>

<template>
  <section class="settings-page" :data-settings-section="activeSettingsSection">
    <main class="settings-content">
      <header class="settings-content__header">
        <div>
          <h1>{{ activeSectionTitle }}</h1>
          <p>{{ activeSectionMeta }}</p>
        </div>
        <button class="settings-action-button" type="button" :disabled="authLoading || configLoading" @click="refreshPage">
          {{ authLoading || configLoading ? '刷新中' : '刷新' }}
        </button>
      </header>

      <nav v-if="activeSettingsSection === 'notifications'" class="settings-notification-nav" aria-label="通知渠道">
        <a
          v-for="channel in notificationChannels"
          :key="channel.id"
          :href="channel.path"
          :aria-current="activeSettingsPanel === channel.id ? 'page' : undefined"
          @click="openNotificationChannel($event, channel.path)"
        >{{ channel.title }}</a>
      </nav>

      <div v-if="authError" class="settings-inline-alert settings-inline-alert--warning">{{ authError }}</div>

      <SettingsAccountProfileSection
        v-if="activeSettingsPanel === 'account' || activeSettingsPanel === 'profile'"
        ref="activeSectionRef"
        :mode="activeSettingsPanel"
        :auth-status="authStatus"
        :config-status="configStatus"
        :is-owner="isOwner"
        @updated="loadAuthStatus"
        @error="authError = $event"
      />
      <SettingsSecuritySection
        v-else-if="activeSettingsPanel === 'security'"
        ref="activeSectionRef"
        :auth-status="authStatus"
        @updated="loadAuthStatus"
        @error="authError = $event"
      />
      <SettingsSlackSection
        v-else-if="activeSettingsPanel === 'slack'"
        ref="activeSectionRef"
        :auth-status="authStatus"
        :is-owner="isOwner"
        @updated="loadAuthStatus"
        @error="authError = $event"
      />
      <SettingsPreferencesSection
        v-else-if="activeSettingsPanel === 'preferences'"
        ref="activeSectionRef"
      />
      <SettingsModelSection
        v-else-if="activeSettingsPanel === 'model'"
        ref="activeSectionRef"
        :is-owner="isOwner"
      />
      <SettingsAdminSection
        v-else-if="isAdminPanel && isOwner"
        ref="activeSectionRef"
        :section="(activeSettingsPanel as 'overview' | 'invites' | 'users' | 'runtime' | 'tests')"
        :auth-status="authStatus"
        :config-status="configStatus"
        :config-loading="configLoading"
        :config-error="configError"
        @refresh-config="loadAdminConfig"
        @error="authError = $event"
      />
      <SettingsContextSection
        v-else-if="activeSettingsPanel === 'context' && isOwner"
        ref="activeSectionRef"
        @error="authError = $event"
      />
    </main>
  </section>
</template>

<style scoped>
.settings-notification-nav { display: flex; flex-wrap: wrap; gap: 8px; }
.settings-notification-nav a {
  display: inline-flex;
  align-items: center;
  min-block-size: 44px;
  padding-inline: 14px;
  border: 1px solid var(--mf-border);
  border-radius: 8px;
  color: var(--mf-text);
  text-decoration: none;
}
.settings-notification-nav a:hover,
.settings-notification-nav a[aria-current='page'] {
  background: var(--mf-surface-raised);
  color: var(--mf-primary-strong);
  text-decoration: underline;
  text-underline-offset: 0.25em;
}
.settings-notification-nav a:focus-visible { outline: 2px solid var(--mf-primary-strong); outline-offset: 2px; }
</style>
