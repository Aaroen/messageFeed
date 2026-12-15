<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { AlignLeft, Info, LayoutGrid, Minimize2, X, Zap } from '@lucide/vue'
import type {
  AgentContextBreakdownItem,
  AgentTurnUsageStep,
  AgentTurnUsageSummary,
} from '@/api/agent'

const props = defineProps<{
  summary?: AgentTurnUsageSummary | null
  steps: AgentTurnUsageStep[]
  loading?: boolean
  error?: string
  compact?: boolean
  modelLabel?: string
}>()

type CatKey = 'system' | 'tools' | 'skills' | 'results' | 'history'

const CATEGORIES: Record<CatKey, { label: string; color: string; bg: string; border: string }> = {
  system: { label: '系统提示词', color: 'var(--mf-chart-1)', bg: 'color-mix(in oklab, var(--mf-chart-1) 20%, transparent)', border: 'color-mix(in oklab, var(--mf-chart-1) 50%, transparent)' },
  tools: { label: '工具', color: 'var(--mf-chart-2)', bg: 'color-mix(in oklab, var(--mf-chart-2) 20%, transparent)', border: 'color-mix(in oklab, var(--mf-chart-2) 50%, transparent)' },
  skills: { label: '技能', color: 'var(--mf-chart-3)', bg: 'color-mix(in oklab, var(--mf-chart-3) 20%, transparent)', border: 'color-mix(in oklab, var(--mf-chart-3) 50%, transparent)' },
  results: { label: '工具结果', color: 'var(--mf-chart-4)', bg: 'color-mix(in oklab, var(--mf-chart-4) 20%, transparent)', border: 'color-mix(in oklab, var(--mf-chart-4) 50%, transparent)' },
  history: { label: '会话内容', color: 'var(--mf-chart-5)', bg: 'color-mix(in oklab, var(--mf-chart-5) 20%, transparent)', border: 'color-mix(in oklab, var(--mf-chart-5) 50%, transparent)' },
}

const categoryKeys: CatKey[] = ['system', 'tools', 'skills', 'results', 'history']

const selectedStepIdx = ref(0)
const viewMode = ref<'treemap' | 'bar'>('treemap')
const contentFilter = ref<'all' | CatKey>('all')
const showAllItems = ref(false)
const previewItem = ref<AgentContextBreakdownItem | null>(null)

watch(
  () => props.steps,
  (list) => {
    selectedStepIdx.value = list.length > 0 ? list.length - 1 : 0
    contentFilter.value = 'all'
    showAllItems.value = false
    previewItem.value = null
  },
  { immediate: true },
)

const activeStep = computed<AgentTurnUsageStep | null>(() => {
  if (!props.steps.length) return null
  return props.steps[Math.min(selectedStepIdx.value, props.steps.length - 1)] ?? props.steps[0] ?? null
})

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

const usedTokens = computed(() => activeStep.value?.context_tokens || props.summary?.peak_context_tokens || 0)
const contextWindow = computed(() => activeStep.value?.context_window || props.summary?.context_window || 128000)
const remainTokens = computed(() => Math.max(0, contextWindow.value - usedTokens.value))
const usedPct = computed(() => (contextWindow.value > 0 ? (usedTokens.value / contextWindow.value) * 100 : 0))
const remainPct = computed(() => Math.max(0, 100 - usedPct.value))
const estMoreTurns = computed(() => {
  if (usedTokens.value <= 0) return 0
  return Math.max(0, Math.floor(remainTokens.value / Math.max(usedTokens.value * 0.055, 400)))
})

const healthBadge = computed(() => {
  if (usedPct.value < 60) return { text: '健康', cls: 'is-ok' }
  if (usedPct.value < 85) return { text: '偏高', cls: 'is-warn' }
  return { text: '接近上限', cls: 'is-danger' }
})

const cacheRead = computed(() => activeStep.value?.cache_read_tokens ?? props.summary?.total_cache_read_tokens ?? 0)
const uncachedInput = computed(() => activeStep.value?.input_tokens ?? props.summary?.total_input_tokens ?? 0)
const cacheWrite = computed(() => activeStep.value?.cache_write_tokens ?? props.summary?.total_cache_write_tokens ?? 0)
const cacheRatePct = computed(() => {
  const denom = cacheRead.value + uncachedInput.value + cacheWrite.value
  if (denom > 0) return (cacheRead.value / denom) * 100
  return (activeStep.value?.cache_hit_ratio ?? props.summary?.cache_hit_ratio ?? 0) * 100
})

const timing = computed(() => {
  const totalMs = Math.max(activeStep.value?.total_ms ?? props.summary?.total_ms ?? 0, 1)
  const ttftMs = activeStep.value?.ttft_ms ?? props.summary?.ttft_ms ?? 0
  const ttctMs = activeStep.value?.ttct_ms ?? props.summary?.ttct_ms ?? ttftMs
  const thinkingMs = activeStep.value?.thinking_ms ?? props.summary?.thinking_ms ?? 0
  const toolMs = activeStep.value?.tool_ms ?? props.summary?.tool_ms ?? 0
  const genMs = Math.max(0, totalMs - ttftMs - thinkingMs - toolMs)
  const tps = activeStep.value?.tokens_per_sec ?? props.summary?.tokens_per_sec ?? 0
  const pWait = Math.min(100, (ttftMs / totalMs) * 100)
  const pThink = Math.min(100 - pWait, (thinkingMs / totalMs) * 100)
  const pTool = Math.min(100 - pWait - pThink, (toolMs / totalMs) * 100)
  const pGen = Math.max(0, 100 - pWait - pThink - pTool)
  return { totalMs, ttftMs, ttctMs, thinkingMs, toolMs, genMs, tps, pWait, pThink, pTool, pGen }
})

const breakdown = computed<AgentContextBreakdownItem[]>(() => activeStep.value?.context_breakdown ?? [])

const catTotals = computed<Record<CatKey, number>>(() => {
  const totals: Record<CatKey, number> = { system: 0, tools: 0, skills: 0, results: 0, history: 0 }
  for (const item of breakdown.value) {
    const key = item.category as CatKey
    if (key in totals) totals[key] += item.tokens
  }
  return totals
})

const filteredItems = computed(() => {
  const list = breakdown.value.filter((i) => contentFilter.value === 'all' || i.category === contentFilter.value)
  return [...list].sort((a, b) => b.tokens - a.tokens)
})

const maxItemTokens = computed(() => Math.max(...breakdown.value.map((i) => i.tokens), 1))
const displayLimit = computed(() => (showAllItems.value ? filteredItems.value.length : props.compact ? 6 : 8))
const visibleItems = computed(() => filteredItems.value.slice(0, displayLimit.value))

const treemapLayout = computed(() => {
  const fixed = breakdown.value.filter((i) => ['system', 'tools', 'skills'].includes(i.category)).sort((a, b) => b.tokens - a.tokens).slice(0, 4)
  const results = breakdown.value.filter((i) => i.category === 'results').sort((a, b) => b.tokens - a.tokens).slice(0, 4)
  const history = breakdown.value.filter((i) => i.category === 'history').sort((a, b) => b.tokens - a.tokens).slice(0, 4)
  const sum = (arr: AgentContextBreakdownItem[]) => arr.reduce((a, b) => a + b.tokens, 0)
  const fSum = sum(fixed)
  const rSum = sum(results)
  const hSum = sum(history)
  const total = Math.max(fSum + rSum + hSum, 1)
  const visualUsedWidth = Math.max(40, Math.min(82, usedPct.value * 1.15))
  const colFixedPct = fSum > 0 ? Math.max(20, (fSum / total) * 100) : 0
  const colResultsPct = rSum > 0 ? Math.max(24, (rSum / total) * 100) : 0
  const colHistoryPct = Math.max(16, 100 - colFixedPct - colResultsPct)
  return { fixed, results, history, fSum, rSum, hSum, visualUsedWidth, visualRemainWidth: 100 - visualUsedWidth, colFixedPct, colResultsPct, colHistoryPct }
})

function tileFlex(tokens: number, colSum: number) {
  if (colSum <= 0) return 25
  return Math.max(16, (tokens / colSum) * 100)
}

function toggleCategory(cat: 'all' | CatKey) {
  if (cat !== 'all' && contentFilter.value === cat) {
    contentFilter.value = 'all'
  } else {
    contentFilter.value = cat
  }
  showAllItems.value = false
}
</script>

<template>
  <div class="mf-inspector">
    <p v-if="loading" class="mf-insp-muted">正在读取上下文与耗时明细…</p>
    <p v-else-if="error" class="mf-insp-error" role="alert">{{ error }}</p>
    <p v-else-if="!summary && !steps.length" class="mf-insp-muted">当前轮次暂无上下文与耗时统计记录。</p>

    <template v-else>
      <!-- Timing Strip & Waterfall -->
      <section class="mf-timing-box" aria-label="耗时拆解">
        <div class="mf-timing-top">
          <div class="mf-timing-metrics">
            <span class="mf-metric-strong"><Zap class="mf-ico" aria-hidden="true" />用 {{ fmtSec(timing.totalMs) }} 完成</span>
            <span class="mf-sep">·</span>
            <span>{{ fmtTokens((activeStep?.input_tokens ?? summary?.total_input_tokens ?? 0) + (activeStep?.output_tokens ?? summary?.total_output_tokens ?? 0)) }} tok</span>
            <span class="mf-sep">·</span>
            <span><strong>{{ fmtSec(timing.ttftMs) }}</strong> 首字</span>
            <span class="mf-sep">·</span>
            <span><strong>{{ fmtSec(timing.ttctMs) }}</strong> 出正文</span>
            <template v-if="timing.tps > 0">
              <span class="mf-sep">·</span>
              <span class="mf-metric-speed">{{ Math.round(timing.tps) }} tok/s</span>
            </template>
          </div>
          <span v-if="activeStep?.model || modelLabel" class="mf-model-tag">{{ activeStep?.model || modelLabel }}</span>
        </div>

        <div class="mf-waterfall-track" aria-hidden="true">
          <div class="mf-wf-wait" :style="{ width: `${timing.pWait}%` }" :title="`首字等待 TTFT: ${fmtSec(timing.ttftMs)}`" />
          <div class="mf-wf-think" :style="{ width: `${timing.pThink}%` }" :title="`思考阶段: ${fmtSec(timing.thinkingMs)}`" />
          <div class="mf-wf-tool" :style="{ width: `${timing.pTool}%` }" :title="`工具执行: ${fmtSec(timing.toolMs)}`" />
          <div class="mf-wf-gen" :style="{ width: `${timing.pGen}%` }" :title="`正文生成: ${fmtSec(timing.genMs)}`" />
        </div>
        <div class="mf-waterfall-legend">
          <span><i class="mf-dot wf-wait" />首字等待 {{ fmtSec(timing.ttftMs) }}</span>
          <span v-if="timing.thinkingMs > 0"><i class="mf-dot wf-think" />思考 {{ fmtSec(timing.thinkingMs) }}</span>
          <span v-if="timing.toolMs > 0"><i class="mf-dot wf-tool" />工具 {{ fmtSec(timing.toolMs) }}</span>
          <span><i class="mf-dot wf-gen" />正文生成 {{ fmtSec(timing.genMs) }}</span>
        </div>
      </section>

      <!-- Step Switcher -->
      <div v-if="steps.length > 1" class="mf-step-tabs" role="tablist" aria-label="执行步骤">
        <button
          v-for="(step, idx) in steps"
          :key="step.step_index"
          type="button"
          role="tab"
          :aria-selected="idx === selectedStepIdx"
          class="mf-step-tab"
          :class="{ active: idx === selectedStepIdx }"
          @click="selectedStepIdx = idx; showAllItems = false"
        >
          {{ step.label || `Step ${step.step_index}` }}
        </button>
      </div>

      <!-- Compaction Notice -->
      <div v-if="summary?.compaction && summary.compaction.tokens_before > 0" class="mf-compaction-note">
        <Minimize2 class="mf-ico" aria-hidden="true" />
        <span>
          本轮触发上下文压缩：<strong>{{ fmtTokens(summary.compaction.tokens_before) }}</strong> →
          <strong>{{ fmtTokens(summary.compaction.tokens_after) }}</strong>
        </span>
      </div>

      <!-- Context & Cache KPIs -->
      <div class="mf-kpi-pair">
        <div class="mf-kpi-block">
          <div class="mf-kpi-head">
            <span>已用上下文</span>
            <span class="mf-health-badge" :class="healthBadge.cls">{{ healthBadge.text }}</span>
          </div>
          <div class="mf-kpi-val">
            <strong>{{ fmtTokens(usedTokens) }}</strong>
            <small>/ {{ fmtTokens(contextWindow) }} token</small>
          </div>
          <div class="mf-kpi-sub">
            已用 {{ usedPct < 1 ? usedPct.toFixed(2) : usedPct.toFixed(1) }}% · 约还能容纳 {{ estMoreTurns }} 轮
          </div>
        </div>

        <div class="mf-kpi-block">
          <div class="mf-kpi-head">
            <span>提示词缓存</span>
            <small>{{ fmtTokens(cacheRead) }} 缓存 · {{ fmtTokens(uncachedInput) }} 新增</small>
          </div>
          <div class="mf-kpi-val">
            <strong :class="{ 'is-hit': cacheRatePct >= 70, 'is-mid': cacheRatePct >= 30 && cacheRatePct < 70 }">
              {{ cacheRatePct.toFixed(2) }}%
            </strong>
            <small>命中</small>
          </div>
          <div class="mf-cache-track">
            <div class="mf-cache-fill" :style="{ width: `${Math.min(100, cacheRatePct)}%` }" />
          </div>
          <div v-if="activeStep?.cache_miss_reason" class="mf-cache-miss">
            <Info class="mf-ico" aria-hidden="true" />
            <span>{{ activeStep.cache_miss_reason }}</span>
          </div>
        </div>
      </div>

      <!-- Treemap or Stacked Bar -->
      <div v-if="breakdown.length > 0 && viewMode === 'treemap'" class="mf-treemap">
        <div class="mf-tm-used" :style="{ width: `${treemapLayout.visualUsedWidth}%` }">
          <div v-if="treemapLayout.fixed.length" class="mf-tm-col" :style="{ width: `${treemapLayout.colFixedPct}%` }">
            <button
              v-for="item in treemapLayout.fixed"
              :key="item.id"
              type="button"
              class="mf-tm-tile"
              :class="{ active: contentFilter === item.category }"
              :style="{
                flex: `${tileFlex(item.tokens, treemapLayout.fSum)} 1 0%`,
                background: CATEGORIES[item.category as CatKey]?.bg,
                borderColor: CATEGORIES[item.category as CatKey]?.border,
              }"
              :title="`${item.name} · ${fmtTokens(item.tokens)} token`"
              @click="previewItem = item"
            >
              <span class="mf-tm-name" :style="{ color: CATEGORIES[item.category as CatKey]?.color }">{{ item.name }}</span>
              <span v-if="tileFlex(item.tokens, treemapLayout.fSum) >= 24" class="mf-tm-sub">{{ fmtTokens(item.tokens) }}</span>
            </button>
          </div>

          <div v-if="treemapLayout.results.length" class="mf-tm-col" :style="{ width: `${treemapLayout.colResultsPct}%` }">
            <button
              v-for="item in treemapLayout.results"
              :key="item.id"
              type="button"
              class="mf-tm-tile"
              :class="{ active: contentFilter === item.category }"
              :style="{
                flex: `${tileFlex(item.tokens, treemapLayout.rSum)} 1 0%`,
                background: CATEGORIES.results.bg,
                borderColor: CATEGORIES.results.border,
              }"
              :title="`${item.name} · ${fmtTokens(item.tokens)} token`"
              @click="previewItem = item"
            >
              <span class="mf-tm-name" :style="{ color: CATEGORIES.results.color }">{{ item.name }}</span>
              <span v-if="tileFlex(item.tokens, treemapLayout.rSum) >= 24" class="mf-tm-sub">
                {{ fmtTokens(item.tokens) }}{{ item.tag ? ` · ${item.tag}` : '' }}
              </span>
            </button>
          </div>

          <div v-if="treemapLayout.history.length" class="mf-tm-col" :style="{ width: `${treemapLayout.colHistoryPct}%` }">
            <button
              v-for="item in treemapLayout.history"
              :key="item.id"
              type="button"
              class="mf-tm-tile"
              :class="{ active: contentFilter === item.category }"
              :style="{
                flex: `${tileFlex(item.tokens, treemapLayout.hSum)} 1 0%`,
                background: CATEGORIES.history.bg,
                borderColor: CATEGORIES.history.border,
              }"
              :title="`${item.name} · ${fmtTokens(item.tokens)} token`"
              @click="previewItem = item"
            >
              <span class="mf-tm-name" :style="{ color: CATEGORIES.history.color }">{{ item.name }}</span>
              <span v-if="tileFlex(item.tokens, treemapLayout.hSum) >= 24" class="mf-tm-sub">{{ fmtTokens(item.tokens) }}</span>
            </button>
          </div>
        </div>

        <div class="mf-tm-remain" :style="{ width: `${treemapLayout.visualRemainWidth}%` }">
          <div>
            <div class="mf-tm-remain-title">剩余空间</div>
            <div class="mf-tm-remain-sub">{{ fmtTokens(remainTokens) }} · {{ remainPct.toFixed(0) }}%</div>
          </div>
          <div class="mf-tm-remain-hint">点击色块预览</div>
        </div>
      </div>

      <div v-else-if="breakdown.length > 0" class="mf-bar-view">
        <div class="mf-bar-track">
          <button
            v-for="key in categoryKeys"
            :key="key"
            v-show="catTotals[key] > 0"
            type="button"
            class="mf-bar-seg"
            :style="{ width: `${Math.max(2, (catTotals[key] / Math.max(usedTokens, 1)) * 100)}%`, background: CATEGORIES[key].color }"
            :title="`${CATEGORIES[key].label}: ${fmtTokens(catTotals[key])}`"
            @click="toggleCategory(key)"
          />
        </div>
      </div>

      <!-- Legend & View Toggle -->
      <div v-if="breakdown.length > 0" class="mf-legend-row">
        <div class="mf-legend-items">
          <button
            v-for="key in categoryKeys"
            :key="key"
            type="button"
            class="mf-legend-btn"
            :class="{ active: contentFilter === key }"
            @click="toggleCategory(key)"
          >
            <i class="mf-sq" :style="{ background: CATEGORIES[key].color }" />
            <span>{{ CATEGORIES[key].label }}</span>
            <strong>{{ fmtTokens(catTotals[key]) }}</strong>
          </button>
          <span class="mf-legend-static"><i class="mf-sq is-remain" />剩余 {{ fmtTokens(remainTokens) }}</span>
        </div>
        <div class="mf-mode-toggle">
          <button type="button" :class="{ active: viewMode === 'treemap' }" title="色块树图" @click="viewMode = 'treemap'">
            <LayoutGrid class="mf-ico" aria-hidden="true" />
          </button>
          <button type="button" :class="{ active: viewMode === 'bar' }" title="比例条形图" @click="viewMode = 'bar'">
            <AlignLeft class="mf-ico" aria-hidden="true" />
          </button>
        </div>
      </div>

      <!-- Content Breakdown List -->
      <section v-if="breakdown.length > 0" class="mf-content-list" aria-label="内容明细">
        <div class="mf-content-head">
          <h4>内容明细</h4>
          <div class="mf-filter-pills">
            <button type="button" :class="{ active: contentFilter === 'all' }" @click="toggleCategory('all')">全部</button>
            <button
              v-for="key in categoryKeys"
              :key="key"
              type="button"
              :class="{ active: contentFilter === key }"
              @click="toggleCategory(key)"
            >
              {{ CATEGORIES[key].label }}
            </button>
          </div>
        </div>

        <div class="mf-item-rows">
          <button
            v-for="item in visibleItems"
            :key="item.id"
            type="button"
            class="mf-item-row"
            @click="previewItem = item"
          >
            <span class="mf-item-left">
              <i class="mf-sq" :style="{ background: CATEGORIES[item.category as CatKey]?.color || 'var(--mf-text-muted)' }" />
              <span class="mf-item-name">{{ item.name }}</span>
            </span>
            <span class="mf-item-right">
              <span v-if="item.tag" class="mf-item-tag">{{ item.tag }}</span>
              <span class="mf-item-bar"><i :style="{ width: `${Math.max(4, (item.tokens / maxItemTokens) * 100)}%`, background: CATEGORIES[item.category as CatKey]?.color || 'var(--mf-text-muted)' }" /></span>
              <strong class="mf-item-tok">{{ fmtTokens(item.tokens) }}</strong>
            </span>
          </button>
        </div>

        <button
          v-if="filteredItems.length > displayLimit"
          type="button"
          class="mf-show-more"
          @click="showAllItems = true"
        >
          显示全部 {{ filteredItems.length }} 项
        </button>
        <button
          v-else-if="showAllItems && filteredItems.length > (compact ? 6 : 8)"
          type="button"
          class="mf-show-more"
          @click="showAllItems = false"
        >
          收起明细
        </button>
      </section>
    </template>

    <!-- Truncated Snippet Preview Modal -->
    <div v-if="previewItem" class="mf-preview-backdrop" @click.self="previewItem = null">
      <div class="mf-preview-modal" role="dialog" aria-label="上下文片段预览">
        <header class="mf-preview-head">
          <div class="mf-preview-title">
            <i class="mf-sq" :style="{ background: CATEGORIES[previewItem.category as CatKey]?.color || 'var(--mf-text-muted)' }" />
            <strong>{{ previewItem.name }}</strong>
            <span class="mf-item-tag">{{ CATEGORIES[previewItem.category as CatKey]?.label || previewItem.category }}</span>
          </div>
          <button type="button" class="mf-preview-close" aria-label="关闭预览" @click="previewItem = null">
            <X class="mf-ico" aria-hidden="true" />
          </button>
        </header>
        <div class="mf-preview-meta">
          <span>占用：<strong>{{ fmtTokens(previewItem.tokens) }} token</strong></span>
          <span>占比：<strong>{{ usedTokens > 0 ? ((previewItem.tokens / usedTokens) * 100).toFixed(1) : '0' }}%</strong></span>
          <span>条目数：<strong>{{ previewItem.count }}</strong></span>
        </div>
        <pre class="mf-preview-code">{{ previewItem.snippet || '（无文本预览）' }}</pre>
      </div>
    </div>
  </div>
</template>

<style scoped>
.mf-inspector { display: grid; gap: 14px; font-size: 12px; color: var(--mf-text); font-variant-numeric: tabular-nums; }
.mf-insp-muted { color: var(--mf-text-muted); margin: 0; padding: 12px 2px; }
.mf-insp-error { color: var(--mf-danger); margin: 0; padding: 8px 0; }
.mf-ico { width: 13px; height: 13px; flex: none; }
.mf-timing-box { background: var(--mf-surface-muted); border: 1px solid var(--mf-border); border-radius: 10px; padding: 11px 12px; display: grid; gap: 8px; }
.mf-timing-top { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 6px; }
.mf-timing-metrics { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.mf-metric-strong { display: inline-flex; align-items: center; gap: 4px; color: var(--mf-success); font-weight: 600; }
.mf-metric-speed { color: var(--mf-chart-sky); font-weight: 600; }
.mf-model-tag { font-family: ui-monospace, Consolas, monospace; font-size: 11px; color: var(--mf-text-muted); }
.mf-sep { color: var(--mf-text-muted); opacity: .45; }
.mf-waterfall-track { height: 7px; border-radius: 999px; overflow: hidden; display: flex; background: color-mix(in oklab, var(--mf-text) 10%, transparent); }
.mf-wf-wait { background: var(--mf-chart-indigo); }
.mf-wf-think { background: var(--mf-chart-violet); }
.mf-wf-tool { background: var(--mf-chart-amber); }
.mf-wf-gen { background: var(--mf-chart-emerald); }
.mf-waterfall-legend { display: flex; flex-wrap: wrap; gap: 10px; font-size: 11px; color: var(--mf-text-muted); }
.mf-waterfall-legend span { display: inline-flex; align-items: center; gap: 5px; }
.mf-dot { width: 7px; height: 7px; border-radius: 999px; display: inline-block; }
.wf-wait { background: var(--mf-chart-indigo); }
.wf-think { background: var(--mf-chart-violet); }
.wf-tool { background: var(--mf-chart-amber); }
.wf-gen { background: var(--mf-chart-emerald); }
.mf-step-tabs { display: flex; flex-wrap: wrap; gap: 6px; }
.mf-step-tab { border: 1px solid var(--mf-border); background: transparent; color: var(--mf-text-muted); border-radius: 6px; padding: 4px 9px; font-size: 11px; cursor: pointer; }
.mf-step-tab.active { border-color: var(--mf-success-border); background: var(--mf-success-bg); color: var(--mf-success); font-weight: 600; }
.mf-compaction-note { display: flex; align-items: center; gap: 6px; padding: 8px 10px; border-radius: 8px; background: color-mix(in oklab, var(--mf-chart-sky) 12%, transparent); border: 1px solid color-mix(in oklab, var(--mf-chart-sky) 30%, transparent); color: var(--mf-chart-sky); font-size: 11px; }
.mf-kpi-pair { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; align-items: end; }
.mf-kpi-head { display: flex; align-items: center; justify-content: space-between; gap: 6px; color: var(--mf-text-muted); font-size: 11px; }
.mf-health-badge { padding: 1px 6px; border-radius: 5px; font-size: 10px; border: 1px solid transparent; }
.mf-health-badge.is-ok { background: var(--mf-success-bg); color: var(--mf-success); border-color: var(--mf-success-border); }
.mf-health-badge.is-warn { background: var(--mf-warning-bg); color: var(--mf-warning); border-color: var(--mf-warning-border); }
.mf-health-badge.is-danger { background: var(--mf-danger-bg); color: var(--mf-danger); border-color: var(--mf-danger-border); }
.mf-kpi-val { display: flex; align-items: baseline; gap: 6px; margin-top: 3px; }
.mf-kpi-val strong { font-size: 21px; line-height: 1.2; font-weight: 700; }
.mf-kpi-val strong.is-hit { color: var(--mf-success); }
.mf-kpi-val strong.is-mid { color: var(--mf-warning); }
.mf-kpi-val small { font-size: 11px; color: var(--mf-text-muted); }
.mf-kpi-sub { font-size: 11px; color: var(--mf-text-muted); margin-top: 2px; }
.mf-cache-track { height: 6px; border-radius: 999px; background: color-mix(in oklab, var(--mf-text) 10%, transparent); overflow: hidden; margin-top: 6px; }
.mf-cache-fill { height: 100%; border-radius: 999px; background: var(--mf-success); }
.mf-cache-miss { display: flex; align-items: center; gap: 4px; margin-top: 5px; font-size: 11px; color: var(--mf-warning); }
.mf-treemap { height: 196px; border-radius: 10px; border: 1px solid var(--mf-border); background: var(--mf-surface-muted); padding: 7px; display: flex; gap: 6px; overflow: hidden; }
.mf-tm-used { display: flex; gap: 5px; height: 100%; min-width: 0; }
.mf-tm-col { display: flex; flex-direction: column; gap: 4px; height: 100%; min-width: 0; }
.mf-tm-tile { width: 100%; min-height: 22px; border: 1px solid transparent; border-radius: 6px; padding: 3px 6px; text-align: left; display: flex; flex-direction: column; justify-content: center; overflow: hidden; cursor: pointer; transition: filter 120ms ease; }
.mf-tm-tile:hover { filter: brightness(1.12); }
.mf-tm-tile.active { box-shadow: 0 0 0 1.5px var(--mf-text); }
.mf-tm-name { font-size: 11px; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; line-height: 1.25; }
.mf-tm-sub { font-size: 10px; color: var(--mf-text-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; line-height: 1.2; margin-top: 1px; }
.mf-tm-remain { height: 100%; min-width: 0; border-radius: 8px; border: 1px dashed var(--mf-border); padding: 8px; display: flex; flex-direction: column; justify-content: space-between; background-image: repeating-linear-gradient(-45deg, transparent, transparent 6px, color-mix(in oklab, var(--mf-text) 5%, transparent) 6px, color-mix(in oklab, var(--mf-text) 5%, transparent) 8px); }
.mf-tm-remain-title { font-size: 11px; font-weight: 500; color: var(--mf-text-muted); }
.mf-tm-remain-sub, .mf-tm-remain-hint { font-size: 10px; color: var(--mf-text-muted); opacity: .8; }
.mf-bar-track { height: 22px; border-radius: 8px; overflow: hidden; display: flex; border: 1px solid var(--mf-border); }
.mf-bar-seg { border: 0; padding: 0; cursor: pointer; opacity: .85; transition: opacity 120ms ease; }
.mf-bar-seg:hover { opacity: 1; }
.mf-legend-row { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; font-size: 11px; }
.mf-legend-items { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
.mf-legend-btn { border: 0; background: transparent; padding: 0; color: var(--mf-text-muted); display: inline-flex; align-items: center; gap: 5px; cursor: pointer; font-size: 11px; }
.mf-legend-btn.active { color: var(--mf-text); text-decoration: underline; }
.mf-legend-btn strong { color: var(--mf-text); font-weight: 600; }
.mf-legend-static { display: inline-flex; align-items: center; gap: 5px; color: var(--mf-text-muted); }
.mf-sq { width: 8px; height: 8px; border-radius: 2px; display: inline-block; flex: none; }
.mf-sq.is-remain { background: color-mix(in oklab, var(--mf-text) 25%, transparent); }
.mf-mode-toggle { display: inline-flex; gap: 2px; padding: 2px; border-radius: 6px; border: 1px solid var(--mf-border); }
.mf-mode-toggle button { border: 0; background: transparent; color: var(--mf-text-muted); padding: 3px 5px; border-radius: 4px; cursor: pointer; display: grid; place-items: center; }
.mf-mode-toggle button.active { background: var(--mf-success-bg); color: var(--mf-success); }
.mf-content-list { border-top: 1px solid var(--mf-border); padding-top: 10px; display: grid; gap: 8px; }
.mf-content-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 6px; }
.mf-content-head h4 { margin: 0; font-size: 12px; font-weight: 600; }
.mf-filter-pills { display: flex; flex-wrap: wrap; gap: 4px; }
.mf-filter-pills button { border: 0; background: transparent; color: var(--mf-text-muted); padding: 2px 7px; border-radius: 5px; font-size: 11px; cursor: pointer; }
.mf-filter-pills button.active { background: var(--mf-success-bg); color: var(--mf-success); font-weight: 600; }
.mf-item-rows { display: grid; gap: 3px; }
.mf-item-row { width: 100%; border: 0; background: transparent; color: inherit; padding: 5px 6px; border-radius: 6px; display: flex; align-items: center; justify-content: space-between; gap: 10px; cursor: pointer; text-align: left; }
.mf-item-row:hover { background: color-mix(in oklab, var(--mf-text) 5%, transparent); }
.mf-item-left { display: flex; align-items: center; gap: 7px; min-width: 0; }
.mf-item-name { font-family: ui-monospace, Consolas, monospace; font-size: 11.5px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.mf-item-right { display: flex; align-items: center; gap: 8px; flex: none; }
.mf-item-tag { font-size: 10px; padding: 1px 5px; border-radius: 4px; background: var(--mf-surface-muted); color: var(--mf-text-muted); }
.mf-item-bar { width: 58px; height: 5px; border-radius: 999px; background: color-mix(in oklab, var(--mf-text) 10%, transparent); overflow: hidden; display: block; }
.mf-item-bar i { display: block; height: 100%; border-radius: 999px; }
.mf-item-tok { width: 42px; text-align: right; font-size: 11.5px; }
.mf-show-more { border: 0; background: transparent; color: var(--mf-text-muted); font-size: 11px; text-align: left; padding: 2px 4px; cursor: pointer; }
.mf-show-more:hover { color: var(--mf-success); }
.mf-preview-backdrop { position: fixed; inset: 0; z-index: 80; background: rgb(0 0 0 / 55%); display: grid; place-items: center; padding: 16px; }
.mf-preview-modal { width: min(520px, 100%); background: var(--mf-surface); border: 1px solid var(--mf-border); border-radius: 12px; padding: 16px; display: grid; gap: 10px; box-shadow: var(--mf-panel-shadow); }
.mf-preview-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.mf-preview-title { display: flex; align-items: center; gap: 7px; min-width: 0; }
.mf-preview-close { border: 0; background: transparent; color: var(--mf-text-muted); cursor: pointer; padding: 4px; }
.mf-preview-meta { display: flex; flex-wrap: wrap; gap: 12px; font-size: 11px; color: var(--mf-text-muted); }
.mf-preview-code { margin: 0; padding: 10px 12px; border-radius: 8px; background: var(--mf-surface-muted); font-family: ui-monospace, Consolas, monospace; font-size: 11.5px; line-height: 1.6; white-space: pre-wrap; overflow-wrap: anywhere; max-height: 240px; overflow: auto; }
</style>
