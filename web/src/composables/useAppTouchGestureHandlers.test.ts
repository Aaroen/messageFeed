import { ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'

import { useAppTouchGestureHandlers } from '@/composables/useAppTouchGestureHandlers'
import { useFeedPagerTransition } from '@/composables/useFeedPagerTransition'
import { useGestureDirection } from '@/composables/useGestureDirection'

function touchEvent(clientX: number, clientY: number, timeStamp: number, preventDefault: () => void = () => undefined) {
  const touch = { clientX, clientY }
  return {
    touches: [touch],
    changedTouches: [touch],
    cancelable: true,
    timeStamp,
    preventDefault,
  } as unknown as TouchEvent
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
    originX: () => startX,
    navigationProgress: () => 0,
    delta: (x: number, y: number) => ({ deltaX: x - startX, deltaY: y - startY }),
  }

  const navigationGesture = {
    setCandidates: vi.fn(),
    cancelCandidates: vi.fn(),
    hasCandidate: () => false,
    hasActiveSwipe: () => false,
    edgeSwipeCandidate: () => false,
    closeSwipeCandidate: () => false,
    beginEdgeSwipe: vi.fn(),
    beginCloseSwipe: vi.fn(),
    edgeSwipe: () => false,
    closeSwipe: () => false,
    dragStarted: () => false,
  }

  const finishViewSwipe = vi.fn()
  const finishBackSwipe = vi.fn()
  const readerBackTracking = ref(false)

  const handlers = useAppTouchGestureHandlers({
    navigationVisible: ref(false),
    navigationOpen: ref(false),
    navigationProgress: ref(0),
    sourceReaderOpen: ref(false),
    isFeedRoute: ref(true),
    viewSwipeCandidateActive: pager.viewSwipeCandidateActive,
    viewSwipeActive: pager.viewSwipeActive,
    viewDragOffset: pager.dragOffset,
    topChromeRevealThreshold: ref(50),
    readerBackSwipeCandidateActive: ref(false),
    readerBackSwipeTrackingActive: readerBackTracking,
    navigationOpenDistance: 72,
    viewSwitchDistance: 108,
    gestureOrigin,
    navigationGesture,
    navigationDrawer: { beginDrag: vi.fn(), updateOpeningDrag: vi.fn(), updateClosingDrag: vi.fn() },
    feedPagerTransition: pager,
    finishCommittedListReturnForGesture: vi.fn(),
    resetGestureTracking: vi.fn(),
    detailBlocksGestures: () => false,
    beginDetailGestureCandidate: vi.fn(),
    beginReaderBackSwipeCandidateState: vi.fn(),
    resetReaderBackSwipeCandidateState: vi.fn(),
    updateBackSwipe: () => false,
    finishBackSwipe,
    cancelBackSwipe: vi.fn(),
    canStartNavigationOpen: () => false,
    canStartViewSwipe: () => true,
    isHorizontalSwipe: direction.isHorizontalSwipe,
    isViewHorizontalSwipe: direction.isViewHorizontalSwipe,
    isNavigationDrag: direction.isNavigationDrag,
    settleNavigation: vi.fn(),
    showTopChromeForVerticalSwipe: vi.fn(),
    showTopChromeForViewSwipe: vi.fn(),
    beginViewSwipeTransition: vi.fn(),
    syncViewSwipeTransition: vi.fn(),
    suppressFollowingClick: vi.fn(),
    finishViewSwipe,
  })

  return { handlers, finishViewSwipe, finishBackSwipe, readerBackTracking, pager }
}

describe('useAppTouchGestureHandlers view swipe axis lock', () => {
  it('keeps a locked horizontal swipe when the hand curves away on release', () => {
    const { handlers, finishViewSwipe } = setup()

    handlers.handleTouchStart(touchEvent(300, 300, 0))
    handlers.handleTouchMove(touchEvent(260, 305, 20))
    handlers.handleTouchMove(touchEvent(150, 60, 60))
    handlers.handleTouchEnd(touchEvent(150, 60, 80))

    expect(finishViewSwipe).toHaveBeenCalledWith('/agent')
  })

  it('commits a quick flick sampled from the trailing 100ms window', () => {
    const { handlers, finishViewSwipe } = setup()

    handlers.handleTouchStart(touchEvent(300, 300, 0))
    handlers.handleTouchMove(touchEvent(280, 300, 20))
    handlers.handleTouchEnd(touchEvent(270, 300, 40))

    expect(finishViewSwipe).toHaveBeenCalledWith('/agent')
  })

  it('rolls back a reversed release that pulls the page back', () => {
    const { handlers, finishViewSwipe } = setup()

    handlers.handleTouchStart(touchEvent(300, 300, 0))
    handlers.handleTouchMove(touchEvent(200, 300, 60))
    handlers.handleTouchMove(touchEvent(100, 300, 130))
    handlers.handleTouchMove(touchEvent(250, 300, 160))
    handlers.handleTouchEnd(touchEvent(250, 300, 170))

    expect(finishViewSwipe).toHaveBeenCalledWith(null)
  })

  it('keeps the flick speed when the release arrives 15ms after the last move at the same point', () => {
    const { handlers, finishViewSwipe } = setup()

    handlers.handleTouchStart(touchEvent(300, 300, 0))
    handlers.handleTouchMove(touchEvent(280, 300, 20))
    handlers.handleTouchMove(touchEvent(270, 300, 40))
    handlers.handleTouchEnd(touchEvent(270, 300, 55))

    expect(finishViewSwipe).toHaveBeenCalledWith('/agent')
  })

  it('prevents the native scroll on the frame the swipe activates', () => {
    const { handlers } = setup()

    handlers.handleTouchStart(touchEvent(300, 300, 0))
    const preventDefault = vi.fn()
    handlers.handleTouchMove(touchEvent(280, 300, 20, preventDefault))

    expect(preventDefault).toHaveBeenCalled()
  })

  it('cancels the pending view swipe when a vertical scroll takes over', () => {
    const { handlers, pager } = setup()

    handlers.handleTouchStart(touchEvent(300, 300, 0))
    handlers.handleTouchMove(touchEvent(280, 330, 20))

    expect(pager.viewSwipeCandidateActive.value).toBe(false)
    expect(pager.viewSwipeActive.value).toBe(false)
  })

  it('does not start a view swipe for a diagonal drag past the view axis lock', () => {
    const { handlers, pager } = setup()

    handlers.handleTouchStart(touchEvent(300, 300, 0))
    handlers.handleTouchMove(touchEvent(260, 328, 20))

    expect(pager.viewSwipeActive.value).toBe(false)
  })

  it('passes the release velocity of the back swipe to the reader stack', () => {
    const { handlers, finishBackSwipe, readerBackTracking } = setup()
    readerBackTracking.value = true

    handlers.handleTouchStart(touchEvent(300, 300, 0))
    handlers.handleTouchMove(touchEvent(200, 300, 60))
    handlers.handleTouchMove(touchEvent(190, 300, 80))
    handlers.handleTouchEnd(touchEvent(190, 300, 95))

    expect(finishBackSwipe).toHaveBeenCalledTimes(1)
    const [, , velocityX] = finishBackSwipe.mock.calls[0]
    expect(velocityX).toBeLessThan(0)
  })

  it('starts a view swipe for a flat horizontal drag', () => {
    const { handlers, pager } = setup()

    handlers.handleTouchStart(touchEvent(300, 300, 0))
    handlers.handleTouchMove(touchEvent(280, 300, 20))

    expect(pager.viewSwipeActive.value).toBe(true)
  })

  it('does not arm page back-swipe when touching inside a horizontal scroll strip', () => {
    const direction = useGestureDirection({ viewDragThreshold: 10 })
    const pager = useFeedPagerTransition({
      getActiveKey: () => 'settings',
      getWindowWidth: () => 390,
      isFeedRoute: () => false,
      isDetailReaderOpen: () => false,
    })
    let startX = 0
    let startY = 0
    const beginReaderBackSwipeCandidateState = vi.fn()
    const handlers = useAppTouchGestureHandlers({
      navigationVisible: ref(false),
      navigationOpen: ref(false),
      navigationProgress: ref(0),
      sourceReaderOpen: ref(false),
      isFeedRoute: ref(false),
      viewSwipeCandidateActive: pager.viewSwipeCandidateActive,
      viewSwipeActive: pager.viewSwipeActive,
      viewDragOffset: pager.dragOffset,
      topChromeRevealThreshold: ref(50),
      readerBackSwipeCandidateActive: ref(false),
      readerBackSwipeTrackingActive: ref(false),
      navigationOpenDistance: 72,
      viewSwitchDistance: 108,
      gestureOrigin: {
        begin: (x, y) => {
          startX = x
          startY = y
        },
        originX: () => startX,
        navigationProgress: () => 0,
        delta: (x, y) => ({ deltaX: x - startX, deltaY: y - startY }),
      },
      navigationGesture: {
        setCandidates: vi.fn(),
        cancelCandidates: vi.fn(),
        hasCandidate: () => false,
        hasActiveSwipe: () => false,
        edgeSwipeCandidate: () => false,
        closeSwipeCandidate: () => false,
        beginEdgeSwipe: vi.fn(),
        beginCloseSwipe: vi.fn(),
        edgeSwipe: () => false,
        closeSwipe: () => false,
        dragStarted: () => false,
      },
      navigationDrawer: { beginDrag: vi.fn(), updateOpeningDrag: vi.fn(), updateClosingDrag: vi.fn() },
      feedPagerTransition: pager,
      finishCommittedListReturnForGesture: vi.fn(),
      resetGestureTracking: vi.fn(),
      detailBlocksGestures: () => false,
      beginDetailGestureCandidate: vi.fn(),
      beginReaderBackSwipeCandidateState,
      resetReaderBackSwipeCandidateState: vi.fn(),
      updateBackSwipe: vi.fn(() => true),
      finishBackSwipe: vi.fn(),
      cancelBackSwipe: vi.fn(),
      canStartNavigationOpen: () => false,
      canStartViewSwipe: () => false,
      isScrollableSwipeTarget: () => true,
      isHorizontalSwipe: direction.isHorizontalSwipe,
      isViewHorizontalSwipe: direction.isViewHorizontalSwipe,
      isNavigationDrag: direction.isNavigationDrag,
      settleNavigation: vi.fn(),
      showTopChromeForVerticalSwipe: vi.fn(),
      showTopChromeForViewSwipe: vi.fn(),
      beginViewSwipeTransition: vi.fn(),
      syncViewSwipeTransition: vi.fn(),
      suppressFollowingClick: vi.fn(),
      finishViewSwipe: vi.fn(),
    })

    const strip = document.createElement('nav')
    strip.setAttribute('data-horizontal-scroll', '')
    const tab = document.createElement('a')
    strip.appendChild(tab)

    const startEvt = { ...touchEvent(220, 90, 0), target: tab } as unknown as TouchEvent
    handlers.handleTouchStart(startEvt)

    expect(beginReaderBackSwipeCandidateState).not.toHaveBeenCalled()
  })

  it('cancels page back-swipe candidate when dragging inside a scrollable horizontal container', () => {
    const direction = useGestureDirection({ viewDragThreshold: 10 })
    const pager = useFeedPagerTransition({
      getActiveKey: () => 'settings',
      getWindowWidth: () => 390,
      isFeedRoute: () => false,
      isDetailReaderOpen: () => false,
    })
    let startX = 0
    let startY = 0
    const readerBackCandidate = ref(false)
    const updateBackSwipe = vi.fn(() => true)
    const resetReaderBackSwipeCandidateState = vi.fn(() => {
      readerBackCandidate.value = false
    })
    const handlers = useAppTouchGestureHandlers({
      navigationVisible: ref(false),
      navigationOpen: ref(false),
      navigationProgress: ref(0),
      sourceReaderOpen: ref(false),
      isFeedRoute: ref(false),
      viewSwipeCandidateActive: pager.viewSwipeCandidateActive,
      viewSwipeActive: pager.viewSwipeActive,
      viewDragOffset: pager.dragOffset,
      topChromeRevealThreshold: ref(50),
      readerBackSwipeCandidateActive: readerBackCandidate,
      readerBackSwipeTrackingActive: ref(false),
      navigationOpenDistance: 72,
      viewSwitchDistance: 108,
      gestureOrigin: {
        begin: (x, y) => {
          startX = x
          startY = y
        },
        originX: () => startX,
        navigationProgress: () => 0,
        delta: (x, y) => ({ deltaX: x - startX, deltaY: y - startY }),
      },
      navigationGesture: {
        setCandidates: vi.fn(),
        cancelCandidates: vi.fn(),
        hasCandidate: () => false,
        hasActiveSwipe: () => false,
        edgeSwipeCandidate: () => false,
        closeSwipeCandidate: () => false,
        beginEdgeSwipe: vi.fn(),
        beginCloseSwipe: vi.fn(),
        edgeSwipe: () => false,
        closeSwipe: () => false,
        dragStarted: () => false,
      },
      navigationDrawer: { beginDrag: vi.fn(), updateOpeningDrag: vi.fn(), updateClosingDrag: vi.fn() },
      feedPagerTransition: pager,
      finishCommittedListReturnForGesture: vi.fn(),
      resetGestureTracking: vi.fn(),
      detailBlocksGestures: () => false,
      beginDetailGestureCandidate: vi.fn(),
      beginReaderBackSwipeCandidateState: () => {
        readerBackCandidate.value = true
      },
      resetReaderBackSwipeCandidateState,
      updateBackSwipe,
      finishBackSwipe: vi.fn(),
      cancelBackSwipe: vi.fn(),
      canStartNavigationOpen: () => false,
      canStartViewSwipe: () => false,
      isScrollableSwipeTarget: () => true,
      isHorizontalSwipe: direction.isHorizontalSwipe,
      isViewHorizontalSwipe: direction.isViewHorizontalSwipe,
      isNavigationDrag: direction.isNavigationDrag,
      settleNavigation: vi.fn(),
      showTopChromeForVerticalSwipe: vi.fn(),
      showTopChromeForViewSwipe: vi.fn(),
      beginViewSwipeTransition: vi.fn(),
      syncViewSwipeTransition: vi.fn(),
      suppressFollowingClick: vi.fn(),
      finishViewSwipe: vi.fn(),
    })

    const preventDefault = vi.fn()
    handlers.handleTouchStart(touchEvent(220, 90, 0))
    handlers.handleTouchMove(touchEvent(170, 90, 20, preventDefault))

    expect(resetReaderBackSwipeCandidateState).toHaveBeenCalledTimes(1)
    expect(updateBackSwipe).not.toHaveBeenCalled()
    expect(preventDefault).not.toHaveBeenCalled()
  })
})
