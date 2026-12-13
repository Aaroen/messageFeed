<script setup lang="ts">
import { useId, type StyleValue } from 'vue'

const titleID = useId()

withDefaults(
  defineProps<{
    sourceName?: string
    sourceMeta?: string
    mainLayerStyle?: StyleValue
    mainHidden?: boolean
  }>(),
  {
    sourceName: '',
    sourceMeta: '',
    mainLayerStyle: undefined,
    mainHidden: false,
  },
)
</script>

<template>
  <div class="reader-source-capsule" :style="mainLayerStyle" :aria-hidden="mainHidden ? 'true' : undefined">
    <div class="reader-overlay__title">
      <button
        class="reader-source-name"
        type="button"
        :popovertarget="titleID"
        :tabindex="mainHidden ? -1 : undefined"
      >
        {{ sourceName }}
      </button>
      <small>{{ sourceMeta }}</small>
    </div>
  </div>
  <div :id="titleID" class="reader-source-name-popover" popover>{{ sourceName }}</div>
</template>
