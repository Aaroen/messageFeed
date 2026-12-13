import { ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'

import { useFeedPagerTransition } from '@/composables/useFeedPagerTransition'
import { useFeedPointerSwipeHandlers } from '@/composables/useFeedPointerSwipeHandlers'
import { useGestureDirection } from '@/composables/useGestureDirection'

function penEvent(pointerId: number, clientX: number, clientY: number, timeStamp = 0) {
  return {
    pointerId,
    pointerType: 'pen',
    isPrimary: true,
    clientX,
    clientY,
    timeStamp,
    target: null,
  } as unknown as PointerEvent
}

function setup() {
  const direction = useGestureDirection({ viewDragThreshold: 10 })
  const pager = useFeedPagerTransition({
    getActiveKey: () => 'recommendations',
    getWindowWidth: () => 390,
    isFeedRoute: () => true,
    isDetailReaderOpen: () => false,
  })

  let startX = 0
  let startY = 0
  const gestureOrigin = {
    begin: (x: number, y: number) => {
      startX = x
      startY = y
    },
    delta: (x: number, y: number) => ({ deltaX: x - startX, deltaY: y - startY }),
  }

  const handlers = useFeedPointerSwipeHandlers({
    isFeedRoute: ref(true),
    navigationVisible: ref(false),
    navigationProgress: ref(0),
    viewSwipeCandidateActive: pager.viewSwipeCandidateActive,
    viewSwipeActive: pager.viewSwipeActive,
    viewDragOffset: pager.dragOffset,
    viewSwitchDistance: 108,
    gestureOrigin,
    navigationGesture: { clearActiveSwipes: vi.fn() },
    feedPagerTransition: pager,
    canStartViewSwipe: () => true,
    finishCommittedListReturnForGesture: vi.fn(),
    isViewHorizontalSwipe: direction.isViewHorizontalSwipe,
    suppressFollowingClick: vi.fn(),
    showTopChromeForViewSwipe: vi.fn(),
    beginViewSwipeTransition: vi.fn(),
    syncViewSwipeTransition: vi.fn(),
    finishViewSwipe: vi.fn(),
  })

  return { handlers, pager }
}

describe('useFeedPointerSwipeHandlers view swipe axis lock', () => {
  it('starts a view swipe for a flat horizontal drag', () => {
    const { handlers, pager } = setup()

    handlers.handleFeedPointerDown(penEvent(1, 300, 300))
    handlers.handleFeedPointerMove(penEvent(1, 280, 300, 20))

    expect(pager.viewSwipeActive.value).toBe(true)
  })

  it('cancels the pending view swipe for a vertical scroll', () => {
    const { handlers, pager } = setup()

    handlers.handleFeedPointerDown(penEvent(1, 300, 300))
    handlers.handleFeedPointerMove(penEvent(1, 280, 330, 20))

    expect(pager.viewSwipeCandidateActive.value).toBe(false)
    expect(pager.viewSwipeActive.value).toBe(false)
  })

  it('does not start a view swipe for a diagonal drag past the view axis lock', () => {
    const { handlers, pager } = setup()

    handlers.handleFeedPointerDown(penEvent(1, 300, 300))
    handlers.handleFeedPointerMove(penEvent(1, 260, 328, 20))

    expect(pager.viewSwipeActive.value).toBe(false)
  })
})
