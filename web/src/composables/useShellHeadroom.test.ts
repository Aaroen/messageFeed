import { afterEach, describe, expect, it, vi } from 'vitest'

import { createShellHeadroom } from '@/composables/useShellHeadroom'

describe('useShellHeadroom', () => {
  afterEach(() => {
    vi.useRealTimers()
  })

  it('hides on downward scroll past top threshold and immediately reveals on upward scroll at any position', () => {
    const changes: boolean[] = []
    const headroom = createShellHeadroom({ minVisibleMs: 0, onChange: (hidden) => changes.push(hidden) })

    headroom.onScroll(20)
    expect(headroom.isHidden()).toBe(false)

    headroom.onScroll(80)
    expect(headroom.isHidden()).toBe(true)

    headroom.onScroll(600)
    expect(headroom.isHidden()).toBe(true)

    headroom.onScroll(586)
    expect(headroom.isHidden()).toBe(false)
    expect(changes).toEqual([true, false])
  })

  it('always reveals when scrolling back near the top threshold', () => {
    const headroom = createShellHeadroom({ minVisibleMs: 0 })
    headroom.onScroll(200)
    expect(headroom.isHidden()).toBe(true)

    headroom.onScroll(40)
    expect(headroom.isHidden()).toBe(false)
  })

  it('resets baseline cleanly on tab switch without false hide trigger', () => {
    const onChange = vi.fn()
    const headroom = createShellHeadroom({ minVisibleMs: 0, onChange })

    headroom.onScroll(300)
    expect(headroom.isHidden()).toBe(true)

    headroom.reset(420)
    expect(headroom.isHidden()).toBe(false)

    headroom.onScroll(424)
    expect(headroom.isHidden()).toBe(false)
  })

  it('keeps the oval visible for the full minimum window before honoring a downward hide', () => {
    vi.useFakeTimers()
    const changes: boolean[] = []
    const headroom = createShellHeadroom({ onChange: (hidden) => changes.push(hidden) })

    headroom.show()
    vi.advanceTimersByTime(500)
    headroom.onScroll(80)
    expect(headroom.isHidden()).toBe(false)

    vi.advanceTimersByTime(2499)
    expect(headroom.isHidden()).toBe(false)

    vi.advanceTimersByTime(1)
    expect(headroom.isHidden()).toBe(true)
    expect(changes).toEqual([true])

    headroom.dispose()
  })

  it('cancels the pending hide when the user scrolls up or returns near the top during the minimum window', () => {
    vi.useFakeTimers()
    const headroom = createShellHeadroom()

    headroom.show()
    vi.advanceTimersByTime(500)
    headroom.onScroll(80)

    vi.advanceTimersByTime(500)
    headroom.onScroll(68)
    expect(headroom.isHidden()).toBe(false)

    vi.advanceTimersByTime(200)
    headroom.onScroll(80)
    vi.advanceTimersByTime(300)
    headroom.onScroll(30)
    expect(headroom.isHidden()).toBe(false)

    vi.advanceTimersByTime(5000)
    expect(headroom.isHidden()).toBe(false)

    headroom.dispose()
  })

  it('hides immediately once the oval has been visible longer than the minimum window', () => {
    vi.useFakeTimers()
    const headroom = createShellHeadroom()

    headroom.show()
    vi.advanceTimersByTime(3200)
    headroom.onScroll(80)
    expect(headroom.isHidden()).toBe(true)

    headroom.dispose()
  })
})
