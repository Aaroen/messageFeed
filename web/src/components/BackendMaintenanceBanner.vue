<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'

import { backendMaintenanceState, checkBackendRecovery } from '@/api/client'

const dismissed = ref(false)
const retrying = ref(false)
let recoveryTimer: ReturnType<typeof window.setInterval> | null = null

function stopRecoveryTimer() {
  if (recoveryTimer !== null) {
    window.clearInterval(recoveryTimer)
    recoveryTimer = null
  }
}

watch(
  () => backendMaintenanceState.unavailable,
  (unavailable) => {
    if (unavailable) {
      dismissed.value = false
      if (recoveryTimer === null) {
        recoveryTimer = window.setInterval(() => {
          if (!retrying.value) {
            void checkBackendRecovery()
          }
        }, 8000)
      }
      return
    }
    stopRecoveryTimer()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  stopRecoveryTimer()
})

async function handleRetry() {
  if (retrying.value) {
    return
  }
  retrying.value = true
  try {
    const recovered = await checkBackendRecovery()
    if (recovered) {
      window.location.reload()
    }
  } finally {
    retrying.value = false
  }
}
</script>

<template>
  <div
    v-if="backendMaintenanceState.unavailable && !dismissed"
    class="mf-maintenance-banner"
    role="status"
    aria-live="polite"
  >
    <span class="mf-maintenance-banner__dot" aria-hidden="true" />
    <span class="mf-maintenance-banner__text">
      {{ backendMaintenanceState.message || '后端服务维护中，暂无法连接数据接口，请稍后重试' }}
    </span>
    <button
      type="button"
      class="mf-maintenance-banner__retry"
      :disabled="retrying"
      @click="handleRetry"
    >
      {{ retrying ? '检查中…' : '重试连接' }}
    </button>
    <button
      type="button"
      class="mf-maintenance-banner__close"
      aria-label="暂时收起维护提示"
      @click="dismissed = true"
    >
      ×
    </button>
  </div>
</template>

<style scoped>
.mf-maintenance-banner {
  position: fixed;
  top: 12px;
  left: 50%;
  transform: translateX(-50%);
  z-index: var(--mf-z-maintenance, 240);
  display: inline-flex;
  align-items: center;
  gap: 10px;
  max-width: calc(100vw - 32px);
  padding: 8px 14px;
  border-radius: 999px;
  border: 1px solid rgba(217, 119, 6, 0.35);
  background: rgba(254, 243, 199, 0.96);
  color: #92400e;
  font-size: 13px;
  line-height: 1.4;
  box-shadow: 0 8px 24px rgba(15, 23, 42, 0.14);
  backdrop-filter: blur(10px);
}

:global(.dark) .mf-maintenance-banner,
:global([data-theme='dark']) .mf-maintenance-banner {
  border-color: rgba(245, 158, 11, 0.4);
  background: rgba(69, 26, 3, 0.94);
  color: #fde68a;
}

.mf-maintenance-banner__dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #d97706;
  flex-shrink: 0;
}

.mf-maintenance-banner__text {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.mf-maintenance-banner__retry {
  border: 1px solid currentColor;
  background: transparent;
  color: inherit;
  font-size: 12px;
  padding: 2px 10px;
  border-radius: 999px;
  cursor: pointer;
  flex-shrink: 0;
}

.mf-maintenance-banner__retry:disabled {
  opacity: 0.6;
  cursor: default;
}

.mf-maintenance-banner__close {
  border: none;
  background: transparent;
  color: inherit;
  font-size: 16px;
  line-height: 1;
  padding: 0 4px;
  cursor: pointer;
  opacity: 0.75;
}
</style>
