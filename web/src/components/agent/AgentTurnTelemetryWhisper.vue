<script setup lang="ts">
import { computed } from 'vue'
import { ChevronRight } from '@lucide/vue'
import type { AgentTurnUsageSummary } from '@/api/agent'

const props = defineProps<{
  summary?: AgentTurnUsageSummary | null
  active?: boolean
}>()

const emit = defineEmits<{ inspect: [] }>()

function fmtTokens(n: number) {
  if (!Number.isFinite(n) || n <= 0) return '0'
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(n >= 100_000 ? 0 : 1)}K`
  return String(Math.round(n))
}

function fmtSec(ms: number) {
  if (!Number.isFinite(ms) || ms <= 0) return '—'
  if (ms < 1000) return `${Math.round(ms)}ms`
  return `${(ms / 1000).toFixed(1)}s`
}

const dotClass = computed(() => {
  const pct = props.summary?.context_percent ?? 0
  if (pct < 60) return 'is-ok'
  if (pct < 85) return 'is-warn'
  return 'is-danger'
})

const cachePctText = computed(() => {
  const ratio = props.summary?.cache_hit_ratio ?? 0
  return `${Math.round(ratio * 100)}%`
})
</script>

<template>
  <div v-if="summary && (summary.peak_context_tokens > 0 || summary.total_ms > 0)" class="mf-whisper-row">
    <button
      type="button"
      class="mf-whisper-btn"
      :class="{ 'is-active': active }"
      title="点击查看本轮上下文窗口与耗时明细"
      @click="emit('inspect')"
    >
      <span class="mf-whisper-dot" :class="dotClass" aria-hidden="true" />
      <span v-if="summary.peak_context_tokens > 0">
        {{ fmtTokens(summary.peak_context_tokens) }} ({{ summary.context_percent.toFixed(1) }}%)
      </span>
      <template v-if="summary.total_cache_read_tokens > 0 || summary.peak_context_tokens > 0">
        <span class="mf-whisper-sep">·</span>
        <span>缓存 {{ cachePctText }}</span>
      </template>
      <template v-if="summary.ttft_ms > 0">
        <span class="mf-whisper-sep">·</span>
        <span>首字 {{ fmtSec(summary.ttft_ms) }}</span>
      </template>
      <template v-if="summary.tokens_per_sec > 0">
        <span class="mf-whisper-sep">·</span>
        <span>{{ Math.round(summary.tokens_per_sec) }} t/s</span>
      </template>
      <template v-if="summary.total_ms > 0">
        <span class="mf-whisper-sep mf-whisper-hide-sm">·</span>
        <span class="mf-whisper-hide-sm">{{ fmtSec(summary.total_ms) }}</span>
      </template>
      <ChevronRight class="mf-whisper-arrow" aria-hidden="true" />
    </button>
  </div>
</template>

<style scoped>
.mf-whisper-row {
  margin-top: 6px;
  display: flex;
  align-items: center;
}
.mf-whisper-btn {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
  margin-left: -6px;
  padding: 2px 6px;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--mf-text-muted);
  opacity: 0.56;
  font-size: 10.5px;
  line-height: 1.45;
  font-variant-numeric: tabular-nums;
  cursor: pointer;
  transition: opacity 140ms ease, background 140ms ease;
}
.mf-whisper-btn:hover,
.mf-whisper-btn.is-active {
  opacity: 0.94;
  background: color-mix(in oklab, var(--mf-text) 5%, transparent);
}
.mf-whisper-dot {
  width: 5px;
  height: 5px;
  border-radius: 999px;
  flex: none;
}
.mf-whisper-dot.is-ok {
  background: rgba(16, 185, 129, 0.65);
}
.mf-whisper-dot.is-warn {
  background: rgba(245, 158, 11, 0.78);
}
.mf-whisper-dot.is-danger {
  background: rgba(244, 63, 94, 0.85);
}
.mf-whisper-sep {
  opacity: 0.42;
}
.mf-whisper-arrow {
  width: 11px;
  height: 11px;
  opacity: 0;
  transition: opacity 140ms ease;
}
.mf-whisper-btn:hover .mf-whisper-arrow,
.mf-whisper-btn.is-active .mf-whisper-arrow {
  opacity: 0.72;
}
@media (max-width: 540px) {
  .mf-whisper-hide-sm {
    display: none;
  }
}
</style>
