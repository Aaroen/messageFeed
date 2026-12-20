import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { createAgentSession, createAgentTask, listAgentSessions, type AgentContextItemInput, type AgentImagePayload, type AgentImageRef, type AgentSession, type WebSearchMode } from '@/api/agent'
import { clearAgentSessionContext, deleteAgentSessionWorkspace, getAgentWorkspace, renameAgentSession, type AgentStreamEvent, type AgentWorkspace } from '@/api/assistant'
import { apiUrl, formatAPIError } from '@/api/client'
import { applyStreamEvent, isActiveStatus, withoutProactiveTurns } from '@/utils/assistant'
import { listAssistantModels, modelSelectionKey, type AgentModel } from '@/api/agentModels'

const MAX_RECONNECT_ATTEMPTS = 3

function parseStreamFrame<T>(event: MessageEvent): T | null {
  try {
    return JSON.parse(event.data) as T
  } catch (cause) {
    console.warn('忽略无法解析的流式数据帧', cause)
    return null
  }
}

const WEB_SEARCH_MODE_KEY = 'mf-assistant-web-search-mode'

function readStoredWebSearchMode(): WebSearchMode {
  const raw = localStorage.getItem(WEB_SEARCH_MODE_KEY)
  return raw === 'on' || raw === 'off' || raw === 'auto' ? raw : 'auto'
}

export const useAssistantStore = defineStore('assistant', () => {
  const sessions = ref<AgentSession[]>([])
  const sessionID = ref(0)
  const workspaces = ref<Record<number, AgentWorkspace>>({})
  const loading = ref(false)
  const sessionsLoaded = ref(false)
  const modelsLoaded = ref(false)
  const sending = ref(false)
  const reconnecting = ref(false)
  const error = ref('')
  const pending = ref<{ sessionID: number; message: string; images: AgentImageRef[] } | null>(null)
  const pendingMessage = computed(() => pending.value?.sessionID === sessionID.value ? pending.value.message : '')
  const pendingImages = computed(() => pending.value?.sessionID === sessionID.value ? pending.value.images : [])
  const models = ref<AgentModel[]>([])
  const selectedModelKey = ref(localStorage.getItem('mf-assistant-selected-model') || '')
  const selectedModel = computed(() => models.value.find((model) => modelSelectionKey(model) === selectedModelKey.value))
  const webSearchMode = ref<WebSearchMode>(readStoredWebSearchMode())
  const workspace = computed(() => workspaces.value[sessionID.value] || null)
  const active = computed(() => workspace.value?.turns.some((turn) => isActiveStatus(turn.status)) || false)
  let source: EventSource | null = null
  let selectionVersion = 0
  let reconnectAttempts = 0
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  const prefetching = new Set<number>()

  function clearReconnectTimer() {
    if (reconnectTimer) {
      clearTimeout(reconnectTimer)
      reconnectTimer = null
    }
  }

  function disconnect() {
    clearReconnectTimer()
    reconnecting.value = false
    source?.close()
    source = null
  }

  async function loadSessions() {
    sessions.value = (await listAgentSessions()).sessions
    sessionsLoaded.value = true
  }

  async function loadModels() {
    models.value = await listAssistantModels()
    modelsLoaded.value = true
    const preferred = selectedModelKey.value || localStorage.getItem('mf-assistant-selected-model') || ''
    if (models.value.some((model) => modelSelectionKey(model) === preferred)) {
      selectedModelKey.value = preferred
    } else {
      const fallback = models.value[0] ? modelSelectionKey(models.value[0]) : ''
      selectedModelKey.value = fallback
      if (fallback) localStorage.setItem('mf-assistant-selected-model', fallback)
      else localStorage.removeItem('mf-assistant-selected-model')
    }
  }

  function applySnapshot(snapshot: AgentWorkspace) {
    const incoming = withoutProactiveTurns(snapshot)
    const previous = workspaces.value[incoming.session.id]
    const previousLatest = previous?.turns[previous.turns.length - 1]
    const snapshotLatest = incoming.turns[incoming.turns.length - 1]
    if (previousLatest && isActiveStatus(previousLatest.status) && previousLatest.id > (snapshotLatest?.id || 0)) return
    const earlierTurns = previous?.turns.filter((turn) => turn.id < (incoming.turns[0]?.id || 0)) || []
    if (earlierTurns.length) {
      incoming.turns = [...earlierTurns, ...incoming.turns]
      const turnIDs = new Set(earlierTurns.map((turn) => turn.id))
      incoming.runs = [...previous!.runs.filter((run) => turnIDs.has(run.turn_id)), ...incoming.runs]
      incoming.plans = [...previous!.plans.filter((plan) => turnIDs.has(plan.turn_id)), ...incoming.plans]
      incoming.items = [...previous!.items.filter((item) => turnIDs.has(item.turn_id)), ...incoming.items]
      incoming.has_more = previous!.has_more
    }
    if (previous && previous.cursor > incoming.cursor) {
      incoming.items = previous.items
      incoming.cursor = previous.cursor
    }
    workspaces.value[incoming.session.id] = incoming
    const index = sessions.value.findIndex((session) => session.id === incoming.session.id)
    if (index >= 0) sessions.value[index] = incoming.session
    else sessions.value.unshift(incoming.session)
  }

  async function refreshWorkspace(id: number, version: number) {
    const snapshot = await getAgentWorkspace(id)
    if (version !== selectionVersion) return
    applySnapshot(snapshot)
    if (active.value) connect(id)
  }

  function connect(id: number) {
    if (source || reconnectTimer) return
    const version = selectionVersion
    const cursor = workspaces.value[id]?.cursor || 0
    const stream = new EventSource(apiUrl(`/api/v1/agent/sessions/${id}/events?after_id=${cursor}`), { withCredentials: true })
    source = stream
    stream.onopen = () => {
      if (source !== stream) return
      reconnectAttempts = 0
      reconnecting.value = false
    }
    stream.onerror = () => {
      if (source !== stream || stream.readyState !== EventSource.CLOSED) return
      source.close()
      source = null
      if (version !== selectionVersion) return
      if ((active.value || sending.value) && reconnectAttempts < MAX_RECONNECT_ATTEMPTS) {
        const delay = 1000 * (2 ** reconnectAttempts)
        reconnectAttempts += 1
        reconnecting.value = true
        clearReconnectTimer()
        reconnectTimer = setTimeout(() => {
          reconnectTimer = null
          if (version === selectionVersion && sessionID.value === id) connect(id)
        }, delay)
        return
      }
      disconnect()
      void refreshWorkspace(id, version).then(() => {
        if (version === selectionVersion && active.value) {
          error.value = '流式连接已中断，请点击重试或刷新对话。'
        }
      }).catch(() => {
        if (version === selectionVersion) {
          error.value = '流式连接已中断，请点击重试或刷新对话。'
        }
      })
    }
    stream.addEventListener('snapshot', (event) => {
      if (source !== stream) return
      reconnectAttempts = 0
      reconnecting.value = false
      const snapshot = parseStreamFrame<AgentWorkspace>(event as MessageEvent)
      if (!snapshot) return
      applySnapshot(snapshot)
      if (!active.value && !sending.value) disconnect()
    })
    stream.addEventListener('state', (event) => {
      if (source !== stream) return
      reconnectAttempts = 0
      reconnecting.value = false
      const update = parseStreamFrame<AgentWorkspace>(event as MessageEvent)
      if (!update) return
      const current = workspaces.value[id]
      if (!current) return
      const incoming = withoutProactiveTurns(update)
      const visibleTurns = new Set(incoming.turns.map((turn) => turn.id))
      incoming.items = current.items.filter((item) => visibleTurns.has(item.turn_id))
      incoming.cursor = current.cursor
      applySnapshot(incoming)
      if (!active.value && !sending.value) {
        disconnect()
        void refreshWorkspace(id, version).catch((cause) => {
          if (version === selectionVersion) error.value = formatAPIError(cause)
        })
      }
    })
    stream.addEventListener('delta', (event) => {
      if (source !== stream) return
      reconnectAttempts = 0
      reconnecting.value = false
      const delta = parseStreamFrame<AgentStreamEvent>(event as MessageEvent)
      if (!delta) return
      const current = workspaces.value[id]
      if (!current || delta.session_id !== id || delta.id <= current.cursor) return
      applyStreamEvent(current.items, delta)
      current.cursor = delta.id
    })
    stream.addEventListener('stream_error', (event) => {
      if (source !== stream) return
      const frame = parseStreamFrame<{ message: string }>(event as MessageEvent)
      if (!frame) return
      error.value = frame.message
      disconnect()
    })
  }

  async function selectSession(id: number) {
    const version = ++selectionVersion
    reconnectAttempts = 0
    disconnect()
    sessionID.value = id
    error.value = ''
    if (!id) { loading.value = false; return }
    const cached = workspaces.value[id]
    loading.value = !cached
    if (cached && active.value) connect(id)
    try {
      await refreshWorkspace(id, version)
    } catch (cause) {
      if (version === selectionVersion) error.value = formatAPIError(cause)
    } finally {
      if (version === selectionVersion) loading.value = false
    }
  }

  function prefetchSession(id: number) {
    if (!id || workspaces.value[id] || prefetching.has(id)) return
    prefetching.add(id)
    void getAgentWorkspace(id)
      .then((snapshot) => {
        if (!workspaces.value[snapshot.session.id]) applySnapshot(snapshot)
      })
      .catch(() => undefined)
      .finally(() => prefetching.delete(id))
  }

  function pauseStream() {
    if (active.value || sending.value) return
    disconnect()
  }

  function resumeStream() {
    if (!sessionID.value) return
    if (active.value) connect(sessionID.value)
  }

  function setWebSearchMode(mode: WebSearchMode) {
    webSearchMode.value = mode
    localStorage.setItem(WEB_SEARCH_MODE_KEY, mode)
  }

  async function send(message: string, reasoningEffort: string, contextItem?: AgentContextItemInput, searchMode?: WebSearchMode, images?: AgentImagePayload[]) {
    if (sending.value || (!message.trim() && !(images && images.length))) return false
    const model = selectedModel.value
    if (!model) { error.value = '请先在设置中启用并选择模型'; return false }
    localStorage.setItem('mf-assistant-selected-model', selectedModelKey.value)
    sending.value = true
    error.value = ''
    let targetID = sessionID.value
    const version = selectionVersion
    let accepted = false
    try {
      if (!targetID) {
        const session = await createAgentSession({ external_account_id: 0, title: message.trim().slice(0, 50) })
        if (version !== selectionVersion) return false
        targetID = session.id
        reconnectAttempts = 0
        disconnect()
        sessionID.value = targetID
        workspaces.value[targetID] = {
          session,
          turns: [],
          runs: [],
          plans: [],
          items: [],
          cursor: 0,
          has_more: false,
        }
        if (!sessions.value.some((entry) => entry.id === session.id)) {
          sessions.value.unshift(session)
        }
      }
      pending.value = {
        sessionID: targetID,
        message,
        images: (images ?? []).map((image) => ({ name: image.name || 'image', mime_type: image.mime_type, size_bytes: 0, url: `data:${image.mime_type};base64,${image.data}` })),
      }
      const result = await createAgentTask({ message, session_id: targetID, channel: 'assistant', model_config_id: model.config_id, model: model.model, reasoning_effort: reasoningEffort || undefined, context_item: contextItem, web_search_mode: searchMode || webSearchMode.value, images })
      accepted = true
      if (version !== selectionVersion) return true
      const current = workspaces.value[targetID]
      if (current && result.turn?.id && !current.turns.some((turn) => turn.id === result.turn.id)) {
        current.turns.push(result.turn)
      }
      if (active.value) connect(targetID)
      else await refreshWorkspace(targetID, version)
      return true
    } catch (cause) {
      if (version === selectionVersion) error.value = formatAPIError(cause)
      return accepted
    } finally {
      pending.value = null
      sending.value = false
    }
  }

  function reconnectStream() {
    if (!sessionID.value) return
    reconnectAttempts = 0
    error.value = ''
    disconnect()
    void refreshWorkspace(sessionID.value, selectionVersion).catch((cause) => {
      error.value = formatAPIError(cause)
    })
  }

  async function loadOlder() {
    const current = workspace.value
    if (!current?.has_more || !current.turns.length) return
    const snapshot = withoutProactiveTurns(await getAgentWorkspace(current.session.id, current.turns[0]!.id))
    const latest = workspaces.value[current.session.id]
    if (!latest) return
    const identifiers = new Set(latest.turns.map((turn) => turn.id))
    const added = snapshot.turns.filter((turn) => !identifiers.has(turn.id))
    const addedIDs = new Set(added.map((turn) => turn.id))
    latest.turns = [...added, ...latest.turns]
    latest.runs = [...snapshot.runs.filter((run) => addedIDs.has(run.turn_id)), ...latest.runs]
    latest.plans = [...snapshot.plans.filter((plan) => addedIDs.has(plan.turn_id)), ...latest.plans]
    latest.items = [...snapshot.items.filter((item) => addedIDs.has(item.turn_id)), ...latest.items]
    latest.has_more = snapshot.has_more
  }

  function reset() {
    ++selectionVersion
    reconnectAttempts = 0
    disconnect()
    sessions.value = []
    workspaces.value = {}
    sessionID.value = 0
    models.value = []
    sessionsLoaded.value = false
    modelsLoaded.value = false
    loading.value = false
    error.value = ''
    pending.value = null
    sending.value = false
    reconnecting.value = false
    selectedModelKey.value = ''
    webSearchMode.value = 'auto'
    prefetching.clear()
  }


  async function renameSession(id: number, title: string) {
    const trimmed = title.trim()
    if (!id || !trimmed) return
    const updated = await renameAgentSession(id, trimmed)
    const idx = sessions.value.findIndex((entry) => entry.id === id)
    if (idx >= 0) sessions.value[idx] = { ...sessions.value[idx]!, ...updated, title: updated.title }
    if (workspaces.value[id]) workspaces.value[id]!.session = { ...workspaces.value[id]!.session, ...updated, title: updated.title }
  }

  async function deleteSession(id: number) {
    if (!id) return
    await deleteAgentSessionWorkspace(id)
    sessions.value = sessions.value.filter((entry) => entry.id !== id)
    delete workspaces.value[id]
    if (sessionID.value === id) {
      const nextID = sessions.value[0]?.id || 0
      await selectSession(nextID)
    }
  }

  async function clearContext(id: number) {
    if (!id) return
    await clearAgentSessionContext(id)
    await refreshWorkspace(id, selectionVersion)
  }

  return { sessions, sessionID, workspace, loading, sessionsLoaded,
    modelsLoaded, sending, reconnecting, error, active, pendingMessage, pendingImages, models, selectedModelKey, selectedModel, webSearchMode, setWebSearchMode, loadModels, loadSessions, selectSession, prefetchSession, pauseStream, resumeStream, send, reconnectStream, renameSession, deleteSession, clearContext, loadOlder, reset }
})
