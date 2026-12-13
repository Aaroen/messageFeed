import { computed, type Ref } from 'vue'

type ReaderSourceSurfaceMotionOptions = {
  feedHeaderHeight: Ref<number>
  visible: Ref<boolean>
  underDetail: Ref<boolean>
  offset: Ref<number>
  dragging: Ref<boolean>
  blocksGestures: () => boolean
}

function cssPx(value: number) {
  return `${(Number.isFinite(value) ? value : 0).toFixed(2)}px`
}

export function useReaderSourceSurfaceMotion(options: ReaderSourceSurfaceMotionOptions) {
  const surfaceStyle = computed(() => {
    const visible = options.visible.value
    const transition = options.dragging.value ? 'none' : 'transform var(--motion-reader) var(--ease-standard), opacity var(--motion-reader) var(--ease-standard)'
    return {
      '--feed-header-height': `${options.feedHeaderHeight.value}px`,
      zIndex: options.underDetail.value ? 96 : visible ? 110 : 90,
      visibility: visible ? ('visible' as const) : ('hidden' as const),
      opacity: visible ? '1' : '0',
      transform: `translate3d(${cssPx(options.offset.value)}, 0, 0)`,
      transition,
      pointerEvents: !visible || options.blocksGestures() ? ('none' as const) : ('auto' as const),
    }
  })

  return {
    surfaceStyle,
  }
}
