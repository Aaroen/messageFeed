import { defineStore } from 'pinia'

import type { FeedItem } from '@/api/feed'

const legacyStorageKey = 'mf-feed-list-cache-v1'

export type FeedListCacheEntry = {
  items: FeedItem[]
  total: number
  nextOffset: number
  cursor?: string
  generation?: string
  reachedEnd: boolean
  lastUpdatedAt: string
  cachedAt: number
  fromOfflineSnapshot?: boolean
}

function cloneItems(items: FeedItem[]) {
  return items.map((item) => ({ ...item }))
}

function cloneEntry(entry: FeedListCacheEntry): FeedListCacheEntry {
  return {
    ...entry,
    items: cloneItems(entry.items),
  }
}

function clearLegacyStorage() {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.removeItem(legacyStorageKey)
  } catch {
    // 忽略隐私模式或存储权限异常。
  }
}

export const useFeedListCacheStore = defineStore('feedListCache', {
  state: () => {
    clearLegacyStorage()
    return {
      entries: {} as Record<string, FeedListCacheEntry>,
      revisions: {} as Record<string, number>,
    }
  },
  actions: {
    get(key: string) {
      const entry = this.entries[key]
      return entry ? cloneEntry(entry) : null
    },
    set(key: string, entry: FeedListCacheEntry) {
      this.entries[key] = cloneEntry(entry)
    },
    remove(key: string) {
      delete this.entries[key]
    },
    invalidate(key: string) {
      delete this.entries[key]
      this.revisions[key] = (this.revisions[key] ?? 0) + 1
    },
    findItemByID(id: number): FeedItem | null {
      if (!id) return null
      const ordered = Object.values(this.entries).sort((a, b) => (b.cachedAt || 0) - (a.cachedAt || 0))
      for (const entry of ordered) {
        const matched = entry.items.find((item) => item.id === id)
        if (matched) return { ...matched }
      }
      return null
    },
    updateItem(item: FeedItem) {
      for (const entry of Object.values(this.entries)) {
        const index = entry.items.findIndex((cached) => cached.id === item.id)
        if (index < 0) continue
        entry.items[index] = { ...item }
      }
    },
  },
})
