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
  sourceToggleActive: ReadableRef<boolean>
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
  const sourceMeta = computed(() => (options.sourceToggleActive.value ? '已订阅' : '未订阅'))

  return {
    sourceTitle,
    sourceMeta,
    detailDisplayDate: options.readerMotion.detailDisplayDate,
  }
}
