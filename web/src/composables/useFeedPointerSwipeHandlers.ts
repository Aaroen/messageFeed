import { createSwipeVelocityTracker } from '@/utils/swipeVelocity'
import type { FeedPagerCommitOptions } from '@/composables/useFeedPagerTransition'

type ReadableRef<T> = {
  readonly value: T
}

type GestureOriginController = {
  begin: (startX: number, startY: number, navigationProgress: number) => void
  delta: (clientX: number, clientY: number) => { deltaX: number; deltaY: number }
}

type NavigationGestureController = {
  clearActiveSwipes: () => void
}

type FeedPagerPointerController = {
  beginPointerTracking: (pointerId: number) => void
  isActivePointer: (pointerId: number) => boolean
  cancelPointerCandidate: () => void
  tryBeginDrag: (deltaX: number) => { started: boolean; blocked: boolean }
  updateDragDelta: (
    deltaX: number,
    options?: { resetBlockedDirection?: boolean },
  ) => { blocked: boolean }
  resolveDragCommitPath: (
    deltaX: number,
    horizontal: boolean,
    switchDistance: number,
    options?: FeedPagerCommitOptions,
  ) => string | null
  endPointerTracking: () => void
}

type FeedPointerSwipeHandlersOptions = {
  isFeedRoute: ReadableRef<boolean>
  navigationVisible: ReadableRef<boolean>
  navigationProgress: ReadableRef<number>
  viewSwipeCandidateActive: ReadableRef<boolean>
  viewSwipeActive: ReadableRef<boolean>
  viewDragOffset: ReadableRef<number>
  viewSwitchDistance: number
  gestureOrigin: GestureOriginController
  navigationGesture: NavigationGestureController
  feedPagerTransition: FeedPagerPointerController
  canStartViewSwipe: (clientX: number) => boolean
  finishCommittedListReturnForGesture: () => void
  isViewHorizontalSwipe: (deltaX: number, deltaY: number) => boolean
  suppressFollowingClick: () => void
  showTopChromeForViewSwipe: () => void
  beginViewSwipeTransition: (deltaX: number) => void
  syncViewSwipeTransition: (offset: number) => void
  finishViewSwipe: (nextPath: string | null) => void
}

export function useFeedPointerSwipeHandlers(options: FeedPointerSwipeHandlersOptions) {
  const velocityTracker = createSwipeVelocityTracker()

  function ignoresPointerGesture(event: PointerEvent) {
    return event.pointerType === 'mouse' || event.pointerType === 'touch'
  }

  function handleFeedPointerDown(event: PointerEvent) {
    if (
      !options.isFeedRoute.value ||
      options.navigationVisible.value ||
      event.isPrimary === false ||
      ignoresPointerGesture(event)
    ) {
      return
    }

    options.finishCommittedListReturnForGesture()

    if (!options.canStartViewSwipe(event.clientX)) {
      return
    }

    options.gestureOrigin.begin(event.clientX, event.clientY, options.navigationProgress.value)
    velocityTracker.reset()
    velocityTracker.record(event.clientX, event.timeStamp)
    options.navigationGesture.clearActiveSwipes()
    options.feedPagerTransition.beginPointerTracking(event.pointerId)
  }

  function handleFeedPointerMove(event: PointerEvent) {
    if (!options.feedPagerTransition.isActivePointer(event.pointerId) || ignoresPointerGesture(event)) {
      return
    }

    const { deltaX, deltaY } = options.gestureOrigin.delta(event.clientX, event.clientY)
    velocityTracker.record(event.clientX, event.timeStamp)

    if (options.viewSwipeCandidateActive.value && !options.viewSwipeActive.value) {
      if (Math.abs(deltaY) > 12 && Math.abs(deltaY) >= Math.abs(deltaX) * 0.85) {
        options.feedPagerTransition.cancelPointerCandidate()
        return
      }
      if (!options.isViewHorizontalSwipe(deltaX, deltaY)) {
        return
      }

      const dragStart = options.feedPagerTransition.tryBeginDrag(deltaX)
      if (dragStart.blocked) {
        options.feedPagerTransition.cancelPointerCandidate()
        return
      }

      if (dragStart.started) {
        options.suppressFollowingClick()
        options.showTopChromeForViewSwipe()
        options.beginViewSwipeTransition(deltaX)
        ;(event.currentTarget as HTMLElement | null)?.setPointerCapture?.(event.pointerId)
      } else {
        return
      }
    }

    if (!options.viewSwipeActive.value) {
      return
    }

    const dragUpdate = options.feedPagerTransition.updateDragDelta(deltaX, { resetBlockedDirection: true })
    if (dragUpdate.blocked) {
      options.syncViewSwipeTransition(options.viewDragOffset.value)
      return
    }

    options.syncViewSwipeTransition(options.viewDragOffset.value)
  }

  function handleFeedPointerUp(event: PointerEvent) {
    if (!options.feedPagerTransition.isActivePointer(event.pointerId) || ignoresPointerGesture(event)) {
      return
    }

    if (!options.viewSwipeActive.value) {
      velocityTracker.reset()
      options.feedPagerTransition.endPointerTracking()
      return
    }

    const { deltaX } = options.gestureOrigin.delta(event.clientX, event.clientY)
    velocityTracker.record(event.clientX, event.timeStamp)
    const velocityX = velocityTracker.velocity()

    const nextPath = options.feedPagerTransition.resolveDragCommitPath(
      deltaX,
      true,
      options.viewSwitchDistance,
      { velocityX },
    )
    if (nextPath) {
      options.suppressFollowingClick()
      options.finishViewSwipe(nextPath)
    } else {
      options.finishViewSwipe(null)
    }

    velocityTracker.reset()
    options.feedPagerTransition.endPointerTracking()
  }

  function handleFeedPointerCancel(event: PointerEvent) {
    if (!options.feedPagerTransition.isActivePointer(event.pointerId) || ignoresPointerGesture(event)) {
      return
    }

    const hadViewSwipe = options.viewSwipeActive.value
    if (hadViewSwipe) {
      options.finishViewSwipe(null)
    }
    velocityTracker.reset()
    options.feedPagerTransition.endPointerTracking()
  }

  return {
    handleFeedPointerDown,
    handleFeedPointerMove,
    handleFeedPointerUp,
    handleFeedPointerCancel,
  }
}
