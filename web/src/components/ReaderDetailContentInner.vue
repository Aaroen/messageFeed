<script setup lang="ts">
import { type ComponentPublicInstance, type StyleValue } from 'vue'
import { ChevronRight } from '@lucide/vue'

import type { FeedItem } from '@/api/feed'
import AppAlert from '@/components/AppAlert.vue'
import FluidLoader from '@/components/FluidLoader.vue'

withDefaults(
  defineProps<{
    item?: FeedItem | null
    loading?: boolean
    error?: string
    displayDate?: string
    srcdoc?: string
    inlineMetaStyle?: StyleValue
    inlineSourceStyle?: StyleValue
    frameStyle?: StyleValue
  }>(),
  {
    item: null,
    loading: false,
    error: '',
    displayDate: '',
    srcdoc: '',
    inlineMetaStyle: undefined,
    inlineSourceStyle: undefined,
    frameStyle: undefined,
  },
)

const emit = defineEmits<{
  (event: 'inline-source-ref', element: HTMLElement | null): void
  (event: 'frame-ref', element: HTMLIFrameElement | null): void
  (event: 'frame-load'): void
  (event: 'open-source'): void
}>()

function domElement(value: Element | ComponentPublicInstance | null) {
  return value instanceof HTMLElement ? value : null
}

function setInlineSourceRef(value: Element | ComponentPublicInstance | null) {
  emit('inline-source-ref', domElement(value))
}

function setFrameRef(value: Element | ComponentPublicInstance | null) {
  const element = domElement(value)
  emit('frame-ref', element instanceof HTMLIFrameElement ? element : null)
}
</script>

<template>
  <AppAlert v-if="error" type="warning" show-icon :content="error" />
  <section v-if="item" class="reader-detail__surface">
    <div class="reader-detail__inline-meta" :style="inlineMetaStyle">
      <button
        :ref="setInlineSourceRef"
        class="reader-detail__inline-source"
        :style="inlineSourceStyle"
        type="button"
        :title="`查看来源：${item.source_name || '未知来源'}`"
        @pointerdown.stop
        @touchstart.stop
        @click="emit('open-source')"
      >
        <span>{{ item.source_name || '未知来源' }}</span>
        <ChevronRight aria-hidden="true" />
      </button>
      <span>{{ displayDate }}</span>
    </div>
    <iframe
      :ref="setFrameRef"
      class="reader-detail__frame"
      :style="frameStyle"
      title="条目正文"
      sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"
      :srcdoc="srcdoc"
      @load="emit('frame-load')"
    />
  </section>
  <section v-else class="empty-surface">
    <FluidLoader v-if="loading" :size="68" />
    <template v-else>
      <div class="empty-surface__mark">读</div>
      <h2>暂无条目内容</h2>
    </template>
  </section>
</template>
