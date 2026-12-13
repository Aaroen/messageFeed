<script setup lang="ts">
import { computed, ref, type ComponentPublicInstance, type StyleValue } from 'vue'
import { ArrowLeft, RefreshCw } from '@lucide/vue'

import type { FeedItem } from '@/api/feed'
import type { ChromePhase } from '@/composables/useChromeState'
import type { FeedSourceKind, ReaderSource } from '@/composables/useReaderSession'
import RefreshStatusLayer from '@/components/RefreshStatusLayer.vue'
import ReaderSourceChromeContent from '@/components/ReaderSourceChromeContent.vue'
import ReaderSourceFeed from '@/components/ReaderSourceFeed.vue'
import ReaderSourceNotice from '@/components/ReaderSourceNotice.vue'

type SourceNotice = {
  type: 'running' | 'success' | 'warning'
  message: string
}

type SourceFeedExpose = {
  refresh?: () => void
  refreshing?: boolean
}

const props = withDefaults(
  defineProps<{
    notice?: SourceNotice | null
    topChromePhase?: ChromePhase
    topChromeProgress?: number
    topChromeContentCollapsed?: boolean
    headerStyle?: StyleValue
    chromeInteractive?: boolean
    sourceName?: string
    sourceMeta?: string
    titleTextStyle?: StyleValue
    titleLayerStyle?: StyleValue
    mainLayerStyle?: StyleValue
    pullStatusStyle?: StyleValue
    pullIconStyle?: StyleValue
    pullActive?: boolean
    pullRefreshing?: boolean
    pullStatusText?: string
    pullStatusMeta?: string
    toggleActive?: boolean
    toggleLabel?: string
    toggleDisabled?: boolean
    contentStyle?: StyleValue
    readerSource?: ReaderSource | null
    sourceTimelineId?: number
    scrollTop?: number
    headerHeight?: number
    morphingItemId?: number | null
    morphingHeightLockItemId?: number | null
    morphingItemHeight?: number | null
    morphingPreviewProgress?: number
    backgroundRefresh?: boolean
  }>(),
  {
    notice: null,
    topChromePhase: 'visible',
    topChromeProgress: 1,
    topChromeContentCollapsed: false,
    headerStyle: undefined,
    chromeInteractive: true,
    sourceName: '',
    sourceMeta: '',
    titleTextStyle: undefined,
    titleLayerStyle: undefined,
    mainLayerStyle: undefined,
    pullStatusStyle: undefined,
    pullIconStyle: undefined,
    pullActive: false,
    pullRefreshing: false,
    pullStatusText: '',
    pullStatusMeta: '',
    toggleActive: false,
    toggleLabel: '',
    toggleDisabled: false,
    contentStyle: undefined,
    readerSource: null,
    sourceTimelineId: 0,
    scrollTop: 0,
    headerHeight: 86,
    morphingItemId: null,
    morphingHeightLockItemId: null,
    morphingItemHeight: null,
    morphingPreviewProgress: 0,
    backgroundRefresh: false,
  },
)

const emit = defineEmits<{
  (event: 'content-ref', element: HTMLElement | null): void
  (event: 'content-scroll', value: Event): void
  (event: 'close-source'): void
  (event: 'toggle-subscription'): void
  (event: 'top-pull-start', startedWithVisibleChrome: boolean): void
  (event: 'top-pull-move', distance: number): void
  (event: 'top-pull-end', shouldRefresh: boolean): void
  (event: 'open-item', item: FeedItem, sourceKind: FeedSourceKind, originRect?: DOMRect): void
}>()

const sourceFeedRef = ref<SourceFeedExpose | null>(null)
const sourceRefreshing = computed(
  () => Boolean(props.readerSource) && Boolean(sourceFeedRef.value?.refreshing),
)
const refreshDisabled = computed(
  () => !props.chromeInteractive || props.backgroundRefresh || sourceRefreshing.value,
)
const mainHidden = computed(() => !props.chromeInteractive || props.pullActive)

function domElement(value: Element | ComponentPublicInstance | null) {
  return value instanceof HTMLElement ? value : null
}

function setContentRef(value: Element | ComponentPublicInstance | null) {
  emit('content-ref', domElement(value))
}

function refreshSource() {
  if (refreshDisabled.value) {
    return
  }
  sourceFeedRef.value?.refresh?.()
}
</script>

<template>
  <ReaderSourceNotice :notice="notice" />
  <header
    class="reader-source-bar"
    :style="headerStyle"
    :data-chrome-phase="topChromePhase"
    :data-chrome-progress="topChromeProgress.toFixed(3)"
  >
    <button
      class="reader-glass-button reader-source-bar__back"
      type="button"
      aria-label="返回"
      :aria-hidden="chromeInteractive ? undefined : 'true'"
      :tabindex="chromeInteractive ? undefined : -1"
      @pointerdown.stop
      @touchstart.stop
      @click="emit('close-source')"
    >
      <ArrowLeft aria-hidden="true" />
    </button>
    <ReaderSourceChromeContent
      :source-name="sourceName"
      :source-meta="sourceMeta"
      :title-text-style="titleTextStyle"
      :title-layer-style="titleLayerStyle"
      :main-layer-style="mainLayerStyle"
      :main-hidden="mainHidden"
    />
    <div class="reader-source-bar__actions" :style="mainLayerStyle" :aria-hidden="mainHidden ? 'true' : undefined">
      <button
        class="reader-glass-button reader-source-refresh"
        type="button"
        :aria-label="sourceRefreshing ? '正在刷新来源' : '刷新来源'"
        :title="sourceRefreshing ? '正在刷新来源' : '刷新来源'"
        :aria-busy="sourceRefreshing ? 'true' : undefined"
        :disabled="refreshDisabled"
        :tabindex="mainHidden ? -1 : undefined"
        @pointerdown.stop
        @touchstart.stop
        @click="refreshSource"
      >
        <RefreshCw :class="{ 'is-spinning': sourceRefreshing }" aria-hidden="true" />
      </button>
      <button
        class="sources-button reader-source-toggle"
        :class="{ 'sources-button--active': toggleActive }"
        type="button"
        :disabled="toggleDisabled"
        :tabindex="mainHidden ? -1 : undefined"
        @pointerdown.stop
        @touchstart.stop
        @click="emit('toggle-subscription')"
      >
        {{ toggleLabel }}
      </button>
    </div>
    <RefreshStatusLayer
      root-class="reader-source-refresh-layer"
      :hidden="!chromeInteractive || !pullActive"
      :root-style="pullStatusStyle"
      :refreshing="pullRefreshing"
      :icon-style="pullIconStyle"
      :title="pullStatusText"
      :meta="pullStatusMeta"
    />
  </header>
  <div
    :ref="setContentRef"
    class="reader-overlay__content reader-overlay__content--source"
    :style="contentStyle"
    @scroll.passive="(event) => emit('content-scroll', event)"
  >
    <ReaderSourceFeed
      ref="sourceFeedRef"
      :reader-source="readerSource"
      :source-timeline-id="sourceTimelineId"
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
  </div>
</template>
