import { computed, ref } from 'vue'

import type { FeedItem } from '@/api/feed'

type ReadableRef<T> = {
  readonly value: T
}

type ReaderDetailTopBarStateOptions = {
  item: ReadableRef<FeedItem | null>
  chromeVisible: ReadableRef<boolean>
  scrollThreshold?: number
}

export function useReaderDetailTopBarState(options: ReaderDetailTopBarStateOptions) {
  const scrollThreshold = options.scrollThreshold ?? 36
  const scrollTop = ref(0)
  const titleVisible = computed(
    () =>
      options.chromeVisible.value &&
      scrollTop.value > scrollThreshold &&
      Boolean(options.item.value?.title),
  )

  function syncScrollTop(value: number) {
    scrollTop.value = Number.isFinite(value) ? Math.max(0, value) : 0
  }

  return {
    titleVisible,
    syncScrollTop,
  }
}
