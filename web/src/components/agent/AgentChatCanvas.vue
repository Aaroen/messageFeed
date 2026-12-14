<script setup lang="ts">
import { ref, watch } from 'vue'
import AgentWorkspaceShell from '@/components/agent/AgentWorkspaceShell.vue'
import FluidLoader from '@/components/FluidLoader.vue'

withDefaults(
  defineProps<{
    sessions: { id: number; title: string; isPrimary?: boolean }[]
    activeID: number
    sessionBusy?: boolean
    canManageSessions?: boolean
    loading?: boolean
    empty?: boolean
    welcomeHint?: string
    showJumpButton?: boolean
    keyboardOpen?: boolean
    dragging?: boolean
    messageListClass?: string | Record<string, boolean> | (string | Record<string, boolean>)[]
  }>(),
  {
    sessionBusy: false,
    canManageSessions: false,
    loading: false,
    empty: false,
    welcomeHint: '助理随时都在',
    showJumpButton: false,
    keyboardOpen: false,
    dragging: false,
    messageListClass: undefined,
  },
)

const emit = defineEmits<{
  selectSession: [id: number]
  prefetchSession: [id: number]
  renameSession: [id: number, title: string]
  deleteSession: [id: number]
  scroll: [event: Event]
  scrollAreaChange: [element: HTMLElement | null]
  jumpLatest: []
  paste: [event: ClipboardEvent]
  dragenter: [event: DragEvent]
  dragover: [event: DragEvent]
  dragleave: [event: DragEvent]
  drop: [event: DragEvent]
}>()

const scrollArea = ref<HTMLElement | null>(null)
watch(scrollArea, (el) => emit('scrollAreaChange', el), { immediate: true })
defineExpose({ scrollArea })
</script>

<template>
  <AgentWorkspaceShell
    :sessions="sessions"
    :active-i-d="activeID"
    :session-busy="sessionBusy"
    :can-manage-sessions="canManageSessions"
    @select-session="emit('selectSession', $event)"
    @prefetch-session="emit('prefetchSession', $event)"
    @rename-session="(id, title) => emit('renameSession', id, title)"
    @delete-session="emit('deleteSession', $event)"
  >
    <template #sessions-footer><slot name="sessions-footer" /></template>
    <slot name="banners" />
    <div
      ref="scrollArea"
      class="agent-chat-messages"
      :class="messageListClass"
      aria-label="对话消息"
      @scroll.passive="emit('scroll', $event)"
    >
      <slot v-if="loading" name="loading">
        <div class="agent-chat-welcome"><FluidLoader :size="88" /></div>
      </slot>
      <div v-else-if="empty" class="agent-chat-welcome">
        <div class="agent-chat-welcome-content">
          <FluidLoader :size="88" />
          <p class="agent-chat-welcome-hint">{{ welcomeHint }}</p>
          <slot name="welcome-extra" />
        </div>
      </div>
      <slot name="before-messages" />
      <div class="agent-chat-column">
        <slot />
      </div>
    </div>
    <div
      class="agent-chat-composer"
      :class="{ 'is-dragging': dragging, 'is-keyboard-open': keyboardOpen }"
      @paste="emit('paste', $event)"
      @dragenter.prevent="emit('dragenter', $event)"
      @dragover="emit('dragover', $event)"
      @dragleave="emit('dragleave', $event)"
      @drop="emit('drop', $event)"
    >
      <button v-if="showJumpButton" class="agent-chat-jump" type="button" @click="emit('jumpLatest')">查看最新消息</button>
      <slot name="composer-before" />
      <slot name="composer" />
      <slot name="composer-after" />
    </div>
  </AgentWorkspaceShell>
</template>

<style scoped>
.agent-chat-messages {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: calc(var(--feed-header-height, 56px) + 14px) 28px 124px;
}

.agent-chat-column {
  width: min(100%, 712px);
  margin: 0 auto;
}

.agent-chat-welcome {
  flex: 1 1 auto;
  width: 100%;
  min-height: 100%;
  display: grid;
  place-items: center;
  text-align: center;
  padding: 0;
}

.agent-chat-welcome-content {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 14px;
  transform: translateY(-20px);
}

.agent-chat-welcome-hint {
  margin: 0;
  font-size: 14px;
  font-weight: 500;
  letter-spacing: 0.04em;
  color: var(--mf-text-muted);
  text-align: center;
}

.agent-chat-composer {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 18px;
  z-index: var(--mf-z-composer, 25);
  width: min(100%, 748px);
  margin: 0 auto;
  padding: 8px 28px;
  border: 0;
  background: transparent;
  pointer-events: none;
}

.agent-chat-composer > * {
  pointer-events: auto;
}

.agent-chat-composer.is-dragging {
  outline: 2px dashed color-mix(in oklab, var(--mf-primary) 55%, transparent);
  outline-offset: 4px;
  border-radius: 14px;
}

.agent-chat-jump {
  position: absolute;
  top: -42px;
  left: 50%;
  transform: translateX(-50%);
  border: 1px solid color-mix(in oklab, #fff 74%, var(--mf-border-strong, var(--mf-border)));
  background: color-mix(in oklab, var(--mf-surface) 60%, transparent);
  -webkit-backdrop-filter: blur(24px) saturate(210%);
  backdrop-filter: blur(24px) saturate(210%);
  box-shadow: inset 0 1px 0.5px rgb(255 255 255 / 90%), inset 0 -1px 0 rgb(255 255 255 / 26%), 0 8px 24px rgb(0 0 0 / 14%), 0 2px 6px rgb(0 0 0 / 8%);
  padding: 6px 14px;
  border-radius: 20px;
  font-size: 12px;
  color: var(--mf-text);
  cursor: pointer;
}

:global(body[data-theme='dark']) .agent-chat-jump {
  border-color: rgb(255 255 255 / 22%);
  background: linear-gradient(rgb(255 255 255 / 12%), rgb(255 255 255 / 7%));
  box-shadow: inset 0 1px 0.5px rgb(255 255 255 / 26%), inset 0 -1px 0 rgb(255 255 255 / 8%), 0 10px 28px rgb(0 0 0 / 48%), 0 2px 8px rgb(0 0 0 / 32%);
}

@container (max-width: 630px) {
  .agent-chat-messages {
    padding-inline: 17px;
  }

  .agent-chat-composer {
    padding-inline: 14px;
  }
}

@media (max-width: 799px) {
  .agent-chat-messages {
    display: flex;
    flex-direction: column;
    flex: 1 0 auto;
    height: auto;
    min-height: 0;
    overflow: visible;
    overscroll-behavior: auto;
    padding: calc(var(--feed-header-height, 56px) + 22px) 12px calc(124px + env(safe-area-inset-bottom, 0px));
  }

  .agent-chat-welcome {
    flex: 1 1 auto;
    min-height: 0;
  }

  .agent-chat-composer {
    position: sticky;
    right: auto;
    bottom: calc(max(14px, env(safe-area-inset-bottom, 0px) + 10px) + var(--agent-keyboard-offset, 0px));
    left: auto;
    z-index: var(--mf-z-composer, 25);
    width: auto;
    margin: 0;
    padding: 6px 8px 0;
    border: 0;
    background: transparent;
    pointer-events: none;
  }

  .agent-chat-composer.is-keyboard-open {
    bottom: calc(6px + var(--agent-keyboard-offset, 0px));
    padding-bottom: 6px;
  }
}
</style>
