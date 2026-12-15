import { createPinia, setActivePinia } from 'pinia'
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'

import type { Source, SourceCatalogEntry } from '@/api/feed'
import SubscriptionSourcesView from '@/views/SubscriptionSourcesView.vue'

const api = vi.hoisted(() => ({
  importCatalogSources: vi.fn(),
  importOPMLSource: vi.fn(),
  importURLSources: vi.fn(),
  listSourceCatalog: vi.fn(),
  listSources: vi.fn(),
  fetchSource: vi.fn(),
  listTimelineItems: vi.fn(),
  updateSourceFetchInterval: vi.fn(),
  updateSourceStatus: vi.fn(),
}))

vi.mock('@/api/feed', () => api)
vi.mock('@/components/WeChatRSSPanel.vue', () => ({ default: { render: () => null } }))
vi.mock('@/components/XBrowserPanel.vue', () => ({ default: { render: () => null } }))

function makeSource(overrides: Partial<Source> = {}): Source {
  return {
    id: 1,
    name: 'Example',
    type: 'rss',
    url: 'https://example.com/feed.xml',
    normalized_url: 'https://example.com/feed.xml',
    status: 'active',
    fetch_interval_seconds: 3600,
    tags: [],
    weight: 0,
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
    ...overrides,
  }
}

function makeCatalogEntry(overrides: Partial<SourceCatalogEntry> = {}): SourceCatalogEntry {
  return {
    id: 3,
    source_key: 'go-blog',
    name: 'Go 官方',
    site_url: 'https://go.dev/blog',
    feed_url: 'https://go.dev/feed.xml',
    normalized_url: 'https://go.dev/feed.xml',
    type: 'rss',
    category: '编程',
    tags: ['go'],
    language: 'en',
    country: 'US',
    official: true,
    source_origin: 'catalog',
    health_status: 'healthy',
    license_status: 'allowed',
    popularity_score: 90,
    subscribed: true,
    source_id: 7,
    source_status: 'active',
    ...overrides,
  }
}

const catalogSource = makeSource({
  id: 7,
  name: 'Go Blog',
  url: 'https://go.dev/feed.xml',
  normalized_url: 'https://go.dev/feed.xml',
  fetch_interval_seconds: 3600,
  tags: ['go'],
})
const activeCustomSource = makeSource({
  id: 42,
  name: 'DeepSeek（Google News 镜像）',
  url: 'https://news.google.com/rss/search?q=DeepSeek',
  normalized_url: 'https://news.google.com/rss/search?q=DeepSeek',
  fetch_interval_seconds: 900,
  tags: ['AI'],
})
const inactiveCustomSource = makeSource({
  id: 43,
  name: 'OpenAI 官方镜像',
  url: 'https://news.google.com/rss/search?q=OpenAI',
  normalized_url: 'https://news.google.com/rss/search?q=OpenAI',
  status: 'inactive',
  fetch_interval_seconds: 3600,
  tags: ['AI'],
})
const internalSource = makeSource({
  id: 99,
  name: 'X 内部源',
  type: 'internal',
  url: 'internal://x',
  normalized_url: 'internal://x',
})

let app: App | undefined
let element: HTMLDivElement | undefined

async function mountView() {
  element = document.createElement('div')
  document.body.appendChild(element)
  const opened: Array<{ id: number; name: string; kind: string }> = []
  app = createApp({
    render: () => h(SubscriptionSourcesView, {
      onOpenSource: (source: { id: number; name: string; kind: string }) => opened.push(source),
    }),
  })
  app.mount(element)
  await vi.waitFor(() => expect(element?.textContent).toContain('全部 (3)'))
  return { element, opened }
}

beforeEach(() => {
  setActivePinia(createPinia())
  Object.values(api).forEach((fn) => fn.mockReset())
  api.listSources.mockResolvedValue([catalogSource, activeCustomSource, inactiveCustomSource, internalSource])
  api.listSourceCatalog.mockResolvedValue({
    entries: [makeCatalogEntry()],
    total: 1,
    limit: 200,
    offset: 0,
  })
  api.listTimelineItems.mockResolvedValue({ items: [], total: 0, limit: 100, offset: 0 })
  api.fetchSource.mockResolvedValue({ source: activeCustomSource, item_count: 0, created_count: 0, updated_count: 0 })
  api.updateSourceStatus.mockImplementation(async (id: number, status: Source['status']) => {
    const source = [catalogSource, activeCustomSource, inactiveCustomSource, internalSource].find((item) => item.id === id)!
    return { ...source, status }
  })
  api.updateSourceFetchInterval.mockImplementation(async (id: number, fetchIntervalSeconds: number) => {
    const source = [catalogSource, activeCustomSource, inactiveCustomSource, internalSource].find((item) => item.id === id)!
    return { ...source, fetch_interval_seconds: fetchIntervalSeconds }
  })
})

afterEach(() => {
  app?.unmount()
  app = undefined
  element?.remove()
  element = undefined
})

describe('SubscriptionSourcesView', () => {
  it('合并自定义订阅源并统计全部/已开启/未开启数量', async () => {
    const { element: root } = await mountView()
    expect(root.textContent).toContain('全部 (3)')
    expect(root.textContent).toContain('已开启 (2)')
    expect(root.textContent).toContain('未开启 (1)')
    expect(root.textContent).toContain('DeepSeek（Google News 镜像）')
    expect(root.textContent).toContain('OpenAI 官方镜像')
    expect(root.textContent).toContain('自定义')
    expect(root.textContent).not.toContain('X 内部源')
  })

  it('支持搜索自定义订阅源并打开阅读', async () => {
    const { element: root, opened } = await mountView()
    const input = root.querySelector('input[type="search"]') as HTMLInputElement
    input.value = 'DeepSeek'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    expect(root.textContent).toContain('DeepSeek（Google News 镜像）')
    expect(root.textContent).not.toContain('OpenAI 官方镜像')

    const customRow = Array.from(root.querySelectorAll('.source-row')).find((row) =>
      row.textContent?.includes('DeepSeek（Google News 镜像）'),
    )!
    customRow.querySelector<HTMLButtonElement>('.source-row__open')!.click()
    expect(opened).toEqual([{ id: 42, name: 'DeepSeek（Google News 镜像）', kind: 'subscriptions' }])
  })

  it('支持自定义源开启切换并在开启后触发抓取', async () => {
    const { element: root } = await mountView()
    const customRow = Array.from(root.querySelectorAll('.source-row')).find((row) =>
      row.textContent?.includes('OpenAI 官方镜像'),
    )!
    const checkbox = customRow.querySelector<HTMLInputElement>('input[type="checkbox"]')!
    checkbox.click()
    await vi.waitFor(() => expect(api.updateSourceStatus).toHaveBeenCalledWith(43, 'active'))
    await vi.waitFor(() => expect(api.fetchSource).toHaveBeenCalledWith(43))
  })

  it('通过抓取频率控件更新 fetch_interval_seconds', async () => {
    const { element: root } = await mountView()
    const select = root.querySelector<HTMLSelectElement>('select[aria-label="Go 官方 抓取频率"]')!
    expect(Array.from(select.options).map((option) => option.value)).toEqual(['300', '900', '3600'])
    select.value = '900'
    select.dispatchEvent(new Event('change', { bubbles: true }))
    await vi.waitFor(() => expect(api.updateSourceFetchInterval).toHaveBeenCalledWith(7, 900))
  })
})
