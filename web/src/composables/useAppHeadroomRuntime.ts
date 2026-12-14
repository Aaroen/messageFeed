import { nextTick, onBeforeUnmount, onMounted, watch, type ComputedRef, type Ref } from 'vue'
import type { RouteLocationNormalizedLoaded, Router } from 'vue-router'

import { createShellHeadroom } from '@/composables/useShellHeadroom'
import {
  asMobileFeedTabKey,
  beginMobileTabSwitch,
  captureActiveAgentScroll,
  endMobileTabSwitchSoon,
  getMobileFeedTabScroll,
  isMobileDocumentScrollViewport,
  isMobileTabSwitching,
  saveMobileAgentParkedScroll,
  saveMobileFeedTabScroll,
  scrollWindowInstant,
} from '@/composables/useMobileTabScroll'
import { useLayoutChromeStore } from '@/stores/layoutChrome'

export type UseAppHeadroomRuntimeOptions = {
  route: RouteLocationNormalizedLoaded
  router: Router
  windowWidth: Ref<number>
  isFeedRoute: ComputedRef<boolean>
  agentRouteActive: ComputedRef<boolean>
  detailReaderOpen: ComputedRef<boolean>
  sourceReaderOpen: ComputedRef<boolean>
  feedPullActive: ComputedRef<boolean>
  syncFeedScrollTop: (scrollTop: number) => void
  navigateTo: (path: string) => void
}

export function useAppHeadroomRuntime(options: UseAppHeadroomRuntimeOptions) {
  const layoutChrome = useLayoutChromeStore()
  const paneScrollPositions: Record<'subscriptions' | 'recommendations', number> = {
    subscriptions: 0,
    recommendations: 0,
  }

  const feedHeadroom = createShellHeadroom({
    onChange: (hidden) => layoutChrome.setFeedHeaderHidden(hidden),
  })

  const mobileAgentHeadroom = createShellHeadroom({
    onChange: (hidden) => layoutChrome.setAgentHeaderHidden(hidden),
  })

  let mobileScrollRaf = 0

  function resetDesktopFeedHeadroom() {
    if (isMobileDocumentScrollViewport() && !options.agentRouteActive.value) {
      feedHeadroom.reset(typeof window !== 'undefined' ? window.scrollY : 0)
      return
    }
    const activeTab =
      options.route.name === 'subscriptions'
        ? 'subscriptions'
        : options.route.name === 'recommendations'
          ? 'recommendations'
          : null
    feedHeadroom.reset(activeTab ? paneScrollPositions[activeTab] : 0)
  }

  function resetMobileHeadroomBaseline() {
    mobileAgentHeadroom.reset(typeof window !== 'undefined' ? window.scrollY : 0)
    resetDesktopFeedHeadroom()
  }

  function handlePaneScrollEvent(event: Event) {
    const detail = (event as CustomEvent<{ tab?: 'subscriptions' | 'recommendations'; scrollTop?: number }>).detail
    if (!detail?.tab || typeof detail.scrollTop !== 'number') return
    paneScrollPositions[detail.tab] = detail.scrollTop
    if (isMobileDocumentScrollViewport()) return
    if (
      !options.isFeedRoute.value ||
      options.agentRouteActive.value ||
      options.detailReaderOpen.value ||
      options.sourceReaderOpen.value ||
      options.route.name !== detail.tab
    ) {
      return
    }
    options.syncFeedScrollTop(detail.scrollTop)
    if (options.feedPullActive.value) {
      feedHeadroom.reset(detail.scrollTop)
      return
    }
    feedHeadroom.onScroll(detail.scrollTop)
  }

  function handleTopTabNavigate(path: string) {
    if (
      options.route.path === path &&
      (path === '/subscriptions' || path === '/recommendations') &&
      !options.detailReaderOpen.value &&
      !options.sourceReaderOpen.value
    ) {
      const activeTab = asMobileFeedTabKey(options.route.name)
      if (activeTab) {
        saveMobileFeedTabScroll(activeTab, 0)
      }
      feedHeadroom.reset(0)
      layoutChrome.setFeedHeaderHidden(false)
      if (typeof window !== 'undefined') {
        const tab = path === '/subscriptions' ? 'subscriptions' : 'recommendations'
        window.dispatchEvent(new CustomEvent('mf:scroll-pane-top', { detail: { tab } }))
      }
      return
    }
    options.navigateTo(path)
  }

  function flushMobileWindowScroll() {
    mobileScrollRaf = 0
    const mobileActive =
      options.windowWidth.value < 800 &&
      options.isFeedRoute.value &&
      !options.detailReaderOpen.value &&
      !options.sourceReaderOpen.value
    if (!mobileActive) {
      layoutChrome.resetHeaders()
      return
    }
    if (isMobileTabSwitching()) {
      resetMobileHeadroomBaseline()
      return
    }

    const y = window.scrollY
    const isAgent = options.route.name === 'agent'

    if (!isAgent) {
      if (mobileAgentHeadroom.isHidden()) {
        mobileAgentHeadroom.reset(y)
      } else {
        layoutChrome.setAgentHeaderHidden(false)
      }
      const activeTab = asMobileFeedTabKey(options.route.name)
      if (activeTab) {
        saveMobileFeedTabScroll(activeTab, y)
      }
      options.syncFeedScrollTop(y)
      if (options.feedPullActive.value) {
        feedHeadroom.reset(y)
        return
      }
      feedHeadroom.onScroll(y)
      return
    }

    layoutChrome.setFeedHeaderHidden(false)
    saveMobileAgentParkedScroll(y)
    mobileAgentHeadroom.onScroll(y)
  }

  function handleMobileWindowScroll() {
    if (mobileScrollRaf || typeof window === 'undefined') {
      return
    }
    mobileScrollRaf = window.requestAnimationFrame(flushMobileWindowScroll)
  }

  const removeMobileScrollBeforeEach = options.router.beforeEach((to, from) => {
    if (!isMobileDocumentScrollViewport() || to.name === from.name) {
      return
    }
    const fromFeedTab = asMobileFeedTabKey(from.name)
    const toFeedTab = asMobileFeedTabKey(to.name)
    if (fromFeedTab && !options.detailReaderOpen.value && !options.sourceReaderOpen.value) {
      saveMobileFeedTabScroll(fromFeedTab, window.scrollY)
    } else if (from.name === 'agent') {
      captureActiveAgentScroll()
    }
    if (fromFeedTab || from.name === 'agent' || toFeedTab || to.name === 'agent') {
      beginMobileTabSwitch()
    }
  })

  watch(
    () => options.route.name,
    (nextName) => {
      layoutChrome.resetHeaders()
      resetMobileHeadroomBaseline()
      const nextFeedTab = asMobileFeedTabKey(nextName)
      if (!isMobileDocumentScrollViewport()) {
        if (nextFeedTab && !options.detailReaderOpen.value && !options.sourceReaderOpen.value) {
          options.syncFeedScrollTop(paneScrollPositions[nextFeedTab])
        }
        endMobileTabSwitchSoon()
        return
      }
      if (nextFeedTab && !options.detailReaderOpen.value && !options.sourceReaderOpen.value) {
        void nextTick(() => {
          const targetY = getMobileFeedTabScroll(nextFeedTab)
          scrollWindowInstant(targetY)
          resetMobileHeadroomBaseline()
          options.syncFeedScrollTop(typeof window !== 'undefined' ? window.scrollY : targetY)
        })
        return
      }
      if (nextName !== 'agent') {
        endMobileTabSwitchSoon()
      }
    },
  )

  watch(
    () => [options.windowWidth.value < 800, options.detailReaderOpen.value, options.sourceReaderOpen.value],
    () => {
      resetMobileHeadroomBaseline()
      layoutChrome.resetHeaders()
    },
  )

  watch(options.feedPullActive, (pulling) => {
    if (pulling) {
      feedHeadroom.show()
      layoutChrome.setFeedHeaderHidden(false)
    }
  })

  onMounted(() => {
    if (typeof window !== 'undefined') {
      resetMobileHeadroomBaseline()
      window.addEventListener('scroll', handleMobileWindowScroll, { passive: true })
      window.addEventListener('mf:pane-scroll', handlePaneScrollEvent as EventListener)
    }
  })

  onBeforeUnmount(() => {
    removeMobileScrollBeforeEach()
    if (typeof window !== 'undefined') {
      if (mobileScrollRaf) {
        window.cancelAnimationFrame(mobileScrollRaf)
        mobileScrollRaf = 0
      }
      window.removeEventListener('scroll', handleMobileWindowScroll)
      window.removeEventListener('mf:pane-scroll', handlePaneScrollEvent as EventListener)
    }
    feedHeadroom.dispose()
    mobileAgentHeadroom.dispose()
    layoutChrome.resetHeaders()
  })

  return {
    handleTopTabNavigate,
  }
}
