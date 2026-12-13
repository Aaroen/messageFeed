import { describe, expect, it, vi } from 'vitest'

import { createShellHeadroom } from '@/composables/useShellHeadroom'

describe('useShellHeadroom', () => {
  it('hides on downward scroll past top threshold and immediately reveals on upward scroll at any position', () => {
    const changes: boolean[] = []
    const headroom = createShellHeadroom({ onChange: (hidden) => changes.push(hidden) })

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
    const headroom = createShellHeadroom()
    headroom.onScroll(200)
    expect(headroom.isHidden()).toBe(true)

    headroom.onScroll(40)
    expect(headroom.isHidden()).toBe(false)
  })

  it('resets baseline cleanly on tab switch without false hide trigger', () => {
    const onChange = vi.fn()
    const headroom = createShellHeadroom({ onChange })

    headroom.onScroll(300)
    expect(headroom.isHidden()).toBe(true)

    headroom.reset(420)
    expect(headroom.isHidden()).toBe(false)

    headroom.onScroll(424)
    expect(headroom.isHidden()).toBe(false)
  })
})
