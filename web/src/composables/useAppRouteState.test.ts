import { describe, expect, it } from 'vitest'
import type { RouteLocationNormalizedLoaded } from 'vue-router'

import { useAppRouteState } from '@/composables/useAppRouteState'

function makeRoute(name: string, title = '页面') {
  return {
    name,
    meta: { title },
  } as unknown as RouteLocationNormalizedLoaded
}

describe('useAppRouteState 路由壳层判定', () => {
  it('Agent 计划列表、详情与证据页面统一使用 Feed 壳层', () => {
    for (const name of ['agent-plans', 'agent-plan', 'agent-evidence-detail']) {
      expect(useAppRouteState(makeRoute(name)).isFeedRoute.value).toBe(true)
    }
  })

  it('收藏与历史页面保持独立页面壳层', () => {
    expect(useAppRouteState(makeRoute('favorites')).isFeedRoute.value).toBe(false)
    expect(useAppRouteState(makeRoute('history')).isFeedRoute.value).toBe(false)
  })

  it('页面标题读取路由 meta', () => {
    expect(useAppRouteState(makeRoute('settings-account', '账户与安全')).pageTitle.value).toBe('账户与安全')
  })
})
