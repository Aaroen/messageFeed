import { createApp, h } from 'vue'
import { describe, expect, it } from 'vitest'

import AppNavigationLayer from '@/components/AppNavigationLayer.vue'

function renderNavigationLayer(pinned?: boolean) {
  const element = document.createElement('div')
  const props = pinned === undefined ? {} : { navOpenButtonPinned: pinned }
  const app = createApp({ render: () => h(AppNavigationLayer, props) })
  app.mount(element)
  return { element, unmount: () => app.unmount() }
}

describe('AppNavigationLayer 导航按钮固定状态', () => {
  it('默认不添加固定类名', () => {
    const mounted = renderNavigationLayer()
    try {
      const button = mounted.element.querySelector('.nav-open-button')
      expect(button).toBeTruthy()
      expect(button?.classList.contains('nav-open-button--pinned')).toBe(false)
    } finally {
      mounted.unmount()
    }
  })

  it('navOpenButtonPinned 为 true 时添加固定类名', () => {
    const mounted = renderNavigationLayer(true)
    try {
      const button = mounted.element.querySelector('.nav-open-button')
      expect(button?.classList.contains('nav-open-button--pinned')).toBe(true)
    } finally {
      mounted.unmount()
    }
  })
})
