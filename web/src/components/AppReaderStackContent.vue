<script setup lang="ts">
import type { StyleValue } from 'vue'

import type { FeedItem } from '@/api/feed'
import AppReaderDetailOutlet from '@/components/AppReaderDetailOutlet.vue'
import AppReaderSourceOutlet from '@/components/AppReaderSourceOutlet.vue'
import type { ChromePhase } from '@/composables/useChromeState'
import type { FeedSourceKind, ReaderSource } from '@/composables/useReaderSession'
import type { ItemStateKey } from '@/composables/useItemStateActions'
import ReaderStack from '@/components/ReaderStack.vue'

type SourceNotice = {
  type: 'running' | 'success' | 'warning'
  message: string
}

withDefaults(
  defineProps<{
    sourceMounted?: boolean
    sourceVisible?: boolean
    sourceInteractive?: boolean
    sourceUnderDetail?: boolean
    sourceStyle?: StyleValue
    detailOpen?: boolean
    detailInteractive?: boolean
    detailStyle?: StyleValue
    sourceNotice?: SourceNotice | null
    topChromePhase?: ChromePhase
    topChromeProgress?: number
    topChromeContentCollapsed?: boolean
    sourceHeaderStyle?: StyleValue
    sourceChromeInteractive?: boolean
    sourceName?: string
    sourceMeta?: string
    sourceMainLayerStyle?: StyleValue
    sourcePullStatusStyle?: StyleValue
    sourcePullIconStyle?: StyleValue
    sourcePullActive?: boolean
    sourcePullRefreshing?: boolean
    pullStatusText?: string
    pullStatusMeta?: string
    sourceToggleActive?: boolean
    sourceToggleLabel?: string
    sourceToggleDisabled?: boolean
    readerSource?: ReaderSource | null
    sourceTimelineId?: number
    sourceScrollTop?: number
    feedHeaderHeight?: number
    morphingItemId?: number | null
    morphingHeightLockItemId?: number | null
    morphingItemHeight?: number | null
    feedItemPreviewProgress?: number
    sourceBackgroundRefresh?: boolean
    detailItem?: FeedItem | null
    detailDisplayDate?: string
    detailLoading?: boolean
    detailError?: string
    detailSrcdoc?: string
    detailFrameStyle?: StyleValue
    detailProgressVisible?: boolean
    detailReadingProgress?: number
    detailProgressStyle?: StyleValue
    detailProgressFillStyle?: StyleValue
    detailProgressThumbStyle?: StyleValue
    detailChromeVisible?: boolean
    detailCloseLabel?: string
    detailActionBusy?: ItemStateKey | ''
    detailActionError?: string
    detailScrimStyle?: StyleValue
    detailChromeStyle?: StyleValue
    detailActionStyle?: StyleValue
    detailRevealSettled?: boolean
  }>(),
  {
    sourceMounted: false,
    sourceVisible: false,
    sourceInteractive: false,
    sourceUnderDetail: false,
    sourceStyle: undefined,
    detailOpen: false,
    detailInteractive: false,
    detailStyle: undefined,
    sourceNotice: null,
    topChromePhase: 'visible',
    topChromeProgress: 1,
    topChromeContentCollapsed: false,
    sourceHeaderStyle: undefined,
    sourceChromeInteractive: true,
    sourceName: '',
    sourceMeta: '',
    sourceMainLayerStyle: undefined,
    sourcePullStatusStyle: undefined,
    sourcePullIconStyle: undefined,
    sourcePullActive: false,
    sourcePullRefreshing: false,
    pullStatusText: '',
    pullStatusMeta: '',
    sourceToggleActive: false,
    sourceToggleLabel: '',
    sourceToggleDisabled: false,
    readerSource: null,
    sourceTimelineId: 0,
    sourceScrollTop: 0,
    feedHeaderHeight: 56,
    morphingItemId: null,
    morphingHeightLockItemId: null,
    morphingItemHeight: null,
    feedItemPreviewProgress: 0,
    sourceBackgroundRefresh: false,
    detailItem: null,
    detailDisplayDate: '',
    detailLoading: false,
    detailError: '',
    detailSrcdoc: '',
    detailFrameStyle: undefined,
    detailProgressVisible: false,
    detailReadingProgress: 0,
    detailProgressStyle: undefined,
    detailProgressFillStyle: undefined,
    detailProgressThumbStyle: undefined,
    detailChromeVisible: false,
    detailCloseLabel: '返回',
    detailActionBusy: '',
    detailActionError: '',
    detailScrimStyle: undefined,
    detailChromeStyle: undefined,
    detailActionStyle: undefined,
    detailRevealSettled: true,
  },
)

const emit = defineEmits<{
  (event: 'source-content-ref', element: HTMLElement | null): void
  (event: 'source-content-scroll', value: Event): void
  (event: 'close-source'): void
  (event: 'toggle-source-subscription'): void
  (event: 'top-pull-start', startedWithVisibleChrome: boolean): void
  (event: 'top-pull-move', distance: number): void
  (event: 'top-pull-end', shouldRefresh: boolean): void
  (event: 'open-item', item: FeedItem, sourceKind: FeedSourceKind, originRect?: DOMRect): void
  (event: 'detail-content-ref', element: HTMLElement | null): void
  (event: 'detail-content-scroll', value: Event): void
  (event: 'detail-inline-source-ref', element: HTMLElement | null): void
  (event: 'detail-frame-ref', element: HTMLIFrameElement | null): void
  (event: 'detail-frame-load'): void
  (event: 'detail-progress-drag-start'): void
  (event: 'detail-progress-drag-end'): void
  (event: 'detail-progress-change', progress: number): void
  (event: 'detail-close'): void
  (event: 'detail-open-source'): void
  (event: 'detail-toggle-read'): void
  (event: 'detail-toggle-favorite'): void
  (event: 'detail-toggle-hidden'): void
}>()
</script>

<template>
  <ReaderStack
    :source-mounted="sourceMounted"
    :source-visible="sourceVisible"
    :source-interactive="sourceInteractive"
    :source-under-detail="sourceUnderDetail"
    :source-style="sourceStyle"
    :detail-open="detailOpen"
    :detail-interactive="detailInteractive"
  >
    <template #source>
      <AppReaderSourceOutlet
        :source-notice="sourceNotice"
        :top-chrome-phase="topChromePhase"
        :top-chrome-progress="topChromeProgress"
        :top-chrome-content-collapsed="topChromeContentCollapsed"
        :source-header-style="sourceHeaderStyle"
        :source-chrome-interactive="sourceChromeInteractive"
        :source-name="sourceName"
        :source-meta="sourceMeta"
        :source-main-layer-style="sourceMainLayerStyle"
        :source-pull-status-style="sourcePullStatusStyle"
        :source-pull-icon-style="sourcePullIconStyle"
        :source-pull-active="sourcePullActive"
        :source-pull-refreshing="sourcePullRefreshing"
        :pull-status-text="pullStatusText"
        :pull-status-meta="pullStatusMeta"
        :source-toggle-active="sourceToggleActive"
        :source-toggle-label="sourceToggleLabel"
        :source-toggle-disabled="sourceToggleDisabled"
        :reader-source="readerSource"
        :source-timeline-id="sourceTimelineId"
        :source-scroll-top="sourceScrollTop"
        :feed-header-height="feedHeaderHeight"
        :morphing-item-id="morphingItemId"
        :morphing-height-lock-item-id="morphingHeightLockItemId"
        :morphing-item-height="morphingItemHeight"
        :feed-item-preview-progress="feedItemPreviewProgress"
        :source-background-refresh="sourceBackgroundRefresh"
        @source-content-ref="(element) => emit('source-content-ref', element)"
        @source-content-scroll="(event) => emit('source-content-scroll', event)"
        @close-source="emit('close-source')"
        @toggle-source-subscription="emit('toggle-source-subscription')"
        @top-pull-start="(startedWithVisibleChrome) => emit('top-pull-start', startedWithVisibleChrome)"
        @top-pull-move="(distance) => emit('top-pull-move', distance)"
        @top-pull-end="(shouldRefresh) => emit('top-pull-end', shouldRefresh)"
        @open-item="(item, sourceKind, originRect) => emit('open-item', item, sourceKind, originRect)"
      />
    </template>

    <template #detail>
      <AppReaderDetailOutlet
        :detail-item="detailItem"
        :detail-display-date="detailDisplayDate"
        :detail-loading="detailLoading"
        :detail-error="detailError"
        :detail-srcdoc="detailSrcdoc"
        :detail-frame-style="detailFrameStyle"
        :detail-progress-visible="detailProgressVisible"
        :detail-reading-progress="detailReadingProgress"
        :detail-progress-style="detailProgressStyle"
        :detail-progress-fill-style="detailProgressFillStyle"
        :detail-progress-thumb-style="detailProgressThumbStyle"
        :detail-chrome-visible="detailChromeVisible"
        :detail-close-label="detailCloseLabel"
        :detail-action-busy="detailActionBusy"
        :detail-action-error="detailActionError"
        :detail-panel-style="detailStyle"
        :detail-scrim-style="detailScrimStyle"
        :detail-chrome-style="detailChromeStyle"
        :detail-action-style="detailActionStyle"
        :detail-reveal-settled="detailRevealSettled"
        @detail-content-ref="(element) => emit('detail-content-ref', element)"
        @detail-content-scroll="(event) => emit('detail-content-scroll', event)"
        @detail-inline-source-ref="(element) => emit('detail-inline-source-ref', element)"
        @detail-frame-ref="(element) => emit('detail-frame-ref', element)"
        @detail-frame-load="emit('detail-frame-load')"
        @detail-progress-drag-start="emit('detail-progress-drag-start')"
        @detail-progress-drag-end="emit('detail-progress-drag-end')"
        @detail-progress-change="(progress) => emit('detail-progress-change', progress)"
        @detail-close="emit('detail-close')"
        @detail-open-source="emit('detail-open-source')"
        @detail-toggle-read="emit('detail-toggle-read')"
        @detail-toggle-favorite="emit('detail-toggle-favorite')"
        @detail-toggle-hidden="emit('detail-toggle-hidden')"
      />
    </template>
  </ReaderStack>
</template>
