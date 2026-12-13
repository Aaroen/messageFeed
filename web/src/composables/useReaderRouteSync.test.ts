import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { RouteLocationNormalizedLoaded, Router } from 'vue-router'

import { useReaderRouteSync } from '@/composables/useReaderRouteSync'

type RouteSyncOptions = Parameters<typeof useReaderRouteSync>[0]

function createOptions(back: () => void) {
  const route = {
    name: 'recommendations',
    query: { item: '7' },
    hash: '',
    fullPath: '/recommendations?item=7',
  } as unknown as RouteLocationNormalizedLoaded
  const router = {
    back,
    resolve: () => ({ fullPath: '/recommendations' }),
    push: vi.fn(),
    replace: vi.fn(),
  } as unknown as Router
  const options: RouteSyncOptions = {
    route,
    router,
    canSync: () => true,
    getReaderSource: () => null,
    isSourceReaderOpen: () => false,
    getDetailItemID: () => null,
    getDetailCatalogID: () => undefined,
    getDetailSourceKind: () => 'subscriptions',
    setProgrammaticRouteNavigation: vi.fn(),
    syncVirtualHistoryState: vi.fn(),
  }
  return options
}

beforeEach(() => {
  vi.useFakeTimers()
  window.history.replaceState(
    { messagefeedReaderOrigin: '/recommendations', back: '/recommendations' },
    '',
    '/recommendations?item=7',
  )
})

afterEach(() => {
  vi.useRealTimers()
})

describe('useReaderRouteSync 关闭阅读器', () => {
  it('路由尚未刷新时重复同步也只回退一次历史', async () => {
    const back = vi.fn()
    const sync = useReaderRouteSync(createOptions(back))

    sync.scheduleSync(true)
    await vi.advanceTimersByTimeAsync(20)
    expect(back).toHaveBeenCalledTimes(1)

    // 路由对象仍停留在带 item 的旧值，第二轮同步不能再次回退到会话首个历史条目
    sync.scheduleSync(true)
    await vi.advanceTimersByTimeAsync(20)
    expect(back).toHaveBeenCalledTimes(1)
  })

  it('历史状态就绪后仍可再次回退关闭新的阅读器', async () => {
    const back = vi.fn()
    const sync = useReaderRouteSync(createOptions(back))

    sync.scheduleSync(true)
    await vi.advanceTimersByTimeAsync(420)
    expect(back).toHaveBeenCalledTimes(1)

    sync.scheduleSync(true)
    await vi.advanceTimersByTimeAsync(20)
    expect(back).toHaveBeenCalledTimes(2)
  })
})
