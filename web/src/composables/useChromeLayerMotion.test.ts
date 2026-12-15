import { describe, expect, it } from 'vitest'

import { useChromeLayerMotion } from '@/composables/useChromeLayerMotion'

describe('useChromeLayerMotion 覆层顶栏', () => {
  it('订阅源顶栏随滚动进度上移并恢复交互', () => {
    const motion = useChromeLayerMotion()

    const hidden = motion.sourceHeaderStyle(0, 86, false)
    expect(hidden.opacity).toBe('0.000')
    expect(hidden.pointerEvents).toBe('none')
    expect(hidden.transform).toContain('-86.00px')

    const visible = motion.sourceHeaderStyle(1, 86, true)
    expect(visible.opacity).toBe('1.000')
    expect(visible.pointerEvents).toBe('auto')
    expect(visible.transition).toContain('transform')
  })

  it('订阅源刷新按钮的旋转状态与下拉进度对应', () => {
    const motion = useChromeLayerMotion()

    expect(motion.refreshIconStyle(true, 0.5)).toEqual({ transform: 'none' })
    expect(motion.refreshIconStyle(false, 0.5).transform).toBe('rotate(150.00deg)')
  })

  it('顶层顶栏样式不再为详情页提升层级', () => {
    const motion = useChromeLayerMotion()

    expect('zIndex' in motion.headerStyle({ progress: 1, headerHeight: 86 })).toBe(false)
  })

  it('顶栏刷新不再写入旧版全宽渐变背景', () => {
    const motion = useChromeLayerMotion()

    expect('background' in motion.headerStyle({ progress: 1, headerHeight: 56, refreshing: true })).toBe(false)
  })

  it('顶部导航按钮位置包含顶部安全区偏移', () => {
    const motion = useChromeLayerMotion()

    expect(motion.navOpenButtonStyle(1, 56, true).top).toBe('calc(var(--mf-safe-top, 0px) + 6.00px)')
  })
})
