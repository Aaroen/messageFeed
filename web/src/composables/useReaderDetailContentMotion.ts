import { computed, type Ref } from 'vue'

type ReaderDetailContentMotionOptions = {
  frameContentHeight: Ref<number>
}

const minimumFrameHeight = 320

export function useReaderDetailContentMotion(options: ReaderDetailContentMotionOptions) {
  const frameStyle = computed(() => ({
    height: `${Math.max(minimumFrameHeight, Math.ceil(options.frameContentHeight.value))}px`,
  }))

  return {
    frameStyle,
  }
}
