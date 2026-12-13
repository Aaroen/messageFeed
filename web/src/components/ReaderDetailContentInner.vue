<script setup lang="ts">
import AppAlert from '@/components/AppAlert.vue'
import FluidLoader from '@/components/FluidLoader.vue'
import { inject, type ComponentPublicInstance, type StyleValue } from 'vue'
import { useRouter } from 'vue-router'
import { Sparkles } from '@lucide/vue'
import { appAskAgentKey } from '@/composables/useAppNavigationActions'

import type { FeedItem } from '@/api/feed'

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
    actionsStyle?: StyleValue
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
    actionsStyle: undefined,
  },
)

const router = useRouter()
const appAskAgent = inject(appAskAgentKey, undefined)

function askAgent(itemID: number) {
  if (appAskAgent) {
    appAskAgent(itemID)
    return
  }
  void router.push({ name: 'agent', query: { feed_item: String(itemID) } })
}

const emit = defineEmits<{
  (event: 'inline-source-ref', element: HTMLElement | null): void
  (event: 'frame-ref', element: HTMLIFrameElement | null): void
  (event: 'frame-load'): void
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
      <span
        :ref="setInlineSourceRef"
        class="reader-detail__inline-source"
        :style="inlineSourceStyle"
      >
        {{ item.source_name || '未知来源' }}
      </span>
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
    <div class="reader-detail__actions" :style="actionsStyle">
      <button class="reader-detail__ask-button" type="button" @click="askAgent(item.id)"><Sparkles aria-hidden="true" />问助理</button>
      <a :href="item.url" target="_blank" rel="noreferrer">阅读原文</a>
    </div>
  </section>
  <section v-else class="empty-surface">
    <FluidLoader v-if="loading" :size="68" />
    <template v-else>
      <div class="empty-surface__mark">读</div>
      <h2>暂无条目内容</h2>
    </template>
  </section>
</template>
