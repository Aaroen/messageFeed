<script setup lang="ts">
import type { StyleValue } from 'vue'

withDefaults(
  defineProps<{
    phase?: string
    progress?: number
    rootStyle?: StyleValue
  }>(),
  {
    phase: 'visible',
    progress: 1,
    rootStyle: undefined,
  },
)
</script>

<template>
  <header
    class="app-header"
    :style="rootStyle"
    :data-chrome-phase="phase"
    :data-chrome-progress="progress.toFixed(3)"
  >
    <div class="app-header-progressive-blur" aria-hidden="true"><span></span><span></span><span></span><span></span></div>
    <slot />
  </header>
</template>
