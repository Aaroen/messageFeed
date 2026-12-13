<script lang="ts">
let fluidLoaderSequence = 0
</script>

<script setup lang="ts">
const props = withDefaults(defineProps<{ size?: number }>(), { size: 96 })
const filterID = `mf-fluid-gooey-${++fluidLoaderSequence}`
</script>

<template>
  <span class="fluid-loader" :style="{ '--fluid-size': `${props.size}px` }" aria-hidden="true">
    <svg class="fluid-loader__svg" viewBox="0 0 100 100" focusable="false">
      <defs>
        <filter :id="filterID" x="-40%" y="-40%" width="180%" height="180%" color-interpolation-filters="sRGB">
          <feGaussianBlur in="SourceGraphic" stdDeviation="5.5" result="fluid-blur" />
          <feColorMatrix
            in="fluid-blur"
            mode="matrix"
            values="1 0 0 0 0  0 1 0 0 0  0 0 1 0 0  0 0 0 22 -9"
            result="fluid-goo"
          />
          <feComposite in="SourceGraphic" in2="fluid-goo" operator="atop" />
        </filter>
      </defs>
      <g :filter="`url(#${filterID})`" fill="var(--mf-text)">
        <circle class="fluid-loader__core" cx="50" cy="50" r="11.5" />
        <circle class="fluid-loader__drop fluid-loader__drop--top" cx="50" cy="23" r="8.3" />
        <circle class="fluid-loader__drop fluid-loader__drop--bottom" cx="50" cy="77" r="8.3" />
        <circle class="fluid-loader__drop fluid-loader__drop--left" cx="23" cy="50" r="8.3" />
        <circle class="fluid-loader__drop fluid-loader__drop--right" cx="77" cy="50" r="8.3" />
      </g>
    </svg>
  </span>
</template>

<style scoped>
.fluid-loader {
  display: inline-grid;
  place-items: center;
  flex: none;
  width: var(--fluid-size, 96px);
  height: var(--fluid-size, 96px);
}

.fluid-loader__svg {
  width: 100%;
  height: 100%;
  overflow: visible;
}

.fluid-loader__drop {
  animation: fluid-loader-breathe 2.6s cubic-bezier(.45, 0, .55, 1) infinite;
}

.fluid-loader__drop--right { animation-delay: -.65s; }
.fluid-loader__drop--bottom { animation-delay: -1.3s; }
.fluid-loader__drop--left { animation-delay: -1.95s; }

@keyframes fluid-loader-breathe {
  0%, 100% { transform: translate(0, 0); }
  50% { transform: var(--fluid-drift); }
}

.fluid-loader__drop--top { --fluid-drift: translateY(13px); }
.fluid-loader__drop--bottom { --fluid-drift: translateY(-13px); }
.fluid-loader__drop--left { --fluid-drift: translateX(13px); }
.fluid-loader__drop--right { --fluid-drift: translateX(-13px); }

@media (prefers-reduced-motion: reduce) {
  .fluid-loader__drop { animation: none; }
}
</style>
