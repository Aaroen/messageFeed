import { defineStore } from 'pinia'

import { setAgentHeaderHidden as syncAgentHeaderHiddenBridge } from '@/composables/useAgentTopBarBridge'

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
  },
})
