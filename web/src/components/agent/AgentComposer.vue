<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'

const props = defineProps<{ disabled?: boolean; label: string; expand?: boolean }>()
const draft = defineModel<string>({ required: true })
const emit = defineEmits<{ submit: [] }>()
const form = ref<HTMLFormElement | null>(null)
const input = ref<HTMLTextAreaElement | null>(null)
const id = useId()
const minHeight = 26
const maxHeight = 224
const height = ref(minHeight)
const focused = ref(false)
const interacting = ref(false)
const drawerInteractive = ref(false)
const expanded = computed(() => focused.value || interacting.value || draft.value.trim() !== '' || Boolean(props.expand))
let drawerTimer = 0
let drag: { id: number; start: number; height: number; nextHeight: number } | null = null
let frame = 0

watch(expanded, (value) => {
  clearTimeout(drawerTimer)
  if (!value) {
    drawerInteractive.value = false
    return
  }
  drawerTimer = window.setTimeout(() => { drawerInteractive.value = true }, 240)
}, { flush: 'sync' })

function handlePointerDown() {
  if (!expanded.value) return
  interacting.value = true
}

function handleClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  if (!target || target.closest('button, a, select, textarea, .agent-composer-handle')) return
  input.value?.focus()
}

function resize(value: number) {
  height.value = Math.max(minHeight, Math.min(maxHeight, value))
}

function handleKey(event: KeyboardEvent) {
  if (event.key !== 'Enter' || event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) return
  if (event.isComposing || event.keyCode === 229 || !window.matchMedia('(min-width: 768px) and (pointer: fine)').matches) return
  event.preventDefault()
  emit('submit')
}

function startResize(event: PointerEvent) {
  if (event.button !== 0 || drag) return
  const handle = event.currentTarget as HTMLElement
  handle.setPointerCapture(event.pointerId)
  drag = { id: event.pointerId, start: event.clientY, height: height.value, nextHeight: height.value }
}

function moveResize(event: PointerEvent) {
  if (!drag || drag.id !== event.pointerId) return
  drag.nextHeight = drag.height + drag.start - event.clientY
  if (frame) return
  frame = requestAnimationFrame(() => {
    frame = 0
    if (drag) resize(drag.nextHeight)
  })
}

function stopResize(event: PointerEvent) {
  if (drag?.id !== event.pointerId) return
  cancelAnimationFrame(frame)
  frame = 0
  resize(event.type === 'pointerup' ? drag.height + drag.start - event.clientY : drag.nextHeight)
  drag = null
}

function handleOutsidePointerDown(event: PointerEvent) {
  const root = form.value
  if (!root || !(event.target instanceof Node) || root.contains(event.target)) return
  if (event.target instanceof Element && event.target.closest('dialog')) return
  interacting.value = false
}

onMounted(() => document.addEventListener('pointerdown', handleOutsidePointerDown, true))
onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', handleOutsidePointerDown, true)
  clearTimeout(drawerTimer)
  cancelAnimationFrame(frame)
})
defineExpose({ focus: () => input.value?.focus() })
</script>

<template>
  <form ref="form" class="agent-composer" :class="{ 'is-expanded': expanded, 'is-drawer-interactive': drawerInteractive }" @submit.prevent="emit('submit')" @pointerdown="handlePointerDown" @click="handleClick">
    <div class="agent-composer-handle" role="separator" tabindex="0" aria-orientation="horizontal"
      aria-label="调整输入框高度" :aria-controls="id" :aria-valuenow="height" :aria-valuemin="minHeight" :aria-valuemax="maxHeight"
      @pointerdown="startResize" @pointermove="moveResize" @pointerup="stopResize" @pointercancel="stopResize" @lostpointercapture="stopResize"
      @keydown.up.prevent="resize(height + 16)" @keydown.down.prevent="resize(height - 16)"
      @keydown.home.prevent="resize(minHeight)" @keydown.end.prevent="resize(maxHeight)" />
    <label class="agent-composer-label" :for="id">{{ label }}</label>
    <div class="agent-composer-line">
      <div class="agent-composer-field" :data-draft="draft" :style="{ '--composer-height': `${height}px` }">
        <textarea :id="id" ref="input" v-model="draft" rows="1" :disabled="disabled" placeholder="向助理发送消息…" @keydown="handleKey" @focus="focused = true" @blur="focused = false" />
      </div>
      <div v-if="!expanded" class="agent-composer-inline-send"><slot name="send" /></div>
    </div>
    <div class="agent-composer-drawer">
      <div class="composer-drawer-inner">
        <div class="agent-composer-toolbar">
          <slot />
          <div v-if="expanded" class="agent-composer-toolbar-send"><slot name="send" /></div>
        </div>
      </div>
    </div>
  </form>
</template>

<style scoped>
.agent-composer { position: relative; display: grid; gap: 0; padding: 7px 10px; border: 1px solid color-mix(in oklab, #fff 74%, var(--mf-border-strong, var(--mf-border))); border-radius: 999px; background: color-mix(in oklab, var(--mf-surface) 60%, transparent); -webkit-backdrop-filter: blur(24px) saturate(210%); backdrop-filter: blur(24px) saturate(210%); box-shadow: inset 0 1px 0.5px rgb(255 255 255 / 90%), inset 0 -1px 0 rgb(255 255 255 / 26%), 0 10px 30px rgb(0 0 0 / 12%), 0 2px 6px rgb(0 0 0 / 6%); transition: border-radius 260ms cubic-bezier(0.22, 1, 0.36, 1), border-color 180ms ease-out, box-shadow 180ms ease-out; }
.agent-composer.is-expanded { border-radius: 26px; }
.agent-composer:has(textarea:focus) { box-shadow: inset 0 1px 0.5px rgb(255 255 255 / 90%), inset 0 -1px 0 rgb(255 255 255 / 26%), 0 12px 34px rgb(0 0 0 / 14%), 0 0 0 3px color-mix(in oklab, var(--mf-primary) 10%, transparent); }
.agent-composer:has(textarea:focus-visible) { border-color: color-mix(in oklab, var(--mf-primary) 38%, transparent); }
:global(body[data-theme='dark']) .agent-composer { border-color: rgb(255 255 255 / 22%); background: linear-gradient(rgb(255 255 255 / 12%), rgb(255 255 255 / 7%)); box-shadow: inset 0 1px 0.5px rgb(255 255 255 / 26%), inset 0 -1px 0 rgb(255 255 255 / 8%), 0 12px 34px rgb(0 0 0 / 50%), 0 2px 8px rgb(0 0 0 / 34%); }
.agent-composer-label { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
.agent-composer-handle { position: absolute; z-index: 1; inset: -8px 0 auto; height: 16px; cursor: ns-resize; touch-action: none; }
.agent-composer-handle::after { content: ''; display: block; width: 32px; height: 3px; margin: 6px auto; border-radius: 3px; background: var(--mf-text-muted); opacity: .55; }
.agent-composer-handle:focus-visible { outline: 2px solid var(--mf-primary, #2563eb); border-radius: 4px; }
.agent-composer-line { display: flex; align-items: flex-end; gap: 6px; min-width: 0; }
.agent-composer-field { flex: 1 1 auto; min-width: 0; }
.agent-composer-inline-send { flex: none; display: flex; }
.agent-composer-inline-send :deep(button) { width: 30px; height: 30px; min-width: 30px; min-height: 30px; }
.agent-composer textarea { display: block; box-sizing: border-box; width: 100%; height: auto; min-height: var(--composer-height); max-height: min(224px, 32dvh); padding: 2px 4px; overflow: auto; resize: none; border: 0; background: transparent; color: var(--mf-text); font: inherit; font-size: 15px; line-height: 1.55; field-sizing: content; }
.agent-composer textarea:focus { outline: none; }
.agent-composer textarea::placeholder { color: var(--mf-text-muted); }
@supports not (field-sizing: content) {
  .agent-composer-field { display: grid; }
  .agent-composer-field::after, .agent-composer textarea { grid-area: 1 / 1; }
  .agent-composer-field::after { content: attr(data-draft) ' '; visibility: hidden; overflow: hidden; white-space: pre-wrap; overflow-wrap: anywhere; padding: 2px 4px; min-height: var(--composer-height); max-height: min(224px, 32dvh); font: inherit; font-size: 15px; line-height: 1.55; }
}
.agent-composer-drawer { display: grid; grid-template-rows: 0fr; opacity: 0; visibility: hidden; pointer-events: none; transition: grid-template-rows 220ms cubic-bezier(0.22, 1, 0.36, 1), opacity 220ms cubic-bezier(0.22, 1, 0.36, 1), visibility 0s linear 220ms; }
.agent-composer.is-expanded .agent-composer-drawer { grid-template-rows: 1fr; opacity: 1; visibility: visible; transition: grid-template-rows 220ms cubic-bezier(0.22, 1, 0.36, 1), opacity 220ms cubic-bezier(0.22, 1, 0.36, 1), visibility 0s; }
.agent-composer.is-drawer-interactive .agent-composer-drawer { pointer-events: auto; }
.composer-drawer-inner { min-height: 0; overflow: hidden; }
.agent-composer.is-drawer-interactive .composer-drawer-inner { overflow: visible; }
.agent-composer-toolbar { display: flex; align-items: center; gap: 8px; min-width: 0; padding-top: 6px; }
.agent-composer-toolbar > :last-child { margin-inline-start: auto; }
@media (max-width: 799px), (pointer: coarse) {
  .agent-composer { padding: 7px 9px; }
  .agent-composer-handle { display: none; }
  .agent-composer textarea { font-size: 16px; }
  .agent-composer-field::after { font-size: 16px; }
}
</style>
