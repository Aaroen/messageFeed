<script setup lang="ts">
import { computed } from 'vue'
import { AlertCircle, CheckCircle2, Info, XCircle } from '@lucide/vue'

const props = withDefaults(defineProps<{
  type?: 'warning' | 'error' | 'info' | 'success'
  content?: string
  showIcon?: boolean
}>(), {
  type: 'info',
  content: '',
  showIcon: true,
})

const iconComponent = computed(() => {
  if (props.type === 'success') return CheckCircle2
  if (props.type === 'error') return XCircle
  if (props.type === 'warning') return AlertCircle
  return Info
})
</script>

<template>
  <div class="mf-alert" :class="`mf-alert--${type}`" role="alert">
    <component :is="iconComponent" v-if="showIcon" class="mf-alert__icon" aria-hidden="true" />
    <div class="mf-alert__content">
      <slot>{{ content }}</slot>
    </div>
  </div>
</template>

<style scoped>
.mf-alert {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 14px;
  border-radius: 10px;
  border: 1px solid var(--mf-border);
  background: var(--mf-surface-muted);
  color: var(--mf-text);
  font-size: 13px;
  line-height: 1.55;
}
.mf-alert--warning {
  background: var(--mf-warning-bg);
  border-color: var(--mf-warning-border);
  color: var(--mf-warning);
}
.mf-alert--error {
  background: var(--mf-danger-bg);
  border-color: var(--mf-danger-border);
  color: var(--mf-danger);
}
.mf-alert--success {
  background: var(--mf-success-bg);
  border-color: var(--mf-success-border);
  color: var(--mf-success);
}
.mf-alert--info {
  background: var(--mf-accent-soft);
  border-color: var(--mf-accent-border);
  color: var(--mf-primary-strong);
}
.mf-alert__icon {
  width: 16px;
  height: 16px;
  margin-top: 2px;
  flex: none;
}
.mf-alert__content {
  min-width: 0;
  flex: 1;
  overflow-wrap: anywhere;
}
</style>
