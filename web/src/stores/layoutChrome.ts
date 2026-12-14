import { defineStore } from 'pinia'

import { setAgentHeaderHidden as syncAgentHeaderHiddenBridge } from '@/composables/useAgentTopBarBridge'

export type LayoutPaneTab = 'subscriptions' | 'recommendations'
export type PaneScrollDetail = { tab: LayoutPaneTab; scrollTop: number }

// 模块级监听集合，高频滚动不进入 Pinia 响应式追踪
const paneScrollListeners = new Set<(detail: PaneScrollDetail) => void>()
const scrollPaneTopListeners = new Set<(tab: LayoutPaneTab) => void>()

function syncHeaderClass(className: string, hidden: boolean) {
  if (typeof document === 'undefined') return
  document.documentElement.classList.toggle(className, hidden)
}

export const useLayoutChromeStore = defineStore('layoutChrome', {
  state: () => ({
    feedHeaderHidden: false,
    agentHeaderHidden: false,
  }),
  actions: {
    setFeedHeaderHidden(hidden: boolean) {
      this.feedHeaderHidden = hidden
      syncHeaderClass('feed-header-hidden', hidden)
    },
    setAgentHeaderHidden(hidden: boolean) {
      this.agentHeaderHidden = hidden
      syncHeaderClass('agent-header-hidden', hidden)
      syncAgentHeaderHiddenBridge(hidden)
    },
    resetHeaders() {
      this.setFeedHeaderHidden(false)
      this.setAgentHeaderHidden(false)
    },
    emitPaneScroll(tab: LayoutPaneTab, scrollTop: number) {
      paneScrollListeners.forEach((listener) => listener({ tab, scrollTop }))
    },
    onPaneScroll(listener: (detail: PaneScrollDetail) => void) {
      paneScrollListeners.add(listener)
      return () => {
        paneScrollListeners.delete(listener)
      }
    },
    requestScrollPaneTop(tab: LayoutPaneTab) {
      scrollPaneTopListeners.forEach((listener) => listener(tab))
    },
    onScrollPaneTop(listener: (tab: LayoutPaneTab) => void) {
      scrollPaneTopListeners.add(listener)
      return () => {
        scrollPaneTopListeners.delete(listener)
      }
    },
  },
})
