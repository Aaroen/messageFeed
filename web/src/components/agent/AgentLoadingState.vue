<script setup lang="ts">
withDefaults(defineProps<{ title?: string; subtitle?: string; compact?: boolean }>(), {
  title: '正在加载',
  subtitle: '',
  compact: false,
})
</script>

<template>
  <div class="agent-loading-state" :class="{ 'is-compact': compact }" role="status" aria-live="polite">
    <span class="agent-loading-rings" aria-hidden="true">
      <span></span>
      <span></span>
      <span></span>
    </span>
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

.agent-loading-rings {
  position: relative;
  width: 46px;
  height: 46px;
  flex: none;
}

.agent-loading-rings span {
  position: absolute;
  border-radius: 50%;
}

.agent-loading-rings span:nth-child(1) {
  inset: 0;
  border: 2px solid color-mix(in oklab, var(--mf-border) 70%, transparent);
  border-top-color: var(--mf-primary);
  animation: agent-loading-spin 1.15s linear infinite;
}

.agent-loading-rings span:nth-child(2) {
  inset: 8px;
  border: 2px solid color-mix(in oklab, var(--mf-border) 55%, transparent);
  border-bottom-color: var(--mf-aqua, var(--mf-primary));
  animation: agent-loading-spin 1.7s linear infinite reverse;
}

.agent-loading-rings span:nth-child(3) {
  inset: 18px;
  background: color-mix(in oklab, var(--mf-primary) 34%, transparent);
  animation: agent-loading-breathe 1.8s ease-in-out infinite;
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

@keyframes agent-loading-spin {
  to { transform: rotate(360deg); }
}

@keyframes agent-loading-breathe {
  0%, 100% { opacity: .35; transform: scale(.82); }
  50% { opacity: .95; transform: scale(1); }
}

@media (prefers-reduced-motion: reduce) {
  .agent-loading-rings span:nth-child(1),
  .agent-loading-rings span:nth-child(2),
  .agent-loading-rings span:nth-child(3) {
    animation: none;
  }
  .agent-loading-rings span:nth-child(3) { opacity: .8; }
}
</style>
