import { describe, expect, it } from 'vitest'
import { ref } from 'vue'

import type { RectSnapshot } from '@/composables/useReaderSession'
import { useReaderDetailSurfaceMotion } from '@/composables/useReaderDetailSurfaceMotion'

const originRect: RectSnapshot = { left: 0, top: 400, width: 390, height: 120 }
const sourceItemRect: RectSnapshot = { left: 0, top: 200, width: 390, height: 140 }

function setup(options: { rect?: RectSnapshot | null } = {}) {
  const rect = ref<RectSnapshot | null>(options.rect === undefined ? originRect : options.rect)
  const sourceItemTargetRect = ref<RectSnapshot | null>(sourceItemRect)
  const surfaceProgress = ref(0)
  const sourceExitProgress = ref(0)
  const dragging = ref(false)
  const settling = ref(true)
  const motion = useReaderDetailSurfaceMotion({
    originRect: rect,
    sourceItemTargetRect,
    surfaceProgress,
    sourceExitProgress,
    dragging,
    settling,
  })
  return { motion, surfaceProgress, sourceExitProgress, dragging, settling }
}

describe('useReaderDetailSurfaceMotion', () => {
  it('收拢时把面板定位到列表条目原位置', () => {
    const { motion } = setup()
    expect(motion.panelStyle.value.top).toBe('calc(400.00px * 1.0000)')
    expect(motion.panelStyle.value.height).toBe('calc(120.00px + (100% - 120.00px) * 0.0000)')
    expect(motion.panelStyle.value['--detail-reveal']).toBe('0.0000')
    expect(motion.chromeStyle.value.transform).toBe('translate3d(0, -24.00px, 0)')
    expect(motion.actionStyle.value.transform).toBe('translate3d(0, 28.00px, 0)')
  })

  it('展开完成后面板铺满视口并回到原位顶栏', () => {
    const { motion, surfaceProgress } = setup()
    surfaceProgress.value = 1
    expect(motion.panelStyle.value.left).toBe('calc(0.00px * 0.0000)')
    expect(motion.panelStyle.value.top).toBe('calc(400.00px * 0.0000)')
    expect(motion.panelStyle.value.width).toBe('calc(390.00px + (100% - 390.00px) * 1.0000)')
    expect(motion.panelStyle.value.height).toBe('calc(120.00px + (100% - 120.00px) * 1.0000)')
    expect(motion.panelStyle.value['--detail-reveal']).toBe('1.0000')
    expect(motion.chromeStyle.value.transform).toBe('translate3d(0, 0.00px, 0)')
    expect(motion.actionStyle.value.transform).toBe('translate3d(0, 0.00px, 0)')
  })

  it('切订阅源时缩回订阅源列表里的同一条目', () => {
    const { motion, surfaceProgress, sourceExitProgress } = setup()
    sourceExitProgress.value = 0.5
    surfaceProgress.value = 0.5
    expect(motion.panelStyle.value.top).toBe('calc(200.00px * 0.5000)')
    expect(motion.panelStyle.value.height).toBe('calc(140.00px + (100% - 140.00px) * 0.5000)')
  })

  it('缺少条目位置时直接铺满视口', () => {
    const { motion } = setup({ rect: null })
    expect(motion.panelStyle.value.inset).toBe('0')
    expect(motion.panelStyle.value['--detail-reveal']).toBe('1')
  })

  it('拖动中关闭过渡并保持滚动锁', () => {
    const { motion, dragging, settling, surfaceProgress } = setup()
    surfaceProgress.value = 1
    settling.value = false
    expect(motion.settled.value).toBe(true)
    dragging.value = true
    expect(motion.panelStyle.value.transition).toBe('none')
    expect(motion.settled.value).toBe(false)
  })
})
