import { createSwipeVelocityTracker } from '@/utils/swipeVelocity'

type ReadableRef<T> = {
  readonly value: T
}

type ViewportOffset = {
  left: number
  top: number
}

type DetailGesturePayload = {
  phase?: 'start' | 'move' | 'end' | 'cancel'
  source?: string
  frameId?: string
  startX?: number
  startY?: number
  x?: number
  dx?: number
  dy?: number
  t?: number
}

type DetailScrollPayload = {
  frameId?: string
  scrollTop?: number
  scrollHeight?: number
  clientHeight?: number
}

type ReaderDetailMessageHandlerOptions = {
  detailReaderOpen: ReadableRef<boolean>
  detailFrameId: ReadableRef<string>
  navigationVisible: ReadableRef<boolean>
  readerBackSwipeTrackingActive: ReadableRef<boolean>
  topChromeRevealThreshold: ReadableRef<number>
  detailCommittedListReturn: () => boolean
  isCurrentDetailFrameMessageSource: (source: MessageEventSource | null) => boolean
  updateDetailFrameContentHeight: (scrollHeight: number) => void
  syncDetailContainerMetrics: () => void
  detailFrameViewportOffset: () => ViewportOffset
  beginDetailGestureCandidate: (startX: number, startY: number) => void
  updateBackSwipe: (
    deltaX: number,
    deltaY: number,
    fromDetailFrame: boolean,
    currentX: number,
  ) => boolean
  finishBackSwipe: (deltaX: number, deltaY: number, velocityX: number) => void
  cancelBackSwipe: () => void
  resetGestureTracking: () => void
  showTopChromeForVerticalSwipe: () => void
}

export function useReaderDetailMessageHandler(options: ReaderDetailMessageHandlerOptions) {
  let metricsFrame = 0
  let metricsFrameToken = 0
  let verticalTopChromeRevealed = false
  const velocityTracker = createSwipeVelocityTracker()

  function clearMetricsFrame() {
    metricsFrameToken += 1
    if (typeof window !== 'undefined' && metricsFrame !== 0) {
      window.cancelAnimationFrame(metricsFrame)
    }
    metricsFrame = 0
  }

  function handleDetailScrollMessage(data: DetailScrollPayload) {
    const frameId = data.frameId
    const scrollHeight = Number(data.scrollHeight ?? 0)
    clearMetricsFrame()
    const token = metricsFrameToken
    metricsFrame = window.requestAnimationFrame(() => {
      if (token !== metricsFrameToken) {
        return
      }
      metricsFrame = 0
      if (
        !options.detailReaderOpen.value ||
        options.detailCommittedListReturn() ||
        frameId !== options.detailFrameId.value
      ) {
        return
      }
      if (Number.isFinite(scrollHeight)) {
        options.updateDetailFrameContentHeight(scrollHeight)
      }
      options.syncDetailContainerMetrics()
    })
  }

  function handleDetailGestureMessage(payload: DetailGesturePayload) {
    if (options.navigationVisible.value) {
      if (options.readerBackSwipeTrackingActive.value) {
        options.cancelBackSwipe()
      }
      options.resetGestureTracking()
      return
    }

    const fromDetailFrame = payload.source === 'detail-frame'
    const frameOffset = fromDetailFrame ? options.detailFrameViewportOffset() : { left: 0, top: 0 }
    const startX = Number(payload.startX ?? 0) + frameOffset.left
    const startY = Number(payload.startY ?? 0) + frameOffset.top
    const deltaX = Number(payload.dx ?? 0)
    const deltaY = Number(payload.dy ?? 0)
    const currentX = Number(payload.x ?? Number(payload.startX ?? 0) + deltaX) + frameOffset.left
    const timeStamp = Number(payload.t ?? 0)

    if (payload.phase === 'start') {
      verticalTopChromeRevealed = false
      velocityTracker.reset()
      velocityTracker.record(currentX, timeStamp)
      if (options.readerBackSwipeTrackingActive.value) {
        options.cancelBackSwipe()
      }
      options.beginDetailGestureCandidate(startX, startY)
      return
    }

    if (payload.phase === 'move') {
      if (
        !verticalTopChromeRevealed &&
        !options.readerBackSwipeTrackingActive.value &&
        deltaY > 0 &&
        deltaY >= options.topChromeRevealThreshold.value &&
        Math.abs(deltaY) > Math.abs(deltaX) * 1.18
      ) {
        verticalTopChromeRevealed = true
        options.showTopChromeForVerticalSwipe()
      }
      options.updateBackSwipe(deltaX, deltaY, fromDetailFrame, currentX)
      velocityTracker.record(currentX, timeStamp)
      return
    }

    if (payload.phase === 'end') {
      verticalTopChromeRevealed = false
      if (options.readerBackSwipeTrackingActive.value) {
        velocityTracker.record(currentX, timeStamp)
        options.finishBackSwipe(deltaX, deltaY, velocityTracker.velocity(timeStamp))
        velocityTracker.reset()
        options.resetGestureTracking()
        return
      }
      velocityTracker.reset()
      options.resetGestureTracking()
      return
    }

    if (payload.phase === 'cancel') {
      verticalTopChromeRevealed = false
      velocityTracker.reset()
      if (options.readerBackSwipeTrackingActive.value) {
        options.cancelBackSwipe()
      }
      options.resetGestureTracking()
    }
  }

  function handleMessage(event: MessageEvent) {
    if (options.detailCommittedListReturn()) {
      return
    }

    if (!options.isCurrentDetailFrameMessageSource(event.source)) {
      return
    }

    if (event.data?.frameId !== options.detailFrameId.value) {
      return
    }

    if (event.data?.type === 'messagefeed-detail-scroll' && options.detailReaderOpen.value) {
      handleDetailScrollMessage(event.data as DetailScrollPayload)
      return
    }

    if (event.data?.type !== 'messagefeed-detail-gesture' || !options.detailReaderOpen.value) {
      return
    }

    handleDetailGestureMessage(event.data as DetailGesturePayload)
  }

  return {
    handleMessage,
    clearMetricsFrame,
  }
}
