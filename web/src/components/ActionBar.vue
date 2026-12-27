<script setup lang="ts">
import { CheckCircle2, EyeOff, Star } from '@lucide/vue'

const props = withDefaults(
  defineProps<{
    isRead?: boolean
    isFavorite?: boolean
    isHidden?: boolean
    busyKey?: string
    compact?: boolean
  }>(),
  {
    isRead: false,
    isFavorite: false,
    isHidden: false,
    busyKey: '',
    compact: false,
  },
)

const emit = defineEmits<{
  (event: 'toggle-read'): void
  (event: 'toggle-favorite'): void
  (event: 'toggle-hidden'): void
}>()

function buttonTitle(kind: 'read' | 'favorite' | 'hidden') {
  if (kind === 'read') {
    return props.isRead ? '取消已读' : '标记已读'
  }
  if (kind === 'favorite') {
    return props.isFavorite ? '取消收藏' : '收藏'
  }
  return props.isHidden ? '取消隐藏' : '隐藏'
}
</script>

<template>
  <div class="item-action-bar" :class="{ 'item-action-bar--compact': compact }">
    <button
      class="item-action-bar__button"
      :class="{ 'item-action-bar__button--active': isRead }"
      type="button"
      :title="buttonTitle('read')"
      :aria-label="buttonTitle('read')"
      :aria-pressed="isRead"
      :disabled="busyKey === 'read'"
      @pointerdown.stop
      @touchstart.stop
      @click.prevent.stop="emit('toggle-read')"
    >
      <CheckCircle2 />
    </button>
    <button
      class="item-action-bar__button"
      :class="{ 'item-action-bar__button--active': isFavorite }"
      type="button"
      :title="buttonTitle('favorite')"
      :aria-label="buttonTitle('favorite')"
      :aria-pressed="isFavorite"
      :disabled="busyKey === 'favorite'"
      @pointerdown.stop
      @touchstart.stop
      @click.prevent.stop="emit('toggle-favorite')"
    >
      <Star />
    </button>
    <button
      class="item-action-bar__button"
      :class="{ 'item-action-bar__button--active': isHidden }"
      type="button"
      :title="buttonTitle('hidden')"
      :aria-label="buttonTitle('hidden')"
      :aria-pressed="isHidden"
      :disabled="busyKey === 'hidden'"
      @pointerdown.stop
      @touchstart.stop
      @click.prevent.stop="emit('toggle-hidden')"
    >
      <EyeOff />
    </button>
  </div>
</template>

<style scoped>
.item-action-bar {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.item-action-bar__button {
  display: grid;
  width: 34px;
  height: 34px;
  place-items: center;
  border: 1px solid var(--mf-border);
  border-radius: 9px;
  background: var(--mf-surface);
  color: var(--mf-text-muted);
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--ease-standard),
    border-color var(--motion-fast) var(--ease-standard),
    background var(--motion-fast) var(--ease-standard),
    color var(--motion-fast) var(--ease-standard);
}

.item-action-bar--compact .item-action-bar__button {
  width: 32px;
  height: 32px;
}

@media (max-width: 799px), (pointer: coarse) {
  .item-action-bar--compact {
    gap: 5px;
  }

  .item-action-bar--compact .item-action-bar__button {
    width: 38px;
    height: 38px;
    border-radius: 10px;
  }
}

.item-action-bar__button svg {
  width: 16px;
  height: 16px;
}

.item-action-bar__button:hover,
.item-action-bar__button--active {
  border-color: var(--mf-accent-border);
  color: var(--mf-primary-strong);
  background: var(--mf-accent-soft);
}

.item-action-bar__button:disabled {
  cursor: wait;
  opacity: 0.55;
  transform: none;
}
</style>
