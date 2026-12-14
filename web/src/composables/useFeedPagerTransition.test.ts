import { describe, expect, it, vi } from 'vitest'

import {
  resolveSwipeSettleDuration,
  useFeedPagerTransition,
} from '@/composables/useFeedPagerTransition'

const stageWidth = 390
const switchDistance = 108

function createPager(activeKey: string | symbol | null | undefined = 'recommendations') {
  return useFeedPagerTransition({
    getActiveKey: () => activeKey,
    getWindowWidth: () => stageWidth,
    isFeedRoute: () => true,
    isDetailReaderOpen: () => false,
  })
}

function lockHorizontalSwipe(pager: ReturnType<typeof createPager>) {
  pager.beginViewSwipeCandidate()
  const result = pager.tryBeginDrag(-20)
  expect(result.started).toBe(true)
}

describe('useFeedPagerTransition drag threshold', () => {
  it('exposes the 12px horizontal drag threshold', () => {
    const pager = createPager()
    expect(pager.dragThreshold).toBe(12)
  })

  it('keeps a sub threshold horizontal drag from starting a view swipe', () => {
    const pager = createPager()
    pager.beginViewSwipeCandidate()

    expect(pager.tryBeginDrag(-10).started).toBe(false)
    expect(pager.viewSwipeActive.value).toBe(false)
  })

  it('starts a view swipe once the drag passes the threshold', () => {
    const pager = createPager()
    pager.beginViewSwipeCandidate()

    expect(pager.tryBeginDrag(-20).started).toBe(true)
    expect(pager.viewSwipeActive.value).toBe(true)
  })
})

describe('useFeedPagerTransition subscriptions left edge', () => {
  it('does not begin a view swipe for a rightward drag on the subscriptions page', () => {
    const pager = createPager('subscriptions')
    pager.beginViewSwipeCandidate()

    const result = pager.tryBeginDrag(30)

    expect(result).toEqual({ started: false, blocked: true })
    expect(pager.viewSwipeActive.value).toBe(false)
    expect(pager.dragOffset.value).toBe(0)
  })

  it('clamps the offset to zero when a leftward drag is pulled back past its origin', () => {
    const pager = createPager('subscriptions')
    pager.beginViewSwipeCandidate()
    expect(pager.tryBeginDrag(-20).started).toBe(true)

    pager.updateDragDelta(-120)
    expect(pager.dragOffset.value).toBe(-100)

    pager.updateDragDelta(30)
    expect(pager.dragOffset.value).toBe(0)
  })

  it('still commits a leftward drag into the recommendations page', () => {
    const pager = createPager('subscriptions')
    pager.beginViewSwipeCandidate()
    const result = pager.tryBeginDrag(-20)
    expect(result).toEqual({ started: true, blocked: false })

    pager.updateDragDelta(-120)
    expect(pager.dragOffset.value).toBe(-100)
    expect(
      pager.resolveDragCommitPath(-120, true, switchDistance, { velocityX: -0.5 }),
    ).toBe('/recommendations')
  })
})

describe('useFeedPagerTransition agent right edge', () => {
  it('does not begin a view swipe for a leftward drag on the agent page', () => {
    const pager = createPager('agent')
    pager.beginViewSwipeCandidate()

    const result = pager.tryBeginDrag(-30)

    expect(result).toEqual({ started: false, blocked: true })
    expect(pager.viewSwipeActive.value).toBe(false)
    expect(pager.dragOffset.value).toBe(0)
  })

  it('clamps the offset to zero when an agent drag is pushed back past the right edge', () => {
    const pager = createPager('agent')
    pager.beginViewSwipeCandidate()
    expect(pager.tryBeginDrag(20).started).toBe(true)

    pager.updateDragDelta(120)
    expect(pager.dragOffset.value).toBe(100)

    pager.updateDragDelta(-30)
    expect(pager.dragOffset.value).toBe(0)
  })

  it('still commits a rightward drag back into the recommendations page', () => {
    const pager = createPager('agent')
    pager.beginViewSwipeCandidate()
    const result = pager.tryBeginDrag(20)
    expect(result).toEqual({ started: true, blocked: false })

    pager.updateDragDelta(120)
    expect(pager.dragOffset.value).toBe(100)
    expect(
      pager.resolveDragCommitPath(120, true, switchDistance, { velocityX: 0.5 }),
    ).toBe('/recommendations')
  })
})

describe('useFeedPagerTransition resolveDragCommitPath', () => {
  it('returns null before the view swipe axis is locked', () => {
    const pager = createPager()
    expect(pager.resolveDragCommitPath(-150, true, switchDistance, { velocityX: -0.5 })).toBeNull()
  })

  it('commits a slow drag once it crosses the switch distance', () => {
    const pager = createPager()
    lockHorizontalSwipe(pager)
    expect(pager.resolveDragCommitPath(-130, true, switchDistance, { velocityX: 0 })).toBe('/agent')
  })

  it('rolls back a slow drag that stays under the switch distance', () => {
    const pager = createPager()
    lockHorizontalSwipe(pager)
    expect(pager.resolveDragCommitPath(-70, true, switchDistance, { velocityX: 0 })).toBeNull()
  })

  it('commits a flick when velocity and delta share a direction', () => {
    const pager = createPager()
    lockHorizontalSwipe(pager)
    expect(pager.resolveDragCommitPath(-40, true, switchDistance, { velocityX: -0.5 })).toBe('/agent')
  })

  it('commits a light 0.15 px/ms flick', () => {
    const pager = createPager()
    lockHorizontalSwipe(pager)
    expect(pager.resolveDragCommitPath(-20, true, switchDistance, { velocityX: -0.15 })).toBe('/agent')
  })

  it('commits a one third screen drag finished with a flick', () => {
    const pager = createPager()
    lockHorizontalSwipe(pager)
    expect(pager.resolveDragCommitPath(-130, true, switchDistance, { velocityX: -0.42 })).toBe('/agent')
  })

  it('rolls back when the release velocity reverses the drag direction', () => {
    const pager = createPager()
    lockHorizontalSwipe(pager)
    expect(pager.resolveDragCommitPath(-130, true, switchDistance, { velocityX: 0.4 })).toBeNull()
  })

  it('projects a short fast flick past half the stage width', () => {
    const pager = createPager()
    lockHorizontalSwipe(pager)
    expect(pager.resolveDragCommitPath(-10, true, switchDistance, { velocityX: -1.2 })).toBe('/agent')
  })

  it('rolls back a short flick whose projection stays under half the stage width', () => {
    const pager = createPager()
    lockHorizontalSwipe(pager)
    expect(pager.resolveDragCommitPath(-10, true, switchDistance, { velocityX: -0.4 })).toBeNull()
  })

  it('accepts an explicit stage width for the projection threshold', () => {
    const pager = createPager()
    lockHorizontalSwipe(pager)
    expect(
      pager.resolveDragCommitPath(-10, true, 300, { velocityX: -0.3, stageWidth: 200 }),
    ).toBe('/agent')
  })
})

describe('useFeedPagerTransition gesture interruption', () => {
  it('cancels a pending programmatic commit and releases settling when a view swipe candidate begins', () => {
    vi.useFakeTimers()
    try {
      const pager = createPager('recommendations')
      expect(pager.beginProgrammaticFeedSwitch('/agent').animated).toBe(true)
      expect(pager.settling.value).toBe(true)
      let committed = 0
      pager.commitProgrammaticNavigation(120, () => { committed += 1 })

      pager.beginViewSwipeCandidate()
      expect(pager.settling.value).toBe(false)

      vi.advanceTimersByTime(300)
      expect(committed).toBe(0)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('useFeedPagerTransition track style', () => {
  it('pads the parked track with margin and no transform', () => {
    for (const [key, marginLeft] of [
      ['subscriptions', '0%'],
      ['recommendations', '-100%'],
      ['agent', '-200%'],
    ] as const) {
      const style = createPager(key).trackStyle.value
      expect('transform' in style ? style.transform : undefined).toBeUndefined()
      expect(style.marginLeft).toBe(marginLeft)
    }
  })
})

describe('useFeedPagerTransition settle duration', () => {
  it('clamps the computed duration between 130ms and 220ms', () => {
    expect(resolveSwipeSettleDuration(0, 0)).toBe(130)
    expect(resolveSwipeSettleDuration(400, 0)).toBe(220)
    expect(resolveSwipeSettleDuration(390, 2)).toBe(195)
    expect(resolveSwipeSettleDuration(390, 10)).toBe(130)
    for (const sample of [
      resolveSwipeSettleDuration(10, 0),
      resolveSwipeSettleDuration(120, 0.8),
      resolveSwipeSettleDuration(300, 2),
    ]) {
      expect(sample).toBeGreaterThanOrEqual(130)
      expect(sample).toBeLessThanOrEqual(220)
    }
  })

  it('applies a velocity aware duration while settling and restores the default transition', () => {
    const pager = createPager()
    lockHorizontalSwipe(pager)
    pager.resolveDragCommitPath(-130, true, switchDistance, { velocityX: -2 })
    const result = pager.finishSwipeResult('/agent')
    expect(result.committed).toBe(true)
    expect(pager.trackStyle.value.transition).toBe('transform 195ms cubic-bezier(0.25, 1, 0.5, 1)')

    pager.beginProgrammaticNavigation()
    expect(pager.trackStyle.value.transition).toBe(
      'transform var(--motion-normal) cubic-bezier(0.25, 1, 0.5, 1)',
    )
  })
})
