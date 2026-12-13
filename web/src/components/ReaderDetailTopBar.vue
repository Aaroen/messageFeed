<script setup lang="ts">
import { computed, inject } from 'vue'
import { ArrowLeft, ExternalLink } from '@lucide/vue'

const props = withDefaults(
  defineProps<{
    title?: string
    url?: string
    closeLabel?: string
    visible?: boolean
    titleVisible?: boolean
  }>(),
  {
    title: '',
    url: '',
    closeLabel: '返回',
    visible: true,
    titleVisible: false,
  },
)

const emit = defineEmits<{
  (event: 'close'): void
}>()

const titleShown = computed(() => props.visible && props.titleVisible && Boolean(props.title))
</script>

<template>
  <header
    class="reader-detail-chrome"
    :class="{ 'reader-detail-chrome--visible': visible, 'is-title-visible': titleShown }"
  >
    <button
      class="reader-glass-button reader-detail-chrome__back"
      type="button"
      :aria-label="closeLabel"
      :title="closeLabel"
      :tabindex="visible ? undefined : -1"
      :aria-hidden="visible ? undefined : 'true'"
      @pointerdown.stop
      @touchstart.stop
      @click="emit('close')"
    >
      <ArrowLeft aria-hidden="true" />
    </button>

    <div class="reader-detail-chrome__title" :aria-hidden="titleShown ? undefined : 'true'">
      <span>{{ title }}</span>
    </div>

    <a
      v-if="url"
      class="reader-glass-button reader-detail-chrome__origin"
      :href="url"
      target="_blank"
      rel="noreferrer"
      aria-label="阅读原文"
      title="阅读原文"
      :tabindex="visible ? undefined : -1"
    >
      <ExternalLink aria-hidden="true" />
    </a>
    <span v-else class="reader-detail-chrome__spacer" aria-hidden="true" />
  </header>
</template>
