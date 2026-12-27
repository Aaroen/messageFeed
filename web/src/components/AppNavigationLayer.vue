<script setup lang="ts">
import { computed, nextTick, ref, watch, type Component, type StyleValue } from 'vue'
import { MessageSquare, PanelLeftOpen, Moon, Settings, Sun, X } from '@lucide/vue'

type ManagementItem = {
  key: string
  label: string
  icon: Component
  ownerOnly?: boolean
}

const props = withDefaults(
  defineProps<{
    navigationVisible?: boolean
    navOpenButtonStyle?: StyleValue
    navOpenButtonInteractive?: boolean
    navOpenButtonPinned?: boolean
    cornerButtonLabel?: string
    navigationScrimStyle?: StyleValue
    navigationPanelStyle?: StyleValue
    managementItems?: ManagementItem[]
    selectedKeys?: string[]
    darkTheme?: boolean
    settingsActive?: boolean
    agentRouteActive?: boolean
    agentSessionsOpen?: boolean
    authenticated?: boolean | null
  }>(),
  {
    navigationVisible: false,
    navOpenButtonStyle: undefined,
    navOpenButtonInteractive: true,
    navOpenButtonPinned: false,
    cornerButtonLabel: '打开导航',
    navigationScrimStyle: undefined,
    navigationPanelStyle: undefined,
    managementItems: () => [],
    selectedKeys: () => [],
    darkTheme: false,
    settingsActive: false,
    agentRouteActive: false,
    agentSessionsOpen: false,
    authenticated: null,
  },
)

const emit = defineEmits<{
  (event: 'corner-click'): void
  (event: 'close-navigation'): void
  (event: 'go-home'): void
  (event: 'menu-click', key: string): void
  (event: 'toggle-theme'): void
  (event: 'open-settings'): void
  (event: 'open-login'): void
  (event: 'agent-toggle-sessions'): void
}>()

const topRightHidden = computed(() => !props.agentRouteActive || (props.navOpenButtonPinned && props.agentSessionsOpen))

const panel = ref<HTMLElement | null>(null)
const opener = ref<HTMLButtonElement | null>(null)
const readingKeys = new Set(['sources', 'favorites', 'history'])
const sections = computed(() => [
  { label: '阅读', items: props.managementItems.filter(item => readingKeys.has(item.key)) },
  { label: '设置', items: props.managementItems.filter(item => !readingKeys.has(item.key) && !item.ownerOnly) },
  { label: '管理员', items: props.managementItems.filter(item => item.ownerOnly) },
].filter(section => section.items.length))

watch(() => props.navigationVisible, async (visible) => {
  await nextTick()
  if (visible !== props.navigationVisible) return
  if (visible) panel.value?.focus({ preventScroll: true })
  else opener.value?.focus({ preventScroll: true })
})

function handleOpenButton() {
  emit('corner-click')
}

function keepFocusInPanel(event: KeyboardEvent) {
  const controls = panel.value?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')
  if (!controls?.length) return
  const first = controls[0]
  const last = controls[controls.length - 1]
  const active = document.activeElement
  if (event.shiftKey && (active === first || active === panel.value)) {
    event.preventDefault()
    last?.focus()
  } else if (!event.shiftKey && active === last) {
    event.preventDefault()
    first?.focus()
  }
}
</script>

<template>
  <button
    v-if="!navigationVisible"
    ref="opener"
    class="nav-open-button"
    :class="{ 'nav-open-button--pinned': navOpenButtonPinned }"
    :style="navOpenButtonStyle"
    type="button"
    :aria-label="cornerButtonLabel"
    :title="cornerButtonLabel"
    :aria-expanded="navigationVisible"
    aria-controls="main-navigation-panel"
    :aria-hidden="!navOpenButtonInteractive ? 'true' : undefined"
    :tabindex="!navOpenButtonInteractive ? -1 : undefined"
    @pointerdown.stop
    @touchstart.stop
    @click="handleOpenButton"
  >
    <PanelLeftOpen aria-hidden="true" />
  </button>

  <button
    v-if="!navigationVisible"
    class="agent-top-right-button"
    :class="{ 'is-empty': topRightHidden }"
    type="button"
    aria-label="打开对话记录"
    title="对话记录"
    :aria-hidden="topRightHidden ? 'true' : undefined"
    :tabindex="topRightHidden ? -1 : undefined"
    @pointerdown.stop
    @touchstart.stop
    @click="emit('agent-toggle-sessions')"
  >
    <MessageSquare aria-hidden="true" />
  </button>

  <button
    v-show="navigationVisible"
    class="nav-scrim"
    type="button"
    aria-label="关闭导航"
    tabindex="-1"
    :style="navigationScrimStyle"
    @click="emit('close-navigation')"
  />

  <aside
    v-show="navigationVisible"
    id="main-navigation-panel"
    ref="panel"
    class="nav-panel"
    :style="navigationPanelStyle"
    aria-label="主导航"
    role="dialog"
    aria-modal="true"
    tabindex="-1"
    @keydown.esc.stop="emit('close-navigation')"
    @keydown.tab="keepFocusInPanel"
  >
    <div class="brand">
      <div class="brand-mark">MF</div>
      <button
        class="brand-home-button"
        type="button"
        aria-label="返回主页"
        @pointerdown.stop
        @touchstart.stop
        @click="emit('go-home')"
      >
        <div class="brand-title">messageFeed</div>
        <div class="brand-subtitle">信息阅读</div>
      </button>
      <button
        class="nav-close-button"
        type="button"
        aria-label="收起导航"
        title="收起导航"
        @pointerdown.stop
        @touchstart.stop
        @click="emit('close-navigation')"
      >
        <X aria-hidden="true" />
      </button>
    </div>

    <nav class="app-menu" aria-label="管理导航">
      <section v-for="section in sections" :key="section.label" class="nav-section" :aria-label="section.label">
        <h2>{{ section.label }}</h2>
        <button
          v-for="item in section.items"
          :key="item.key"
          class="nav-item"
          :class="{ 'nav-item--active': selectedKeys.includes(item.key) }"
          :aria-current="selectedKeys.includes(item.key) ? 'page' : undefined"
          type="button"
          @pointerdown.stop
          @touchstart.stop
          @click="emit('menu-click', item.key)"
        >
          <component :is="item.icon" aria-hidden="true" />
          <span>{{ item.label }}</span>
        </button>
      </section>
    </nav>

    <div class="nav-panel-footer">
      <button
        v-if="authenticated === false"
        class="nav-auth-banner"
        type="button"
        @pointerdown.stop
        @touchstart.stop
        @click="emit('open-login')"
      >
        <span class="nav-auth-banner__copy">
          <strong>当前为游客模式</strong>
          <span>登录同步订阅、记忆与全部设置</span>
        </span>
        <span class="nav-auth-banner__cta">登录</span>
      </button>

      <div class="nav-panel-actions">
        <button
          class="theme-icon-button"
          type="button"
          :aria-label="darkTheme ? '切换到日间模式' : '切换到深色模式'"
          :title="darkTheme ? '切换到日间模式' : '切换到深色模式'"
          @pointerdown.stop
          @touchstart.stop
          @click="emit('toggle-theme')"
        >
          <component :is="darkTheme ? Sun : Moon" />
        </button>

        <button
          class="settings-icon-button"
          :class="{ 'settings-icon-button--active': settingsActive }"
          type="button"
          aria-label="设置"
          @pointerdown.stop
          @touchstart.stop
          @click="emit('open-settings')"
        >
          <Settings />
        </button>
      </div>
    </div>
  </aside>
</template>
