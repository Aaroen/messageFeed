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
    sourceInteractive?: boolean
    sourceUnderDetail?: boolean
    sourceStyle?: StyleValue
    sourceTitleRevealMounted?: boolean
    sourceTitleRevealStyle?: StyleValue
    sourceTitle?: string
    sourceMeta?: string
    sourceNameMorphMounted?: boolean
    sourceNameMorphStyle?: StyleValue
    sourceNameMorphText?: string
    detailOpen?: boolean
    detailInteractive?: boolean
    detailStyle?: StyleValue
    detailBackdropStyle?: StyleValue
    sourceNotice?: SourceNotice | null
    topChromePhase?: ChromePhase
    topChromeProgress?: number
    topChromeContentCollapsed?: boolean
    sourceHeaderStyle?: StyleValue
    sourceChromeInteractive?: boolean
    sourceName?: string
    sourceTitleTextStyle?: StyleValue
    sourceTitleLayerStyle?: StyleValue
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
    sourceContentStyle?: StyleValue
    readerSource?: ReaderSource | null
    sourceTimelineId?: number
    sourceScrollTop?: number
    feedHeaderHeight?: number
    morphingItemId?: number | null
    morphingHeightLockItemId?: number | null
    morphingItemHeight?: number | null
    feedItemPreviewProgress?: number
    sourceBackgroundRefresh?: boolean
    detailTransitionStyle?: StyleValue
    detailItem?: FeedItem | null
    detailMorphVisible?: boolean
    detailMorphTextStyle?: StyleValue
    detailMorphMetaStyle?: StyleValue
    detailMorphTitleStyle?: StyleValue
    detailMorphSummaryStyle?: StyleValue
    detailMorphSourceLabelStyle?: StyleValue
    detailDisplayDate?: string
    detailMorphSummaryVisible?: boolean
    detailPreviewSummary?: string
    detailContentStyle?: StyleValue
    detailInlineMetaStyle?: StyleValue
    detailFrameStyle?: StyleValue
    detailActionsStyle?: StyleValue
    detailLoading?: boolean
    detailError?: string
    detailSrcdoc?: string
    detailInlineSourceStyle?: StyleValue
    detailProgressVisible?: boolean
    detailReadingProgress?: number
    detailProgressStyle?: StyleValue
    detailProgressFillStyle?: StyleValue
    detailProgressThumbStyle?: StyleValue
    detailChromeVisible?: boolean
    detailCloseLabel?: string
    detailActionBusy?: ItemStateKey | ''
    detailActionError?: string
  }>(),
  {
    sourceMounted: false,
    sourceInteractive: false,
    sourceUnderDetail: false,
    sourceStyle: undefined,
    sourceTitleRevealMounted: false,
    sourceTitleRevealStyle: undefined,
    sourceTitle: '',
    sourceMeta: '',
    sourceNameMorphMounted: false,
    sourceNameMorphStyle: undefined,
    sourceNameMorphText: '',
    detailOpen: false,
    detailInteractive: false,
    detailStyle: undefined,
    detailBackdropStyle: undefined,
    sourceNotice: null,
    topChromePhase: 'visible',
    topChromeProgress: 1,
    topChromeContentCollapsed: false,
    sourceHeaderStyle: undefined,
    sourceChromeInteractive: true,
    sourceName: '',
    sourceTitleTextStyle: undefined,
    sourceTitleLayerStyle: undefined,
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
    sourceContentStyle: undefined,
    readerSource: null,
    sourceTimelineId: 0,
    sourceScrollTop: 0,
    feedHeaderHeight: 86,
    morphingItemId: null,
    morphingHeightLockItemId: null,
    morphingItemHeight: null,
    feedItemPreviewProgress: 0,
    sourceBackgroundRefresh: false,
    detailTransitionStyle: undefined,
    detailItem: null,
    detailMorphVisible: false,
    detailMorphTextStyle: undefined,
    detailMorphMetaStyle: undefined,
    detailMorphTitleStyle: undefined,
    detailMorphSummaryStyle: undefined,
    detailMorphSourceLabelStyle: undefined,
    detailDisplayDate: '',
    detailMorphSummaryVisible: false,
    detailPreviewSummary: '',
    detailContentStyle: undefined,
    detailInlineMetaStyle: undefined,
    detailFrameStyle: undefined,
    detailActionsStyle: undefined,
    detailLoading: false,
    detailError: '',
    detailSrcdoc: '',
    detailInlineSourceStyle: undefined,
    detailProgressVisible: false,
    detailReadingProgress: 0,
    detailProgressStyle: undefined,
    detailProgressFillStyle: undefined,
    detailProgressThumbStyle: undefined,
    detailChromeVisible: false,
    detailCloseLabel: '返回',
    detailActionBusy: '',
    detailActionError: '',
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
    :source-interactive="sourceInteractive"
    :source-under-detail="sourceUnderDetail"
    :source-style="sourceStyle"
    :source-title-reveal-mounted="sourceTitleRevealMounted"
    :source-title-reveal-style="sourceTitleRevealStyle"
    :source-title="sourceTitle"
    :source-meta="sourceMeta"
    :source-name-morph-mounted="sourceNameMorphMounted"
    :source-name-morph-style="sourceNameMorphStyle"
    :source-name-morph-text="sourceNameMorphText"
    :detail-open="detailOpen"
    :detail-interactive="detailInteractive"
    :detail-style="detailStyle"
    :detail-backdrop-style="detailBackdropStyle"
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
        :source-title-text-style="sourceTitleTextStyle"
        :source-title-layer-style="sourceTitleLayerStyle"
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
        :source-content-style="sourceContentStyle"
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
        :detail-transition-style="detailTransitionStyle"
        :detail-item="detailItem"
        :detail-morph-visible="detailMorphVisible"
        :detail-morph-text-style="detailMorphTextStyle"
        :detail-morph-meta-style="detailMorphMetaStyle"
        :detail-morph-title-style="detailMorphTitleStyle"
        :detail-morph-summary-style="detailMorphSummaryStyle"
        :detail-morph-source-label-style="detailMorphSourceLabelStyle"
        :detail-display-date="detailDisplayDate"
        :detail-morph-summary-visible="detailMorphSummaryVisible"
        :detail-preview-summary="detailPreviewSummary"
        :detail-content-style="detailContentStyle"
        :detail-inline-meta-style="detailInlineMetaStyle"
        :detail-frame-style="detailFrameStyle"
        :detail-actions-style="detailActionsStyle"
        :detail-loading="detailLoading"
        :detail-error="detailError"
        :detail-srcdoc="detailSrcdoc"
        :detail-inline-source-style="detailInlineSourceStyle"
        :detail-progress-visible="detailProgressVisible"
        :detail-reading-progress="detailReadingProgress"
        :detail-progress-style="detailProgressStyle"
        :detail-progress-fill-style="detailProgressFillStyle"
        :detail-progress-thumb-style="detailProgressThumbStyle"
        :detail-chrome-visible="detailChromeVisible"
        :detail-close-label="detailCloseLabel"
        :detail-action-busy="detailActionBusy"
        :detail-action-error="detailActionError"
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
