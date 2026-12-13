<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { Brain, Check, ChevronDown, X, Zap } from '@lucide/vue'
import { getCachedModelReasoningLevels, getModelReasoningLevels, modelSelectionKey, type AgentModel, type AgentModelIcon } from '@/api/agentModels'
import AgentEffortSlider from './AgentEffortSlider.vue'

const props = defineProps<{ models: AgentModel[]; disabled?: boolean; guest?: boolean }>()
const modelValue = defineModel<string>({ required: true })
const effort = defineModel<string>('effort', { required: true })
const open = defineModel<boolean>('open', { default: false })
const id = useId()
const dialog = ref<HTMLDialogElement | null>(null)
const levelsMap = ref<Record<string, string[]>>({})
const loadingMap = ref<Record<string, boolean>>({})
const unavailableMap = ref<Record<string, boolean>>({})
const icons: Record<AgentModelIcon, typeof Zap> = { '': Zap, lightning: Zap, brain: Brain }
const labels: Record<string, string> = { off: '关闭', none: '关闭', minimal: '极低', low: '低', medium: '中等', high: '高', xhigh: '极高', max: '最高' }
const selected = computed(() => props.models.find((model) => modelSelectionKey(model) === modelValue.value))
const selectedKey = computed(() => selected.value ? modelSelectionKey(selected.value) : '')
const selectedName = computed(() => selected.value ? selected.value.display_name || selected.value.model : '')
const effortLabel = computed(() => effort.value ? labels[effort.value] || effort.value : '')
const levels = computed(() => (selectedKey.value ? levelsMap.value[selectedKey.value] || [] : []))
const levelsLoading = computed(() => (selectedKey.value ? Boolean(loadingMap.value[selectedKey.value]) : false))
const levelsUnavailable = computed(() => (selectedKey.value ? Boolean(unavailableMap.value[selectedKey.value]) : false))
const effortOptions = computed(() => ['', ...levels.value])

function loadModelLevels(model: AgentModel) {
  const key = modelSelectionKey(model)
  const guest = Boolean(props.guest)
  const cached = getCachedModelReasoningLevels(model, guest)
  if (cached) {
    levelsMap.value = { ...levelsMap.value, [key]: cached }
    loadingMap.value = { ...loadingMap.value, [key]: false }
    unavailableMap.value = { ...unavailableMap.value, [key]: false }
    return
  }
  if (loadingMap.value[key]) return
  loadingMap.value = { ...loadingMap.value, [key]: true }
  unavailableMap.value = { ...unavailableMap.value, [key]: false }
  void getModelReasoningLevels(model, guest)
    .then((result) => {
      levelsMap.value = { ...levelsMap.value, [key]: result }
      unavailableMap.value = { ...unavailableMap.value, [key]: false }
    })
    .catch(() => {
      unavailableMap.value = { ...unavailableMap.value, [key]: true }
    })
    .finally(() => {
      loadingMap.value = { ...loadingMap.value, [key]: false }
    })
}

function loadAllModelLevels() {
  for (const model of props.models) {
    loadModelLevels(model)
  }
}

watch(
  () => props.models,
  (models) => {
    if (models.length) loadAllModelLevels()
  },
  { immediate: true },
)

watch(selected, (model, previous) => {
  if (previous && model !== previous) {
    effort.value = ''
  }
  if (model) {
    loadModelLevels(model)
  }
}, { immediate: true })

watch(() => props.disabled, (disabled) => { if (disabled) dialog.value?.close() })

function show() {
  if (props.disabled || !props.models.length) return
  loadAllModelLevels()
  dialog.value!.showModal()
  open.value = true
}

function onClose() {
  open.value = false
}

function closeBackdrop(event: MouseEvent) {
  if (event.target === dialog.value) dialog.value?.close()
}

function chooseModel(key: string) {
  modelValue.value = key
}
</script>

<template>
  <button type="button" class="model-trigger" :aria-label="selected ? `模型与思考强度：${selectedName}${effortLabel ? `，${effortLabel}` : ''}` : '选择模型'" aria-haspopup="dialog" :aria-controls="`${id}-dialog`" :aria-expanded="open" :disabled="disabled || !models.length" @click="show">
    <component :is="icons[selected.icon]" v-if="selected?.icon" aria-hidden="true" />
    <span class="model-trigger-name">{{ selectedName || (models.length ? '选择模型' : '暂无可用模型') }}</span>
    <small v-if="effortLabel" class="model-trigger-effort">· {{ effortLabel }}</small>
    <ChevronDown aria-hidden="true" />
  </button>
  <Teleport to="body">
    <dialog :id="`${id}-dialog`" ref="dialog" class="model-overlay" aria-label="模型与思考强度" @close="onClose" @click="closeBackdrop">
      <div class="model-overlay-card">
        <header class="model-overlay-head"><h2>模型与思考强度</h2><button type="button" aria-label="关闭" title="关闭" @click="dialog?.close()"><X aria-hidden="true" /></button></header>
        <section class="model-overlay-section">
          <h3>模型</h3>
          <div class="model-overlay-models">
            <button v-for="model in models" :key="modelSelectionKey(model)" type="button" class="model-overlay-model" :aria-pressed="modelSelectionKey(model) === modelValue" @click="chooseModel(modelSelectionKey(model))">
              <component :is="icons[model.icon]" v-if="model.icon" aria-hidden="true" />
              <span>{{ model.display_name || model.model }}</span>
              <Check v-if="modelSelectionKey(model) === modelValue" aria-hidden="true" />
            </button>
          </div>
        </section>
        <section v-if="effortOptions.length > 1" class="model-overlay-section">
          <h3>思考强度</h3>
          <AgentEffortSlider v-model="effort" :levels="levels" :active="open" :disabled="disabled" />
        </section>
        <p v-else-if="levelsLoading" class="model-overlay-note" role="status">正在读取思考档位…</p>
        <p v-else-if="levelsUnavailable" class="model-overlay-note" role="status">暂时无法读取思考档位</p>
      </div>
    </dialog>
  </Teleport>
</template>

<style scoped>
.model-trigger { display: inline-flex; align-items: center; gap: 4px; min-width: 0; max-width: min(52vw, 220px); min-height: 28px; padding: 0 9px; border: 1px solid var(--mf-border); border-radius: 999px; background: var(--mf-surface-muted, #f4f5f7); color: var(--mf-text); font: 12px/1 var(--mf-font-family); cursor: pointer; transition: background 140ms ease, border-color 140ms ease, color 140ms ease; }
.model-trigger:hover:not(:disabled) { border-color: var(--mf-border-strong, var(--mf-border)); }
.model-trigger:disabled { opacity: .45; cursor: default; }
.model-trigger svg { flex: none; width: 13px; height: 13px; color: var(--mf-text-muted); }
.model-trigger-name { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.model-trigger-effort { flex: none; color: var(--mf-text-muted); font-size: 11px; }
.model-overlay { --model-overlay-card: min(420px, calc(100vw - 32px)); position: fixed; inset: 0; box-sizing: border-box; width: 100%; height: 100%; max-width: none; max-height: none; margin: 0; padding: 16px; overflow: auto; border: 0; background: transparent; color: var(--mf-text); }
.model-overlay[open] { display: grid; place-items: center; }
.model-overlay::backdrop { background: rgb(0 0 0 / 38%); }
.model-overlay-card { box-sizing: border-box; display: flex; flex-direction: column; width: var(--model-overlay-card); max-height: min(80dvh, 560px); overflow: hidden; border: 1px solid var(--mf-border); border-radius: 18px; background: var(--mf-surface); box-shadow: 0 22px 56px rgb(0 0 0 / 34%); }
.model-overlay-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 14px 12px 8px 16px; }
.model-overlay-head h2 { margin: 0; font-size: 14px; font-weight: 650; }
.model-overlay-head button { display: grid; place-items: center; width: 30px; height: 30px; padding: 0; border: 0; border-radius: 50%; background: transparent; color: var(--mf-text-muted); cursor: pointer; }
.model-overlay-head button:hover { background: var(--mf-surface-muted); color: var(--mf-text); }
.model-overlay-head svg { width: 15px; height: 15px; }
.model-overlay-section { display: flex; flex-direction: column; flex: 1 1 auto; gap: 6px; padding: 6px 16px 10px; min-height: 0; }
.model-overlay-section + .model-overlay-section { flex: none; padding-bottom: 16px; }
.model-overlay-section h3 { margin: 0; color: var(--mf-text-muted); font-size: 11px; font-weight: 550; letter-spacing: .02em; }
.model-overlay-models { display: grid; flex: 1 1 auto; gap: 2px; min-height: 0; overflow: auto; overscroll-behavior: contain; }
.model-overlay-model { display: flex; align-items: center; gap: 8px; min-height: 38px; padding: 6px 10px; border: 0; border-radius: 10px; background: transparent; color: var(--mf-text); font: inherit; font-size: 13px; text-align: start; cursor: pointer; }
.model-overlay-model > span { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.model-overlay-model svg { flex: none; width: 15px; height: 15px; }
.model-overlay-model:hover { background: var(--mf-surface-muted); }
.model-overlay-model[aria-pressed='true'] { background: color-mix(in oklab, var(--mf-primary) 14%, var(--mf-surface)); color: var(--mf-primary-strong); font-weight: 600; }
.model-overlay-note { margin: 0; padding: 0 16px 14px; color: var(--mf-text-muted); font-size: 12px; }
@media (max-width: 799px), (pointer: coarse) {
  .model-trigger { min-height: 28px; padding-inline: 8px; }
  .model-overlay-model { min-height: 44px; }
}
@media (max-width: 799px) {
  .model-overlay { padding: 0; }
  .model-overlay[open] { place-items: end stretch; }
  .model-overlay-card { width: 100%; max-height: 82dvh; padding-bottom: env(safe-area-inset-bottom); border-radius: 18px 18px 0 0; border-bottom: 0; }
}
@media (prefers-reduced-motion: no-preference) {
  .model-overlay { transition: opacity 190ms cubic-bezier(.2, .75, .25, 1); }
  .model-overlay-card { transition: transform 190ms cubic-bezier(.2, .75, .25, 1); }
  @starting-style {
    .model-overlay[open] { opacity: 0; }
    .model-overlay[open] .model-overlay-card { transform: translateY(14px); }
  }
}
</style>
