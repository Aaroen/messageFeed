<script setup lang="ts">
import { computed, type ComponentPublicInstance, type StyleValue } from 'vue'

import type { FeedItem } from '@/api/feed'
import ReaderDetailActionBar from '@/components/ReaderDetailActionBar.vue'
import ReaderDetailContentInner from '@/components/ReaderDetailContentInner.vue'
import ReaderDetailProgress from '@/components/ReaderDetailProgress.vue'
import ReaderDetailTopBar from '@/components/ReaderDetailTopBar.vue'
import type { ItemStateKey } from '@/composables/useItemStateActions'
import { useReaderDetailTopBarState } from '@/composables/useReaderDetailTopBarState'

const props = withDefaults(
  defineProps<{
    item?: FeedItem | null
    displayDate?: string
    frameStyle?: StyleValue
    loading?: boolean
    error?: string
    srcdoc?: string
    progressVisible?: boolean
    readingProgress?: number
    progressStyle?: StyleValue
    progressFillStyle?: StyleValue
    progressThumbStyle?: StyleValue
    chromeVisible?: boolean
    closeLabel?: string
    actionBusy?: ItemStateKey | ''
    actionError?: string
    panelStyle?: StyleValue
    scrimStyle?: StyleValue
    chromeStyle?: StyleValue
    actionStyle?: StyleValue
    revealSettled?: boolean
  }>(),
  {
    item: null,
    displayDate: '',
    frameStyle: undefined,
    loading: false,
    error: '',
    srcdoc: '',
    progressVisible: false,
    readingProgress: 0,
    progressStyle: undefined,
    progressFillStyle: undefined,
    progressThumbStyle: undefined,
    chromeVisible: false,
    closeLabel: '返回',
    actionBusy: '',
    actionError: '',
    panelStyle: undefined,
    scrimStyle: undefined,
    chromeStyle: undefined,
    actionStyle: undefined,
    revealSettled: true,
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
  <div class="reader-detail-scrim" :style="scrimStyle" aria-hidden="true" />
  <div
    class="reader-overlay__panel"
    :class="{ 'reader-overlay__panel--revealing': !revealSettled }"
    :style="panelStyle"
  >
    <ReaderDetailTopBar
      :title="item?.title || ''"
      :url="item?.url || ''"
      :close-label="closeLabel"
      :visible="chromeVisible"
      :title-visible="titleVisible"
      :style="chromeStyle"
      @close="emit('close')"
    />
    <div
      :ref="setContentRef"
      class="reader-overlay__content reader-detail"
      @scroll.passive="handleContentScroll"
    >
      <ReaderDetailContentInner
        :item="item"
        :loading="loading"
        :error="error"
        :display-date="displayDate"
        :srcdoc="srcdoc"
        :frame-style="frameStyle"
        @inline-source-ref="(element) => emit('inline-source-ref', element)"
        @frame-ref="(element) => emit('frame-ref', element)"
        @frame-load="emit('frame-load')"
        @open-source="emit('open-source')"
      />
    </div>
    <ReaderDetailActionBar
      v-if="chromeVisible"
      :item="item"
      :busy-key="actionBusy"
      :style="actionStyle"
      @toggle-read="emit('toggle-read')"
      @toggle-favorite="emit('toggle-favorite')"
      @toggle-hidden="emit('toggle-hidden')"
    />
  </div>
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
