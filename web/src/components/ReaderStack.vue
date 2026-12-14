<script setup lang="ts">
import type { StyleValue } from 'vue'

withDefaults(
  defineProps<{
    sourceMounted?: boolean
    sourceVisible?: boolean
    sourceInteractive?: boolean
    sourceUnderDetail?: boolean
    sourceStyle?: StyleValue
    detailOpen?: boolean
    detailInteractive?: boolean
  }>(),
  {
    sourceMounted: false,
    sourceVisible: false,
    sourceInteractive: false,
    sourceUnderDetail: false,
    sourceStyle: undefined,
    detailOpen: false,
    detailInteractive: false,
  },
)
</script>

<template>
  <section
    v-if="sourceMounted"
    class="reader-overlay reader-overlay--source"
    :class="{
      'reader-overlay--under-detail': sourceUnderDetail,
      'reader-overlay--revealed': sourceVisible,
    }"
    :style="sourceStyle"
    :aria-hidden="!sourceInteractive"
    :inert="!sourceInteractive"
  >
    <slot name="source" />
  </section>

  <section
    v-if="detailOpen"
    class="reader-overlay reader-overlay--detail"
    :aria-hidden="!detailInteractive"
    :inert="!detailInteractive"
  >
    <slot name="detail" />
  </section>
</template>
