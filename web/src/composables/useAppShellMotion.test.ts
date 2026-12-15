import { ref } from 'vue'
import { describe, expect, it } from 'vitest'

import { useAppShellMotion } from '@/composables/useAppShellMotion'

function createMotion() {
  return useAppShellMotion({
    feedHeaderHeight: ref(56),
    feedContentSpace: ref(56),
    detailSurfaceProgress: ref(1),
    feedRefreshSettling: ref(false),
    feedChromeSettling: ref(false),
    feedTopPulling: ref(false),
    readerBackDragging: ref(false),
    detailReaderOpen: ref(false),
    detailReturningToFeed: ref(false),
  })
}

describe('useAppShellMotion 页面内容顶栏避让', () => {
  it('页面内容 paddingTop 计入顶部安全区', () => {
    const motion = createMotion()

    expect(motion.pageContentStyle.value.paddingTop).toBe(
      'calc(56.00px + var(--app-content-top-offset, var(--app-content-top-gap, 14px)) + var(--mf-safe-top, 0px))',
    )
  })

  it('页面内容样式不含旧版顶栏背景或阴影', () => {
    const motion = createMotion()

    expect('background' in motion.pageContentStyle.value).toBe(false)
    expect('boxShadow' in motion.pageContentStyle.value).toBe(false)
  })
})
