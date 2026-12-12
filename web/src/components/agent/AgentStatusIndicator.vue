<script setup lang="ts">
withDefaults(defineProps<{ label: string; variant?: 'dots' | 'pulse' }>(), { variant: 'dots' })
</script>

<template>
  <span class="agent-status-indicator" :class="`is-${variant}`" role="status" :aria-label="label" :title="label">
    <template v-if="variant === 'dots'">
      <span class="agent-status-dot" />
      <span class="agent-status-dot" />
      <span class="agent-status-dot" />
    </template>
    <span v-else class="agent-status-pulse" />
  </span>
</template>

<style scoped>
.agent-status-indicator { display: inline-flex; align-items: center; gap: 3px; height: 14px; color: var(--mf-text-muted); vertical-align: middle; }
.agent-status-dot { width: 5px; height: 5px; border-radius: 50%; background: currentColor; animation: agent-status-wave 1.25s ease-in-out infinite; }
.agent-status-dot:nth-child(2) { animation-delay: .16s; }
.agent-status-dot:nth-child(3) { animation-delay: .32s; }
.agent-status-pulse { width: 9px; height: 9px; border-radius: 50%; background: currentColor; animation: agent-status-pulse 1.45s ease-in-out infinite; }
@keyframes agent-status-wave {
  0%, 60%, 100% { transform: translateY(0); opacity: .4; }
  30% { transform: translateY(-4px); opacity: 1; }
}
@keyframes agent-status-pulse {
  0%, 100% { transform: scale(.7); opacity: .45; }
  50% { transform: scale(1); opacity: 1; }
}
@media (prefers-reduced-motion: reduce) {
  .agent-status-dot, .agent-status-pulse { animation: none; }
  .agent-status-dot { opacity: .7; }
  .agent-status-pulse { opacity: .8; }
}
</style>
