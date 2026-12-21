import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  saveFeedViewMode: vi.fn().mockResolvedValue({ view_mode: 'timeline' }),
}))

vi.mock('@/api/feed', () => ({
  getFeedViewMode: vi.fn(),
  saveFeedViewMode: mocks.saveFeedViewMode,
}))

vi.mock('@/api/auth', () => ({
  getCurrentAuth: vi.fn(),
}))

import { rememberFeedViewMode } from './index'

const storage = new Map<string, string>()

describe('rememberFeedViewMode', () => {
  beforeEach(() => {
    storage.clear()
    Object.defineProperty(window, 'localStorage', {
      configurable: true,
      value: {
        getItem: (key: string) => storage.get(key) ?? null,
        setItem: (key: string, value: string) => {
          storage.set(key, String(value))
        },
        removeItem: (key: string) => {
          storage.delete(key)
        },
        clear: () => {
          storage.clear()
        },
      },
    })
  })

  afterEach(() => {
    mocks.saveFeedViewMode.mockClear()
    storage.clear()
  })

  it('timeline 与 recommendations 都同步保存到服务端', () => {
    rememberFeedViewMode('timeline')
    expect(window.localStorage.getItem('messagefeed-feed-view-mode')).toBe('timeline')
    expect(mocks.saveFeedViewMode).toHaveBeenNthCalledWith(1, 'timeline')

    rememberFeedViewMode('recommendations')
    expect(window.localStorage.getItem('messagefeed-feed-view-mode')).toBe('recommendations')
    expect(mocks.saveFeedViewMode).toHaveBeenNthCalledWith(2, 'recommendations')
    expect(mocks.saveFeedViewMode).toHaveBeenCalledTimes(2)
  })
})
