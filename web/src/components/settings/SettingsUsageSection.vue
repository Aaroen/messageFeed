<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  getAgentTurnUsage,
  getAgentUsageStats,
  type AgentTurnUsageDetail,
  type AgentUsageStats,
} from '@/api/agent'
import { formatAPIError } from '@/api/client'
import AgentContextInspector from '@/components/agent/AgentContextInspector.vue'

const emit = defineEmits<{ error: [message: string] }>()

const range = ref<'24h' | '7d' | '30d'>('7d')
const modelFilter = ref('all')
const chartMode = ref<'context' | 'latency'>('context')
const loading = ref(false)
const stats = ref<AgentUsageStats | null>(null)
const selectedTurnID = ref<number>(0)
const turnDetail = ref<AgentTurnUsageDetail | null>(null)
const detailLoading = ref(false)
const detailError = ref('')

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

function fmtShortTime(iso: string) {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return `${String(d.getMonth() + 1).padStart(2, '0')}/${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

async function selectTurn(turnID: number) {
  selectedTurnID.value = turnID
  turnDetail.value = null
  detailError.value = ''
  if (!turnID) return
  detailLoading.value = true
  try {
    turnDetail.value = await getAgentTurnUsage(turnID)
  } catch (cause) {
    detailError.value = formatAPIError(cause)
  } finally {
    detailLoading.value = false
  }
}

async function refresh() {
  loading.value = true
  emit('error', '')
  try {
    const res = await getAgentUsageStats({ range: range.value, model: modelFilter.value })
    stats.value = res
    const firstTurnID = res.recent_turns[0]?.turn_id ?? 0
    if (firstTurnID && (!selectedTurnID.value || !res.recent_turns.some((t) => t.turn_id === selectedTurnID.value))) {
      await selectTurn(firstTurnID)
    } else if (!firstTurnID) {
      selectedTurnID.value = 0
      turnDetail.value = null
    }
  } catch (cause) {
    emit('error', formatAPIError(cause))
  } finally {
    loading.value = false
  }
}

watch([range, modelFilter], () => {
  void refresh()
})

const chartPoints = computed(() => {
  const turns = [...(stats.value?.recent_turns ?? [])].slice(0, 14).reverse()
  if (!turns.length) return []
  const maxCtx = Math.max(...turns.map((t) => t.summary.peak_context_tokens), 1000)
  const maxTtft = Math.max(...turns.map((t) => Math.max(t.summary.ttft_ms, t.summary.ttct_ms)), 1000)
  return turns.map((t, idx) => {
    const x = turns.length === 1 ? 50 : (idx / (turns.length - 1)) * 100
    const ctxY = 100 - Math.min(96, (t.summary.peak_context_tokens / maxCtx) * 86)
    const cacheY = 100 - Math.min(96, t.summary.cache_hit_ratio * 90)
    const ttftY = 100 - Math.min(96, (t.summary.ttft_ms / maxTtft) * 86)
    return {
      turnID: t.turn_id,
      label: fmtShortTime(t.created_at),
      x,
      ctxY,
      cacheY,
      ttftY,
      ctxTokens: t.summary.peak_context_tokens,
      cachePct: Math.round(t.summary.cache_hit_ratio * 100),
      ttftMs: t.summary.ttft_ms,
      tps: Math.round(t.summary.tokens_per_sec),
    }
  })
})

const linePathPrimary = computed(() => {
  if (chartPoints.value.length < 2) return ''
  return chartPoints.value
    .map((p, i) => `${i === 0 ? 'M' : 'L'} ${p.x.toFixed(1)} ${(chartMode.value === 'context' ? p.cacheY : p.ttftY).toFixed(1)}`)
    .join(' ')
})

onMounted(() => {
  void refresh()
})

defineExpose({ refresh })
</script>

<template>
  <section class="usage-section" aria-label="用量、延迟与上下文统计">
    <header class="usage-header">
      <div>
        <h2>用量、延迟与上下文统计</h2>
        <p>覆盖你的所有登录会话：首字延迟 (TTFT)、首正文延迟、生成速度、提示词缓存命中率与每轮上下文构成。</p>
      </div>
      <div class="usage-filters">
        <select v-model="range" aria-label="时间范围">
          <option value="24h">最近 24 小时</option>
          <option value="7d">最近 7 天</option>
          <option value="30d">最近 30 天</option>
        </select>
        <select v-model="modelFilter" aria-label="模型筛选">
          <option value="all">全部模型</option>
          <option v-for="m in stats?.available_models || []" :key="m" :value="m">{{ m }}</option>
        </select>
      </div>
    </header>

    <div v-if="loading && !stats" class="usage-empty">正在读取统计数据…</div>

    <template v-else-if="stats">
      <!-- 6 KPI Cards -->
      <div class="usage-kpi-grid">
        <div class="usage-kpi-card">
          <span>平均首字 (TTFT)</span>
          <strong class="is-indigo">{{ fmtSec(stats.avg_ttft_ms) }}</strong>
          <small>含排队与预填充</small>
        </div>
        <div class="usage-kpi-card">
          <span>平均首正文</span>
          <strong class="is-violet">{{ fmtSec(stats.avg_ttct_ms) }}</strong>
          <small>跳过思考后出字</small>
        </div>
        <div class="usage-kpi-card">
          <span>平均生成速度</span>
          <strong class="is-sky">{{ stats.avg_tokens_per_sec > 0 ? `${Math.round(stats.avg_tokens_per_sec)} tok/s` : '—' }}</strong>
          <small>流式输出吞吐</small>
        </div>
        <div class="usage-kpi-card">
          <span>整体缓存命中率</span>
          <strong class="is-emerald">{{ (stats.overall_cache_hit_ratio * 100).toFixed(1) }}%</strong>
          <small>命中 {{ fmtTokens(stats.total_cache_read_tokens) }} tok</small>
        </div>
        <div class="usage-kpi-card">
          <span>累计 Token</span>
          <strong>{{ fmtTokens(stats.total_tokens) }}</strong>
          <small>{{ stats.turn_count }} 轮 · {{ stats.step_count }} 步</small>
        </div>
        <div class="usage-kpi-card">
          <span>上下文压缩</span>
          <strong class="is-amber">{{ stats.compaction_count }} 次</strong>
          <small>自动释放长上下文</small>
        </div>
      </div>

      <!-- Trend + Recent Turns -->
      <div class="usage-mid-grid">
        <div class="usage-card">
          <div class="usage-card-head">
            <h3>逐轮趋势</h3>
            <div class="usage-mode-pills">
              <button type="button" :class="{ active: chartMode === 'context' }" @click="chartMode = 'context'">上下文 & 缓存</button>
              <button type="button" :class="{ active: chartMode === 'latency' }" @click="chartMode = 'latency'">TTFT 延迟</button>
            </div>
          </div>

          <div v-if="!chartPoints.length" class="usage-empty-sm">所选范围内暂无已计数的对话轮次。</div>
          <div v-else class="usage-svg-wrap">
            <svg viewBox="0 0 100 100" preserveAspectRatio="none" class="usage-svg" aria-label="趋势图">
              <line x1="0" y1="25" x2="100" y2="25" class="svg-grid" />
              <line x1="0" y1="50" x2="100" y2="50" class="svg-grid" />
              <line x1="0" y1="75" x2="100" y2="75" class="svg-grid" />
              <rect
                v-for="pt in chartPoints"
                :key="`bar-${pt.turnID}`"
                :x="Math.max(0, pt.x - 2.2)"
                :y="chartMode === 'context' ? pt.ctxY : pt.ttftY"
                width="4.4"
                :height="Math.max(2, 100 - (chartMode === 'context' ? pt.ctxY : pt.ttftY))"
                rx="1"
                class="svg-bar"
                :class="{ active: pt.turnID === selectedTurnID }"
                @click="selectTurn(pt.turnID)"
              >
                <title>{{ pt.label }} · 上下文 {{ fmtTokens(pt.ctxTokens) }} · 缓存 {{ pt.cachePct }}% · TTFT {{ fmtSec(pt.ttftMs) }}</title>
              </rect>
              <path v-if="linePathPrimary" :d="linePathPrimary" fill="none" :class="chartMode === 'context' ? 'svg-line-green' : 'svg-line-indigo'" />
            </svg>
            <div class="usage-chart-caption">
              <span v-if="chartMode === 'context'">柱状：峰值上下文占用 · 折线：缓存命中率 (%)</span>
              <span v-else>柱状/折线：首字延迟 TTFT（点击柱条可切换下方明细）</span>
            </div>
          </div>
        </div>

        <div class="usage-card">
          <div class="usage-card-head">
            <h3>最近对话轮次</h3>
            <small>{{ stats.recent_turns.length }} 条</small>
          </div>
          <div v-if="!stats.recent_turns.length" class="usage-empty-sm">发起新对话后，这里会自动汇总每轮耗时与上下文占用。</div>
          <div v-else class="usage-turn-list">
            <button
              v-for="turn in stats.recent_turns"
              :key="turn.turn_id"
              type="button"
              class="usage-turn-row"
              :class="{ active: turn.turn_id === selectedTurnID }"
              @click="selectTurn(turn.turn_id)"
            >
              <div class="usage-turn-top">
                <span class="usage-turn-q">{{ turn.input_text || turn.session_title || `轮次 #${turn.turn_id}` }}</span>
                <small>{{ fmtShortTime(turn.created_at) }}</small>
              </div>
              <div class="usage-turn-meta">
                <span class="is-emerald">缓存 {{ Math.round(turn.summary.cache_hit_ratio * 100) }}%</span>
                <span>上下文 {{ fmtTokens(turn.summary.peak_context_tokens) }} ({{ turn.summary.context_percent.toFixed(1) }}%)</span>
                <span>TTFT {{ fmtSec(turn.summary.ttft_ms) }}</span>
                <span v-if="turn.summary.tokens_per_sec > 0">{{ Math.round(turn.summary.tokens_per_sec) }} t/s</span>
              </div>
            </button>
          </div>
        </div>
      </div>

      <!-- Full Turn Context Window & Timing Inspector -->
      <div v-if="selectedTurnID" class="usage-card">
        <div class="usage-card-head">
          <h3>上下文窗口与耗时明细 · 轮次 #{{ selectedTurnID }}</h3>
          <small v-if="turnDetail?.session_title">{{ turnDetail.session_title }}</small>
        </div>
        <AgentContextInspector
          :summary="turnDetail?.summary"
          :steps="turnDetail?.steps || []"
          :loading="detailLoading"
          :error="detailError"
          :model-label="turnDetail?.model"
        />
      </div>
    </template>
  </section>
</template>

<style scoped>
.usage-section { display: grid; min-width: 0; max-width: 100%; gap: 16px; font-variant-numeric: tabular-nums; }
.usage-header { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: 12px; min-width: 0; }
.usage-header h2 { margin: 0; font-size: 17px; font-weight: 600; }
.usage-header p { margin: 4px 0 0; font-size: 13px; color: var(--mf-text-muted); }
.usage-filters { display: flex; flex-wrap: wrap; gap: 8px; min-width: 0; max-width: 100%; }
.usage-filters select { box-sizing: border-box; min-width: 0; max-width: 100%; border: 1px solid var(--mf-border); background: var(--mf-surface); color: var(--mf-text); border-radius: 8px; padding: 6px 10px; font-size: 12px; }
.usage-kpi-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(145px, 1fr)); gap: 10px; min-width: 0; }
.usage-kpi-card { border: 1px solid var(--mf-border); background: var(--mf-surface); border-radius: 14px; box-shadow: var(--mf-card-shadow); padding: 13px 14px; display: grid; min-width: 0; gap: 3px; overflow-wrap: anywhere; }
.usage-kpi-card span { font-size: 11.5px; color: var(--mf-text-muted); }
.usage-kpi-card strong { font-size: 19px; font-weight: 700; line-height: 1.25; }
.usage-kpi-card small { font-size: 11px; color: var(--mf-text-muted); }
.is-indigo { color: var(--mf-chart-indigo); }
.is-violet { color: var(--mf-chart-violet); }
.is-sky { color: var(--mf-chart-sky); }
.is-emerald { color: var(--mf-chart-emerald); }
.is-amber { color: var(--mf-chart-amber); }
.usage-mid-grid { display: grid; grid-template-columns: minmax(0, 1.25fr) minmax(0, 1fr); gap: 14px; min-width: 0; }
@media (max-width: 960px) { .usage-mid-grid { grid-template-columns: minmax(0, 1fr); } }
.usage-card { border: 1px solid var(--mf-border); background: var(--mf-surface); border-radius: 14px; box-shadow: var(--mf-card-shadow); padding: 16px; display: grid; min-width: 0; gap: 12px; align-content: start; }
.usage-card-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; min-width: 0; }
.usage-card-head h3 { margin: 0; font-size: 14px; font-weight: 660; }
.usage-card-head small { font-size: 11px; color: var(--mf-text-muted); }
.usage-mode-pills { display: inline-flex; gap: 4px; }
.usage-mode-pills button { border: 1px solid var(--mf-border); background: transparent; color: var(--mf-text-muted); border-radius: 999px; padding: 4px 10px; font-size: 11.5px; font-weight: 560; cursor: pointer; }
.usage-mode-pills button.active { border-color: var(--mf-accent); background: var(--mf-accent); color: var(--mf-on-accent); font-weight: 650; }
.usage-svg-wrap { display: grid; gap: 6px; }
.usage-svg { width: 100%; height: 170px; overflow: visible; }
.svg-grid { stroke: var(--mf-border); stroke-width: 0.4; stroke-dasharray: 2 2; }
.svg-bar { fill: color-mix(in oklab, var(--mf-accent) 35%, transparent); cursor: pointer; transition: fill 120ms ease; }
.svg-bar:hover, .svg-bar.active { fill: color-mix(in oklab, var(--mf-accent) 82%, transparent); }
.svg-line-green { stroke: var(--mf-success); stroke-width: 1.5; }
.svg-line-indigo { stroke: var(--mf-chart-indigo); stroke-width: 1.5; }
.usage-chart-caption { font-size: 11px; color: var(--mf-text-muted); }
.usage-turn-list { display: grid; gap: 6px; max-height: 210px; overflow-y: auto; }
.usage-turn-row { border: 1px solid var(--mf-border); background: var(--mf-page); color: inherit; border-radius: 10px; padding: 9px 11px; text-align: left; cursor: pointer; display: grid; gap: 4px; transition: border-color 140ms ease, background 140ms ease; }
.usage-turn-row.active { border-color: var(--mf-accent-border); background: var(--mf-accent-soft); }
.usage-turn-top { display: flex; align-items: center; justify-content: space-between; gap: 8px; min-width: 0; font-size: 12px; }
.usage-turn-q { min-width: 0; font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.usage-turn-top small { font-size: 11px; color: var(--mf-text-muted); flex: none; }
.usage-turn-meta { display: flex; flex-wrap: wrap; gap: 8px; font-size: 11px; color: var(--mf-text-muted); }
.usage-empty, .usage-empty-sm { color: var(--mf-text-muted); font-size: 13px; padding: 18px 4px; }
@media (max-width: 799px) {
  .usage-section { gap: 12px; }
  .usage-header h2 { font-size: 15px; }
  .usage-header p { font-size: 12px; }
  .usage-filters { width: 100%; }
  .usage-filters select { flex: 1 1 8rem; font-size: 16px; padding: 4px 8px; }
  .usage-kpi-grid { grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); }
  .usage-kpi-card { padding: 10px; }
  .usage-card { padding: 12px; }
  .usage-svg { height: 140px; }
}
</style>
