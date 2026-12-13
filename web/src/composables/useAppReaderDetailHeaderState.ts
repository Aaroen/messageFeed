import { computed } from 'vue'

import type { FeedItem } from '@/api/feed'

type ReadableRef<T> = {
  readonly value: T
}

type AppReaderDetailHeaderStateOptions = {
  chromeVisible: ReadableRef<boolean>
  item: ReadableRef<FeedItem | null>
}

export type AppReaderDetailHeaderState = {
  chromeVisible: ReadableRef<boolean>
  title: ReadableRef<string>
}

export function useAppReaderDetailHeaderState(
  options: AppReaderDetailHeaderStateOptions,
): AppReaderDetailHeaderState {
  return {
    chromeVisible: options.chromeVisible,
    title: computed(() => options.item.value?.title || ''),
  }
}
