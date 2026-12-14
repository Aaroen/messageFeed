import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { useLayoutChromeStore } from '@/stores/layoutChrome'

const setAgentHeaderHiddenBridge = vi.hoisted(() => vi.fn())

vi.mock('@/composables/useAgentTopBarBridge', () => ({
  setAgentHeaderHidden: setAgentHeaderHiddenBridge,
}))

describe('layoutChrome store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    document.documentElement.className = ''
    setAgentHeaderHiddenBridge.mockReset()
  })

  it('syncs feed and agent header state to the document and back to the bridge', () => {
    const store = useLayoutChromeStore()

    store.setFeedHeaderHidden(true)
    store.setAgentHeaderHidden(true)

    expect(store.feedHeaderHidden).toBe(true)
    expect(store.agentHeaderHidden).toBe(true)
    expect(document.documentElement.classList.contains('feed-header-hidden')).toBe(true)
    expect(document.documentElement.classList.contains('agent-header-hidden')).toBe(true)
    expect(setAgentHeaderHiddenBridge).toHaveBeenLastCalledWith(true)

    store.setFeedHeaderHidden(false)
    store.setAgentHeaderHidden(false)

    expect(store.feedHeaderHidden).toBe(false)
    expect(store.agentHeaderHidden).toBe(false)
    expect(document.documentElement.classList.contains('feed-header-hidden')).toBe(false)
    expect(document.documentElement.classList.contains('agent-header-hidden')).toBe(false)
    expect(setAgentHeaderHiddenBridge).toHaveBeenLastCalledWith(false)
  })

  it('resetHeaders clears both header states', () => {
    const store = useLayoutChromeStore()
    store.setFeedHeaderHidden(true)
    store.setAgentHeaderHidden(true)

    store.resetHeaders()

    expect(store.feedHeaderHidden).toBe(false)
    expect(store.agentHeaderHidden).toBe(false)
    expect(document.documentElement.classList.contains('feed-header-hidden')).toBe(false)
    expect(document.documentElement.classList.contains('agent-header-hidden')).toBe(false)
  })

  it('delivers pane scroll events to subscribers until they unsubscribe', () => {
    const store = useLayoutChromeStore()
    const listener = vi.fn()
    const unsubscribe = store.onPaneScroll(listener)

    store.emitPaneScroll('subscriptions', 128)
    expect(listener).toHaveBeenCalledWith({ tab: 'subscriptions', scrollTop: 128 })

    unsubscribe()
    store.emitPaneScroll('recommendations', 64)
    expect(listener).toHaveBeenCalledTimes(1)
  })

  it('delivers scroll-to-top requests to subscribers until they unsubscribe', () => {
    const store = useLayoutChromeStore()
    const listener = vi.fn()
    const unsubscribe = store.onScrollPaneTop(listener)

    store.requestScrollPaneTop('recommendations')
    expect(listener).toHaveBeenCalledWith('recommendations')

    unsubscribe()
    store.requestScrollPaneTop('subscriptions')
    expect(listener).toHaveBeenCalledTimes(1)
  })
})
