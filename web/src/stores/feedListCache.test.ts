import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { FeedItem } from '@/api/feed'
import { useFeedListCacheStore } from '@/stores/feedListCache'

function createMemoryStorage() {
  const store = new Map<string, string>()
  return {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => {
      store.set(key, value)
    },
    removeItem: (key: string) => {
      store.delete(key)
    },
    clear: () => {
      store.clear()
    },
  }
}

function makeItem(id: number, extra: Partial<FeedItem> = {}): FeedItem {
  return {
    id,
    source_id: 1,
    source_name: 'TechFeed',
    title: `Article ${id}`,
    url: `https://example.com/${id}`,
    fetched_at: '2026-12-10T00:00:00Z',
    is_read: false,
    is_favorite: false,
    is_hidden: false,
    ...extra,
  }
}

describe('feedListCache persistence', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', createMemoryStorage())
    setActivePinia(createPinia())
  })

  it('persists entries to localStorage and hydrates on fresh pinia instance', () => {
    const store = useFeedListCacheStore()
    const items = Array.from({ length: 35 }, (_, idx) => makeItem(idx + 1, { content_html: 'x'.repeat(40000) }))
    store.set('recommendations:all', {
      items,
      total: 35,
      nextOffset: 35,
      reachedEnd: false,
      lastUpdatedAt: '16:00:00',
      cachedAt: 1000,
    })

    setActivePinia(createPinia())
    const hydrated = useFeedListCacheStore()
    const entry = hydrated.get('recommendations:all')
    expect(entry).not.toBeNull()
    expect(entry?.items).toHaveLength(30)
    expect(entry?.items[0]?.content_html?.length).toBe(32768)
    expect(hydrated.findItemByID(12)?.title).toBe('Article 12')
  })

  it('ignores corrupt JSON in localStorage safely', () => {
    localStorage.setItem('mf-feed-list-cache-v1', '{invalid-json')
    const store = useFeedListCacheStore()
    expect(store.get('recommendations:all')).toBeNull()
    expect(store.findItemByID(1)).toBeNull()
  })

  it('条目状态变更回写到包含该条目的所有列表', () => {
    const store = useFeedListCacheStore()
    const shared = makeItem(5)
    const other = makeItem(6)
    store.set('subscriptions:all', {
      items: [shared, other],
      total: 2,
      nextOffset: 2,
      reachedEnd: true,
      lastUpdatedAt: '10:00:00',
      cachedAt: 2,
    })
    store.set('source:subscriptions:1:0', {
      items: [{ ...shared }],
      total: 1,
      nextOffset: 1,
      reachedEnd: true,
      lastUpdatedAt: '10:00:00',
      cachedAt: 1,
    })

    store.updateItem({ ...shared, is_read: true, is_favorite: true })

    for (const key of ['subscriptions:all', 'source:subscriptions:1:0']) {
      const entry = store.get(key)
      const updated = entry?.items.find((item) => item.id === 5)
      expect(updated?.is_read).toBe(true)
      expect(updated?.is_favorite).toBe(true)
    }
    expect(store.findItemByID(6)?.is_read).toBe(false)
  })
})
