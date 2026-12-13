<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { LayoutGrid, GitBranch, Clock, X, PanelLeftClose, MessageSquare, Plus, Pencil, Trash2, Check } from '@lucide/vue'
import { registerAgentTopBarHandlers, syncAgentPanelStates } from '@/composables/useAgentTopBarBridge'

defineProps<{
  sessions: { id: number; title: string; isPrimary?: boolean }[]
  activeID: number
  sessionBusy?: boolean
  canManageSessions?: boolean
  detailsLabel?: string
}>()
const emit = defineEmits<{
  selectSession: [id: number]
  prefetchSession: [id: number]
  toggleDetails: []
  renameSession: [id: number, title: string]
  deleteSession: [id: number]
}>()
const sessionsID = useId()
const detailsID = useId()
const leftMedia = window.matchMedia('(min-width: 800px)')
const rightMedia = window.matchMedia('(min-width: 1190px)')
const leftDocked = ref(leftMedia.matches)
const rightDocked = ref(rightMedia.matches)
const sessionsOpen = ref(true)
const detailsOpen = ref(true)
const drawer = ref<'sessions' | 'details' | null>(null)
const sessionsDialog = ref<HTMLDialogElement | null>(null)
const detailsDialog = ref<HTMLDialogElement | null>(null)
const detailsToggle = ref<HTMLButtonElement | null>(null)

const editingSessionID = ref(0)
const editingTitle = ref('')
const confirmingDeleteID = ref(0)

function startRename(session: { id: number; title: string }) {
  confirmingDeleteID.value = 0
  editingSessionID.value = session.id
  editingTitle.value = session.title
}

function submitRename(id: number) {
  const title = editingTitle.value.trim()
  if (title) emit('renameSession', id, title)
  editingSessionID.value = 0
}

function cancelRename() {
  editingSessionID.value = 0
  editingTitle.value = ''
}

function requestDelete(id: number) {
  editingSessionID.value = 0
  if (confirmingDeleteID.value === id) {
    confirmingDeleteID.value = 0
    emit('deleteSession', id)
  } else {
    confirmingDeleteID.value = id
  }
}

function syncViewport() {
  if (leftMedia.matches) sessionsDialog.value?.close()
  if (rightMedia.matches) detailsDialog.value?.close()
  leftDocked.value = leftMedia.matches
  rightDocked.value = rightMedia.matches
}

function openDrawer(side: 'sessions' | 'details', dialog: HTMLDialogElement | null) {
  if (!dialog) return
  dialog.showModal()
  drawer.value = side
}

function toggleSessions() {
  if (leftDocked.value) sessionsOpen.value = !sessionsOpen.value
  else openDrawer('sessions', sessionsDialog.value)
}

function openDetails() {
  if (rightDocked.value) detailsOpen.value = true
  else openDrawer('details', detailsDialog.value)
}

function toggleDetails() {
  if (rightDocked.value && detailsOpen.value) detailsOpen.value = false
  else {
    emit('toggleDetails')
    openDetails()
  }
}

function closeDetails() {
  if (!rightDocked.value) detailsDialog.value?.close()
  else {
    detailsOpen.value = false
    nextTick(() => detailsToggle.value?.focus())
  }
}

function closePanels() {
  sessionsDialog.value?.close()
  detailsDialog.value?.close()
  drawer.value = null
}

function dismissOutside(event: MouseEvent) {
  if (event.target === event.currentTarget) (event.currentTarget as HTMLDialogElement).close()
}

function selectSession(id: number) {
  confirmingDeleteID.value = 0
  editingSessionID.value = 0
  sessionsDialog.value?.close()
  emit('selectSession', id)
}

let unregisterTopBarHandlers: (() => void) | null = null

watch([sessionsOpen, detailsOpen, drawer], () => {
  syncAgentPanelStates(
    leftDocked.value ? sessionsOpen.value : drawer.value === 'sessions',
    rightDocked.value ? detailsOpen.value : drawer.value === 'details',
  )
}, { immediate: true })

onMounted(() => {
  leftMedia.addEventListener('change', syncViewport)
  rightMedia.addEventListener('change', syncViewport)
  syncViewport()
  unregisterTopBarHandlers = registerAgentTopBarHandlers({
    toggleSessions,
    toggleDetails,
  })
})
onBeforeUnmount(() => {
  unregisterTopBarHandlers?.()
  unregisterTopBarHandlers = null
  closePanels()
  leftMedia.removeEventListener('change', syncViewport)
  rightMedia.removeEventListener('change', syncViewport)
})
defineExpose({ openDetails, closePanels })
</script>

<template>
  <section class="assistant-shell" :class="{ 'has-sessions': leftDocked && sessionsOpen, 'has-details': rightDocked && detailsOpen }" aria-label="助理工作区" @touchstart.stop @touchmove.stop @touchend.stop @pointerdown.stop>
    <section class="assistant-shell-conversation" aria-label="当前对话">
      <div class="assistant-shell-float">
        <div class="assistant-top-progressive-blur" aria-hidden="true"><span></span><span></span><span></span><span></span></div>
        <button type="button" class="assistant-shell-float-button assistant-shell-float-sessions" :aria-label="leftDocked && sessionsOpen ? '收起会话侧栏' : '打开会话列表'" :title="leftDocked && sessionsOpen ? '收起会话侧栏' : '打开会话列表'" :aria-expanded="leftDocked ? sessionsOpen : drawer === 'sessions'" :aria-controls="sessionsID" @click="toggleSessions"><PanelLeftClose aria-hidden="true" /></button>
        <div class="assistant-shell-float-end">
          <button type="button" class="assistant-shell-float-button assistant-shell-float-sessions-compact" :aria-label="leftDocked && sessionsOpen ? '收起会话侧栏' : '打开会话列表'" :title="leftDocked && sessionsOpen ? '收起会话侧栏' : '打开会话列表'" :aria-expanded="leftDocked ? sessionsOpen : drawer === 'sessions'" :aria-controls="sessionsID" @click="toggleSessions"><MessageSquare aria-hidden="true" /></button>
          <button ref="detailsToggle" type="button" class="assistant-shell-float-button" :aria-label="rightDocked && detailsOpen ? '收起右侧检视面板' : '打开右侧检视面板'" :title="rightDocked && detailsOpen ? '收起右侧检视面板' : '打开右侧检视面板'" :aria-expanded="rightDocked ? detailsOpen : drawer === 'details'" :aria-controls="detailsID" @click="toggleDetails"><GitBranch aria-hidden="true" /></button>
        </div>
      </div>
      <slot />
      <div class="assistant-bottom-progressive-blur" aria-hidden="true"><span></span><span></span><span></span><span></span></div>
    </section>

    <dialog ref="sessionsDialog" class="assistant-shell-dialog from-left" aria-label="会话列表" @click="dismissOutside" @close="drawer = drawer === 'sessions' ? null : drawer" />
    <dialog ref="detailsDialog" class="assistant-shell-dialog from-right" aria-label="子代理详情" @click="dismissOutside" @close="drawer = drawer === 'details' ? null : drawer" />

    <Teleport :to="sessionsDialog ?? 'body'" :disabled="leftDocked || !sessionsDialog">
      <aside :id="sessionsID" class="assistant-shell-sidebar assistant-shell-sessions" :inert="leftDocked && !sessionsOpen" aria-label="会话列表">
        <header class="assistant-shell-sidebar-header"><span class="assistant-shell-mark" aria-hidden="true"><LayoutGrid /></span><div class="assistant-shell-brand"><strong>MessageFeed</strong><span>助理工作区</span></div><button v-if="!leftDocked" type="button" class="assistant-shell-button" aria-label="关闭会话列表" title="关闭会话列表" autofocus @click="sessionsDialog?.close()"><X aria-hidden="true" /></button></header>
        <button class="assistant-shell-new-session" type="button" :disabled="sessionBusy" @click="selectSession(0)"><Plus aria-hidden="true" />新建对话</button>
        <h2 class="assistant-shell-section-label"><Clock aria-hidden="true" />最近对话</h2>
        <nav class="assistant-shell-history" aria-label="历史会话">
          <div v-for="session in sessions" :key="session.id" class="assistant-shell-session-row" :class="{ active: session.id === activeID }">
            <form v-if="editingSessionID === session.id" class="assistant-shell-rename-form" @submit.prevent="submitRename(session.id)">
              <input v-model="editingTitle" class="assistant-shell-rename-input" type="text" maxlength="120" aria-label="会话标题" autofocus @keydown.escape.prevent="cancelRename" />
              <button type="submit" class="assistant-shell-session-op" aria-label="保存标题" title="保存标题"><Check aria-hidden="true" /></button>
              <button type="button" class="assistant-shell-session-op" aria-label="取消重命名" title="取消重命名" @click="cancelRename"><X aria-hidden="true" /></button>
            </form>
            <template v-else>
              <button type="button" class="assistant-shell-session" :aria-current="session.id === activeID ? 'true' : undefined" :title="session.title" :disabled="sessionBusy" @pointerenter="emit('prefetchSession', session.id)" @focus="emit('prefetchSession', session.id)" @click="selectSession(session.id)"><MessageSquare aria-hidden="true" /><span>{{ session.title }}</span></button>
              <div v-if="canManageSessions && !session.isPrimary" class="assistant-shell-session-ops" :class="{ confirming: confirmingDeleteID === session.id }">
                <template v-if="confirmingDeleteID === session.id">
                  <button type="button" class="assistant-shell-session-confirm" :disabled="sessionBusy" @click.stop="requestDelete(session.id)">确认删除</button>
                  <button type="button" class="assistant-shell-session-op" aria-label="取消删除" @click.stop="confirmingDeleteID = 0"><X aria-hidden="true" /></button>
                </template>
                <template v-else>
                  <button type="button" class="assistant-shell-session-op" :disabled="sessionBusy" aria-label="重命名会话" title="重命名" @click.stop="startRename(session)"><Pencil aria-hidden="true" /></button>
                  <button type="button" class="assistant-shell-session-op danger" :disabled="sessionBusy" aria-label="删除会话" title="删除" @click.stop="requestDelete(session.id)"><Trash2 aria-hidden="true" /></button>
                </template>
              </div>
            </template>
          </div>
          <p v-if="!sessions.length" class="assistant-shell-empty">暂无会话记录</p>
        </nav>
        <div class="assistant-shell-foot"><slot name="sessions-footer" /></div>
      </aside>
    </Teleport>

    <Teleport :to="detailsDialog ?? 'body'" :disabled="rightDocked || !detailsDialog">
      <aside :id="detailsID" class="assistant-shell-sidebar assistant-shell-details" :inert="rightDocked && !detailsOpen" aria-label="子代理详情">
        <header class="assistant-shell-sidebar-header assistant-shell-details-header"><h2><GitBranch aria-hidden="true" />{{ detailsLabel || '检视' }}</h2><button type="button" class="assistant-shell-button" aria-label="关闭右侧检视面板" title="关闭右侧检视面板" :autofocus="!rightDocked" @click="closeDetails"><X aria-hidden="true" /></button></header>
        <slot name="details" />
      </aside>
    </Teleport>

    <slot v-if="rightDocked && detailsOpen" name="resize-handle" />
  </section>
</template>

<style scoped>
.assistant-shell { --assistant-left: 0px; --assistant-right: 0px; --assistant-panel-motion: 190ms cubic-bezier(.2, .75, .25, 1); position: relative; isolation: isolate; display: grid; grid-template-columns: var(--assistant-left) minmax(0, 1fr) var(--assistant-right); flex: 1; min-height: 0; height: 100%; overflow: clip; background: var(--mf-surface); color: var(--mf-text); font: 14px/1.5 var(--mf-font-family); }
.has-sessions { --assistant-left: 248px; }
.has-details { --assistant-right: var(--assistant-panel-width, 288px); }
.assistant-shell-conversation { position: relative; display: flex; flex-direction: column; grid-column: 2; min-width: 0; min-height: 0; container-type: inline-size; }
.assistant-shell-float { position: sticky; top: 8px; z-index: 22; display: flex; align-items: flex-start; justify-content: space-between; flex: none; height: 0; padding-inline: 10px; overflow: visible; pointer-events: none; }
.assistant-shell-float-end { display: flex; align-items: flex-start; gap: 8px; }
.assistant-top-progressive-blur { display: none; }
.assistant-bottom-progressive-blur { position: absolute; right: 0; bottom: 0; left: 0; z-index: 20; height: 96px; pointer-events: none; background: linear-gradient(to top, color-mix(in oklab, var(--mf-page) 46%, transparent) 0%, transparent 100%); }
.assistant-bottom-progressive-blur span { position: absolute; inset: 0; }
.assistant-bottom-progressive-blur span:nth-child(1) { -webkit-backdrop-filter: blur(2px) saturate(140%); backdrop-filter: blur(2px) saturate(140%); -webkit-mask-image: linear-gradient(to top, #000 0%, #000 45%, transparent 100%); mask-image: linear-gradient(to top, #000 0%, #000 45%, transparent 100%); }
.assistant-bottom-progressive-blur span:nth-child(2) { -webkit-backdrop-filter: blur(6px) saturate(160%); backdrop-filter: blur(6px) saturate(160%); -webkit-mask-image: linear-gradient(to top, #000 0%, #000 32%, transparent 78%); mask-image: linear-gradient(to top, #000 0%, #000 32%, transparent 78%); }
.assistant-bottom-progressive-blur span:nth-child(3) { -webkit-backdrop-filter: blur(12px) saturate(180%); backdrop-filter: blur(12px) saturate(180%); -webkit-mask-image: linear-gradient(to top, #000 0%, #000 18%, transparent 56%); mask-image: linear-gradient(to top, #000 0%, #000 18%, transparent 56%); }
.assistant-bottom-progressive-blur span:nth-child(4) { -webkit-backdrop-filter: blur(20px) saturate(200%); backdrop-filter: blur(20px) saturate(200%); -webkit-mask-image: linear-gradient(to top, #000 0%, #000 6%, transparent 34%); mask-image: linear-gradient(to top, #000 0%, #000 6%, transparent 34%); }
@media (min-width: 800px) { :global(body[data-theme='dark']) .assistant-bottom-progressive-blur { display: none; } }
.assistant-shell-float-sessions-compact { display: none; }
.assistant-shell-float-button { pointer-events: auto; display: grid; place-items: center; width: 34px; height: 34px; padding: 0; border: 1px solid color-mix(in oklab, #fff 74%, var(--mf-border-strong, var(--mf-border))); border-radius: 50%; background: color-mix(in oklab, var(--mf-surface) 60%, transparent); -webkit-backdrop-filter: blur(24px) saturate(210%); backdrop-filter: blur(24px) saturate(210%); color: var(--mf-text-muted); box-shadow: inset 0 1px 0.5px rgb(255 255 255 / 90%), inset 0 -1px 0 rgb(255 255 255 / 26%), 0 6px 20px rgb(0 0 0 / 12%), 0 2px 6px rgb(0 0 0 / 6%); cursor: pointer; transition: opacity 180ms ease, transform 180ms ease, visibility 0s linear 0s, color 140ms ease, background 140ms ease; }
.assistant-shell-float-button:hover { color: var(--mf-text); background: color-mix(in oklab, var(--mf-surface) 76%, transparent); }
:global(body[data-theme='dark']) .assistant-shell-float-button { border-color: rgb(255 255 255 / 22%); background: linear-gradient(rgb(255 255 255 / 12%), rgb(255 255 255 / 7%)); box-shadow: inset 0 1px 0.5px rgb(255 255 255 / 26%), inset 0 -1px 0 rgb(255 255 255 / 8%), 0 8px 24px rgb(0 0 0 / 46%), 0 2px 8px rgb(0 0 0 / 32%); }
.assistant-shell-float-button svg { width: 17px; height: 17px; }
.assistant-shell-button, .assistant-shell-session, .assistant-shell-new-session { padding: 0; border: 0; background: transparent; color: var(--mf-text-muted); font: inherit; cursor: pointer; }
.assistant-shell-button { display: inline-flex; align-items: center; justify-content: center; gap: 7px; flex: none; min-width: 34px; min-height: 34px; border-radius: 6px; }
.assistant-shell-button svg { width: 17px; height: 17px; }
.assistant-shell-button:hover, .assistant-shell-session-row:hover .assistant-shell-session:not(:disabled), .assistant-shell-foot :slotted(a:hover) { background: color-mix(in oklab, var(--mf-text-muted) 12%, var(--mf-surface)); color: var(--mf-text); }
.assistant-shell-sidebar { position: absolute; z-index: 2; inset-block: 0; display: flex; flex-direction: column; min-height: 0; overflow: clip; background: var(--mf-surface-muted); }
.assistant-shell-sessions { --assistant-shadow-offset: 4px; inset-inline-start: 0; width: 248px; transform: translateX(-100%); }
.assistant-shell-details { --assistant-shadow-offset: -4px; inset-inline-end: 0; width: var(--assistant-panel-width, 288px); transform: translateX(100%); }
.has-sessions > .assistant-shell-sessions, .has-details > .assistant-shell-details { transform: translateX(0); box-shadow: var(--assistant-shadow-offset) 0 12px -6px rgb(0 0 0 / 22%); }
.assistant-shell-sidebar-header { flex: none; display: flex; align-items: center; gap: 10px; min-height: 70px; padding: 12px 17px; }
.assistant-shell-mark { display: grid; place-items: center; flex: none; width: 32px; height: 32px; border-radius: 7px; color: var(--mf-primary-strong); background: color-mix(in oklab, var(--mf-primary) 14%, var(--mf-surface)); font-size: 18px; }
.assistant-shell-brand { flex: 1; display: grid; min-width: 0; }
.assistant-shell-brand strong { font-size: 15px; font-weight: 700; }
.assistant-shell-brand > span { margin-top: 1px; font-size: 12px; color: var(--mf-text-muted); }
.assistant-shell-new-session { flex: none; display: flex; align-items: center; gap: 8px; min-height: 37px; margin: 5px 12px 0; padding-inline: 10px; border-radius: 8px; background: var(--mf-surface); color: var(--mf-text); text-align: start; font-weight: 600; }
.assistant-shell-new-session:hover:not(:disabled), .assistant-shell-session[aria-current] { background: color-mix(in oklab, var(--mf-primary) 14%, var(--mf-surface)); color: var(--mf-primary-strong); }
.assistant-shell-section-label, .assistant-shell-foot, .assistant-shell-empty { display: flex; align-items: center; gap: 8px; padding-inline: 17px; color: var(--mf-text-muted); font-size: 12px; font-weight: 550; }
.assistant-shell-section-label { margin: 22px 0 8px; }
.assistant-shell-history { flex: 1; min-height: 0; overflow: auto; overscroll-behavior: contain; padding: 2px 10px; }
.assistant-shell-session-row { display: flex; align-items: center; gap: 2px; margin-bottom: 3px; border-radius: 6px; }
.assistant-shell-session-row.active .assistant-shell-session { background: color-mix(in oklab, var(--mf-primary) 14%, var(--mf-surface)); color: var(--mf-primary-strong); font-weight: 650; }
.assistant-shell-session { flex: 1; min-width: 0; display: flex; align-items: center; gap: 8px; min-height: 37px; padding: 5px 8px; border-radius: 6px; text-align: start; }
.assistant-shell-session svg { flex: none; }
.assistant-shell-session span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.assistant-shell-session-ops { display: none; align-items: center; gap: 2px; flex: none; padding-inline-end: 4px; }
.assistant-shell-session-row:hover .assistant-shell-session-ops,
.assistant-shell-session-row:focus-within .assistant-shell-session-ops,
.assistant-shell-session-ops.confirming { display: flex; }
.assistant-shell-session-op { display: grid; place-items: center; width: 26px; height: 26px; border: 0; border-radius: 5px; background: transparent; color: var(--mf-text-muted); cursor: pointer; font-size: 13px; }
.assistant-shell-session-op:hover { background: var(--mf-surface); color: var(--mf-text); }
.assistant-shell-session-op.danger:hover { color: var(--mf-danger); }
.assistant-shell-session-confirm { border: 0; border-radius: 5px; padding: 3px 7px; background: var(--mf-danger-bg); color: var(--mf-danger); font-size: 12px; font-weight: 600; cursor: pointer; white-space: nowrap; }
.assistant-shell-rename-form { display: flex; align-items: center; gap: 3px; width: 100%; padding: 3px 4px; }
.assistant-shell-rename-input { flex: 1; min-width: 0; height: 30px; padding: 2px 7px; border: 1px solid var(--mf-accent-border, var(--mf-primary)); border-radius: 5px; background: var(--mf-surface); color: var(--mf-text); font: inherit; font-size: 13px; }
.assistant-shell-session:disabled, .assistant-shell-new-session:disabled { opacity: .65; cursor: default; }
.assistant-shell-empty { margin: 0; padding: 10px 9px; }
.assistant-shell-foot { min-height: 52px; margin-top: auto; padding-bottom: env(safe-area-inset-bottom, 0px); }
.assistant-shell-foot :slotted(a) { display: inline-flex; align-items: center; gap: 8px; min-height: 44px; border-radius: 6px; padding-inline: 6px; margin-inline-start: -6px; color: inherit; text-decoration: none; }
.assistant-shell-details-header { justify-content: space-between; min-height: 63px; padding: 10px 13px 10px 17px; }
.assistant-shell-details-header h2 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: 14px; font-weight: 650; }
.assistant-shell-details-header h2 svg { color: var(--mf-primary-strong); }
.assistant-shell-dialog { inset: 0; width: 100%; height: 100%; max-width: none; max-height: none; margin: 0; padding: 0; border: 0; background: transparent; color: inherit; overflow: clip; }
.assistant-shell-dialog::backdrop { background: rgb(0 0 0 / 28%); }
.assistant-shell-dialog > .assistant-shell-sidebar { width: min(328px, calc(100% - 36px)); transform: translateX(0); box-shadow: var(--mf-panel-shadow); }
.assistant-shell-dialog > .assistant-shell-details { width: min(350px, calc(100% - 32px)); }
.assistant-shell-dialog .assistant-shell-sidebar-header { padding-top: max(12px, env(safe-area-inset-top)); }
@media (max-width: 799px) {
  .app-main--agent-mobile .assistant-shell { height: auto !important; min-height: 100svh; overflow: visible !important; }
  .app-main--agent-mobile .assistant-shell-conversation { height: auto !important; min-height: 100svh; overflow: visible !important; container-type: normal; }
  .assistant-shell-float { padding-inline: 8px; top: calc(var(--feed-header-height, 56px) + 6px); transition: top var(--motion-short) var(--ease-emphasized); }
  html:not(.agent-header-hidden) .app-main--agent-mobile .assistant-shell-float-sessions { opacity: 0; visibility: hidden; pointer-events: none; transform: scale(.85); transition-delay: 0s, 0s, 180ms, 0s, 0s; }
  html:not(.agent-header-hidden) .app-main--agent-mobile .assistant-shell-float-sessions-compact { display: grid; }
  html.agent-header-hidden .app-main--agent-mobile .assistant-shell-float-sessions-compact { display: none; }
  .assistant-top-progressive-blur { position: fixed; top: 0; right: 0; left: 0; z-index: -1; display: block; height: calc(env(safe-area-inset-top, 0px) + 74px); pointer-events: none; background: linear-gradient(to bottom, color-mix(in oklab, var(--mf-page) 42%, transparent) 0%, transparent 100%); }
  .assistant-top-progressive-blur span { position: absolute; inset: 0; }
  .assistant-top-progressive-blur span:nth-child(1) { -webkit-backdrop-filter: blur(2px) saturate(140%); backdrop-filter: blur(2px) saturate(140%); -webkit-mask-image: linear-gradient(to bottom, #000 0%, #000 45%, transparent 100%); mask-image: linear-gradient(to bottom, #000 0%, #000 45%, transparent 100%); }
  .assistant-top-progressive-blur span:nth-child(2) { -webkit-backdrop-filter: blur(6px) saturate(160%); backdrop-filter: blur(6px) saturate(160%); -webkit-mask-image: linear-gradient(to bottom, #000 0%, #000 32%, transparent 78%); mask-image: linear-gradient(to bottom, #000 0%, #000 32%, transparent 78%); }
  .assistant-top-progressive-blur span:nth-child(3) { -webkit-backdrop-filter: blur(12px) saturate(180%); backdrop-filter: blur(12px) saturate(180%); -webkit-mask-image: linear-gradient(to bottom, #000 0%, #000 18%, transparent 56%); mask-image: linear-gradient(to bottom, #000 0%, #000 18%, transparent 56%); }
  .assistant-top-progressive-blur span:nth-child(4) { -webkit-backdrop-filter: blur(20px) saturate(200%); backdrop-filter: blur(20px) saturate(200%); -webkit-mask-image: linear-gradient(to bottom, #000 0%, #000 6%, transparent 34%); mask-image: linear-gradient(to bottom, #000 0%, #000 6%, transparent 34%); }
  html.agent-header-hidden .app-main--agent-mobile .assistant-shell-float { top: max(8px, env(safe-area-inset-top)); }
  .app-main--agent-mobile .assistant-bottom-progressive-blur { position: fixed; bottom: var(--agent-keyboard-offset, 0px); z-index: 40; height: calc(env(safe-area-inset-bottom, 0px) + 104px); }
}
@media (max-width: 799px), (pointer: coarse) {
  .assistant-shell-button { min-width: 44px; min-height: 44px; }
  .assistant-shell-session, .assistant-shell-new-session { min-height: 44px; }
  .assistant-shell-session-ops { display: flex; }
  .assistant-shell-session-op { width: 34px; height: 34px; }
  .assistant-shell-sidebar-header .assistant-shell-button { margin-inline-end: -5px; }
}
@media (prefers-reduced-motion: no-preference) {
  .assistant-shell-sidebar { transition: transform var(--assistant-panel-motion); }
  @supports (transition-behavior: allow-discrete) {
    .assistant-shell-dialog, .assistant-shell-dialog::backdrop { transition: opacity var(--assistant-panel-motion), display var(--assistant-panel-motion) allow-discrete, overlay var(--assistant-panel-motion) allow-discrete; }
    .assistant-shell-dialog:not([open])::backdrop { opacity: 0; }
    .assistant-shell-dialog.from-left:not([open]) > .assistant-shell-sidebar { transform: translateX(-100%); }
    .assistant-shell-dialog.from-right:not([open]) > .assistant-shell-sidebar { transform: translateX(100%); }
    @starting-style {
      .assistant-shell-dialog[open]::backdrop { opacity: 0; }
      .assistant-shell-dialog.from-left[open] > .assistant-shell-sidebar { transform: translateX(-100%); }
      .assistant-shell-dialog.from-right[open] > .assistant-shell-sidebar { transform: translateX(100%); }
    }
  }
}
</style>
