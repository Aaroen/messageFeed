import { computed } from 'vue'

import { clampProgress } from '@/composables/feedChromeMetrics'

type ReadableRef<T> = {
  readonly value: T
}

type FeedChromeVisibilityStateOptions = {
  isFeedRoute: ReadableRef<boolean>
  feedHeaderProgress: ReadableRef<number>
  feedPullActive: ReadableRef<boolean>
  sourceReaderOpen: ReadableRef<boolean>
  detailReaderOpen: ReadableRef<boolean>
}

export function useFeedChromeVisibilityState(options: FeedChromeVisibilityStateOptions) {
  const feedCornerHidden = computed(
    () =>
      options.sourceReaderOpen.value ||
      options.detailReaderOpen.value ||
      (options.isFeedRoute.value &&
        (options.feedPullActive.value || clampProgress(options.feedHeaderProgress.value) <= 0.05)),
  )

  return {
    feedCornerHidden,
  }
}
