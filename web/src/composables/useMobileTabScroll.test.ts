import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  asMobileFeedTabKey,
  beginMobileTabSwitch,
  captureActiveAgentScroll,
  getMobileFeedTabScroll,
  isMobileTabSwitching,
  registerAgentScrollSaveHook,
  resetMobileTabScrollStateForTests,
  saveMobileFeedTabScroll,
} from '@/composables/useMobileTabScroll'

describe('useMobileTabScroll', () => {
  afterEach(() => {
    resetMobileTabScrollStateForTests()
  })

  it('tracks subscriptions and recommendations scroll positions independently', () => {
    expect(asMobileFeedTabKey('subscriptions')).toBe('subscriptions')
    expect(asMobileFeedTabKey('recommendations')).toBe('recommendations')
    expect(asMobileFeedTabKey('agent')).toBeNull()

    saveMobileFeedTabScroll('subscriptions', 420)
    saveMobileFeedTabScroll('recommendations', 1180)

    expect(getMobileFeedTabScroll('subscriptions')).toBe(420)
    expect(getMobileFeedTabScroll('recommendations')).toBe(1180)
  })

  it('ignores implicit live scroll saves while a tab switch lock is active', () => {
    saveMobileFeedTabScroll('recommendations', 960)
    beginMobileTabSwitch()
    expect(isMobileTabSwitching()).toBe(true)

    saveMobileFeedTabScroll('recommendations')
    expect(getMobileFeedTabScroll('recommendations')).toBe(960)

    // Explicit pre-leave snapshot still works
    saveMobileFeedTabScroll('recommendations', 1020)
    expect(getMobileFeedTabScroll('recommendations')).toBe(1020)
  })

  it('releases the tab switch lock after the fallback timeout without an explicit end', () => {
    vi.useFakeTimers()
    beginMobileTabSwitch()
    expect(isMobileTabSwitching()).toBe(true)

    vi.advanceTimersByTime(450)
    expect(isMobileTabSwitching()).toBe(false)
    vi.useRealTimers()
  })

  it('invokes and cleans up the active agent scroll capture hook', () => {
    const spy = vi.fn()
    const unregister = registerAgentScrollSaveHook(spy)
    captureActiveAgentScroll()
    expect(spy).toHaveBeenCalledTimes(1)

    unregister()
    captureActiveAgentScroll()
    expect(spy).toHaveBeenCalledTimes(1)
  })
})
