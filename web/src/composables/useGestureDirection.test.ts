import { describe, expect, it } from 'vitest'

import { useGestureDirection } from '@/composables/useGestureDirection'

describe('useGestureDirection view axis lock', () => {
  const direction = useGestureDirection({ viewDragThreshold: 10 })

  it('locks a 38 degree arc as horizontal under the wider view ratio', () => {
    expect(direction.isViewHorizontalSwipe(100, 70)).toBe(true)
  })

  it('still rejects a dominant vertical drag', () => {
    expect(direction.isViewHorizontalSwipe(60, 100)).toBe(false)
  })

  it('keeps the sidebar navigation drag ratio unchanged', () => {
    expect(direction.isNavigationDrag(100, 80)).toBe(true)
    expect(direction.isNavigationDrag(100, 120)).toBe(false)
  })
})
