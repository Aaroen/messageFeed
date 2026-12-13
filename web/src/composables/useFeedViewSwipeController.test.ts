import { describe, expect, it, vi } from 'vitest'

import { useFeedViewSwipeController } from '@/composables/useFeedViewSwipeController'

type Surface = 'feed:subscriptions' | 'feed:recommendations' | 'feed:agent'

function setup(settleDurationMS: number) {
  const settleSwipeTransition = vi.fn()
  const settleFinishedSwipe = vi.fn()
  const scheduleSwipeReset = vi.fn()
  const pushRoute = vi.fn(() => Promise.resolve())

  const controller = useFeedViewSwipeController<Surface>({
    topChromeProgress: { value: 1 },
    feedContentCollapsed: { value: false },
    feedScrollTop: { value: 0 },
    feedHeaderHeight: { value: 86 },
    motionNormalDuration: 200,
    resolveDelay: (duration) => duration + 30,
    beginSwipeTransition: vi.fn(),
    updateSwipeTransition: vi.fn(),
    settleSwipeTransition,
    scheduleSwipeReset,
    swipeTransitionBeginPayload: () => ({ from: 'feed:subscriptions', direction: 'left' }),
    swipeTransitionUpdatePayload: () => ({}),
    finishSwipeResult: () => ({
      committed: true,
      settlePayload: { progress: 1, isBlocked: false },
      startedWithHiddenChrome: false,
      settleDurationMS,
    }),
    settleFinishedSwipe,
    markStartedWithHiddenChrome: vi.fn(),
    beginTopChromeGestureReturn: vi.fn(),
    hideTopChromeOverlay: vi.fn(),
    pushRoute,
    topChromeGestureSettleDelayMS: 100,
  })

  return { controller, settleFinishedSwipe, scheduleSwipeReset, pushRoute }
}

describe('useFeedViewSwipeController finishViewSwipe', () => {
  it('drives the route commit and transition reset from the pager settle duration', () => {
    const { controller, settleFinishedSwipe, scheduleSwipeReset, pushRoute } = setup(150)

    controller.finishViewSwipe('/agent')

    expect(settleFinishedSwipe).toHaveBeenCalledTimes(1)
    expect(settleFinishedSwipe.mock.calls[0][0]).toBe(180)
    expect(scheduleSwipeReset).toHaveBeenCalledWith(180)

    const commit = settleFinishedSwipe.mock.calls[0][1] as () => void
    commit()
    expect(pushRoute).toHaveBeenCalledWith('/agent')
  })
})
