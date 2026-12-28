import { createApp, defineComponent, h, nextTick, type App } from 'vue'
import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/api/agent', () => ({
  getAgentNotificationPreference: vi.fn().mockResolvedValue({
    process_notifications_enabled: true,
    final_reports_enabled: true,
    failure_notifications_enabled: true,
    recovery_notifications_enabled: true,
    quiet_hours_enabled: false,
    quiet_hours_start: '23:00',
    quiet_hours_end: '08:00',
    quiet_hours_timezone: 'Asia/Shanghai',
    default_push_channel: 'slack',
    fallback_push_channel: 'none',
    auto_recovery_enabled: true,
    handoff_on_failure: false,
    handoff_on_permission: true,
    handoff_on_budget: false,
    max_concurrent_tasks: 2,
    max_queued_tasks: 20,
    quality_handoff_threshold: 0.6,
    daily_task_quota: 100,
    daily_external_call_quota: 500,
    daily_capability_call_quota: 500,
    capability_policy: {},
  }),
  updateAgentNotificationPreference: vi.fn(),
  listAgentProactiveRules: vi.fn().mockResolvedValue({ rules: [], recent_runs: [] }),
  createAgentProactiveRule: vi.fn(),
  updateAgentProactiveRule: vi.fn(),
  deleteAgentProactiveRule: vi.fn(),
  runAgentProactiveRuleNow: vi.fn(),
  listAgentMemories: vi.fn().mockResolvedValue([]),
  createAgentMemory: vi.fn(),
  deleteAgentMemory: vi.fn(),
  listAgentSessions: vi.fn().mockResolvedValue([]),
  listAgentAccounts: vi.fn().mockResolvedValue([]),
  listAgentSessionTranscripts: vi.fn().mockResolvedValue([]),
  getAgentEventWatchSettings: vi.fn().mockResolvedValue({
    user_id: 1,
    enabled: true,
    mode: 'live',
    triage_threshold: 60,
    critical_threshold: 80,
    debounce_seconds: 240,
    freshness_hours: 24,
    daily_research_limit: 25,
    daily_push_limit: 8,
    cluster_cooldown_minutes: 210,
    allow_unverified_rumor_push: true,
    allow_critical_break_quiet: true,
    soft_tool_calls: 14,
    hard_tool_calls: 20,
    soft_duration_seconds: 210,
    hard_duration_seconds: 300,
    triage_model: '',
    research_model: '',
    verifier_model: '',
    target_channel: '',
    fallback_channel: '',
    watchlist_keywords: [],
    blocklist_keywords: [],
    watchlist_source_ids: [],
    blocklist_source_ids: [],
    today_research_count: 1,
    today_push_count: 0,
  }),
  updateAgentEventWatchSettings: vi.fn(),
  listAgentEventClusters: vi.fn().mockResolvedValue([]),
  getAgentEventClusterDetail: vi.fn(),
  triggerAgentEventClusterResearch: vi.fn(),
  redeliverAgentEventCluster: vi.fn(),
}))

vi.mock('@/api/agentModels', () => ({
  listAssistantModels: vi.fn().mockResolvedValue([]),
}))

vi.mock('@/api/auth', () => ({
  getUserProfile: vi.fn().mockResolvedValue({
    agent_notes: '',
    reply_style: 'plain_text_short',
    updated_at: '2026-12-28T00:00:00Z',
  }),
  updateUserProfile: vi.fn(),
}))

vi.mock('@/components/settings/SettingsEventWatchSection.vue', () => ({
  default: defineComponent({
    name: 'SettingsEventWatchSection',
    setup(_, { expose }) {
      expose({ refresh: vi.fn() })
      return () => h('section', { 'data-test': 'event-watch-stub' }, '主动研究配置')
    },
  }),
}))

vi.mock('@/components/settings/SettingsContextSection.vue', () => ({
  default: defineComponent({
    name: 'SettingsContextSection',
    setup(_, { expose }) {
      expose({ refresh: vi.fn() })
      return () => h('div', { 'data-test': 'context-section-stub' }, '用户上下文管理')
    },
  }),
}))

import SettingsPersonaSection from './SettingsPersonaSection.vue'
import SettingsPreferencesSection from './SettingsPreferencesSection.vue'

let mountedApp: App<Element> | null = null
let container: HTMLDivElement | null = null

async function flush() {
  await Promise.resolve()
  await nextTick()
  await Promise.resolve()
  await nextTick()
}

function mountComponent(component: Parameters<typeof h>[0], props: Record<string, unknown>) {
  container = document.createElement('div')
  document.body.appendChild(container)
  mountedApp = createApp({ render: () => h(component, props) })
  mountedApp.use(createPinia())
  mountedApp.mount(container)
  return container
}

const storage = new Map<string, string>()

beforeEach(() => {
  storage.clear()
  const mockStorage = {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => { storage.set(key, String(value)) },
    removeItem: (key: string) => { storage.delete(key) },
    clear: () => { storage.clear() },
  }
  Object.defineProperty(window, 'localStorage', { configurable: true, value: mockStorage })
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: mockStorage })
})

afterEach(() => {
  mountedApp?.unmount()
  mountedApp = null
  container?.remove()
  container = null
})

describe('设置页信息架构重组', () => {
  it('阅读与通知保留阅读体验、Agent 消息提醒与主动定时推送，且不再包含主动研究配置', async () => {
    const el = mountComponent(SettingsPreferencesSection, { mode: 'reading' })
    await flush()

    const text = el.textContent ?? ''
    expect(text).toContain('阅读体验')
    expect(text).toContain('Agent 消息提醒')
    expect(text).toContain('主动定时与规则推送（微信 / Slack）')
    expect(el.querySelector('[data-test="event-watch-stub"]')).toBeNull()
  })

  it('Agent 策略包含对话偏好、配额、高级策略，并合并了主动研究配置', async () => {
    const el = mountComponent(SettingsPreferencesSection, { mode: 'agent' })
    await flush()

    const text = el.textContent ?? ''
    expect(text).toContain('对话偏好与主会话')
    expect(text).toContain('并发与每日配额')
    expect(text).toContain('高级接管与能力策略')
    expect(el.querySelector('[data-test="event-watch-stub"]')).not.toBeNull()
  })

  it('人设记忆页对普通成员隐藏上下文边界，对管理员展示并可点击进入', async () => {
    const memberEl = mountComponent(SettingsPersonaSection, { isOwner: false })
    await flush()
    expect(memberEl.textContent).toContain('人设')
    expect(memberEl.textContent).toContain('记忆')
    expect(memberEl.querySelector('.persona-card--context')).toBeNull()

    mountedApp?.unmount()
    container?.remove()

    const ownerEl = mountComponent(SettingsPersonaSection, { isOwner: true })
    await flush()
    const contextCard = ownerEl.querySelector<HTMLButtonElement>('.persona-card--context')
    expect(contextCard).not.toBeNull()
    expect(contextCard?.textContent).toContain('上下文边界')

    contextCard?.click()
    await flush()
    expect(ownerEl.querySelector('.persona-topbar h2')?.textContent).toBe('上下文边界')
  })

  it('主动研究配置标题已更新，近期事件核实记录默认收纳且不显示括号与次数', async () => {
    const mod = await vi.importActual<{ default: Parameters<typeof h>[0] }>(
      '@/components/settings/SettingsEventWatchSection.vue',
    )
    const el = mountComponent(mod.default, {})
    await flush()

    const title = el.querySelector('.settings-panel__title')?.textContent?.trim()
    expect(title).toBe('主动研究配置')

    const details = el.querySelector<HTMLDetailsElement>('details.ew-disclosure')
    expect(details).not.toBeNull()
    expect(details?.open).toBe(false)

    const summaryTitle = details?.querySelector('summary .settings-panel__title')?.textContent?.trim()
    expect(summaryTitle).toBe('近期事件核实记录')
  })
})
