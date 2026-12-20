import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { useAssistantStore } from '@/stores/assistant'
import { useFeedInteractionStore } from '@/stores/feedInteraction'
import { useFeedListCacheStore } from '@/stores/feedListCache'
import { useLayoutChromeStore } from '@/stores/layoutChrome'
import {
  readerSessionStorageKey,
  resetClientSessionState,
  userScopedLocalStorageKeys,
} from '@/stores/sessionReset'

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

describe('resetClientSessionState', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', createMemoryStorage())
    vi.stubGlobal('sessionStorage', createMemoryStorage())
    setActivePinia(createPinia())
  })

  it('clears user-scoped stores and storage while preserving theme', () => {
    const feedCache = useFeedListCacheStore()
    const interaction = useFeedInteractionStore()
    const assistant = useAssistantStore()
    const layoutChrome = useLayoutChromeStore()

    feedCache.set('recommendations:all', {
      items: [],
      total: 0,
      nextOffset: 0,
      reachedEnd: true,
      lastUpdatedAt: '',
      cachedAt: 1,
    })
    interaction.setPullState({
      viewKey: 'recommendations:all',
      offset: 20,
      active: true,
      refreshing: true,
      lastUpdatedAt: '10:00',
      statusText: '刷新中',
      statusMeta: 'meta',
    })
    assistant.setWebSearchMode('on')
    assistant.selectedModelKey = '1:provider/model'
    layoutChrome.setFeedHeaderHidden(true)

    for (const key of userScopedLocalStorageKeys) {
      localStorage.setItem(key, 'stale-user-value')
    }
    localStorage.setItem('messagefeed-theme', 'dark')
    sessionStorage.setItem(readerSessionStorageKey, '{"detailItemId":1}')

    resetClientSessionState()

    expect(feedCache.entries).toEqual({})
    expect(interaction.pullViewKey).toBe('')
    expect(interaction.pullActive).toBe(false)
    expect(assistant.selectedModelKey).toBe('')
    expect(assistant.webSearchMode).toBe('auto')
    expect(assistant.sessions).toEqual([])
    expect(layoutChrome.feedHeaderHidden).toBe(false)
    for (const key of userScopedLocalStorageKeys) {
      expect(localStorage.getItem(key)).toBeNull()
    }
    expect(sessionStorage.getItem(readerSessionStorageKey)).toBeNull()
    expect(localStorage.getItem('messagefeed-theme')).toBe('dark')
  })
})
