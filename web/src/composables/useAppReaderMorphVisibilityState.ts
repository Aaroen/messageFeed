import { computed } from 'vue'

import type { FeedItem } from '@/api/feed'
import type { AppReaderMotionState } from '@/composables/useAppReaderMotionState'
import type { ReaderSource } from '@/composables/useReaderSession'

type ReadableRef<T> = {
  readonly value: T
}

type AppReaderMorphVisibilityStateOptions = {
  readerSource: ReadableRef<ReaderSource | null>
  readerMotion: AppReaderMotionState
  detailItem: ReadableRef<FeedItem | null>
}

export type AppReaderMorphVisibilityState = {
  sourceTitle: ReadableRef<string>
  sourceMeta: ReadableRef<string>
  detailDisplayDate: ReadableRef<string>
}

export function useAppReaderMorphVisibilityState(
  options: AppReaderMorphVisibilityStateOptions,
): AppReaderMorphVisibilityState {
  const sourceTitle = computed(() => options.readerSource.value?.name.trim() || '')
  const sourceMeta = computed(() =>
    options.readerSource.value?.kind === 'recommendations' ? '推荐来源' : '订阅来源',
  )

  return {
    sourceTitle,
    sourceMeta,
    detailDisplayDate: options.readerMotion.detailDisplayDate,
  }
}
