import { describe, expect, it } from 'vitest'

import { createSwipeVelocityTracker } from '@/utils/swipeVelocity'

describe('createSwipeVelocityTracker', () => {
  it('returns zero until two spaced samples exist', () => {
    const tracker = createSwipeVelocityTracker()
    expect(tracker.velocity()).toBe(0)
    tracker.record(100, 0)
    expect(tracker.velocity()).toBe(0)
  })

  it('measures the trailing direction with sign preserved', () => {
    const tracker = createSwipeVelocityTracker()
    tracker.record(200, 0)
    tracker.record(180, 20)
    tracker.record(160, 40)
    expect(tracker.velocity()).toBe(-1)
  })

  it('tracks a reversal in the tail of the gesture', () => {
    const tracker = createSwipeVelocityTracker()
    tracker.record(300, 0)
    tracker.record(200, 60)
    tracker.record(100, 130)
    tracker.record(250, 160)
    expect(tracker.velocity(170)).toBeGreaterThan(0)
  })

  it('drops samples older than the trailing window', () => {
    const tracker = createSwipeVelocityTracker()
    tracker.record(0, 0)
    tracker.record(200, 100)
    tracker.record(210, 105)
    expect(tracker.velocity()).toBe(0)
    tracker.reset()
    expect(tracker.velocity()).toBe(0)
  })

  it('keeps the real flick speed when the release point stays at the last move coordinate', () => {
    const tracker = createSwipeVelocityTracker()
    tracker.record(200, 0)
    tracker.record(120, 20)
    expect(tracker.velocity(35)).toBe(-4)
  })

  it('returns zero when the finger rests longer than the window before release', () => {
    const tracker = createSwipeVelocityTracker()
    tracker.record(200, 0)
    tracker.record(120, 20)
    expect(tracker.velocity(200)).toBe(0)
  })
})
