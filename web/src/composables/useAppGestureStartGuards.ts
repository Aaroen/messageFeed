type ReadableRef<T> = {
  readonly value: T
}

type AppGestureStartGuardsOptions = {
  isFeedRoute: ReadableRef<boolean>
  navigationVisible: ReadableRef<boolean>
  sourceReaderOpen: ReadableRef<boolean>
  isSubscriptionsRoute: () => boolean
  detailBlocksGestures: () => boolean
  feedPullBusy: ReadableRef<boolean>
}

function navigationEdgeWidth() {
  const viewportWidth = typeof window === 'undefined' ? 390 : window.innerWidth
  return Math.min(Math.max(viewportWidth * 0.08, 44), 56)
}

function isTextEntryTarget(target: EventTarget | null | undefined) {
  return target instanceof Element && !!target.closest('input, textarea, [contenteditable=""], [contenteditable="true"]')
}

function isScrollableSwipeTarget(target: EventTarget | null, deltaX: number) {
  if (!(target instanceof Element)) {
    return false
  }
  for (let node: Element | null = target; node; node = node.parentElement) {
    if (node.scrollWidth <= node.clientWidth + 1) {
      continue
    }
    const overflowX = getComputedStyle(node).overflowX
    if (overflowX !== 'auto' && overflowX !== 'scroll') {
      continue
    }
    if (deltaX < 0 && node.scrollLeft + node.clientWidth < node.scrollWidth - 1) {
      return true
    }
    if (deltaX > 0 && node.scrollLeft > 1) {
      return true
    }
  }
  return false
}

export function useAppGestureStartGuards(options: AppGestureStartGuardsOptions) {
  function canStartViewSwipe(_clientX: number, target?: EventTarget | null) {
    if (isTextEntryTarget(target)) {
      return false
    }
    if (
      !options.isFeedRoute.value ||
      options.navigationVisible.value ||
      options.sourceReaderOpen.value ||
      options.feedPullBusy.value ||
      options.detailBlocksGestures()
    ) {
      return false
    }

    return true
  }

  function canStartNavigationOpen(clientX: number) {
    return (
      options.isSubscriptionsRoute() &&
      clientX <= navigationEdgeWidth() &&
      !options.navigationVisible.value &&
      !options.sourceReaderOpen.value &&
      !options.feedPullBusy.value &&
      !options.detailBlocksGestures()
    )
  }

  return {
    canStartViewSwipe,
    canStartNavigationOpen,
    isScrollableSwipeTarget,
  }
}
