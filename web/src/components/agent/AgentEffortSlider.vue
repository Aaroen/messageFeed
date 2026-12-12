<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import AgentEffortFlame from './AgentEffortFlame.vue'

const props = defineProps<{ levels: string[]; disabled?: boolean; active?: boolean }>()
const effort = defineModel<string>({ required: true })
const id = useId()
const labels: Record<string, string> = { off: '关闭', none: '关闭', minimal: '极低', low: '低', medium: '中等', high: '高', xhigh: '极高', max: '最高' }
const options = computed(() => ['', ...props.levels])
const committed = computed(() => Math.max(0, options.value.indexOf(effort.value)))
const position = ref(committed.value)
const selected = computed(() => Math.round(position.value))
const atLimit = computed(() => props.levels.length > 0 && position.value === props.levels.length)
const ratio = computed(() => position.value / Math.max(1, props.levels.length))
const dragging = ref(false)
const flow = [5, 9, 14].map((count, zone) => Array.from({ length: count }, (_, index) => {
  const start = (index + .1 + Math.random() * .8) / count
  const progress = (zone + start) / 3
  const distance = 8 + progress * 12 + Math.random() * 7
  const speed = 7 + 62 * progress ** 1.5
  const duration = 1240 * distance / speed
  return {
    '--flow-start': `${start * 100}%`,
    '--flow-height': `${18 + Math.random() * 64}%`,
    '--flow-drift': `${-6 + Math.random() * 12}px`,
    '--flow-distance': `${distance}px`,
    '--flow-duration': `${duration}ms`,
    '--flow-delay': `${-Math.random() * duration}ms`,
    '--flow-opacity': `${.42 + progress * .33 + Math.random() * .14}`,
    '--flow-size': `${1.25 + progress * 1.2 + Math.random() * 1.2}px`,
  }
}))
const particles = Array.from({ length: 32 }, (_, index) => {
  const kind = index < 10 ? 'spark' : index < 18 ? 'shard' : index < 24 ? 'ember' : 'spill'
  const direction = index % 2 ? -1 : 1
  const angle = kind === 'spill' ? 40 + Math.random() * 30 : kind === 'spark' ? 3 + Math.random() * 8 : 9 + Math.random() * 25
  const distance = kind === 'spill' ? 15 + Math.random() * 14 : kind === 'ember' ? -(32 + Math.random() * 55) : -(56 + Math.random() * 112)
  const duration = kind === 'spark' ? 340 + Math.random() * 360 : 700 + Math.random() * 820
  return {
    kind,
    style: {
      '--particle-angle': `${direction * angle}deg`,
      '--particle-bend': `${direction * (4 + Math.random() * 14)}px`,
      '--particle-distance': `${distance}px`,
      '--particle-delay': `${-Math.random() * duration}ms`,
      '--particle-duration': `${duration}ms`,
      '--particle-size': `${1.25 + Math.random() * 2.5}px`,
      '--particle-brightness': `${.36 + Math.random() * .58}`,
      '--particle-turn': `${direction * (40 + Math.random() * 125)}deg`,
    },
  }
})
const tailParticles = particles.slice(0, 24)
const spillParticles = particles.slice(24)
let dragBounds: DOMRect

watch(committed, cancelDrag)

function label(level: string) { return level ? labels[level] || level : '默认' }

function cancelDrag() {
  dragging.value = false
  position.value = committed.value
}

function startDrag(event: PointerEvent) {
  if (!event.isPrimary || event.button !== 0) return
  event.preventDefault()
  const input = event.currentTarget as HTMLInputElement
  dragBounds = input.getBoundingClientRect()
  input.focus({ preventScroll: true })
  input.setPointerCapture(event.pointerId)
  dragging.value = true
  moveDrag(event)
}

function moveDrag(event: PointerEvent) {
  const input = event.currentTarget as HTMLInputElement
  if (!dragging.value || !input.hasPointerCapture(event.pointerId)) return
  const fraction = (event.clientX - dragBounds.left - 14) / (dragBounds.width - 28)
  position.value = Math.min(1, Math.max(0, fraction)) * props.levels.length
}

function endDrag(event: PointerEvent) {
  if (!dragging.value || !(event.currentTarget as HTMLInputElement).hasPointerCapture(event.pointerId)) return
  moveDrag(event)
  commit(position.value)
}

function commit(index: number) {
  dragging.value = false
  position.value = Math.min(props.levels.length, Math.max(0, Math.round(index)))
  effort.value = options.value[position.value]!
}

function handleKey(event: KeyboardEvent) {
  const offsets = new Map([['ArrowLeft', -1], ['ArrowDown', -1], ['PageDown', -1], ['ArrowRight', 1], ['ArrowUp', 1], ['PageUp', 1]])
  const offset = offsets.get(event.key)
  if (event.key !== 'Home' && event.key !== 'End' && offset === undefined) return
  event.preventDefault()
  commit(event.key === 'Home' ? 0 : event.key === 'End' ? props.levels.length : selected.value + offset!)
}
</script>

<template>
  <div class="effort-slider" :class="{ 'at-limit': atLimit, lit: ratio > 0, 'is-active': active }">
    <div class="effort-range-wrap" :style="{ '--effort-ratio': ratio }">
      <div class="effort-track" aria-hidden="true">
        <div class="effort-progress">
          <AgentEffortFlame :active="Boolean(active) && ratio > 0" :ratio="ratio" :at-limit="atLimit" />
          <span class="effort-flow">
            <span v-for="(zone, zoneIndex) in flow" :key="zoneIndex" class="effort-flow-zone">
              <span v-for="(speck, index) in zone" :key="index" class="effort-flow-speck" :style="speck"></span>
            </span>
          </span>
        </div>
      </div>
      <div class="effort-markers" aria-hidden="true">
        <span v-for="(option, index) in options" :key="option" class="effort-tick" :class="{ reached: index <= position }" :style="{ left: `${index / levels.length * 100}%` }"></span>
        <span class="effort-travel">
          <span class="effort-tail">
            <span v-for="(particle, index) in tailParticles" :key="index" class="effort-particle" :class="particle.kind" :style="particle.style"></span>
          </span>
          <span v-for="(particle, index) in spillParticles" v-show="atLimit" :key="index" class="effort-particle spill" :style="particle.style"></span>
          <span class="effort-thumb"></span>
        </span>
      </div>
      <input :id="id" class="effort-input" type="range" min="0" :max="levels.length" step="any" :value="position" :disabled="disabled" aria-label="思考强度" :aria-valuetext="`${label(options[selected]!)}${atLimit ? '，模型最高档' : ''}`" @change="commit(($event.target as HTMLInputElement).valueAsNumber)" @pointerdown="startDrag" @pointermove="moveDrag" @pointerup="endDrag" @lostpointercapture="cancelDrag" @keydown="handleKey" />
    </div>
    <div class="effort-labels" aria-hidden="true"><span v-for="(option, index) in options" :key="option" :class="{ selected: index === selected }" :style="{ left: `${index / levels.length * 100}%` }">{{ label(option) }}</span></div>
  </div>
</template>

<style scoped>
.effort-slider { position: relative; container-type: inline-size; min-width: 0; }
.effort-slider.lit .effort-progress { visibility: visible; }
.effort-slider.at-limit .effort-range-wrap { --effort-progress-end: 100%; }
.effort-range-wrap { --effort-track-height: 26px; --effort-progress-end: calc(14px + (100% - 28px) * var(--effort-ratio)); position: relative; container-type: inline-size; height: 46px; margin-block-start: 8px; }
.effort-input { position: absolute; inset: 0; width: 100%; height: 100%; margin: 0; opacity: 0; appearance: none; background: transparent; cursor: pointer; touch-action: none; }
.effort-input::-webkit-slider-thumb { appearance: none; width: 28px; height: 28px; }
.effort-input::-moz-range-thumb { width: 28px; height: 28px; box-sizing: border-box; border: 0; }
.effort-input:disabled { cursor: default; }
.effort-track { position: absolute; inset: calc((100% - var(--effort-track-height)) / 2) 0; overflow: clip; border-radius: 999px; background: var(--mf-surface-muted); }
.effort-range-wrap:has(:focus-visible) .effort-track { outline: 2px solid var(--mf-primary); outline-offset: 4px; }
.effort-progress { position: absolute; inset: 0; visibility: hidden; clip-path: inset(0 calc(100% - var(--effort-progress-end)) 0 0); background: linear-gradient(90deg, var(--mf-primary), var(--mf-aqua)); }
:global(body[data-theme='dark']) .effort-progress { background: linear-gradient(90deg, #3a3a3a, #606060); }
.effort-flow { position: absolute; inset: 0 4px; display: grid; grid-template-columns: repeat(3, 1fr); }
.effort-flow-zone { position: relative; }
.effort-flow-speck { position: absolute; left: var(--flow-start); top: var(--flow-height); width: var(--flow-size); height: var(--flow-size); border-radius: 50%; background: #fff; box-shadow: 0 0 2px rgb(0 0 0 / 74%); opacity: 0; }
.effort-flow-zone:last-child .effort-flow-speck:nth-child(even) { width: calc(var(--flow-size) * 2.5); }
.effort-markers { position: absolute; inset: 0 14px; pointer-events: none; }
.effort-tick, .effort-travel { position: absolute; top: 50%; }
.effort-tick { width: 4px; height: 4px; border-radius: 50%; background: var(--mf-text-muted); transform: translate(-50%, -50%); }
.effort-tick.reached { background: var(--mf-surface); }
.effort-travel { left: calc(var(--effort-ratio) * 100%); }
.effort-thumb { display: block; width: 28px; height: 28px; border-radius: 50%; background: var(--mf-surface); box-shadow: 0 2px 5px rgb(0 0 0 / 32%); transform: translate(-50%, -50%); }
.effort-thumb::after { content: ''; position: absolute; inset: 9px; border-radius: 50%; background: var(--mf-primary); }
.effort-tail { display: none; position: absolute; inset: 0 calc(100% + 2px) auto auto; width: min(var(--tail-length, 108px), calc((100cqw - 28px) * var(--effort-ratio))); height: var(--effort-track-height); overflow: clip; transform: translateY(-50%); }
.lit .effort-tail { display: block; }
.at-limit .effort-tail { --tail-length: 188px; }
.effort-particle { position: absolute; z-index: 1; top: 50%; right: 6px; width: var(--particle-size); height: var(--particle-size); border-radius: 50%; background: white; opacity: 0; }
.effort-particle.spark { width: calc(var(--particle-size) * 3); height: calc(var(--particle-size) * .65); background: linear-gradient(90deg, transparent, white); }
.effort-particle.shard { display: none; width: calc(var(--particle-size) * 1.6); height: calc(var(--particle-size) * .55); background: color-mix(in srgb, var(--mf-aqua) 45%, white); }
.at-limit .effort-particle.shard { display: block; }
.effort-particle.ember { background: color-mix(in srgb, var(--mf-primary) 38%, white); }
.effort-particle.spill { right: -2px; background: var(--mf-text-muted); box-shadow: 0 0 2px var(--mf-surface); }
.effort-labels { position: relative; height: 18px; margin-inline: 14px; color: var(--mf-text-muted); font-size: 12px; }
.effort-labels span { position: absolute; transform: translateX(-50%); white-space: nowrap; }
.effort-labels span:first-child { transform: translateX(0); }
.effort-labels span:last-child { transform: translateX(-100%); }
.effort-labels .selected { color: var(--mf-text); font-weight: 700; }
@media (forced-colors: active) { .effort-track, .effort-markers { display: none; } .effort-input { appearance: auto; opacity: 1; } }
@media (prefers-reduced-motion: no-preference) {
  .effort-slider.is-active.lit .effort-particle { animation: effort-particle var(--particle-duration) cubic-bezier(.16, .55, .58, 1) var(--particle-delay) infinite; }
  .effort-slider.is-active.lit .effort-flow-speck { animation: effort-flow var(--flow-duration) linear var(--flow-delay) infinite; }
}
@keyframes effort-flow {
  0% { transform: translateX(calc(var(--flow-distance) * -.65)) scale(.65); }
  0%, 100% { opacity: 0; }
  20%, 72% { opacity: var(--flow-opacity); }
  100% { transform: translate(var(--flow-distance), var(--flow-drift)) scaleX(1.5); }
}
@keyframes effort-particle {
  0% { transform: rotate(var(--particle-angle)) translateX(0) scale(.45); opacity: 0; }
  16% { opacity: var(--particle-brightness); }
  52% { transform: rotate(var(--particle-angle)) translate(calc(var(--particle-distance) * .54), calc(var(--particle-bend) * .28)) rotate(calc(var(--particle-turn) * .36)); }
  66% { opacity: calc(var(--particle-brightness) * .74); }
  100% { transform: rotate(var(--particle-angle)) translate(var(--particle-distance), var(--particle-bend)) rotate(var(--particle-turn)) scale(.15); opacity: 0; }
}
</style>
