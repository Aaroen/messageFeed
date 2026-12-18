import { ref } from 'vue'
import { describe, expect, it } from 'vitest'

import { useAppChromeLayerState } from '@/composables/useAppChromeLayerState'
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

  it('固定导航按钮在顶栏进度为零时仍保持可见和可点击', () => {
    const motion = useChromeLayerMotion()

    const pinned = motion.navOpenButtonStyle(0, 56, false, true)
    expect(pinned.opacity).toBe('1.000')
    expect(pinned.pointerEvents).toBe('auto')
    expect(pinned.visibility).toBe('visible')
    expect(pinned.transform).toContain('0.00px')
    expect(pinned.transform).toContain('scale(1.000)')

    const hidden = motion.navOpenButtonStyle(0, 56, false, false)
    expect(hidden.opacity).toBe('0.000')
    expect(hidden.pointerEvents).toBe('none')
    expect(hidden.visibility).toBe('hidden')
  })

  it('助理桌面视图固定导航按钮，不随页面自动隐藏', () => {
    const layerState = (pinned: boolean, hidden: boolean) => useAppChromeLayerState({
      feedPullActive: ref(false),
      feedPullRefreshing: () => false,
      pullProgress: ref(0),
      pagePullActive: ref(false),
      pagePullRefreshing: ref(false),
      pagePullProgress: ref(0),
      detailReaderOpen: ref(false),
      feedHeaderReturnProgress: ref(0),
      readerBackDragging: ref(false),
      detailBlocksGestures: () => false,
      feedHeaderProgress: ref(0),
      sourcePullActive: ref(false),
      sourcePullRefreshing: () => false,
      sourcePullProgress: ref(0),
      topChromeProgress: ref(0),
      feedHeaderHeight: ref(56),
      feedChromeSettling: ref(false),
      feedRefreshSettling: ref(false),
      feedTopPulling: ref(false),
      feedCornerHidden: ref(hidden),
      navOpenButtonPinned: ref(pinned),
    })

    const pinned = layerState(true, true).navOpenButtonStyle.value
    expect(pinned.opacity).toBe('1.000')
    expect(pinned.pointerEvents).toBe('auto')
    expect(pinned.visibility).toBe('visible')

    const hidden = layerState(false, true).navOpenButtonStyle.value
    expect(hidden.opacity).toBe('0.000')
    expect(hidden.visibility).toBe('hidden')
  })
})
