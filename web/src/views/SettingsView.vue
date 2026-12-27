<script setup lang="ts">
import { computed, defineAsyncComponent, inject, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { RefreshCw } from '@lucide/vue'
import { getAdminConfigStatus, type AdminConfigStatus } from '@/api/adminConfig'
import { getCurrentAuth, type CurrentAuth } from '@/api/auth'
import { formatAPIError } from '@/api/client'
import { appPushRouteKey } from '@/composables/useAppNavigationActions'

const SettingsAccountProfileSection = defineAsyncComponent(() => import('@/components/settings/SettingsAccountProfileSection.vue'))
const SettingsSecuritySection = defineAsyncComponent(() => import('@/components/settings/SettingsSecuritySection.vue'))
const SettingsSlackSection = defineAsyncComponent(() => import('@/components/settings/SettingsSlackSection.vue'))
const SettingsWeChatSection = defineAsyncComponent(() => import('@/components/settings/SettingsWeChatSection.vue'))
const SettingsPreferencesSection = defineAsyncComponent(() => import('@/components/settings/SettingsPreferencesSection.vue'))
const SettingsModelSection = defineAsyncComponent(() => import('@/components/settings/SettingsModelSection.vue'))
const SettingsKeenableSection = defineAsyncComponent(() => import('@/components/settings/SettingsKeenableSection.vue'))
const SettingsPersonaSection = defineAsyncComponent(() => import('@/components/settings/SettingsPersonaSection.vue'))
const SettingsAdminSection = defineAsyncComponent(() => import('@/components/settings/SettingsAdminSection.vue'))
const SettingsContextSection = defineAsyncComponent(() => import('@/components/settings/SettingsContextSection.vue'))
const SettingsUsageSection = defineAsyncComponent(() => import('@/components/settings/SettingsUsageSection.vue'))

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
const tabsNavRef = ref<HTMLElement | null>(null)
const tabsCanScrollLeft = ref(false)
const tabsCanScrollRight = ref(false)

function updateTabsScrollHints() {
  const el = tabsNavRef.value
  if (!el) {
    tabsCanScrollLeft.value = false
    tabsCanScrollRight.value = false
    return
  }
  const maxScroll = Math.max(0, el.scrollWidth - el.clientWidth)
  tabsCanScrollLeft.value = el.scrollLeft > 4
  tabsCanScrollRight.value = maxScroll - el.scrollLeft > 4
}

async function syncActiveTabIntoView(behavior: ScrollBehavior = 'smooth') {
  await nextTick()
  const el = tabsNavRef.value
  if (!el) return
  const activeTab = el.querySelector<HTMLElement>('.settings-tab.is-active')
  if (activeTab && typeof activeTab.scrollIntoView === 'function') {
    activeTab.scrollIntoView({ behavior, inline: 'center', block: 'nearest' })
  }
  updateTabsScrollHints()
}

const isOwner = computed(() => authStatus.value?.user?.role === 'owner')
const activeSettingsSection = computed(() => typeof route.meta.settingsSection === 'string' ? route.meta.settingsSection : 'account')
const activeSettingsPanel = computed(() => {
  if (activeSettingsSection.value !== 'notifications') return activeSettingsSection.value
  return route.params.channel === 'wechat' ? 'wechat' : 'slack'
})

type SettingsTabItem = {
  id: string
  title: string
  path: string
}

const allowedSections = computed(() => {
  const base = ['account', 'profile', 'security', 'preferences', 'notifications', 'model', 'keenable', 'persona', 'agent-policy', 'usage']
  if (!isOwner.value) return base
  return [...base, 'overview', 'invites', 'users', 'runtime', 'tests', 'context']
})

const groupTabs = computed<SettingsTabItem[]>(() => {
  const section = activeSettingsSection.value
  if (['account', 'profile', 'security'].includes(section)) {
    return [
      { id: 'account', title: '账户与资料', path: '/settings/account' },
      { id: 'security', title: '安全与会话', path: '/settings/security' },
    ]
  }
  if (['preferences', 'notifications'].includes(section)) {
    const tabs: SettingsTabItem[] = [
      { id: 'preferences', title: '阅读与提醒', path: '/settings/preferences' },
      { id: 'slack', title: 'Slack 通知', path: '/settings/notifications/slack' },
      { id: 'wechat', title: '微信通知', path: '/settings/notifications/wechat' },
    ]
    return tabs
  }
  if (['model', 'keenable', 'persona', 'agent-policy', 'usage', 'context'].includes(section)) {
    const tabs: SettingsTabItem[] = [
      { id: 'model', title: '模型配置', path: '/settings/model' },
      { id: 'keenable', title: 'Keenable 搜索', path: '/settings/keenable' },
      { id: 'persona', title: '人设与记忆', path: '/settings/persona' },
      { id: 'agent-policy', title: 'Agent 策略', path: '/settings/agent-policy' },
      { id: 'usage', title: '用量与上下文', path: '/settings/usage' },
    ]
    if (isOwner.value) {
      tabs.push({ id: 'context', title: '上下文边界', path: '/settings/context' })
    }
    return tabs
  }
  if (isOwner.value) {
    return [
      { id: 'overview', title: '系统概览', path: '/settings/overview' },
      { id: 'users', title: '用户管理', path: '/settings/users' },
      { id: 'invites', title: '邀请码', path: '/settings/invites' },
      { id: 'runtime', title: '运行配置', path: '/settings/runtime' },
      { id: 'tests', title: '连通性测试', path: '/settings/tests' },
    ]
  }
  return []
})

function isTabActive(tabId: string) {
  if (tabId === 'account' && activeSettingsSection.value === 'profile') return true
  if (activeSettingsSection.value === 'notifications') return activeSettingsPanel.value === tabId
  return activeSettingsSection.value === tabId
}

const isAdminPanel = computed(() => ['overview', 'invites', 'users', 'runtime', 'tests'].includes(activeSettingsPanel.value))

function openTab(event: MouseEvent, path: string) {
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
    if (authStatus.value.authenticated && !allowedSections.value.includes(activeSettingsSection.value)) {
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

onMounted(() => {
  void refreshPage().catch(() => undefined)
  void syncActiveTabIntoView('auto')
  if (typeof window !== 'undefined') {
    window.addEventListener('resize', updateTabsScrollHints, { passive: true })
  }
})
onBeforeUnmount(() => {
  if (typeof window !== 'undefined') {
    window.removeEventListener('resize', updateTabsScrollHints)
  }
})
watch(activeSettingsPanel, () => {
  void refreshPage().catch(() => undefined)
  void syncActiveTabIntoView('smooth')
})
watch(groupTabs, () => {
  void syncActiveTabIntoView('auto')
})
defineExpose({ refreshPage })
</script>

<template>
  <section class="settings-page" :data-settings-section="activeSettingsSection">
    <main class="settings-content">
      <div class="settings-toolbar">
        <div
          v-if="groupTabs.length"
          class="settings-tabs-wrap"
          :class="{ 'is-scrollable-left': tabsCanScrollLeft, 'is-scrollable-right': tabsCanScrollRight }"
        >
          <nav
            ref="tabsNavRef"
            class="settings-tabs"
            aria-label="设置子项"
            data-horizontal-scroll
            @scroll.passive="updateTabsScrollHints"
          >
            <a
              v-for="tab in groupTabs"
              :key="tab.id"
              class="settings-tab"
              :class="{ 'is-active': isTabActive(tab.id) }"
              :href="tab.path"
              :aria-current="isTabActive(tab.id) ? 'page' : undefined"
              @click="openTab($event, tab.path)"
            >
              {{ tab.title }}
            </a>
          </nav>
        </div>
        <button class="settings-refresh-button" type="button" aria-label="刷新" :disabled="authLoading || configLoading" @click="refreshPage">
          <RefreshCw :class="{ 'is-spinning': authLoading || configLoading }" aria-hidden="true" />
          <span>{{ authLoading || configLoading ? '刷新中' : '刷新' }}</span>
        </button>
      </div>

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
      <SettingsWeChatSection
        v-else-if="activeSettingsPanel === 'wechat'"
        ref="activeSectionRef"
        :auth-status="authStatus"
        :is-owner="isOwner"
        @updated="loadAuthStatus"
        @error="authError = $event"
      />
      <SettingsPreferencesSection
        v-else-if="activeSettingsPanel === 'preferences' || activeSettingsPanel === 'agent-policy'"
        ref="activeSectionRef"
        :mode="activeSettingsPanel === 'agent-policy' ? 'agent' : 'reading'"
      />
      <SettingsModelSection
        v-else-if="activeSettingsPanel === 'model'"
        ref="activeSectionRef"
        :is-owner="isOwner"
      />
      <SettingsKeenableSection
        v-else-if="activeSettingsPanel === 'keenable'"
        ref="activeSectionRef"
        @error="authError = $event"
      />
      <SettingsPersonaSection
        v-else-if="activeSettingsPanel === 'persona'"
        ref="activeSectionRef"
        @error="authError = $event"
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
      <SettingsUsageSection
        v-else-if="activeSettingsPanel === 'usage'"
        ref="activeSectionRef"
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
