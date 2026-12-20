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

describe('feedListCache memory isolation', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', createMemoryStorage())
    setActivePinia(createPinia())
  })

  it('only keeps entries in memory and clears legacy localStorage cache', () => {
    localStorage.setItem('mf-feed-list-cache-v1', JSON.stringify({ stale: { items: [makeItem(99)] } }))
    const store = useFeedListCacheStore()
    expect(localStorage.getItem('mf-feed-list-cache-v1')).toBeNull()
    expect(store.get('recommendations:all')).toBeNull()

    store.set('recommendations:all', {
      items: [makeItem(1)],
      total: 1,
      nextOffset: 1,
      reachedEnd: true,
      lastUpdatedAt: '16:00:00',
      cachedAt: 1000,
    })
    expect(store.get('recommendations:all')?.items[0]?.id).toBe(1)
    expect(localStorage.getItem('mf-feed-list-cache-v1')).toBeNull()

    setActivePinia(createPinia())
    const fresh = useFeedListCacheStore()
    expect(fresh.get('recommendations:all')).toBeNull()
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
