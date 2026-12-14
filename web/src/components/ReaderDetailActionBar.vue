<script setup lang="ts">
import { ExternalLink } from '@lucide/vue'

import type { FeedItem } from '@/api/feed'
import ActionBar from '@/components/ActionBar.vue'
import type { ItemStateKey } from '@/composables/useItemStateActions'

withDefaults(
  defineProps<{
    item?: FeedItem | null
    busyKey?: ItemStateKey | ''
    floating?: boolean
  }>(),
  {
    item: null,
    busyKey: '',
    floating: true,
  },
)

const emit = defineEmits<{
  (event: 'toggle-read'): void
  (event: 'toggle-favorite'): void
  (event: 'toggle-hidden'): void
}>()
</script>

<template>
  <div
    class="reader-detail-action-bar"
    :class="{ 'reader-detail-action-bar--floating': floating }"
  >
    <ActionBar
      :is-read="item?.is_read ?? false"
      :is-favorite="item?.is_favorite ?? false"
      :is-hidden="item?.is_hidden ?? false"
      :busy-key="busyKey"
      compact
      @toggle-read="emit('toggle-read')"
      @toggle-favorite="emit('toggle-favorite')"
      @toggle-hidden="emit('toggle-hidden')"
    />
    <a
      v-if="item?.url"
      class="reader-detail-action-bar__origin"
      :href="item.url"
      target="_blank"
      rel="noreferrer"
      aria-label="阅读原文"
      title="阅读原文"
    >
      <ExternalLink aria-hidden="true" />
      <span>阅读原文</span>
    </a>
  </div>
</template>
