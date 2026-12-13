<script lang="ts">
let fluidLoaderSequence = 0
</script>

<script setup lang="ts">
const props = withDefaults(defineProps<{ size?: number }>(), { size: 96 })
const filterID = `mf-fluid-gooey-${++fluidLoaderSequence}`
const blurStdDeviation = +(5.5 * (props.size / 96)).toFixed(2)
</script>

<template>
  <div class="fluid-loader" :style="{ '--fluid-size': `${props.size}px` }" aria-hidden="true">
    <svg width="0" height="0" class="fluid-loader__defs" focusable="false">
      <defs>
        <filter :id="filterID" x="-40%" y="-40%" width="180%" height="180%" color-interpolation-filters="sRGB">
          <feGaussianBlur in="SourceGraphic" :stdDeviation="blurStdDeviation" result="blur" />
          <feColorMatrix in="blur" mode="matrix" values="1 0 0 0 0  0 1 0 0 0  0 0 1 0 0  0 0 0 22 -9" result="goo" />
          <feComposite in="SourceGraphic" in2="goo" operator="atop" />
        </filter>
      </defs>
    </svg>
    <div class="fluid-loader__goo" :style="{ filter: `url(#${filterID})` }">
      <span class="fluid-loader__core" />
      <span class="fluid-loader__drop fluid-loader__drop--top" />
      <span class="fluid-loader__drop fluid-loader__drop--right" />
      <span class="fluid-loader__drop fluid-loader__drop--bottom" />
      <span class="fluid-loader__drop fluid-loader__drop--left" />
    </div>
  </div>
</template>

<style scoped>
.fluid-loader {
  display: inline-grid;
  place-items: center;
  flex: none;
  width: var(--fluid-size, 96px);
  height: var(--fluid-size, 96px);
}

.fluid-loader__defs {
  position: absolute;
  width: 0;
  height: 0;
  overflow: hidden;
}

.fluid-loader__goo {
  position: relative;
  width: var(--fluid-size, 96px);
  height: var(--fluid-size, 96px);
}

.fluid-loader__core,
.fluid-loader__drop {
  position: absolute;
  top: 50%;
  left: 50%;
  display: block;
  border-radius: 50%;
  background: var(--mf-text);
}

.fluid-loader__core {
  width: 22.917%;
  height: 22.917%;
  margin: -11.458% 0 0 -11.458%;
  animation: mf-fluid-core 2.2s ease-in-out infinite;
}

.fluid-loader__drop {
  width: 16.667%;
  height: 16.667%;
  margin: -8.333% 0 0 -8.333%;
  animation-duration: 2.2s;
  animation-timing-function: cubic-bezier(0.55, 0.05, 0.45, 0.95);
  animation-iteration-count: infinite;
}

.fluid-loader__drop--top { animation-name: mf-fluid-orbit-1; }
.fluid-loader__drop--right { animation-name: mf-fluid-orbit-2; }
.fluid-loader__drop--bottom { animation-name: mf-fluid-orbit-3; }
.fluid-loader__drop--left { animation-name: mf-fluid-orbit-4; }

@keyframes mf-fluid-core {
  0%, 100% { transform: scale(1.12); }
  50% { transform: scale(0.78); }
}

@keyframes mf-fluid-orbit-1 {
  0%, 100% { transform: translate3d(0, 0, 0) scale(0.85); }
  50% { transform: translate3d(0, calc(var(--fluid-size) * -0.2708), 0) scale(1); }
}

@keyframes mf-fluid-orbit-2 {
  0%, 100% { transform: translate3d(0, 0, 0) scale(0.85); }
  50% { transform: translate3d(calc(var(--fluid-size) * 0.2708), 0, 0) scale(1); }
}

@keyframes mf-fluid-orbit-3 {
  0%, 100% { transform: translate3d(0, 0, 0) scale(0.85); }
  50% { transform: translate3d(0, calc(var(--fluid-size) * 0.2708), 0) scale(1); }
}

@keyframes mf-fluid-orbit-4 {
  0%, 100% { transform: translate3d(0, 0, 0) scale(0.85); }
  50% { transform: translate3d(calc(var(--fluid-size) * -0.2708), 0, 0) scale(1); }
}

@media (prefers-reduced-motion: reduce) {
  .fluid-loader__core,
  .fluid-loader__drop { animation: none; }
}
</style>
