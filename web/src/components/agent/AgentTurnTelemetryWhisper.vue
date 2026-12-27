<script setup lang="ts">
import { computed } from 'vue'
import type { AgentTurnUsageSummary } from '@/api/agent'

const props = defineProps<{
  summary?: AgentTurnUsageSummary | null
}>()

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
    <div class="mf-whisper">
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
    </div>
  </div>
</template>

<style scoped>
.mf-whisper-row {
  margin-top: 6px;
  display: flex;
  align-items: center;
}
.mf-whisper {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
  margin-left: -6px;
  padding: 2px 6px;
  color: var(--mf-text-muted);
  opacity: 0.56;
  font-size: 10.5px;
  line-height: 1.45;
  font-variant-numeric: tabular-nums;
}
.mf-whisper-dot {
  width: 5px;
  height: 5px;
  border-radius: 999px;
  flex: none;
}
.mf-whisper-dot.is-ok {
  background: var(--mf-success);
  opacity: 0.72;
}
.mf-whisper-dot.is-warn {
  background: var(--mf-warning);
  opacity: 0.85;
}
.mf-whisper-dot.is-danger {
  background: var(--mf-danger);
  opacity: 0.88;
}
.mf-whisper-sep {
  opacity: 0.42;
}
@media (max-width: 540px) {
  .mf-whisper-hide-sm {
    display: none;
  }
}
</style>
