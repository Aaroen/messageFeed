<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ArrowUp, LayoutGrid, Square, User, Copy, RotateCcw } from '@lucide/vue'
import { getGuestHistory, listAssistantModels, modelSelectionKey, streamGuestChat, type AgentModel, type GuestChatMessage, type GuestHistory } from '@/api/agentModels'
import type { AgentTurnUsageSummary } from '@/api/agent'
import { formatAPIError } from '@/api/client'
import AgentMarkdown from '@/components/agent/AgentMarkdown.vue'
import AgentModelSelect from '@/components/agent/AgentModelSelect.vue'
import AgentReasoningStream from '@/components/agent/AgentReasoningStream.vue'
import AgentComposer from '@/components/agent/AgentComposer.vue'
import AgentChatCanvas from '@/components/agent/AgentChatCanvas.vue'
import AgentTurnTelemetryWhisper from '@/components/agent/AgentTurnTelemetryWhisper.vue'
import { useLayoutChromeStore } from '@/stores/layoutChrome'
import { useAgentScroll } from '@/composables/useAgentScroll'
import { createShellHeadroom } from '@/composables/useShellHeadroom'
import { endMobileTabSwitchSoon, isMobileDocumentScrollViewport, isMobileTabSwitching, registerAgentScrollSaveHook, saveMobileAgentParkedScroll } from '@/composables/useMobileTabScroll'

const props = withDefaults(defineProps<{ active?: boolean }>(), { active: true })
const layoutChrome = useLayoutChromeStore()

const models = ref<AgentModel[]>([])
const selectedKey = ref('')
const reasoningEffort = ref('')
const modelPickerOpen = ref(false)
type Message = GuestChatMessage & { id: string; model?: string; reasoning?: string; statusText?: string; failed?: boolean; usageSummary?: AgentTurnUsageSummary }
const messages = ref<Message[]>([])
const history = ref<GuestHistory | null>(null)
const conversationID = ref(0)
const draft = ref('')
const drafts = new Map<number, string>()
const error = ref('')
const loading = ref(true)
const sending = ref(false)
const scrollArea = ref<HTMLElement | null>(null)
const messageContent = ref<HTMLElement | null>(null)
const { followBottom, handleScroll, scrollBottom, saveScrollPosition, restoreScrollPosition } = useAgentScroll(scrollArea, { isActive: () => props.active, content: messageContent })
const selectedModel = computed(() => models.value.find((model) => modelSelectionKey(model) === selectedKey.value))
const conversations = computed(() => {
  const entries = new Map<number, string>()
  for (const turn of history.value?.turns || []) {
    const title = entries.get(turn.conversation_id) ?? (turn.input_text.replace(/\s+/g, ' ').trim() || '未命名对话')
    entries.delete(turn.conversation_id)
    entries.set(turn.conversation_id, title)
  }
  return [...entries].reverse().map(([id, title]) => ({ id, title }))
})
let controller: AbortController | null = null
let nextMessageID = 0
const copiedID = ref('')
let copyTimer: ReturnType<typeof setTimeout> | null = null

// 桌面端内部滚动时同步顶栏 headroom，移动端统一交给 App.vue 的窗口滚动监听
const mobileViewport = window.matchMedia('(max-width: 799px)')
const keyboardOpen = ref(false)
let keyboardFrame = 0
function setDesktopGuestHeaderHidden(hidden: boolean) {
  if (isMobileDocumentScrollViewport()) return
  layoutChrome.setAgentHeaderHidden(hidden)
}
const guestHeadroom = createShellHeadroom({
  onChange: (hidden) => setDesktopGuestHeaderHidden(hidden),
})
function resetGuestHeadroom() {
  guestHeadroom.reset(scrollArea.value?.scrollTop ?? 0)
  setDesktopGuestHeaderHidden(false)
}
function handleGuestScroll() {
  handleScroll()
  if (!props.active || isMobileDocumentScrollViewport()) return
  const el = scrollArea.value
  if (!el) return
  guestHeadroom.onScroll(el.scrollTop)
}
function syncKeyboardState() {
  const focusedInput = document.activeElement instanceof HTMLTextAreaElement || document.activeElement instanceof HTMLInputElement
  const viewport = window.visualViewport
  const offset = viewport ? Math.max(0, window.innerHeight - (viewport.height + viewport.offsetTop)) : 0
  const active = mobileViewport.matches && focusedInput && offset > 80
  document.documentElement.style.setProperty('--agent-keyboard-offset', `${active ? offset : 0}px`)
  keyboardOpen.value = active
}
function scheduleKeyboardState() {
  if (keyboardFrame) return
  keyboardFrame = requestAnimationFrame(() => {
    keyboardFrame = 0
    syncKeyboardState()
  })
}
function attachKeyboardListeners() {
  window.visualViewport?.addEventListener('resize', scheduleKeyboardState)
  window.visualViewport?.addEventListener('scroll', scheduleKeyboardState)
  document.addEventListener('focusin', scheduleKeyboardState)
  document.addEventListener('focusout', scheduleKeyboardState)
}
function detachKeyboardListeners() {
  window.visualViewport?.removeEventListener('resize', scheduleKeyboardState)
  window.visualViewport?.removeEventListener('scroll', scheduleKeyboardState)
  document.removeEventListener('focusin', scheduleKeyboardState)
  document.removeEventListener('focusout', scheduleKeyboardState)
  if (keyboardFrame) cancelAnimationFrame(keyboardFrame)
  keyboardFrame = 0
  keyboardOpen.value = false
  document.documentElement.style.removeProperty('--agent-keyboard-offset')
}

async function copyMessage(message: Message) {
  try {
    await navigator.clipboard.writeText(message.content)
    copiedID.value = message.id
    if (copyTimer) clearTimeout(copyTimer)
    copyTimer = setTimeout(() => { copiedID.value = '' }, 1800)
  } catch { /* ignore */ }
}

async function regenerateAt(index: number) {
  if (sending.value || index < 1) return
  const prev = messages.value[index - 1]
  if (!prev || prev.role !== 'user') return
  draft.value = prev.content
  await send()
}

async function send() {
  const model = selectedModel.value
  const content = draft.value.trim()
  if (sending.value || !model || !content) return
  sending.value = true
  error.value = ''
  draft.value = ''
  drafts.delete(conversationID.value)
  const userIndex = messages.value.length
  const id = `local-${++nextMessageID}`
  messages.value.push({ id: `${id}:user`, role: 'user', content }, { id: `${id}:assistant`, role: 'assistant', content: '', model: model.display_name || model.model, reasoning: '' })
  const reply = messages.value[messages.value.length - 1]!
  const items = new Map<string, { kind: string; text: string }>()
  controller = new AbortController()
  followBottom.value = true
  scrollBottom(true)
  try {
    await streamGuestChat(model, [{ role: 'user', content }], controller.signal, (kind, event) => {
      if (kind === 'completed') {
        reply.content = event.content || ''
        reply.statusText = ''
        if (event.usage_summary) reply.usageSummary = event.usage_summary
        conversationID.value = event.conversation_id || conversationID.value
        if (!reply.content.trim()) throw new Error('没有收到回答正文，请重试。')
      }
      if (kind === 'delta' && event.kind === 'status') {
        reply.statusText = event.delta || ''
        for (const [key, item] of items) {
          if (item.kind === 'text') items.delete(key)
        }
        reply.content = ''
      }
      if (kind === 'delta' && (event.kind === 'text' || event.kind === 'reasoning')) {
        if (event.kind === 'text' && event.delta) reply.statusText = ''
        const item = items.get(event.item_id || event.kind) || { kind: event.kind, text: '' }
        item.text = event.replace ? event.delta || '' : item.text + (event.delta || '')
        items.set(event.item_id || event.kind, item)
        reply.content = [...items.values()].filter((entry) => entry.kind === 'text').map((entry) => entry.text).join('')
        reply.reasoning = [...items.values()].filter((entry) => entry.kind === 'reasoning').map((entry) => entry.text).join('\n')
      }
      scrollBottom()
    }, conversationID.value, reasoningEffort.value)
  } catch (cause) {
    messages.value[userIndex]!.failed = true
    reply.failed = true
    error.value = controller.signal.aborted ? '已停止生成' : formatAPIError(cause)
  } finally {
    controller = null
    try { history.value = await getGuestHistory() }
    catch (cause) { error.value = formatAPIError(cause) }
    finally { sending.value = false }
  }
}

function selectConversation(id: number) {
  if (sending.value || loading.value || id === conversationID.value) return
  saveScrollPosition(conversationID.value)
  drafts.set(conversationID.value, draft.value)
  conversationID.value = id
  draft.value = drafts.get(id) || ''
  restoreConversation()
}

function restoreConversation() {
  error.value = ''
  messages.value = (history.value?.turns || []).filter((turn) => turn.conversation_id === conversationID.value).flatMap((turn): Message[] => [
    { id: `${turn.id}:user`, role: 'user', content: turn.input_text },
    { id: `${turn.id}:assistant`, role: 'assistant', content: turn.output_text, model: models.value.find((model) => model.config_id === turn.config_id && model.model === turn.model)?.display_name || turn.model, reasoning: turn.reasoning_content, failed: turn.status !== 'succeeded' },
  ])
  // 未激活时不要操作滚动，避免还在推荐页就误滚
  if (props.active) scrollBottom(true)
}

async function restoreActiveScroll() {
  await nextTick()
  if (!props.active) {
    endMobileTabSwitchSoon()
    return
  }
  restoreScrollPosition(conversationID.value, () => endMobileTabSwitchSoon())
}

let unregisterAgentScrollSave: (() => void) | null = null

watch(() => props.active, (active) => {
  if (active) {
    attachKeyboardListeners()
    scheduleKeyboardState()
    void restoreActiveScroll()
    return
  }
  if (!isMobileTabSwitching()) {
    saveScrollPosition(conversationID.value)
  }
  resetGuestHeadroom()
  detachKeyboardListeners()
})

onMounted(async () => {
  unregisterAgentScrollSave = registerAgentScrollSaveHook(() => {
    if (props.active) {
      saveScrollPosition(conversationID.value)
      saveMobileAgentParkedScroll()
    }
  })
  if (props.active) {
    attachKeyboardListeners()
    // 首屏直接挂载助理 tab 时 watch 不会触发，需要主动恢复滚动并释放切换锁
    void restoreActiveScroll()
  }
  try {
    const [available, saved] = await Promise.all([listAssistantModels(true), getGuestHistory()])
    models.value = available
    history.value = saved
    conversationID.value = conversations.value[0]?.id || 0
    restoreConversation()
    selectedKey.value = models.value[0] ? modelSelectionKey(models.value[0]) : ''
  } catch (cause) { error.value = formatAPIError(cause) }
  finally { loading.value = false }
})
onBeforeUnmount(() => {
  controller?.abort()
  unregisterAgentScrollSave?.()
  unregisterAgentScrollSave = null
  detachKeyboardListeners()
  if (copyTimer) clearTimeout(copyTimer)
})
</script>

<template>
  <AgentChatCanvas
    :sessions="conversations"
    :active-i-d="conversationID"
    :session-busy="sending || loading"
    :loading="loading && !messages.length"
    :empty="!messages.length"
    :welcome-hint="models.length ? '助理随时都在' : '游客模型暂未开放'"
    :show-jump-button="!followBottom"
    :keyboard-open="keyboardOpen"
    @select-session="selectConversation"
    @scroll="handleGuestScroll"
    @scroll-area-change="scrollArea = $event"
    @content-change="messageContent = $event"
    @jump-latest="scrollBottom(true)"
  >
    <template #sessions-footer><router-link :to="{ name: 'login', query: { redirect: '/agent' } }"><User aria-hidden="true" />登录</router-link></template>
    <template #welcome-extra>
      <router-link v-if="!models.length" class="guest-login-link" :to="{ name: 'login', query: { redirect: '/agent' } }">登录使用助理</router-link>
      <small v-if="history" class="guest-welcome-note">同一公网 IP 的历史记录保留 {{ history.retention_days }} 天。每个 IP 每日最多 {{ history.client_daily_limit }} 次，全部游客每日合计最多 {{ history.total_daily_limit }} 次。</small>
    </template>
      <article v-for="(message, index) in messages" :key="message.id" :class="['guest-message', message.role]">
        <p v-if="message.role === 'user'">{{ message.content }}</p>
        <template v-else><div class="guest-answer-heading"><span class="guest-answer-mark"><LayoutGrid aria-hidden="true" /></span><strong>助理</strong><small>{{ message.model }}</small></div><AgentReasoningStream v-if="message.reasoning" :content="message.reasoning" :active="sending && index === messages.length - 1 && !message.content" /><p v-if="sending && index === messages.length - 1 && message.statusText && message.content" class="guest-status-note">{{ message.statusText }}</p><AgentMarkdown v-if="message.content" :content="message.content" :streaming="sending && index === messages.length - 1" /><p v-else>{{ sending && index === messages.length - 1 ? (message.statusText || '正在生成…') : '本次未完成回答' }}</p><small v-if="message.failed" class="guest-error">回答未完成</small><AgentTurnTelemetryWhisper v-if="(!sending || index < messages.length - 1) && message.usageSummary" :summary="message.usageSummary" /><div v-if="!sending || index < messages.length - 1" class="guest-answer-footer"><button v-if="message.content" type="button" class="guest-footer-btn" @click="copyMessage(message)"><Copy aria-hidden="true" /><span>{{ copiedID === message.id ? '已复制' : '复制' }}</span></button><button type="button" class="guest-footer-btn" @click="regenerateAt(index)"><RotateCcw aria-hidden="true" /><span>重新生成</span></button></div></template>
      </article>
    <template #composer-before>
      <p v-if="error" class="guest-error" role="alert">{{ error }}</p>
    </template>
    <template #composer>
      <AgentComposer v-if="models.length" v-model="draft" class="guest-composer-inner" label="发送给游客助理的消息" :expand="modelPickerOpen" :disabled="sending" @submit="send">
        <AgentModelSelect v-model="selectedKey" v-model:open="modelPickerOpen" v-model:effort="reasoningEffort" :models="models" :disabled="sending" guest />
        <template #send>
          <button v-if="sending" class="guest-send-button stop" type="button" aria-label="停止游客回答" @click="controller?.abort()"><Square /></button>
          <button v-else class="guest-send-button" type="submit" aria-label="发送游客消息" :disabled="!draft.trim() || !selectedModel"><ArrowUp /></button>
        </template>
      </AgentComposer>
    </template>
  </AgentChatCanvas>
</template>

<style scoped>
.guest-answer-heading small { color: var(--mf-text-muted); font-size: 12px; }
.guest-send-button { flex: none; display: grid; place-items: center; width: 36px; height: 36px; border: 0; border-radius: 50%; background: var(--mf-accent); color: var(--mf-on-accent); cursor: pointer; font-size: 17px; }
.guest-send-button:disabled { opacity: .28; cursor: default; }
.guest-send-button.stop { background: var(--mf-surface-muted); color: var(--mf-text); border: 1px solid var(--mf-border); }
.guest-message { margin-bottom: 30px; font-size: 14px; line-height: 1.8; }
.guest-message.user { display: flex; justify-content: flex-end; margin-bottom: 26px; }
.guest-message.assistant + .guest-message.user { padding-top: 25px; }
.guest-message.user p { white-space: pre-wrap; overflow-wrap: anywhere; max-width: min(560px, 85%); background: var(--mf-surface-muted); padding: 12px 17px; border-radius: 18px 18px 4px; margin: 0; font-size: 15px; line-height: 1.75; }
.guest-answer-heading { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 12px; font-size: 14px; }
.guest-answer-mark { display: grid; place-items: center; width: 28px; height: 28px; border-radius: 8px; background: color-mix(in oklab, var(--mf-primary) 14%, var(--mf-surface)); color: var(--mf-primary-strong); }
.guest-answer-heading small { overflow-wrap: anywhere; }
.guest-composer-inner { width: 100%; }
.guest-welcome-note { max-width: 46ch; color: var(--mf-text-muted); margin: 0; font-size: 12px; line-height: 1.8; }
.guest-login-link { color: var(--mf-primary-strong); font-weight: 600; }
@media (max-width: 799px) {
  .guest-message.user { margin-bottom: 20px; }
  .guest-message.user p { max-width: 94%; padding: 9px 13px; }
}
@media (max-width: 799px), (pointer: coarse) { .guest-send-button { width: 36px; height: 36px; min-width: 36px; min-height: 36px; } }
.guest-answer-footer { display: flex; align-items: center; gap: 8px; margin-top: 12px; }
.guest-footer-btn { display: inline-flex; align-items: center; gap: 5px; border: 0; border-radius: 6px; background: transparent; padding: 5px 8px; color: var(--mf-text-muted); font-size: 12px; cursor: pointer; }
.guest-footer-btn:hover { background: var(--mf-surface-muted); color: var(--mf-text); }
.guest-error { color: var(--mf-danger); font-size: 12px; }
.guest-status-note { color: var(--mf-text-muted); font-size: 12px; margin: 0 0 8px; }
</style>
