<script setup lang="ts">
import FluidLoader from '@/components/FluidLoader.vue'

withDefaults(defineProps<{ title?: string; subtitle?: string; compact?: boolean }>(), {
  title: '正在加载',
  subtitle: '',
  compact: false,
})
</script>

<template>
  <div class="agent-loading-state" :class="{ 'is-compact': compact }" role="status" aria-live="polite">
    <FluidLoader :size="compact ? 56 : 76" />
    <p class="agent-loading-title">{{ title }}</p>
    <p v-if="subtitle" class="agent-loading-subtitle">{{ subtitle }}</p>
  </div>
</template>

<style scoped>
.agent-loading-state {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 14px;
  min-height: min(55svh, 360px);
  padding: 32px 24px;
  text-align: center;
}

.agent-loading-state.is-compact {
  min-height: 220px;
  padding: 22px 20px;
}

.agent-loading-title {
  margin: 0;
  font-size: 14px;
  font-weight: 550;
  letter-spacing: .2px;
  color: var(--mf-text);
}

.agent-loading-subtitle {
  margin: 0;
  max-width: 320px;
  font-size: 12.5px;
  line-height: 1.7;
  color: var(--mf-text-muted);
}
</style>
