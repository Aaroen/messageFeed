<script setup lang="ts">
import { computed, type ComponentPublicInstance, type StyleValue } from 'vue'

import type { FeedItem } from '@/api/feed'
import ReaderDetailActionBar from '@/components/ReaderDetailActionBar.vue'
import ReaderDetailContentInner from '@/components/ReaderDetailContentInner.vue'
import ReaderDetailMorphText from '@/components/ReaderDetailMorphText.vue'
import ReaderDetailProgress from '@/components/ReaderDetailProgress.vue'
import ReaderDetailTopBar from '@/components/ReaderDetailTopBar.vue'
import ReaderDetailTransitionSurface from '@/components/ReaderDetailTransitionSurface.vue'
import type { ItemStateKey } from '@/composables/useItemStateActions'
import { useReaderDetailTopBarState } from '@/composables/useReaderDetailTopBarState'

const props = withDefaults(
  defineProps<{
    transitionStyle?: StyleValue
    item?: FeedItem | null
    morphVisible?: boolean
    morphTextStyle?: StyleValue
    morphMetaStyle?: StyleValue
    morphTitleStyle?: StyleValue
    morphSummaryStyle?: StyleValue
    morphSourceLabelStyle?: StyleValue
    displayDate?: string
    morphSummaryVisible?: boolean
    previewSummary?: string
    contentStyle?: StyleValue
    inlineMetaStyle?: StyleValue
    frameStyle?: StyleValue
    actionsStyle?: StyleValue
    loading?: boolean
    error?: string
    srcdoc?: string
    inlineSourceStyle?: StyleValue
    progressVisible?: boolean
    readingProgress?: number
    progressStyle?: StyleValue
    progressFillStyle?: StyleValue
    progressThumbStyle?: StyleValue
    chromeVisible?: boolean
    closeLabel?: string
    actionBusy?: ItemStateKey | ''
    actionError?: string
  }>(),
  {
    transitionStyle: undefined,
    item: null,
    morphVisible: false,
    morphTextStyle: undefined,
    morphMetaStyle: undefined,
    morphTitleStyle: undefined,
    morphSummaryStyle: undefined,
    morphSourceLabelStyle: undefined,
    displayDate: '',
    morphSummaryVisible: false,
    previewSummary: '',
    contentStyle: undefined,
    inlineMetaStyle: undefined,
    frameStyle: undefined,
    actionsStyle: undefined,
    loading: false,
    error: '',
    srcdoc: '',
    inlineSourceStyle: undefined,
    progressVisible: false,
    readingProgress: 0,
    progressStyle: undefined,
    progressFillStyle: undefined,
    progressThumbStyle: undefined,
    chromeVisible: false,
    closeLabel: '返回',
    actionBusy: '',
    actionError: '',
  },
)

const emit = defineEmits<{
  (event: 'content-ref', element: HTMLElement | null): void
  (event: 'content-scroll', value: Event): void
  (event: 'inline-source-ref', element: HTMLElement | null): void
  (event: 'frame-ref', element: HTMLIFrameElement | null): void
  (event: 'frame-load'): void
  (event: 'progress-drag-start'): void
  (event: 'progress-drag-end'): void
  (event: 'progress-change', progress: number): void
  (event: 'close'): void
  (event: 'open-source'): void
  (event: 'toggle-read'): void
  (event: 'toggle-favorite'): void
  (event: 'toggle-hidden'): void
}>()

const { titleVisible, syncScrollTop } = useReaderDetailTopBarState({
  item: computed(() => props.item),
  chromeVisible: computed(() => props.chromeVisible),
})

function domElement(value: Element | ComponentPublicInstance | null) {
  return value instanceof HTMLElement ? value : null
}

function setContentRef(value: Element | ComponentPublicInstance | null) {
  emit('content-ref', domElement(value))
}

function handleContentScroll(event: Event) {
  const target = event.target
  if (target instanceof HTMLElement) {
    syncScrollTop(target.scrollTop)
  }
  emit('content-scroll', event)
}
</script>

<template>
  <ReaderDetailTopBar
    :title="item?.title || ''"
    :url="item?.url || ''"
    :close-label="closeLabel"
    :visible="chromeVisible"
    :title-visible="titleVisible"
    @close="emit('close')"
  />
  <ReaderDetailTransitionSurface
    :root-style="transitionStyle"
  >
    <ReaderDetailMorphText
      :item="item"
      :visible="morphVisible"
      :root-style="morphTextStyle"
      :meta-style="morphMetaStyle"
      :title-style="morphTitleStyle"
      :summary-style="morphSummaryStyle"
      :source-label-style="morphSourceLabelStyle"
      :display-date="displayDate"
      :summary-visible="morphSummaryVisible"
      :summary="previewSummary"
    />
    <div
      :ref="setContentRef"
      class="reader-overlay__content reader-detail"
      :style="contentStyle"
      @scroll.passive="handleContentScroll"
    >
      <ReaderDetailContentInner
        :item="item"
        :loading="loading"
        :error="error"
        :display-date="displayDate"
        :srcdoc="srcdoc"
        :inline-meta-style="inlineMetaStyle"
        :inline-source-style="inlineSourceStyle"
        :frame-style="frameStyle"
        @inline-source-ref="(element) => emit('inline-source-ref', element)"
        @frame-ref="(element) => emit('frame-ref', element)"
        @frame-load="emit('frame-load')"
        @open-source="emit('open-source')"
      />
    </div>
  </ReaderDetailTransitionSurface>
  <ReaderDetailActionBar
    v-if="chromeVisible"
    :item="item"
    :busy-key="actionBusy"
    :style="actionsStyle"
    @toggle-read="emit('toggle-read')"
    @toggle-favorite="emit('toggle-favorite')"
    @toggle-hidden="emit('toggle-hidden')"
  />
  <p
    v-if="actionError"
    class="reader-detail__action-alert"
    role="alert"
  >
    {{ actionError }}
  </p>
  <ReaderDetailProgress
    :visible="progressVisible"
    :progress="readingProgress"
    :root-style="progressStyle"
    :fill-style="progressFillStyle"
    :thumb-style="progressThumbStyle"
    @drag-start="emit('progress-drag-start')"
    @drag-end="emit('progress-drag-end')"
    @progress-change="(progress) => emit('progress-change', progress)"
  />
</template>
