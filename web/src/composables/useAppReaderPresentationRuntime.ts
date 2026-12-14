import type { Ref } from 'vue'

import { useAppReaderDetailHeaderState } from '@/composables/useAppReaderDetailHeaderState'
import { useAppReaderMorphVisibilityState } from '@/composables/useAppReaderMorphVisibilityState'
import { useAppReaderMotionState } from '@/composables/useAppReaderMotionState'
import type { ChromePhase } from '@/composables/useChromeState'
import type { AppReaderStackRuntime } from '@/composables/useAppReaderStackRuntime'

type ReadableRef<T> = {
  readonly value: T
}

type AppReaderPresentationRuntimeOptions = {
  readerStack: AppReaderStackRuntime
  viewport: {
    windowWidth: Ref<number>
    windowHeight: Ref<number>
  }
  chrome: {
    feedHeaderHeight: Ref<number>
    topChromePhase: Ref<ChromePhase>
    topChromeProgress: Ref<number>
    feedContentCollapsed: Ref<boolean>
  }
  theme: {
    darkTheme: Ref<boolean>
  }
  sourceToggleActive: ReadableRef<boolean>
  timings: {
    detailFrameMetricsInitialDelay: number
    detailFrameMetricsSettledDelay: number
  }
}

export function useAppReaderPresentationRuntime(options: AppReaderPresentationRuntimeOptions) {
  const readerStack = options.readerStack
  const readerMotion = useAppReaderMotionState({
    layout: {
      windowWidth: options.viewport.windowWidth,
      windowHeight: options.viewport.windowHeight,
      feedHeaderHeight: options.chrome.feedHeaderHeight,
      sourceReaderScrollTop: readerStack.sourceReaderScrollTop,
      topChromePhase: options.chrome.topChromePhase,
      topChromeProgress: options.chrome.topChromeProgress,
      feedContentCollapsed: options.chrome.feedContentCollapsed,
    },
    sourceSurface: {
      feedHeaderHeight: options.chrome.feedHeaderHeight,
      visible: readerStack.sourceReaderVisible,
      underDetail: readerStack.sourceReaderUnderDetail,
      offset: readerStack.sourceReaderOffset,
      dragging: readerStack.readerBackDragging,
      blocksGestures: readerStack.detailBlocksGestures,
    },
    detailSurface: {
      originRect: readerStack.detailOriginRect,
      sourceItemTargetRect: readerStack.detailSourceItemTargetRect,
      surfaceProgress: readerStack.detailSurfaceProgress,
      sourceExitProgress: readerStack.detailSourceExitProgress,
      dragging: readerStack.readerBackDragging,
      settling: readerStack.detailEntrySettling,
    },
    detailContent: {
      frameContentHeight: readerStack.detailFrameContentHeight,
    },
    detailProgress: {
      visible: readerStack.detailProgressVisible,
      dragging: readerStack.detailProgressDragging,
      readerBackDragging: readerStack.readerBackDragging,
      readingProgress: readerStack.detailReadingProgress,
    },
    detailFrame: {
      item: readerStack.detailItem,
      darkTheme: options.theme.darkTheme,
      metricsInitialDelay: options.timings.detailFrameMetricsInitialDelay,
      metricsSettledDelay: options.timings.detailFrameMetricsSettledDelay,
    },
  })

  const readerMorph = useAppReaderMorphVisibilityState({
    readerSource: readerStack.readerSource,
    readerMotion,
    detailItem: readerStack.detailItem,
    sourceToggleActive: readerStack.sourceToggleActive,
  })

  return {
    readerMotion,
    readerMorph,
    readerDetailHeader: useAppReaderDetailHeaderState({
      chromeVisible: readerStack.detailChromeVisible,
      item: readerStack.detailItem,
    }),
  }
}
