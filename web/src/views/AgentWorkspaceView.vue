<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Activity, LayoutGrid, ArrowUp, GitBranch, Globe, X, Code2, Copy, History, Square, RotateCcw, Eraser, Sparkles, MoreHorizontal, ImagePlus } from '@lucide/vue'
import { getAgentTurnUsage, type AgentContextItemInput, type AgentImagePayload, type AgentTurn, type AgentTurnUsageDetail } from '@/api/agent'
import { cancelAgentTurn, getAgentActivity, type AgentActivity } from '@/api/assistant'
import { formatAPIError } from '@/api/client'
import { getCurrentAuth } from '@/api/auth'
import { getFeedItem, type FeedItem } from '@/api/feed'
import { modelSelectionKey } from '@/api/agentModels'
import { plainPreviewText } from '@/utils/readerContent'
import AgentModelSelect from '@/components/agent/AgentModelSelect.vue'
import AgentEffortSlider from '@/components/agent/AgentEffortSlider.vue'
import AgentGuestChat from '@/components/agent/AgentGuestChat.vue'
import AgentComposer from '@/components/agent/AgentComposer.vue'
import AgentMarkdown from '@/components/agent/AgentMarkdown.vue'
import AgentWorkspaceShell from '@/components/agent/AgentWorkspaceShell.vue'
import AgentSubagentList from '@/components/agent/AgentSubagentList.vue'
import AgentTurnActivity from '@/components/agent/AgentTurnActivity.vue'
import AgentTurnTelemetryWhisper from '@/components/agent/AgentTurnTelemetryWhisper.vue'
import AgentContextInspector from '@/components/agent/AgentContextInspector.vue'
import AgentInlineApprovalCard from '@/components/agent/AgentInlineApprovalCard.vue'
import { useAssistantStore } from '@/stores/assistant'
import { useAgentScroll } from '@/composables/useAgentScroll'
import { AGENT_IMAGE_ACCEPT, MAX_AGENT_IMAGES, collectImageFiles, prepareAgentImage, type AgentImageDraft } from '@/utils/imageAttach'
import { assistantErrorMessage, extractApprovalTokens, flattenRuns, isReasoningStreamItem, stripApprovalURLs, formatDuration, groupByTurn, isActiveStatus, liveTurnText, readableActivityText, runLabel, subagentRuns, statusLabel } from '@/utils/assistant'

const store = useAssistantStore()
const authenticated = ref(false)
const authLoaded = ref(false)
const route = useRoute()
const router = useRouter()
const draft = ref('')
const reasoningEffort = ref('')
const reasoningLevels = ref<string[]>([])
const drafts = new Map<number, string>()
const messageList = ref<HTMLElement | null>(null)
const composer = ref<InstanceType<typeof AgentComposer> | null>(null)
const shell = ref<InstanceType<typeof AgentWorkspaceShell> | null>(null)
const selectedRunID = ref(0)
const selectedTurnID = ref(0)
const detailTab = ref<'context' | 'subagents'>('context')
const runDetail = ref<AgentActivity | null>(null)
const detailLoading = ref(false)
const detailError = ref('')
const usageCache = ref<Record<number, AgentTurnUsageDetail>>({})
const usageLoading = ref(false)
const usageError = ref('')
let usageVersion = 0
const stopping = ref(false)
const loadingOlder = ref(false)
const { followBottom, handleScroll, scrollBottom, readScrollHeight, shiftScrollTop } = useAgentScroll(messageList)
const detailWidth = ref(340)
const copiedTurnID = ref(0)
const clearingContext = ref(false)
const confirmClearContext = ref(false)
const composerMenuOpen = ref(false)
const composerMenuRef = ref<HTMLElement | null>(null)
const modelPickerOpen = ref(false)
const effortOpen = ref(false)
const composerControls = ref<HTMLElement | null>(null)
const foldSearch = ref(false)
const foldEffort = ref(false)
let foldFrame = 0

const attachedImages = ref<AgentImageDraft[]>([])
const imageInput = ref<HTMLInputElement | null>(null)
const draggingImages = ref(false)
const lightboxImage = ref('')
const imageNotice = ref('')

function closeComposerMenu() {
  composerMenuOpen.value = false
  confirmClearContext.value = false
}

function toggleComposerMenu() {
  if (composerMenuOpen.value) {
    closeComposerMenu()
  } else {
    composerMenuOpen.value = true
    confirmClearContext.value = false
  }
}

function handleDocumentPointerDown(event: PointerEvent) {
  if (!composerMenuOpen.value) return
  const target = event.target as Node | null
  if (composerMenuRef.value && target && composerMenuRef.value.contains(target)) return
  closeComposerMenu()
}

function handleDocumentKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && lightboxImage.value) {
    lightboxImage.value = ''
    return
  }
  if (event.key === 'Escape' && composerMenuOpen.value) {
    closeComposerMenu()
  }
}
const statusNotice = ref('')
const attachedItem = ref<FeedItem | null>(null)
const loadingAttachedItem = ref(false)
let detailVersion = 0
let resizeCleanup: (() => void) | null = null
let copyTimer: ReturnType<typeof setTimeout> | null = null
let noticeTimer: ReturnType<typeof setTimeout> | null = null

const turns = computed(() => store.workspace?.turns || [])
const latestTurn = computed(() => turns.value[turns.value.length - 1])
const runsByTurn = computed(() => groupByTurn(store.workspace?.runs || []))
const itemsByTurn = computed(() => groupByTurn(store.workspace?.items || []))
const detailRuns = computed(() => subagentRuns(turnRuns(selectedTurnID.value || latestTurn.value?.id || 0)))
const detailEntries = computed(() => flattenRuns(detailRuns.value).map(({ run, depth }) => ({ id: run.id, title: runLabel(run), status: statusLabel(run.status), complete: run.status === 'succeeded' || run.status === 'completed', depth })))
const inspectedTurn = computed(() => {
  const id = selectedTurnID.value || latestTurn.value?.id || 0
  return turns.value.find((turn) => turn.id === id) || latestTurn.value || null
})
const inspectedTurnUsage = computed(() => {
  const id = inspectedTurn.value?.id || 0
  return id ? usageCache.value[id] || null : null
})
const detailHeading = computed(() => {
  if (!selectedTurnID.value || selectedTurnID.value === latestTurn.value?.id) return '最新一轮'
  if (store.workspace?.has_more) return '所选轮次'
  return `第 ${turns.value.findIndex((turn) => turn.id === selectedTurnID.value) + 1} 轮`
})
const selectedRun = computed(() => runDetail.value ?? detailRuns.value.find((run) => run.id === selectedRunID.value))
const detailResults = computed(() => (runDetail.value?.results || []).map(readableActivityText).filter(Boolean))
const sessions = computed(() => store.sessions.map((session) => ({ id: session.id, title: session.title || '未命名对话', isPrimary: session.is_primary })))
const selectedModelLabel = computed(() => {
  const model = store.models.find((entry) => modelSelectionKey(entry) === store.selectedModelKey)
  return model ? model.display_name || model.model : ''
})
const composerExpand = computed(() => modelPickerOpen.value || effortOpen.value || composerMenuOpen.value || attachedImages.value.length > 0)
const pendingVisible = computed(() => (!!store.pendingMessage || store.pendingImages.length > 0) && !turns.value.some((turn) => turn.input_text === store.pendingMessage && isActiveStatus(turn.status)))

const welcomeSuggestions = [
  { label: '总结今日重要订阅', prompt: '请总结今日订阅源中最重要的更新与要点。' },
  { label: '按主题梳理近3天热点', prompt: '请按主题梳理最近 3 天各订阅源的主要动向与热点。' },
  { label: '查看最近任务进展', prompt: '查看当前任务的执行情况与历史安排。' },
  { label: '回顾重点收藏内容', prompt: '结合我近期的关注方向，帮我整理重要资讯线索。' },
]

const attachedItemPrompts = [
  '总结核心要点',
  '分析关键观点与影响',
  '结合近期订阅补充背景',
]

function turnRuns(turnID: number) { return runsByTurn.value.get(turnID) || [] }
function turnText(turn: AgentTurn) {
  if (turn.output_text.trim()) return turn.output_text
  return isActiveStatus(turn.status) ? liveTurnText(turnItems(turn.id), turn.id) : ''
}

function turnApprovalTokens(turn: AgentTurn) {
  const seen = new Set<string>()
  const tokens: string[] = []
  const addToken = (token: string) => {
    const clean = token.trim()
    if (clean && !seen.has(clean)) {
      seen.add(clean)
      tokens.push(clean)
    }
  }
  const collect = (text: string) => {
    for (const token of extractApprovalTokens(text)) {
      addToken(token)
    }
  }
  for (const item of turnItems(turn.id)) {
    if (item.kind === 'approval') {
      addToken(item.content || item.item_id)
    }
  }
  collect(turnText(turn))
  for (const run of turnRuns(turn.id)) {
    for (const res of run.results || []) {
      collect(res)
    }
  }
  return tokens
}

function turnDisplayText(turn: AgentTurn) {
  return stripApprovalURLs(turnText(turn))
}
function missingAnswer(turn: AgentTurn) { return (turn.status === 'succeeded' || turn.status === 'completed') && !turn.output_text.trim() }
function modelName(turn: AgentTurn) {
  return store.models.find((entry) => entry.config_id === turn.model_config_id && entry.model === turn.model)?.display_name || turn.model
}
function turnState(turn: AgentTurn) { return turn.cancel_requested && isActiveStatus(turn.status) ? '正在停止' : turn.error_message === '用户停止执行' ? '已停止' : statusLabel(turn.status) }
function turnItems(turnID: number) { return itemsByTurn.value.get(turnID) || [] }

function showTransientNotice(text: string) {
  statusNotice.value = text
  if (noticeTimer) clearTimeout(noticeTimer)
  noticeTimer = setTimeout(() => { statusNotice.value = '' }, 2500)
}

let imageNoticeTimer: ReturnType<typeof setTimeout> | null = null
function showImageNotice(text: string) {
  imageNotice.value = text
  if (imageNoticeTimer) clearTimeout(imageNoticeTimer)
  imageNoticeTimer = setTimeout(() => { imageNotice.value = '' }, 3200)
}

async function addImageFiles(files: File[]) {
  if (!files.length) return
  const remaining = MAX_AGENT_IMAGES - attachedImages.value.length
  if (remaining <= 0) {
    showImageNotice(`最多添加 ${MAX_AGENT_IMAGES} 张图片`)
    return
  }
  if (files.length > remaining) {
    showImageNotice(`最多 ${MAX_AGENT_IMAGES} 张图片，已保留前 ${remaining} 张`)
  }
  for (const file of files.slice(0, remaining)) {
    try {
      const image = await prepareAgentImage(file)
      attachedImages.value = [...attachedImages.value, image]
    } catch (cause) {
      showImageNotice(cause instanceof Error ? cause.message : '图片处理失败')
    }
  }
}

function pickImages() {
  imageInput.value?.click()
}

function onImageInputChange(event: Event) {
  const input = event.target as HTMLInputElement
  void addImageFiles(Array.from(input.files ?? []))
  input.value = ''
}

function removeAttachedImage(id: string) {
  attachedImages.value = attachedImages.value.filter((image) => image.id !== id)
}

function handleComposerPaste(event: ClipboardEvent) {
  const files = collectImageFiles(event.clipboardData?.items ?? null)
  if (!files.length) return
  event.preventDefault()
  void addImageFiles(files)
}

function handleComposerDragOver(event: DragEvent) {
  if (!Array.from(event.dataTransfer?.types ?? []).includes('Files')) return
  event.preventDefault()
  draggingImages.value = true
}

function handleComposerDragLeave(event: DragEvent) {
  const current = event.currentTarget as HTMLElement | null
  const related = event.relatedTarget
  if (current && related instanceof Node && current.contains(related)) return
  draggingImages.value = false
}

function handleComposerDrop(event: DragEvent) {
  event.preventDefault()
  draggingImages.value = false
  void addImageFiles(collectImageFiles(event.dataTransfer?.files ?? null))
}

function openLightbox(url: string) {
  lightboxImage.value = url
}

function buildContextItemPayload(): AgentContextItemInput | undefined {
  const item = attachedItem.value
  if (!item) return undefined
  const excerpt = plainPreviewText(item.content_text, item.content_html, item.content_snippet, item.summary).slice(0, 3000)
  return {
    id: item.id,
    title: item.title,
    source_name: item.source_name || undefined,
    url: item.url,
    summary: excerpt || undefined,
  }
}

function dismissAttachedItem() {
  attachedItem.value = null
  if (route.query.feed_item) {
    const nextQuery = { ...route.query }
    delete nextQuery.feed_item
    void router.replace({ name: 'agent', query: nextQuery })
  }
}

async function loadAttachedFeedItem() {
  const raw = route.query.feed_item
  const id = Number(Array.isArray(raw) ? raw[0] : raw)
  if (!Number.isSafeInteger(id) || id < 1) {
    return
  }
  if (attachedItem.value?.id === id) return
  loadingAttachedItem.value = true
  try {
    attachedItem.value = await getFeedItem(id)
    composer.value?.focus()
  } catch (cause) {
    store.error = `无法读取附带文章：${formatAPIError(cause)}`
  } finally {
    loadingAttachedItem.value = false
  }
}

async function selectSession(id: number) {
  if (store.sending) return
  confirmClearContext.value = false
  const nextQuery: Record<string, string> = { session: id ? String(id) : '0' }
  if (route.query.feed_item) nextQuery.feed_item = String(route.query.feed_item)
  await router.replace({ name: 'agent', query: nextQuery })
}

async function loadSession(id: number) {
  if (id === store.sessionID) return
  drafts.set(store.sessionID, draft.value)
  draft.value = drafts.get(id) || ''
  selectedRunID.value = 0
  selectedTurnID.value = 0
  runDetail.value = null
  detailError.value = ''
  detailLoading.value = false
  confirmClearContext.value = false
  ++detailVersion
  followBottom.value = true
  await store.selectSession(id)
  if (store.sessionID === id) scrollBottom()
}

async function handleRenameSession(id: number, nextTitle: string) {
  try {
    await store.renameSession(id, nextTitle)
    showTransientNotice('会话名称已更新')
  } catch (cause) {
    store.error = formatAPIError(cause)
  }
}

async function handleDeleteSession(id: number) {
  try {
    const wasCurrent = store.sessionID === id
    await store.deleteSession(id)
    drafts.delete(id)
    if (wasCurrent) {
      await router.replace({ name: 'agent', query: store.sessionID ? { session: String(store.sessionID) } : { session: '0' } })
    }
    showTransientNotice('会话已删除')
  } catch (cause) {
    store.error = formatAPIError(cause)
  }
}

async function handleClearContext() {
  if (!store.sessionID || clearingContext.value) return
  if (!confirmClearContext.value) {
    confirmClearContext.value = true
    return
  }
  closeComposerMenu()
  clearingContext.value = true
  try {
    await store.clearContext(store.sessionID)
    showTransientNotice('当前会话记忆上下文已清空')
  } catch (cause) {
    store.error = formatAPIError(cause)
  } finally {
    clearingContext.value = false
  }
}

async function loadDetail(id: number) {
  const version = ++detailVersion
  selectedRunID.value = id
  runDetail.value = null
  detailError.value = ''
  detailLoading.value = true
  try {
    const detail = await getAgentActivity(id)
    if (version === detailVersion) runDetail.value = detail
  } catch (cause) {
    if (version === detailVersion) detailError.value = formatAPIError(cause)
  } finally {
    if (version === detailVersion) detailLoading.value = false
  }
}

async function loadTurnUsage(turnID: number, force = false) {
  if (!turnID) return
  if (!force && usageCache.value[turnID]) {
    usageError.value = ''
    return
  }
  const version = ++usageVersion
  usageLoading.value = true
  usageError.value = ''
  try {
    const detail = await getAgentTurnUsage(turnID)
    if (version === usageVersion) {
      usageCache.value = { ...usageCache.value, [turnID]: detail }
    }
  } catch (cause) {
    if (version === usageVersion) usageError.value = formatAPIError(cause)
  } finally {
    if (version === usageVersion) usageLoading.value = false
  }
}

function showDetails(turnID = 0, openDrawer = true, tab?: 'context' | 'subagents') {
  if (tab) detailTab.value = tab
  if (selectedTurnID.value !== turnID) {
    selectedTurnID.value = turnID
    selectedRunID.value = 0
    runDetail.value = null
    detailLoading.value = false
    detailError.value = ''
    ++detailVersion
  }
  const targetTurnID = turnID || latestTurn.value?.id || 0
  if (detailTab.value === 'context' && targetTurnID) {
    void loadTurnUsage(targetTurnID)
  }
  if (openDrawer) shell.value?.openDetails()
}

function inspectTurnContext(turnID: number) {
  showDetails(turnID, true, 'context')
}

function toggleRun(id: number) {
  if (selectedRunID.value !== id) void loadDetail(id)
  else {
    selectedRunID.value = 0
    runDetail.value = null
    ++detailVersion
  }
}

const webSearchLabel = computed(() => {
  if (store.webSearchMode === 'on') return '联网: 开启'
  if (store.webSearchMode === 'off') return '仅站内'
  return '联网: 自动'
})

async function sendText(rawMessage: string, contextItem?: AgentContextItemInput, images?: AgentImagePayload[]) {
  const message = rawMessage.trim()
  if ((!message && !(images && images.length)) || store.sending || store.active) return false
  const startSession = store.sessionID
  const startRouteSession = route.query.session
  selectedRunID.value = 0
  selectedTurnID.value = 0
  runDetail.value = null
  confirmClearContext.value = false
  ++detailVersion
  followBottom.value = true
  const succeeded = await store.send(message, reasoningEffort.value, contextItem, undefined, images)
  if (route.name !== 'agent' || route.query.session !== startRouteSession) {
    if (!succeeded) drafts.set(startSession, message)
    return succeeded
  }
  if (store.sessionID) {
    await router.replace({ name: 'agent', query: { session: String(store.sessionID) } })
  }
  await nextTick()
  scrollBottom()
  composer.value?.focus()
  return succeeded
}

async function sendMessage() {
  const message = draft.value.trim()
  const imagePayloads: AgentImagePayload[] = attachedImages.value.map((image) => ({
    data: image.base64,
    mime_type: image.mimeType,
    name: image.name,
  }))
  if ((!message && !imagePayloads.length) || store.sending || store.active) return
  const contextPayload = buildContextItemPayload()
  const savedAttached = attachedItem.value
  const savedImages = attachedImages.value
  draft.value = ''
  drafts.delete(store.sessionID)
  attachedItem.value = null
  attachedImages.value = []
  const succeeded = await sendText(message, contextPayload, imagePayloads)
  if (!succeeded) {
    draft.value = message
    attachedItem.value = savedAttached
    attachedImages.value = savedImages
  } else if (route.query.feed_item) {
    const nextQuery: Record<string, string> = store.sessionID ? { session: String(store.sessionID) } : {}
    await router.replace({ name: 'agent', query: nextQuery })
  }
}

async function sendQuickPrompt(prompt: string) {
  if (store.sending || store.active) return
  draft.value = prompt
  await sendMessage()
}

async function regenerateTurn(turn: AgentTurn) {
  if (store.sending || store.active || !turn.input_text.trim()) return
  await sendText(turn.input_text)
}

async function loadOlder() {
  const sessionID = store.sessionID
  const previousHeight = readScrollHeight()
  loadingOlder.value = true
  followBottom.value = false
  try {
    await store.loadOlder()
    await nextTick()
    if (sessionID === store.sessionID) shiftScrollTop(readScrollHeight() - previousHeight)
  } catch (cause) { store.error = formatAPIError(cause) }
  finally { loadingOlder.value = false }
}

async function stopTurn() {
  const turn = [...turns.value].reverse().find((entry) => isActiveStatus(entry.status))
  if (!turn) return
  stopping.value = true
  try { await cancelAgentTurn(turn.id) }
  catch (cause) { store.error = formatAPIError(cause) }
  finally { stopping.value = false }
}

async function copyReply(turn: AgentTurn) {
  try {
    await navigator.clipboard.writeText(turnText(turn))
    copiedTurnID.value = turn.id
    if (copyTimer) clearTimeout(copyTimer)
    copyTimer = setTimeout(() => { copiedTurnID.value = 0 }, 1800)
  } catch (cause) { store.error = formatAPIError(cause) }
}

function beginResize(event: PointerEvent) {
  if (event.button !== 0) return
  event.preventDefault()
  resizeCleanup?.()
  const start = event.clientX
  const width = detailWidth.value
  let frame = 0
  let nextWidth = width
  const move = (value: PointerEvent) => {
    if (value.pointerId !== event.pointerId) return
    nextWidth = Math.max(280, Math.min(560, width + start - value.clientX))
    if (!frame) frame = requestAnimationFrame(() => { frame = 0; detailWidth.value = nextWidth })
  }
  const stop = () => {
    cancelAnimationFrame(frame)
    detailWidth.value = nextWidth
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', stop)
    window.removeEventListener('pointercancel', stop)
    resizeCleanup = null
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', stop, { once: true })
  window.addEventListener('pointercancel', stop, { once: true })
  resizeCleanup = stop
}

watch(() => `${store.workspace?.cursor}:${latestTurn.value?.status}:${turns.value.length}:${store.pendingMessage}`, async () => { await nextTick(); scrollBottom() })
watch(() => store.sessionID, () => { selectedRunID.value = 0; selectedTurnID.value = 0; runDetail.value = null; usageError.value = ''; ++detailVersion; ++usageVersion })
watch(() => [latestTurn.value?.id, latestTurn.value?.status, detailTab.value] as const, ([turnID, status, tab]) => {
  if (tab === 'context' && turnID && !selectedTurnID.value && (status === 'succeeded' || status === 'completed')) {
    void loadTurnUsage(turnID, true)
  }
})
function currentRouteSession() {
  const id = Number(route.query.session ?? store.sessions[0]?.id ?? 0)
  return Number.isSafeInteger(id) && id >= 0 ? id : 0
}

watch(() => route.query.session, () => {
  if (authenticated.value && route.name === 'agent') void loadSession(currentRouteSession())
})
watch(() => route.query.feed_item, () => {
  if (authenticated.value && route.name === 'agent') void loadAttachedFeedItem()
})
watch(() => store.workspace?.runs, (runs) => {
  const selected = runs?.find((run) => run.id === selectedRunID.value)
  if (selected && runDetail.value && runDetail.value.updated_at !== selected.updated_at) void loadDetail(selected.id)
})

function applyComposerFolds() {
  foldFrame = 0
  const box = composerControls.value
  if (!box) return
  foldSearch.value = false
  foldEffort.value = false
  nextTick(() => {
    const opened = composerControls.value
    if (!opened || opened.scrollWidth <= opened.clientWidth + 1) return
    foldSearch.value = true
    nextTick(() => {
      const searched = composerControls.value
      if (searched && searched.scrollWidth > searched.clientWidth + 1) foldEffort.value = true
    })
  })
}

function scheduleComposerFolds() {
  if (foldFrame) return
  foldFrame = requestAnimationFrame(applyComposerFolds)
}

let observedComposerWidth = -1
watch(composerControls, (element, _previous, onCleanup) => {
  if (!element) return
  const observer = new ResizeObserver((entries) => {
    const width = Math.round(entries[0].contentRect.width)
    if (width === observedComposerWidth) return
    observedComposerWidth = width
    scheduleComposerFolds()
  })
  observer.observe(element)
  onCleanup(() => observer.disconnect())
}, { flush: 'post' })

onMounted(async () => {
  document.addEventListener('pointerdown', handleDocumentPointerDown, true)
  document.addEventListener('keydown', handleDocumentKeydown)
  store.reset()
  try {
    authenticated.value = (await getCurrentAuth()).authenticated
    authLoaded.value = true
    if (!authenticated.value) return
    await store.loadModels()
    await store.loadSessions()
    await loadSession(currentRouteSession())
    await loadAttachedFeedItem()
  } catch (cause) { store.error = formatAPIError(cause) }
})

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', handleDocumentPointerDown, true)
  document.removeEventListener('keydown', handleDocumentKeydown)
  cancelAnimationFrame(foldFrame)
  store.reset()
  ++detailVersion
  resizeCleanup?.()
  if (copyTimer) clearTimeout(copyTimer)
  if (noticeTimer) clearTimeout(noticeTimer)
  if (imageNoticeTimer) clearTimeout(imageNoticeTimer)
})
defineExpose({ refreshPage: () => store.sessionID ? store.selectSession(store.sessionID) : store.loadSessions() })
</script>

<template>
  <AgentGuestChat v-if="authLoaded && !authenticated" />
  <p v-else-if="!authLoaded" class="assistant-auth-loading" role="status">{{ store.error || '正在加载助理…' }}</p>
  <AgentWorkspaceShell
    v-else
    ref="shell"
    :sessions="sessions"
    :active-i-d="store.sessionID"
    :session-busy="store.sending"
    can-manage-sessions
    :style="{ '--assistant-panel-width': `${detailWidth}px` }"
    @select-session="selectSession"
    @toggle-details="showDetails(0, false)"
    @rename-session="handleRenameSession"
    @delete-session="handleDeleteSession"
  >

    <template #sessions-footer><router-link :to="{ name: 'agent-plans' }"><History aria-hidden="true" />任务与执行记录</router-link></template>
    <template #details>
      <div class="assistant-details-pane">
        <div class="assistant-details-tabs" role="tablist" aria-label="检视内容">
          <button
            type="button"
            role="tab"
            class="assistant-details-tab"
            :class="{ 'is-active': detailTab === 'context' }"
            :aria-selected="detailTab === 'context'"
            @click="showDetails(selectedTurnID, false, 'context')"
          >
            <Activity aria-hidden="true" />
            <span>上下文</span>
          </button>
          <button
            type="button"
            role="tab"
            class="assistant-details-tab"
            :class="{ 'is-active': detailTab === 'subagents' }"
            :aria-selected="detailTab === 'subagents'"
            @click="showDetails(selectedTurnID, false, 'subagents')"
          >
            <GitBranch aria-hidden="true" />
            <span>子代理</span>
            <span v-if="detailEntries.length" class="assistant-details-badge">{{ detailEntries.length }}</span>
          </button>
        </div>

        <div v-if="detailTab === 'context'" class="assistant-details-body">
          <div class="assistant-details-meta">
            <span>{{ detailHeading }}</span>
            <router-link :to="{ name: 'settings-usage' }" class="assistant-usage-link">全部统计 →</router-link>
          </div>
          <AgentContextInspector
            compact
            :summary="inspectedTurnUsage?.summary || inspectedTurn?.usage_summary || null"
            :steps="inspectedTurnUsage?.steps || []"
            :loading="usageLoading"
            :error="usageError"
            :model-label="inspectedTurn?.model ? modelName(inspectedTurn) : undefined"
          />
        </div>

        <AgentSubagentList v-else :entries="detailEntries" :selected-i-d="selectedRunID" :heading="detailHeading" @select="toggleRun">
          <template #result>
            <p v-if="selectedRun">耗时：{{ formatDuration(selectedRun.started_at, selectedRun.completed_at) }}</p>
            <p v-if="detailLoading" role="status">正在读取详情…</p>
            <p v-else-if="detailError" role="alert">{{ assistantErrorMessage(detailError) }}</p>
            <AgentMarkdown v-for="(result, index) in detailResults" :key="index" :content="result" />
          </template>
        </AgentSubagentList>
      </div>
    </template>
    <template #resize-handle><div class="assistant-resizer" role="separator" aria-label="调整子代理侧栏宽度" aria-orientation="vertical" :aria-valuenow="detailWidth" :aria-valuemin="280" :aria-valuemax="560" tabindex="0" @pointerdown="beginResize" @keydown.left.prevent="detailWidth = Math.min(560, detailWidth + 20)" @keydown.right.prevent="detailWidth = Math.max(280, detailWidth - 20)" /></template>
      <div v-if="statusNotice" class="assistant-notice" role="status">{{ statusNotice }}</div>
      <div v-if="store.reconnecting" class="assistant-reconnect" role="status">连接中断，正在尝试恢复实时对话…</div>
      <div v-if="store.error" class="assistant-error" role="alert"><span>{{ assistantErrorMessage(store.error) }}</span><div class="assistant-error-actions"><button type="button" class="assistant-retry-stream" @click="store.reconnectStream()">重连</button><button class="assistant-icon-button" type="button" aria-label="关闭错误提示" @click="store.error = ''"><X /></button></div></div>
      <div ref="messageList" class="assistant-message-list" aria-label="对话消息" @scroll.passive="handleScroll">
        <div v-if="store.loading && !turns.length" class="assistant-state-note" role="status">正在读取对话…</div>
        <div v-else-if="!turns.length && !store.pendingMessage" class="assistant-welcome">
          <span class="assistant-welcome-symbol"><Code2 /></span>
          <h1>有什么需要处理？</h1>
          <p>继续已有对话，或者开始新的任务。<br />执行步骤随回答实时显示，子代理详情可在右侧查看。</p>
          <div class="assistant-suggestions">
            <button v-for="item in welcomeSuggestions" :key="item.label" type="button" @click="draft = item.prompt; composer?.focus()">{{ item.label }}</button>
          </div>
        </div>
        <div v-if="store.workspace?.has_more" class="assistant-load-older"><button type="button" :disabled="loadingOlder" @click="loadOlder">{{ loadingOlder ? '正在读取…' : '读取更早的对话' }}</button></div>
        <div class="assistant-message-column">
          <article v-for="turn in turns" :key="turn.id" class="assistant-turn">
            <div class="assistant-user-message">
              <p v-if="turn.input_text.trim()">{{ turn.input_text }}</p>
              <div v-if="turn.images?.length" class="assistant-message-images">
                <button v-for="image in turn.images" :key="image.url" type="button" class="assistant-message-image" :aria-label="`查看图片 ${image.name}`" @click="openLightbox(image.url)">
                  <img :src="image.url" :alt="image.name" loading="lazy" />
                </button>
              </div>
            </div>
            <div class="assistant-answer"><div class="assistant-answer-heading"><span class="assistant-avatar"><LayoutGrid aria-hidden="true" /></span><strong>助理</strong><small v-if="turn.model">{{ modelName(turn) }}</small></div>
              <AgentTurnActivity v-if="turnRuns(turn.id).length || turnItems(turn.id).some(isReasoningStreamItem)" :runs="turnRuns(turn.id)" :items="turnItems(turn.id)" :status="turn.status" :replying="Boolean(turnText(turn))" :started-at="turn.started_at || turn.created_at" :completed-at="turn.finished_at" />
              <AgentMarkdown v-if="turnDisplayText(turn)" :content="turnDisplayText(turn)" :streaming="isActiveStatus(turn.status)" />
              <p v-else-if="missingAnswer(turn) && !turnApprovalTokens(turn).length" class="assistant-turn-error" role="alert">没有收到回答正文，请重试。</p>
              <div v-else-if="isActiveStatus(turn.status)" class="assistant-state-note" role="status"><span class="assistant-thinking-dot" />{{ turnState(turn) }}…</div>
              <AgentInlineApprovalCard v-for="token in turnApprovalTokens(turn)" :key="token" :token="token" />
              <p v-if="turn.error_message" class="assistant-turn-error" role="alert">{{ assistantErrorMessage(turn.error_message) }}</p>
              <p v-if="turn.delivery_status === 'failed'" class="assistant-delivery-error" role="alert">回复已保存，渠道发送失败。{{ turn.delivery_error }}</p>
              <p v-else-if="turn.delivery_status === 'pending'" class="assistant-state-note">回复已保存，等待渠道发送。</p>
              <AgentTurnTelemetryWhisper
                v-if="!isActiveStatus(turn.status) && turn.usage_summary"
                :summary="turn.usage_summary"
                :active="detailTab === 'context' && inspectedTurn?.id === turn.id"
                @inspect="inspectTurnContext(turn.id)"
              />
              <div class="assistant-answer-footer">
                <span v-if="!missingAnswer(turn)">{{ isActiveStatus(turn.status) && turnText(turn) ? '回答生成中' : turnState(turn) }}</span>
                <button v-if="turn.output_text?.trim()" class="assistant-icon-button" type="button" :aria-label="copiedTurnID === turn.id ? '已经复制' : '复制回答'" title="复制回答" @click="copyReply(turn)"><Copy /><span v-if="copiedTurnID === turn.id">已复制</span></button>
                <button v-if="!isActiveStatus(turn.status)" class="assistant-icon-button" type="button" :disabled="store.sending || store.active" aria-label="重新生成" title="重新生成" @click="regenerateTurn(turn)"><RotateCcw /><span>重新生成</span></button>
                <button v-if="subagentRuns(turnRuns(turn.id)).length" type="button" class="assistant-detail-toggle" @click="showDetails(turn.id, true, 'subagents')"><GitBranch aria-hidden="true" />查看本次子代理</button>
              </div>
            </div>
          </article>
          <div v-if="pendingVisible" class="assistant-user-message assistant-pending-message">
            <p v-if="store.pendingMessage">{{ store.pendingMessage }}</p>
            <div v-if="store.pendingImages.length" class="assistant-message-images">
              <span v-for="(image, index) in store.pendingImages" :key="`${image.url}-${index}`" class="assistant-message-image is-pending">
                <img :src="image.url" :alt="image.name" />
              </span>
            </div>
            <small>正在提交…</small>
          </div>
        </div>
      </div>
      <div class="assistant-composer-area" :class="{ 'is-dragging': draggingImages }" @paste="handleComposerPaste" @dragenter.prevent="handleComposerDragOver" @dragover="handleComposerDragOver" @dragleave="handleComposerDragLeave" @drop="handleComposerDrop">
        <div v-if="draggingImages" class="assistant-drop-hint" aria-hidden="true">松开鼠标添加图片</div>
        <p v-if="imageNotice" class="assistant-image-notice" role="status">{{ imageNotice }}</p>
        <div v-if="attachedImages.length" class="assistant-image-strip" aria-label="已添加的图片">
          <div v-for="image in attachedImages" :key="image.id" class="assistant-image-thumb">
            <img :src="image.dataUrl" :alt="image.name" />
            <button type="button" :aria-label="`移除图片 ${image.name}`" title="移除图片" @click="removeAttachedImage(image.id)"><X aria-hidden="true" /></button>
          </div>
        </div>
        <button v-if="!followBottom" class="assistant-jump-button" type="button" @click="scrollBottom(true)">查看最新消息</button>
        <div v-if="loadingAttachedItem" class="assistant-attached-card" role="status">正在读取附带文章…</div>
        <div v-else-if="attachedItem" class="assistant-attached-card" aria-label="已附带订阅文章">
          <div class="assistant-attached-head">
            <span class="assistant-attached-badge"><Sparkles aria-hidden="true" />{{ attachedItem.source_name || '订阅文章' }}</span>
            <button type="button" class="assistant-icon-button assistant-attached-close" aria-label="移除附带文章" title="移除附带文章" @click="dismissAttachedItem"><X aria-hidden="true" /></button>
          </div>
          <p class="assistant-attached-title">{{ attachedItem.title }}</p>
          <div class="assistant-attached-chips">
            <button v-for="prompt in attachedItemPrompts" :key="prompt" type="button" :disabled="store.sending || store.active" @click="sendQuickPrompt(prompt)">{{ prompt }}</button>
          </div>
        </div>
        <AgentComposer ref="composer" v-model="draft" class="assistant-composer" label="发送给助理的消息" :disabled="store.sending" :expand="composerExpand" @submit="sendMessage">
          <div ref="composerControls" class="assistant-composer-controls">
            <input ref="imageInput" class="assistant-image-input" type="file" :accept="AGENT_IMAGE_ACCEPT" multiple @change="onImageInputChange" />
            <button type="button" class="assistant-image-button" :disabled="store.sending || attachedImages.length >= MAX_AGENT_IMAGES" aria-label="上传图片" title="上传图片（也可粘贴或拖拽）" @click="pickImages"><ImagePlus aria-hidden="true" /></button>
            <AgentModelSelect v-model="store.selectedModelKey" v-model:effort="reasoningEffort" v-model:levels="reasoningLevels" v-model:open="modelPickerOpen" :models="store.models" :disabled="store.sending || store.active" />
            <AgentEffortSlider v-if="reasoningLevels.length && !foldEffort" v-model="reasoningEffort" v-model:open="effortOpen" :levels="reasoningLevels" :model="selectedModelLabel" :disabled="store.sending || store.active" />
            <button
              v-if="!foldSearch"
              type="button"
              class="assistant-search-toggle"
              :class="`is-${store.webSearchMode}`"
              :disabled="store.sending || store.active"
              :aria-label="`切换联网检索模式，当前：${webSearchLabel}`"
              :title="`点击切换联网模式（自动 / 强制开启 / 仅站内）：${webSearchLabel}`"
              @click="store.cycleWebSearchMode()"
            >
              <Globe aria-hidden="true" />
              <span>{{ webSearchLabel }}</span>
            </button>
          </div>
          <div v-if="foldSearch || foldEffort || (store.sessionID && turns.length)" ref="composerMenuRef" class="assistant-composer-menu">
            <button
              type="button"
              class="assistant-composer-more"
              :class="{ 'is-open': composerMenuOpen, 'has-folded': foldSearch || foldEffort }"
              :disabled="Boolean(store.sessionID && turns.length) && (clearingContext || store.active)"
              :aria-expanded="composerMenuOpen"
              aria-haspopup="menu"
              aria-label="更多操作"
              title="更多操作"
              @click="toggleComposerMenu"
            >
              <MoreHorizontal aria-hidden="true" />
            </button>
            <div v-if="composerMenuOpen" class="assistant-composer-popover" role="menu">
              <button v-if="foldSearch" type="button" class="assistant-popover-item" role="menuitem" @click="store.cycleWebSearchMode()">
                <Globe aria-hidden="true" />
                <span>
                  <strong>联网检索</strong>
                  <small>{{ webSearchLabel }}</small>
                </span>
              </button>
              <div v-if="foldEffort && reasoningLevels.length" class="assistant-popover-fold">
                <AgentEffortSlider v-model="reasoningEffort" v-model:open="effortOpen" :levels="reasoningLevels" :model="selectedModelLabel" :disabled="store.sending || store.active" />
              </div>
              <template v-if="store.sessionID && turns.length">
                <div v-if="foldSearch || foldEffort" class="assistant-popover-divider" />
                <div class="assistant-popover-label">会话上下文</div>
                <div v-if="confirmClearContext" class="assistant-popover-confirm">
                  <p>确认清空当前上下文？模型将不再携带以上历史，但聊天记录会保留。</p>
                  <div class="assistant-popover-confirm-actions">
                    <button type="button" class="assistant-popover-cancel" @click="confirmClearContext = false">取消</button>
                    <button type="button" class="assistant-popover-danger" :disabled="clearingContext || store.active" @click="handleClearContext">{{ clearingContext ? '清空中…' : '确认清空' }}</button>
                  </div>
                </div>
                <button v-else type="button" class="assistant-popover-item is-danger" role="menuitem" :disabled="clearingContext || store.active" @click="handleClearContext">
                  <Eraser aria-hidden="true" />
                  <span>
                    <strong>清空会话上下文</strong>
                    <small>保留消息记录，后续从新上下文开始</small>
                  </span>
                </button>
              </template>
            </div>
          </div>
          <template #send>
            <button v-if="store.active" type="button" class="assistant-send-button stop" :disabled="stopping || latestTurn?.cancel_requested" aria-label="停止当前任务" @click="stopTurn"><Square /></button>
            <button v-else type="submit" class="assistant-send-button" :disabled="(!draft.trim() && !attachedImages.length) || store.sending || !store.selectedModel" aria-label="发送消息"><ArrowUp /></button>
          </template>
        </AgentComposer>
        <p v-if="!store.models.length" class="assistant-composer-hint"><router-link :to="{ name: 'settings-model' }">前往设置启用模型</router-link></p>
      </div>
  </AgentWorkspaceShell>

  <div v-if="lightboxImage" class="assistant-lightbox" role="dialog" aria-label="图片预览" @click.self="lightboxImage = ''">
    <button type="button" class="assistant-lightbox-close" aria-label="关闭预览" title="关闭预览" @click="lightboxImage = ''"><X aria-hidden="true" /></button>
    <img :src="lightboxImage" alt="图片预览" />
  </div>
</template>

<style scoped>
.assistant-auth-loading { padding: 24px; color: var(--mf-text-muted); font-size: 14px; }
.assistant-image-input { display: none; }
.assistant-image-button { display: inline-grid; place-items: center; width: 28px; height: 28px; border: 1px solid var(--mf-border); border-radius: 999px; background: var(--mf-surface-muted, #f4f5f7); color: var(--mf-text-muted); cursor: pointer; transition: color 140ms ease, border-color 140ms ease, background 140ms ease; }
.assistant-image-button:hover:not(:disabled) { color: var(--mf-text); border-color: var(--mf-border-strong, var(--mf-border)); }
.assistant-image-button:disabled { opacity: .45; cursor: default; }
.assistant-image-button svg { width: 14px; height: 14px; }
.assistant-image-notice { margin: 0 0 8px; padding: 6px 10px; border-radius: 8px; background: var(--mf-warning-bg, #fef3c7); color: var(--mf-warning, #92400e); font-size: 12px; }
.assistant-image-strip { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 9px; }
.assistant-image-thumb { position: relative; width: 66px; height: 66px; border-radius: 10px; overflow: hidden; border: 1px solid var(--mf-border); background: var(--mf-surface-muted); }
.assistant-image-thumb img { width: 100%; height: 100%; object-fit: cover; display: block; }
.assistant-image-thumb button { position: absolute; top: 3px; right: 3px; display: grid; place-items: center; width: 19px; height: 19px; padding: 0; border: 0; border-radius: 50%; background: rgb(0 0 0 / 62%); color: #fff; cursor: pointer; }
.assistant-image-thumb button svg { width: 11px; height: 11px; }
.assistant-composer-area.is-dragging { outline: 2px dashed color-mix(in oklab, var(--mf-primary) 55%, transparent); outline-offset: 4px; border-radius: 14px; }
.assistant-drop-hint { position: absolute; inset: 0; z-index: 5; display: grid; place-items: center; border-radius: 14px; background: color-mix(in oklab, var(--mf-primary) 12%, var(--mf-surface)); color: var(--mf-primary-strong, var(--mf-primary)); font-size: 13px; font-weight: 600; pointer-events: none; }
.assistant-message-images { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 8px; justify-content: flex-end; }
.assistant-message-image { width: 132px; height: 132px; padding: 0; border: 1px solid var(--mf-border); border-radius: 12px; overflow: hidden; background: var(--mf-surface-muted); cursor: zoom-in; }
.assistant-message-image img { width: 100%; height: 100%; object-fit: cover; display: block; }
.assistant-message-image.is-pending { cursor: default; opacity: .9; }
.assistant-lightbox { position: fixed; inset: 0; z-index: 80; display: grid; place-items: center; padding: 32px; background: rgb(8 11 18 / 88%); backdrop-filter: blur(3px); }
.assistant-lightbox img { max-width: min(96vw, 1280px); max-height: 88vh; border-radius: 12px; box-shadow: 0 24px 60px rgb(0 0 0 / 55%); }
.assistant-lightbox-close { position: absolute; top: 18px; right: 18px; display: grid; place-items: center; width: 38px; height: 38px; border: 1px solid rgb(255 255 255 / 22%); border-radius: 50%; background: rgb(0 0 0 / 35%); color: #fff; cursor: pointer; }
.assistant-lightbox-close svg { width: 18px; height: 18px; }
.assistant-lightbox-close:hover { background: rgb(255 255 255 / 18%); }
.assistant-composer-menu { position: relative; display: inline-flex; align-items: center; }
.assistant-composer-more { position: relative; display: inline-grid; place-items: center; width: 30px; height: 30px; border: 1px solid transparent; border-radius: 999px; background: transparent; color: var(--mf-text-muted); cursor: pointer; transition: background 0.14s, color 0.14s, border-color 0.14s; }
.assistant-composer-more.has-folded::after { content: ''; position: absolute; top: 3px; right: 3px; width: 5px; height: 5px; border-radius: 50%; background: var(--mf-primary-strong, var(--mf-primary)); }
.assistant-composer-more:hover:not(:disabled), .assistant-composer-more.is-open { background: color-mix(in oklab, var(--mf-surface-muted) 75%, transparent); color: var(--mf-text); border-color: var(--mf-border); }
.assistant-composer-more:disabled { opacity: 0.4; cursor: not-allowed; }
.assistant-composer-more svg { width: 15px; height: 15px; }
.assistant-composer-popover { position: absolute; bottom: calc(100% + 8px); right: 0; left: auto; width: 244px; max-width: calc(100vw - 32px); padding: 6px; border-radius: 10px; border: 1px solid var(--mf-border); background: var(--mf-surface); box-shadow: 0 10px 28px rgb(0 0 0 / 32%); z-index: 30; display: grid; gap: 4px; }
.assistant-popover-divider { height: 1px; margin: 2px 4px; background: var(--mf-border); }
.assistant-popover-fold { display: flex; }
.assistant-popover-fold :deep(.effort-trigger) { flex: 1; justify-content: space-between; min-height: 38px; padding-inline: 8px; font-size: 12.5px; }
.assistant-popover-label { padding: 3px 8px; font-size: 11px; color: var(--mf-text-muted); }
.assistant-popover-item { display: flex; align-items: flex-start; gap: 8px; width: 100%; border: 0; border-radius: 7px; padding: 8px; background: transparent; color: var(--mf-text); text-align: left; cursor: pointer; }
.assistant-popover-item:hover:not(:disabled) { background: color-mix(in oklab, var(--mf-surface-muted) 70%, transparent); }
.assistant-popover-item svg { width: 14px; height: 14px; flex: none; margin-top: 2px; }
.assistant-popover-item strong { display: block; font-size: 12.5px; font-weight: 550; line-height: 1.3; }
.assistant-popover-item small { display: block; margin-top: 2px; font-size: 11px; color: var(--mf-text-muted); line-height: 1.35; }
.assistant-popover-item.is-danger svg, .assistant-popover-item.is-danger strong { color: #f85149; }
.assistant-popover-confirm { padding: 8px; border-radius: 7px; background: rgba(248, 81, 73, 0.1); border: 1px solid rgba(248, 81, 73, 0.25); display: grid; gap: 8px; }
.assistant-popover-confirm p { margin: 0; font-size: 12px; color: #f85149; line-height: 1.45; }
.assistant-popover-confirm-actions { display: flex; justify-content: flex-end; gap: 6px; }
.assistant-popover-cancel { border: 1px solid var(--mf-border); border-radius: 6px; background: transparent; color: var(--mf-text-muted); padding: 3px 9px; font-size: 11.5px; cursor: pointer; }
.assistant-popover-cancel:hover { color: var(--mf-text); }
.assistant-popover-danger { border: 0; border-radius: 6px; background: #f85149; color: #fff; padding: 3px 10px; font-size: 11.5px; font-weight: 550; cursor: pointer; }
.assistant-popover-danger:disabled { opacity: 0.5; cursor: not-allowed; }
.assistant-icon-button { display: inline-flex; align-items: center; justify-content: center; gap: 5px; border: 0; background: transparent; padding: 6px 8px; border-radius: 6px; color: var(--mf-text-muted); cursor: pointer; font-size: 14px; }
.assistant-icon-button:hover:not(:disabled) { background: var(--mf-surface-muted, #eef0f3); color: var(--mf-text); }
.assistant-icon-button:disabled { opacity: .45; cursor: default; }
.assistant-detail-toggle { display: inline-flex; align-items: center; gap: 6px; border: 0; border-radius: 6px; padding: 6px 8px; background: transparent; color: var(--mf-text-muted); font-size: 12px; cursor: pointer; white-space: nowrap; }
.assistant-detail-toggle:hover { background: var(--mf-surface-muted, #eef0f3); color: var(--mf-text); }
.assistant-message-list { flex: 1; min-height: 0; overflow-y: auto; overscroll-behavior: contain; padding: 10px 28px 16px; }
.assistant-message-column { width: min(100%, 712px); margin: 0 auto; }
.assistant-turn { margin-bottom: 30px; }
.assistant-user-message { display: flex; flex-direction: column; align-items: flex-end; margin-bottom: 26px; }
.assistant-user-message p { max-width: min(560px, 85%); margin: 0; padding: 12px 17px; border-radius: 18px 18px 4px; background: var(--mf-surface-muted, #eef0f3); color: var(--mf-text); line-height: 1.75; white-space: pre-wrap; overflow-wrap: anywhere; font-size: 15px; }
.assistant-pending-message small { margin-top: 6px; color: var(--mf-text-muted); font-size: 12px; }
.assistant-answer-heading { display: flex; align-items: center; gap: 10px; margin-bottom: 12px; font-size: 14px; }
.assistant-avatar { display: grid; place-items: center; width: 28px; height: 28px; border-radius: 8px; background: color-mix(in oklab, var(--mf-primary) 14%, var(--mf-surface)); color: var(--mf-primary-strong); }
.assistant-answer-heading small { font-size: 12px; font-weight: 400; color: var(--mf-text-muted); }
.assistant-answer-footer { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; color: var(--mf-text-muted); font-size: 12px; margin-top: 15px; }
.assistant-answer-footer .assistant-icon-button { font-size: 12px; }
.assistant-answer-footer .assistant-icon-button span { font-size: 12px; }
.assistant-state-note { color: var(--mf-text-muted); font-size: 13px; line-height: 1.8; }
.assistant-thinking-dot { display: inline-block; width: 7px; height: 7px; background: #9198a1; border-radius: 50%; margin-right: 8px; animation: assistant-pulse 1.6s ease-in-out infinite; }
.assistant-turn-error, .assistant-delivery-error { border-left: 2px solid var(--mf-danger-border); background: var(--mf-danger-bg); padding: 10px 12px; color: var(--mf-danger); font-size: 13px; line-height: 1.8; overflow-wrap: anywhere; }
.assistant-notice { padding: 7px 16px; color: var(--mf-success); background: var(--mf-success-bg); border-bottom: 1px solid var(--mf-success-border); font-size: 13px; }
.assistant-reconnect { padding: 7px 16px; color: var(--mf-warning, #92400e); background: var(--mf-warning-bg); border-bottom: 1px solid var(--mf-warning-border); font-size: 13px; }
.assistant-error-actions { display: inline-flex; align-items: center; gap: 6px; flex: none; }
.assistant-retry-stream { border: 1px solid var(--mf-danger-border); background: transparent; color: inherit; border-radius: 6px; padding: 3px 9px; font-size: 12px; cursor: pointer; }
.assistant-error { display: flex; align-items: center; justify-content: space-between; padding: 8px 16px; color: var(--mf-danger); background: var(--mf-danger-bg); border-bottom: 1px solid var(--mf-danger-border); font-size: 13px; overflow-wrap: anywhere; }
.assistant-welcome { display: flex; flex-direction: column; align-items: center; justify-content: center; min-height: 90%; text-align: center; padding: 24px 0; }
.assistant-welcome-symbol { display: grid; place-items: center; width: 48px; height: 48px; border: 1px solid var(--mf-border); border-radius: 14px; font-size: 23px; margin-bottom: 20px; }
.assistant-welcome h1 { font-size: clamp(20px, 2vw, 28px); font-weight: 550; letter-spacing: -.5px; margin: 0 0 15px; }
.assistant-welcome p { font-size: 14px; color: var(--mf-text-muted); line-height: 1.8; margin: 0; }
.assistant-suggestions { display: flex; gap: 8px; flex-wrap: wrap; justify-content: center; margin-top: 24px; max-width: 620px; }
.assistant-suggestions button { border: 1px solid var(--mf-border); background: transparent; color: var(--mf-text-muted); padding: 8px 14px; border-radius: 8px; font-size: 13px; cursor: pointer; transition: background 140ms ease, color 140ms ease, border-color 140ms ease; }
.assistant-suggestions button:hover { background: var(--mf-surface-muted); color: var(--mf-text); border-color: var(--mf-border-strong); }
.assistant-composer-area { position: relative; flex-shrink: 0; width: min(100%, 748px); margin: 0 auto; padding: 8px 28px max(9px, env(safe-area-inset-bottom)); }
.assistant-attached-card { display: grid; gap: 8px; margin-bottom: 10px; padding: 11px 14px; border: 1px solid var(--mf-accent-border, var(--mf-border)); border-radius: 14px; background: color-mix(in oklab, var(--mf-accent-soft) 55%, var(--mf-surface)); font-size: 13px; }
.assistant-attached-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.assistant-attached-badge { display: inline-flex; align-items: center; gap: 5px; color: var(--mf-accent, var(--mf-primary-strong)); font-size: 12px; font-weight: 600; }
.assistant-attached-close { padding: 4px; }
.assistant-attached-title { margin: 0; font-size: 14px; font-weight: 600; color: var(--mf-text); line-height: 1.45; }
.assistant-attached-chips { display: flex; flex-wrap: wrap; gap: 6px; }
.assistant-attached-chips button { border: 1px solid var(--mf-border); background: var(--mf-surface); color: var(--mf-text-muted); border-radius: 999px; padding: 4px 11px; font-size: 12px; cursor: pointer; }
.assistant-attached-chips button:hover:not(:disabled) { color: var(--mf-text); border-color: var(--mf-accent-border); }
.assistant-send-button { flex: none; display: grid; place-items: center; width: 35px; height: 35px; border: 0; border-radius: 50%; background: var(--mf-text); color: var(--mf-surface); cursor: pointer; font-size: 17px; }
.assistant-composer-controls { display: flex; flex: 1 1 auto; align-items: center; gap: 6px; min-width: 0; overflow: hidden; }
.assistant-search-toggle { display: inline-flex; align-items: center; gap: 5px; height: 28px; padding: 0 10px; border: 1px solid var(--mf-border); border-radius: 999px; background: var(--mf-surface-muted, #f4f5f7); color: var(--mf-text-muted); font-size: 12px; font-weight: 500; cursor: pointer; white-space: nowrap; transition: background 140ms ease, color 140ms ease, border-color 140ms ease; }
.assistant-search-toggle svg { width: 13px; height: 13px; flex: none; }
.assistant-search-toggle:hover:not(:disabled) { color: var(--mf-text); border-color: var(--mf-border-strong, var(--mf-border)); }
.assistant-search-toggle.is-on { background: color-mix(in oklab, var(--mf-primary) 14%, var(--mf-surface)); color: var(--mf-primary-strong, var(--mf-primary)); border-color: color-mix(in oklab, var(--mf-primary) 38%, var(--mf-border)); }
.assistant-search-toggle.is-off { opacity: .78; }
.assistant-search-toggle:disabled { opacity: .45; cursor: default; }
.assistant-send-button:disabled { opacity: .28; cursor: default; }
.assistant-send-button.stop { background: var(--mf-surface-muted, #eef0f3); color: var(--mf-text); border: 1px solid var(--mf-border); }
.assistant-composer-hint { text-align: center; color: var(--mf-text-muted); font-size: 12px; margin: 9px 0 0; line-height: 1.6; }
.assistant-jump-button { position: absolute; top: -42px; left: 50%; transform: translateX(-50%); border: 1px solid var(--mf-border-strong, var(--mf-border)); background: var(--mf-surface); box-shadow: 0 4px 14px rgb(0 0 0 / 18%); padding: 6px 14px; border-radius: 20px; font-size: 12px; color: var(--mf-text); cursor: pointer; }
.assistant-load-older { text-align: center; margin-bottom: 24px; }
.assistant-load-older button { border: 0; background: transparent; color: var(--mf-text-muted); font-size: 13px; cursor: pointer; padding: 8px; }
.assistant-resizer { position: absolute; z-index: 3; inset-block: 0; inset-inline-end: calc(var(--assistant-panel-width) - 2px); width: 5px; background: transparent; cursor: col-resize; touch-action: none; }
.assistant-resizer:hover, .assistant-resizer:focus-visible { background: var(--mf-border); outline: none; }
.assistant-details-pane { display: flex; flex-direction: column; flex: 1; min-height: 0; overflow: hidden; }
.assistant-details-tabs { display: flex; gap: 4px; padding: 0 12px 10px; border-bottom: 1px solid var(--mf-border); flex: none; }
.assistant-details-tab { display: inline-flex; align-items: center; gap: 5px; border: 0; border-radius: 7px; padding: 5px 10px; background: transparent; color: var(--mf-text-muted); font-size: 12px; font-weight: 500; cursor: pointer; }
.assistant-details-tab svg { width: 13px; height: 13px; }
.assistant-details-tab:hover { background: var(--mf-surface); color: var(--mf-text); }
.assistant-details-tab.is-active { background: var(--mf-surface); color: var(--mf-text); font-weight: 600; box-shadow: 0 1px 2px rgb(0 0 0 / 8%); }
.assistant-details-badge { padding: 0 5px; border-radius: 999px; background: color-mix(in oklab, var(--mf-primary) 16%, transparent); color: var(--mf-primary-strong); font-size: 10.5px; }
.assistant-details-body { flex: 1; min-height: 0; overflow-y: auto; padding: 12px; display: flex; flex-direction: column; gap: 10px; }
.assistant-details-meta { display: flex; align-items: center; justify-content: space-between; font-size: 11.5px; color: var(--mf-text-muted); }
.assistant-usage-link { color: var(--mf-primary-strong); text-decoration: none; font-size: 11.5px; font-weight: 500; }
.assistant-usage-link:hover { text-decoration: underline; }
@keyframes assistant-pulse { 50% { opacity: .35; } }
@media (prefers-reduced-motion: reduce) { .assistant-thinking-dot { animation: none; } }
@container (max-width: 630px) { .assistant-message-list { padding-inline: 17px; } .assistant-composer-area { padding-inline: 14px; } }
@media (max-width: 799px), (pointer: coarse) { .assistant-icon-button, .assistant-detail-toggle, .assistant-send-button { min-width: 44px; min-height: 44px; } }
@media (max-width: 799px) {
  .assistant-message-list { flex: 1 0 auto; overflow: visible; padding: 10px 12px calc(74px + env(safe-area-inset-bottom)); }
  .assistant-turn { margin-bottom: 18px; }
  .assistant-user-message { margin-bottom: 14px; }
  .assistant-user-message p { max-width: 94%; padding: 9px 13px; }
  .assistant-welcome { min-height: 0; justify-content: flex-start; padding: 12px 0; }
  .assistant-composer-area { position: fixed; left: 0; right: 0; bottom: 0; z-index: 25; width: auto; margin: 0; padding: 6px 8px max(6px, env(safe-area-inset-bottom)); background: color-mix(in oklab, var(--mf-page) 94%, transparent); }
  .assistant-composer-controls { gap: 4px; }
  .assistant-image-button, .assistant-search-toggle, .assistant-composer-more { width: 28px; height: 28px; }
  .assistant-search-toggle { padding: 0; justify-content: center; }
  .assistant-search-toggle > span { display: none; }
  .assistant-send-button { width: 30px; height: 30px; min-width: 30px; min-height: 30px; }
}
</style>
