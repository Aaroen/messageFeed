import { computed, type Ref } from 'vue'

import { clampProgress } from '@/composables/feedChromeMetrics'
import type { RectSnapshot } from '@/composables/useReaderSession'

type ReaderDetailSurfaceMotionOptions = {
  originRect: Ref<RectSnapshot | null>
  sourceItemTargetRect: Ref<RectSnapshot | null>
  surfaceProgress: Ref<number>
  sourceExitProgress: Ref<number>
  dragging: Ref<boolean>
  settling: Ref<boolean>
}

const chromeSlideDistance = 24
const actionSlideDistance = 28

function px(value: number) {
  return `${(Number.isFinite(value) ? value : 0).toFixed(2)}px`
}

function number(value: number) {
  return clampProgress(value).toFixed(4)
}

export function useReaderDetailSurfaceMotion(options: ReaderDetailSurfaceMotionOptions) {
  const progress = computed(() => clampProgress(options.surfaceProgress.value))
  const settled = computed(() => !options.settling.value && !options.dragging.value)
  // 详情切订阅源时缩回订阅源列表里同一条目，返回列表时缩回原卡片
  const collapsedRect = computed<RectSnapshot | null>(() => {
    if (options.sourceExitProgress.value > 0.001 && options.sourceItemTargetRect.value) {
      return options.sourceItemTargetRect.value
    }
    return options.originRect.value
  })

  // 面板几何用平缓起步的曲线，让条目垂直展开过程可见
  const panelEasing = 'cubic-bezier(0.4, 0, 0.2, 1)'

  const panelStyle = computed(() => {
    const reveal = number(progress.value)
    const value = progress.value
    const rect = collapsedRect.value
    const transition = options.dragging.value
      ? 'none'
      : `left var(--motion-reader) ${panelEasing}, top var(--motion-reader) ${panelEasing}, width var(--motion-reader) ${panelEasing}, height var(--motion-reader) ${panelEasing}, --detail-reveal var(--motion-reader) ${panelEasing}`

    if (!rect) {
      return {
        '--detail-reveal': '1',
        inset: '0',
        transition,
      }
    }

    return {
      '--detail-reveal': reveal,
      left: `calc(${px(rect.left)} * ${number(1 - value)})`,
      top: `calc(${px(rect.top)} * ${number(1 - value)})`,
      width: `calc(${px(rect.width)} + (100% - ${px(rect.width)}) * ${reveal})`,
      height: `calc(${px(rect.height)} + (100% - ${px(rect.height)}) * ${reveal})`,
      transition,
    }
  })

  // 顶栏与底栏贴着面板内边缘，随展开进度滑入；不透明度由 --detail-reveal 在 CSS 里同步驱动
  const chromeStyle = computed(() => ({
    transform: `translate3d(0, ${px((1 - progress.value) * -chromeSlideDistance)}, 0)`,
    transition: options.dragging.value
      ? 'none'
      : 'transform var(--motion-reader) var(--ease-standard)',
  }))

  const actionStyle = computed(() => ({
    transform: `translate3d(0, ${px((1 - progress.value) * actionSlideDistance)}, 0)`,
    transition: options.dragging.value
      ? 'none'
      : 'transform var(--motion-reader) var(--ease-standard)',
  }))

  const scrimStyle = computed(() => ({
    opacity: number(progress.value * 0.86),
    transition: options.dragging.value
      ? 'none'
      : 'opacity var(--motion-reader) var(--ease-standard)',
  }))

  return {
    progress,
    settled,
    panelStyle,
    chromeStyle,
    actionStyle,
    scrimStyle,
  }
}
