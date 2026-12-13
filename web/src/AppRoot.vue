<script setup lang="ts">
import { computed, defineAsyncComponent, defineComponent, h, onErrorCaptured, ref } from 'vue'
import FluidLoader from './components/FluidLoader.vue'

const bootError = ref('')
const AppBootLoading = defineComponent({
  render() {
    return h('div', { class: 'app-shell app-shell--boot', role: 'status', 'aria-label': '正在加载' }, [
      h(FluidLoader, { size: 96 }),
    ])
  },
})
const AppBootError = defineComponent({
  props: {
    error: {
      type: Error,
      required: false,
      default: null,
    },
  },
  render() {
    const error = this.error as Error | null
    return h('div', { class: 'app-shell app-shell--boot app-shell--boot-error' }, [
      h('div', { class: 'app-boot-message-panel', role: 'alert' }, [
        h('div', { class: 'app-boot-title' }, '页面加载失败'),
        h('div', { class: 'app-boot-message' }, error?.message || '请刷新页面后重试。'),
        h(
          'button',
          {
            class: 'app-boot-button',
            type: 'button',
            onClick: () => window.location.reload(),
          },
          '刷新',
        ),
      ]),
    ])
  },
})
const AppShell = defineAsyncComponent({
  loader: () => import('./App.vue'),
  loadingComponent: AppBootLoading,
  errorComponent: AppBootError,
  delay: 120,
  timeout: 15000,
})
const bootErrorMessage = computed(() => bootError.value.trim())

function reloadPage() {
  window.location.reload()
}

onErrorCaptured((error) => {
  bootError.value = error instanceof Error ? error.message : String(error)
  return false
})
</script>

<template>
  <Suspense>
    <div v-if="bootErrorMessage" class="app-shell app-shell--boot app-shell--boot-error">
      <div class="app-boot-message-panel" role="alert">
        <div class="app-boot-title">页面运行异常</div>
        <div class="app-boot-message">{{ bootErrorMessage }}</div>
        <button class="app-boot-button" type="button" @click="reloadPage">刷新</button>
      </div>
    </div>
    <AppShell v-else />
    <template #fallback>
      <div class="app-shell app-shell--boot" role="status" aria-label="正在加载">
        <FluidLoader :size="96" />
      </div>
    </template>
  </Suspense>
</template>

<style>
.app-shell--boot {
  display: grid;
  place-items: center;
  min-height: var(--mf-viewport-height);
  padding: 24px;
  background:
    radial-gradient(circle at 50% 50%, color-mix(in oklab, var(--mf-text) 6%, transparent), transparent 42%),
    var(--mf-page);
}

.app-shell--boot-error {
  background: var(--mf-page);
}

.app-boot-message-panel {
  display: grid;
  justify-items: center;
  gap: 10px;
  width: min(340px, 100%);
  color: var(--mf-text);
  text-align: center;
}

.app-boot-title {
  font-size: 15px;
  font-weight: 600;
}

.app-boot-message {
  max-width: 100%;
  color: var(--mf-text-muted);
  font-size: 13px;
  line-height: 1.7;
  overflow-wrap: anywhere;
}

.app-boot-button {
  margin-top: 6px;
  height: 34px;
  padding: 0 18px;
  border: 1px solid var(--mf-border-strong);
  border-radius: 8px;
  background: transparent;
  color: var(--mf-text);
  font: inherit;
  cursor: pointer;
}

.app-boot-button:hover {
  background: var(--mf-surface-muted);
}
</style>
