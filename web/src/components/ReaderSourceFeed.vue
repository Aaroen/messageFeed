<script setup lang="ts">
import { computed, ref } from 'vue'

import type { FeedItem } from '@/api/feed'
import type { FeedSourceKind, ReaderSource } from '@/composables/useReaderSession'
import SubscriptionFeedView from '@/views/SubscriptionFeedView.vue'

withDefaults(
  defineProps<{
    readerSource?: ReaderSource | null
    sourceTimelineId?: number
    scrollTop?: number
    topChromeProgress?: number
    topChromeContentCollapsed?: boolean
    headerHeight?: number
    morphingItemId?: number | null
    morphingHeightLockItemId?: number | null
    morphingItemHeight?: number | null
    morphingPreviewProgress?: number
    backgroundRefresh?: boolean
  }>(),
  {
    readerSource: null,
    sourceTimelineId: 0,
    scrollTop: 0,
    topChromeProgress: 1,
    topChromeContentCollapsed: false,
    headerHeight: 86,
    morphingItemId: null,
    morphingHeightLockItemId: null,
    morphingItemHeight: null,
    morphingPreviewProgress: 0,
    backgroundRefresh: false,
  },
)

const emit = defineEmits<{
  'top-pull-start': [startedWithVisibleChrome: boolean]
  'top-pull-move': [distance: number]
  'top-pull-end': [shouldRefresh: boolean]
  'open-item': [item: FeedItem, sourceKind: FeedSourceKind, originRect?: DOMRect]
}>()

type SourceFeedViewExpose = {
  refreshSource?: () => void
  sourceRefreshing?: boolean
}

const viewRef = ref<SourceFeedViewExpose | null>(null)

defineExpose({
  refresh: () => viewRef.value?.refreshSource?.(),
  refreshing: computed(() => Boolean(viewRef.value?.sourceRefreshing)),
})
</script>

<template>
  <SubscriptionFeedView
    v-if="readerSource"
    ref="viewRef"
    mode="source"
    :source-kind="readerSource.kind"
    :source-id="readerSource.id"
    :source-timeline-id="sourceTimelineId"
    :active="true"
    :scroll-top="scrollTop"
    :top-chrome-progress="topChromeProgress"
    :top-chrome-content-collapsed="topChromeContentCollapsed"
    :header-height="headerHeight"
    :morphing-item-id="morphingItemId"
    :morphing-height-lock-item-id="morphingHeightLockItemId"
    :morphing-item-height="morphingItemHeight"
    :morphing-preview-progress="morphingPreviewProgress"
    :background-refresh="backgroundRefresh"
    @top-pull-start="(startedWithVisibleChrome) => emit('top-pull-start', startedWithVisibleChrome)"
    @top-pull-move="(distance) => emit('top-pull-move', distance)"
    @top-pull-end="(shouldRefresh) => emit('top-pull-end', shouldRefresh)"
    @open-item="(item, sourceKind, originRect) => emit('open-item', item, sourceKind, originRect)"
  />
</template>
