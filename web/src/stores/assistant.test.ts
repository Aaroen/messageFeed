import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { getAgentWorkspace, type AgentWorkspace } from '@/api/assistant'
import { listAssistantModels } from '@/api/agentModels'
import { useAssistantStore } from '@/stores/assistant'

vi.mock('@/api/agent', () => ({
  listAgentSessions: vi.fn(),
  createAgentSession: vi.fn(),
  createAgentTask: vi.fn(),
}))
vi.mock('@/api/assistant', () => ({
  getAgentWorkspace: vi.fn(),
  clearAgentSessionContext: vi.fn(),
  deleteAgentSessionWorkspace: vi.fn(),
  renameAgentSession: vi.fn(),
}))
vi.mock('@/api/agentModels', () => ({
  listAssistantModels: vi.fn(),
  modelSelectionKey: (model: { config_id: number; model: string }) => `${model.config_id}:${model.model}`,
}))

function makeWorkspace(id: number): AgentWorkspace {
  return {
    session: {
      id,
      external_account_id: 0,
      provider: 'web',
      channel_session_key: `session-${id}`,
      status: 'active',
      title: `会话 ${id}`,
      is_primary: id === 1,
      active_for_account: true,
      context_version: 1,
      transcript_count_indexed: 0,
      stats: { transcript_count: 0, archive_index_count: 0, recall_count: 0 },
      started_at: '2026-01-01T00:00:00Z',
      last_active_at: '2026-01-01T00:00:00Z',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
    turns: [{
      id: id * 10,
      session_id: id,
      inbound_message_id: 0,
      status: 'succeeded',
      input_text: '你好',
      output_text: '已完成',
      error_message: '',
      started_at: '2026-01-01T00:00:00Z',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    }],
    runs: [],
    plans: [],
    items: [],
    cursor: 1,
    has_more: false,
  }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((next) => { resolve = next })
  return { promise, resolve }
}

function createMemoryStorage() {
  const values = new Map<string, string>()
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => { values.set(key, value) },
    removeItem: (key: string) => { values.delete(key) },
    clear: () => { values.clear() },
  }
}

describe('assistant store session cache', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', createMemoryStorage())
    setActivePinia(createPinia())
    vi.mocked(getAgentWorkspace).mockReset()
  })

  it('prefetches a session once and exposes the cached workspace', async () => {
    const workspace = makeWorkspace(7)
    vi.mocked(getAgentWorkspace).mockResolvedValue(workspace)
    const store = useAssistantStore()

    store.prefetchSession(7)
    store.prefetchSession(7)
    await Promise.resolve()
    await Promise.resolve()

    expect(getAgentWorkspace).toHaveBeenCalledTimes(1)

    await store.selectSession(7)
    expect(store.workspace?.turns).toHaveLength(1)
  })

  it('switches to a cached session without entering the loading state', async () => {
    vi.mocked(getAgentWorkspace).mockResolvedValue(makeWorkspace(7))
    const store = useAssistantStore()
    await store.selectSession(7)

    const refresh = deferred<AgentWorkspace>()
    vi.mocked(getAgentWorkspace).mockReturnValue(refresh.promise)
    const switching = store.selectSession(7)

    expect(store.sessionID).toBe(7)
    expect(store.loading).toBe(false)
    expect(store.workspace?.turns).toHaveLength(1)

    refresh.resolve(makeWorkspace(7))
    await switching
    expect(store.loading).toBe(false)
  })

  it('shows the loading state only for a session without cache', async () => {
    const pending = deferred<AgentWorkspace>()
    vi.mocked(getAgentWorkspace).mockReturnValue(pending.promise)
    const store = useAssistantStore()

    const switching = store.selectSession(9)
    expect(store.sessionID).toBe(9)
    expect(store.loading).toBe(true)
    expect(store.workspace).toBeNull()

    pending.resolve(makeWorkspace(9))
    await switching
    expect(store.loading).toBe(false)
    expect(store.workspace?.session.id).toBe(9)
  })

  it('filters proactive turns out of loaded and older workspace history', async () => {
    const workspace = makeWorkspace(7)
    workspace.turns.push({
      ...workspace.turns[0]!,
      id: 71,
      input_text: '[主动引擎 · 每日早报]',
      output_text: '早报推送',
    })
    workspace.runs = [
      { id: 1, parent_run_id: 0, turn_id: 70, kind: 'controller', status: 'succeeded', started_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z' },
      { id: 2, parent_run_id: 0, turn_id: 71, kind: 'controller', status: 'succeeded', started_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z' },
    ]
    workspace.items = [
      { run_id: 1, turn_id: 70, item_id: 'answer', kind: 'text', name: 'assistant', content: '已完成', stage: 'generation', phase: 'final_answer', model_key: '' },
      { run_id: 2, turn_id: 71, item_id: 'digest', kind: 'text', name: 'assistant', content: '早报推送', stage: 'generation', phase: 'final_answer', model_key: '' },
    ]
    workspace.has_more = true
    vi.mocked(getAgentWorkspace).mockResolvedValue(workspace)
    const store = useAssistantStore()

    await store.selectSession(7)

    expect(store.workspace?.turns.map((turn) => turn.id)).toEqual([70])
    expect(store.workspace?.runs.map((run) => run.id)).toEqual([1])
    expect(store.workspace?.items.map((item) => item.item_id)).toEqual(['answer'])

    const older = makeWorkspace(7)
    older.turns = [
      { ...older.turns[0]!, id: 60, input_text: '更早提问' },
      { ...older.turns[0]!, id: 61, input_text: '[主动引擎 · 每日晚报]' },
    ]
    vi.mocked(getAgentWorkspace).mockResolvedValue(older)
    await store.loadOlder()

    expect(getAgentWorkspace).toHaveBeenLastCalledWith(7, 70)
    expect(store.workspace?.turns.map((turn) => turn.id)).toEqual([60, 70])
  })

  it('keeps cached workspaces when the workspace view deactivates', async () => {
    vi.mocked(getAgentWorkspace).mockResolvedValue(makeWorkspace(7))
    const store = useAssistantStore()
    await store.selectSession(7)

    store.pauseStream()
    expect(store.sessionID).toBe(7)
    expect(store.workspace?.session.id).toBe(7)
    expect(store.workspace?.turns).toHaveLength(1)
  })

  it('falls back to the first available model when the stored selection is stale', async () => {
    localStorage.setItem('mf-assistant-selected-model', '999:deleted-model')
    vi.mocked(listAssistantModels).mockResolvedValue([
      { config_id: 10, provider_name: 'magpie', model: 'group/deepseek-flash', display_name: 'DeepSeek Flash', icon: '', enabled: true, guest_enabled: false },
      { config_id: 10, provider_name: 'magpie', model: 'group/other', display_name: 'Other', icon: '', enabled: true, guest_enabled: false },
    ])
    const store = useAssistantStore()

    await store.loadModels()

    expect(store.selectedModelKey).toBe('10:group/deepseek-flash')
    expect(store.selectedModel?.model).toBe('group/deepseek-flash')
    expect(localStorage.getItem('mf-assistant-selected-model')).toBe('10:group/deepseek-flash')
  })
})
