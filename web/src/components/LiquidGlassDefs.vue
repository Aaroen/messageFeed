<script setup lang="ts">
import { onMounted, ref } from 'vue'

const pillMapUrl = ref('')
const circleMapUrl = ref('')

function createBevelDisplacementDataURL(w: number, h: number, radius: number, bevelPx: number): string {
  if (typeof document === 'undefined') return ''
  try {
    const canvas = document.createElement('canvas')
    canvas.width = w
    canvas.height = h
    const ctx = canvas.getContext('2d')
    if (!ctx) return ''
    const img = ctx.createImageData(w, h)
    const data = img.data
    const cx = w / 2
    const cy = h / 2
    const bx = Math.max(0, cx - radius)
    const by = Math.max(0, cy - radius)

    for (let y = 0; y < h; y++) {
      for (let x = 0; x < w; x++) {
        const px = x + 0.5 - cx
        const py = y + 0.5 - cy
        const qx = Math.abs(px) - bx
        const qy = Math.abs(py) - by

        const ox = Math.max(qx, 0)
        const oy = Math.max(qy, 0)
        const outside = Math.hypot(ox, oy)
        const inside = Math.min(Math.max(qx, qy), 0)
        const dist = outside + inside - radius

        let nx = 0
        let ny = 0
        let mag = 0

        if (dist <= 0) {
          const t = -dist / bevelPx
          if (t < 1) {
            if (qx > 0 || qy > 0) {
              const len = Math.hypot(ox, oy) || 1
              nx = (ox / len) * (px < 0 ? -1 : 1)
              ny = (oy / len) * (py < 0 ? -1 : 1)
            } else if (qx > qy) {
              nx = px < 0 ? -1 : 1
            } else {
              ny = py < 0 ? -1 : 1
            }
            mag = Math.pow(1 - t, 1.75)
          }
        }

        const idx = (y * w + x) * 4
        data[idx] = Math.max(0, Math.min(255, Math.round(128 + nx * mag * 127)))
        data[idx + 1] = Math.max(0, Math.min(255, Math.round(128 + ny * mag * 127)))
        data[idx + 2] = 128
        data[idx + 3] = 255
      }
    }

    ctx.putImageData(img, 0, 0)
    return canvas.toDataURL('image/png')
  } catch {
    return ''
  }
}

onMounted(() => {
  pillMapUrl.value = createBevelDisplacementDataURL(300, 52, 26, 11)
  circleMapUrl.value = createBevelDisplacementDataURL(48, 48, 24, 10)
})
</script>

<template>
  <svg
    v-if="pillMapUrl || circleMapUrl"
    class="lg-svg-defs"
    aria-hidden="true"
    focusable="false"
  >
    <defs>
      <filter
        id="lg-pill-filter"
        x="-12%"
        y="-12%"
        width="124%"
        height="124%"
        color-interpolation-filters="sRGB"
      >
        <feImage
          :href="pillMapUrl"
          preserveAspectRatio="none"
          result="dispMap"
        />
        <feDisplacementMap
          in="SourceGraphic"
          in2="dispMap"
          scale="26"
          xChannelSelector="R"
          yChannelSelector="G"
          result="dispR"
        />
        <feDisplacementMap
          in="SourceGraphic"
          in2="dispMap"
          scale="23"
          xChannelSelector="R"
          yChannelSelector="G"
          result="dispG"
        />
        <feDisplacementMap
          in="SourceGraphic"
          in2="dispMap"
          scale="20"
          xChannelSelector="R"
          yChannelSelector="G"
          result="dispB"
        />
        <feColorMatrix
          in="dispR"
          type="matrix"
          values="1 0 0 0 0  0 0 0 0 0  0 0 0 0 0  0 0 0 1 0"
          result="rOnly"
        />
        <feColorMatrix
          in="dispG"
          type="matrix"
          values="0 0 0 0 0  0 1 0 0 0  0 0 0 0 0  0 0 0 1 0"
          result="gOnly"
        />
        <feColorMatrix
          in="dispB"
          type="matrix"
          values="0 0 0 0 0  0 0 0 0 0  0 0 1 0 0  0 0 0 1 0"
          result="bOnly"
        />
        <feBlend in="rOnly" in2="gOnly" mode="screen" result="rg" />
        <feBlend in="rg" in2="bOnly" mode="screen" />
      </filter>

      <filter
        id="lg-circle-filter"
        x="-15%"
        y="-15%"
        width="130%"
        height="130%"
        color-interpolation-filters="sRGB"
      >
        <feImage
          :href="circleMapUrl"
          preserveAspectRatio="none"
          result="dispMap"
        />
        <feDisplacementMap
          in="SourceGraphic"
          in2="dispMap"
          scale="22"
          xChannelSelector="R"
          yChannelSelector="G"
          result="dispR"
        />
        <feDisplacementMap
          in="SourceGraphic"
          in2="dispMap"
          scale="19"
          xChannelSelector="R"
          yChannelSelector="G"
          result="dispG"
        />
        <feDisplacementMap
          in="SourceGraphic"
          in2="dispMap"
          scale="16"
          xChannelSelector="R"
          yChannelSelector="G"
          result="dispB"
        />
        <feColorMatrix
          in="dispR"
          type="matrix"
          values="1 0 0 0 0  0 0 0 0 0  0 0 0 0 0  0 0 0 1 0"
          result="rOnly"
        />
        <feColorMatrix
          in="dispG"
          type="matrix"
          values="0 0 0 0 0  0 1 0 0 0  0 0 0 0 0  0 0 0 1 0"
          result="gOnly"
        />
        <feColorMatrix
          in="dispB"
          type="matrix"
          values="0 0 0 0 0  0 0 0 0 0  0 0 1 0 0  0 0 0 1 0"
          result="bOnly"
        />
        <feBlend in="rOnly" in2="gOnly" mode="screen" result="rg" />
        <feBlend in="rg" in2="bOnly" mode="screen" />
      </filter>
    </defs>
  </svg>
</template>

<style scoped>
.lg-svg-defs {
  position: fixed;
  width: 0;
  height: 0;
  pointer-events: none;
  overflow: hidden;
}
</style>
