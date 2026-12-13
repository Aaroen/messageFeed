import { describe, expect, it } from 'vitest'

import { useGestureDirection } from '@/composables/useGestureDirection'

describe('useGestureDirection view axis lock', () => {
  const direction = useGestureDirection({ viewDragThreshold: 10 })

  it('accepts a clearly horizontal view swipe', () => {
    expect(direction.isViewHorizontalSwipe(100, 40)).toBe(true)
  })

  it('locks the boundary near a 33 degree arc', () => {
    expect(direction.isViewHorizontalSwipe(100, 64)).toBe(true)
    expect(direction.isViewHorizontalSwipe(100, 66)).toBe(false)
  })

  it('rejects a diagonal drag that leans vertical', () => {
    expect(direction.isViewHorizontalSwipe(100, 70)).toBe(false)
  })

  it('still rejects a dominant vertical drag', () => {
    expect(direction.isViewHorizontalSwipe(60, 100)).toBe(false)
  })

  it('tightens the back swipe with the same view ratio', () => {
    expect(direction.isBackHorizontalSwipe(100, 40)).toBe(true)
    expect(direction.isBackHorizontalSwipe(100, 70)).toBe(false)
  })

  it('keeps the sidebar navigation drag ratio unchanged', () => {
    expect(direction.isNavigationDrag(100, 80)).toBe(true)
    expect(direction.isNavigationDrag(100, 120)).toBe(false)
  })
})
