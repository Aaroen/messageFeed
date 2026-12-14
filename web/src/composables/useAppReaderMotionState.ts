import { useReaderDetailContentMotion } from '@/composables/useReaderDetailContentMotion'
import { useReaderDetailFrame } from '@/composables/useReaderDetailFrame'
import { useReaderDetailProgressMotion } from '@/composables/useReaderDetailProgressMotion'
import { useReaderDetailSurfaceMotion } from '@/composables/useReaderDetailSurfaceMotion'
import { useReaderLayoutState } from '@/composables/useReaderLayoutState'
import { useReaderSourceSurfaceMotion } from '@/composables/useReaderSourceSurfaceMotion'

type AppReaderMotionStateOptions = {
  layout: Parameters<typeof useReaderLayoutState>[0]
  sourceSurface: Parameters<typeof useReaderSourceSurfaceMotion>[0]
  detailSurface: Parameters<typeof useReaderDetailSurfaceMotion>[0]
  detailContent: Parameters<typeof useReaderDetailContentMotion>[0]
  detailProgress: Omit<Parameters<typeof useReaderDetailProgressMotion>[0], 'surfaceMargin' | 'expandedTop'>
  detailFrame: Parameters<typeof useReaderDetailFrame>[0]
}

export function useAppReaderMotionState(options: AppReaderMotionStateOptions) {
  const layout = useReaderLayoutState(options.layout)
  const sourceSurfaceMotion = useReaderSourceSurfaceMotion(options.sourceSurface)
  const detailSurfaceMotion = useReaderDetailSurfaceMotion(options.detailSurface)
  const detailContentMotion = useReaderDetailContentMotion(options.detailContent)
  const detailProgressMotion = useReaderDetailProgressMotion({
    ...options.detailProgress,
    surfaceMargin: layout.detailSurfaceMargin,
    expandedTop: layout.detailExpandedTop,
  })
  const detailFrame = useReaderDetailFrame(options.detailFrame)

  return {
    sourceReaderStyle: sourceSurfaceMotion.surfaceStyle,
    detailReaderStyle: detailSurfaceMotion.panelStyle,
    detailScrimStyle: detailSurfaceMotion.scrimStyle,
    detailChromeStyle: detailSurfaceMotion.chromeStyle,
    detailActionStyle: detailSurfaceMotion.actionStyle,
    detailRevealSettled: detailSurfaceMotion.settled,
    detailFrameStyle: detailContentMotion.frameStyle,
    detailProgressStyle: detailProgressMotion.railStyle,
    detailProgressFillStyle: detailProgressMotion.fillStyle,
    detailProgressThumbStyle: detailProgressMotion.thumbStyle,
    detailPreviewSummary: detailFrame.previewSummary,
    detailDisplayDate: detailFrame.displayDate,
    detailFrameId: detailFrame.frameId,
    detailSrcdoc: detailFrame.srcdoc,
  }
}

export type AppReaderMotionState = ReturnType<typeof useAppReaderMotionState>
