import { defineStore } from 'pinia'

import type { FeedItem } from '@/api/feed'

const storageKey = 'mf-feed-list-cache-v1'
const maxStoredViews = 8
const maxStoredItemsPerView = 30
const maxStoredHTMLChars = 32768
const maxStoredTextChars = 16384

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

function truncateString(value: string | undefined, limit: number): string | undefined {
  if (!value || value.length <= limit) return value
  return value.slice(0, limit)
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

function trimItemForStorage(item: FeedItem): FeedItem {
  return {
    ...item,
    content_html: truncateString(item.content_html, maxStoredHTMLChars),
    content_text: truncateString(item.content_text, maxStoredTextChars),
  }
}

function readPersistedEntries(): Record<string, FeedListCacheEntry> {
  if (typeof localStorage === 'undefined') return {}
  try {
    const raw = localStorage.getItem(storageKey)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as Record<string, FeedListCacheEntry>
    if (!parsed || typeof parsed !== 'object') return {}
    const restored: Record<string, FeedListCacheEntry> = {}
    for (const [key, entry] of Object.entries(parsed)) {
      if (!entry || typeof entry !== 'object' || !Array.isArray(entry.items)) continue
      restored[key] = cloneEntry({
        ...entry,
        items: entry.items.slice(0, maxStoredItemsPerView),
      })
    }
    return restored
  } catch {
    return {}
  }
}

function writePersistedEntries(entries: Record<string, FeedListCacheEntry>) {
  if (typeof localStorage === 'undefined') return
  try {
    const orderedKeys = Object.entries(entries)
      .sort(([, a], [, b]) => (b.cachedAt || 0) - (a.cachedAt || 0))
      .slice(0, maxStoredViews)
    const compact: Record<string, FeedListCacheEntry> = {}
    for (const [key, entry] of orderedKeys) {
      compact[key] = {
        ...entry,
        items: entry.items.slice(0, maxStoredItemsPerView).map(trimItemForStorage),
      }
    }
    localStorage.setItem(storageKey, JSON.stringify(compact))
  } catch {
    // Ignore storage quota or private browsing errors cleanly.
  }
}

export const useFeedListCacheStore = defineStore('feedListCache', {
  state: () => ({
    entries: readPersistedEntries(),
    revisions: {} as Record<string, number>,
  }),
  actions: {
    get(key: string) {
      const entry = this.entries[key]
      return entry ? cloneEntry(entry) : null
    },
    set(key: string, entry: FeedListCacheEntry) {
      this.entries[key] = cloneEntry(entry)
      writePersistedEntries(this.entries)
    },
    remove(key: string) {
      delete this.entries[key]
      writePersistedEntries(this.entries)
    },
    invalidate(key: string) {
      delete this.entries[key]
      this.revisions[key] = (this.revisions[key] ?? 0) + 1
      writePersistedEntries(this.entries)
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
      let changed = false
      for (const entry of Object.values(this.entries)) {
        const index = entry.items.findIndex((cached) => cached.id === item.id)
        if (index < 0) continue
        entry.items[index] = { ...item }
        changed = true
      }
      if (changed) writePersistedEntries(this.entries)
    },
  },
})
