import { computed } from 'vue'

import type { FeedItem } from '@/api/feed'
import { useThemeState } from '@/composables/useThemeState'
import { buildDetailDocument, detailItemBodyHTML, formatItemDate, plainPreviewText } from '@/utils/readerContent'

type ReaderDetailFrameOptions = {
  item: {
    readonly value: FeedItem | null | undefined
  }
  darkTheme?: {
    readonly value: boolean
  }
  metricsInitialDelay: number
  metricsSettledDelay: number
}

function hashFrameSource(value: string) {
  let hash = 2166136261
  for (let index = 0; index < value.length; index += 1) {
    hash ^= value.charCodeAt(index)
    hash = Math.imul(hash, 16777619)
  }
  return (hash >>> 0).toString(36)
}

export function useReaderDetailFrame(options: ReaderDetailFrameOptions) {
  const themeState = useThemeState()
  const isDark = computed(() => options.darkTheme?.value ?? themeState.dark.value)
  const previewSummary = computed(
    () =>
      plainPreviewText(
        options.item.value?.summary,
        options.item.value?.content_snippet,
        options.item.value?.content_text,
        options.item.value?.content_html,
      ) || '暂无摘要。',
  )
  const displayDate = computed(() => formatItemDate(options.item.value).text)
  const body = computed(() => detailItemBodyHTML(options.item.value))
  const frameId = computed(() => {
    const item = options.item.value
    return `detail-${hashFrameSource(
      [
        item?.id ?? '',
        item?.source_id ?? '',
        item?.url ?? '',
        item?.published_at ?? '',
        item?.fetched_at ?? '',
        body.value,
      ].join('\u001f'),
    )}`
  })
  const srcdoc = computed(() =>
    buildDetailDocument({
      body: body.value,
      dark: isDark.value,
      gestureBridge: {
        frameId: frameId.value,
        metricsInitialDelay: options.metricsInitialDelay,
        metricsSettledDelay: options.metricsSettledDelay,
      },
    }),
  )

  return {
    previewSummary,
    displayDate,
    frameId,
    srcdoc,
  }
}
