import { computed, type Ref } from 'vue'

import { clampProgress } from '@/composables/feedChromeMetrics'

type ReaderDetailSurfaceMotionOptions = {
  backExitProgress: Ref<number>
  sourceExitProgress: Ref<number>
  dragging: Ref<boolean>
}

export function readerOverlayExitProgress(backExitProgress: number, sourceExitProgress: number) {
  return clampProgress(Math.max(backExitProgress, sourceExitProgress))
}

export function useReaderDetailSurfaceMotion(options: ReaderDetailSurfaceMotionOptions) {
  const exitProgress = computed(() =>
    readerOverlayExitProgress(options.backExitProgress.value, options.sourceExitProgress.value),
  )

  const readerStyle = computed(() => {
    const exit = exitProgress.value
    return {
      transform: `translate3d(${(exit * 100).toFixed(3)}%, 0, 0)`,
      transition: options.dragging.value ? 'none' : 'transform var(--motion-reader) var(--ease-standard)',
      pointerEvents: exit >= 0.99 ? ('none' as const) : ('auto' as const),
    }
  })

  return {
    exitProgress,
    readerStyle,
  }
}
