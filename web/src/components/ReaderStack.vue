<script setup lang="ts">
import type { StyleValue } from 'vue'

withDefaults(
  defineProps<{
    sourceMounted?: boolean
    sourceInteractive?: boolean
    sourceUnderDetail?: boolean
    sourceStyle?: StyleValue
    detailOpen?: boolean
    detailInteractive?: boolean
    detailStyle?: StyleValue
  }>(),
  {
    sourceMounted: false,
    sourceInteractive: false,
    sourceUnderDetail: false,
    sourceStyle: undefined,
    detailOpen: false,
    detailInteractive: false,
    detailStyle: undefined,
  },
)
</script>

<template>
  <section
    v-if="sourceMounted"
    class="reader-overlay reader-overlay--source"
    :class="{ 'reader-overlay--under-detail': sourceUnderDetail }"
    :style="sourceStyle"
    :aria-hidden="!sourceInteractive"
    :inert="!sourceInteractive"
  >
    <slot name="source" />
  </section>

  <section
    v-if="detailOpen"
    class="reader-overlay reader-overlay--detail"
    :style="detailStyle"
    :aria-hidden="!detailInteractive"
    :inert="!detailInteractive"
  >
    <slot name="detail" />
  </section>
</template>
