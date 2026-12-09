import { storeToRefs } from 'pinia'
import { computed, onMounted, onUnmounted } from 'vue'

import { useAppMainOutletBindings } from '@/composables/useAppMainOutletBindings'
import { useAppReaderDetailInteractions } from '@/composables/useAppReaderDetailInteractions'
import { useAppReaderStackOutletBindings } from '@/composables/useAppReaderStackOutletBindings'
import { useAppTopChromeOutletState } from '@/composables/useAppTopChromeOutletState'
import { useAppWindowEventListeners } from '@/composables/useAppWindowEventListeners'
import { useClickSuppression } from '@/composables/useClickSuppression'
import { useReaderRouteSync } from '@/composables/useReaderRouteSync'
import { useTopPullState } from '@/composables/useTopPullState'
import { useFeedInteractionStore } from '@/stores/feedInteraction'

export function useAppFeedPullInteractionRuntime() {
  const feedInteraction = useFeedInteractionStore()
  const topPull = useTopPullState()
  const topPulling = topPull.pulling
  const topPullStartedWithChrome = topPull.startedWithChrome
  const {
    pullViewKey,
    pullActive,
    pullOffset,
    pullRefreshing,
    statusText: pullStatusText,
    statusMeta: pullStatusMeta,
  } = storeToRefs(feedInteraction)
  const feedPullBusy = computed(
    () => pullActive.value || pullRefreshing.value || pullOffset.value > 1 || topPulling.value,
  )

  return {
    topPull,
    topPulling,
    topPullStartedWithChrome,
    pullViewKey,
    pullActive,
    pullOffset,
    pullRefreshing,
    pullStatusText,
    pullStatusMeta,
    feedPullBusy,
    getPullViewKey: () => pullViewKey.value,
    getPullActive: () => pullActive.value,
    getPullOffset: () => pullOffset.value,
    getPullRefreshing: () => pullRefreshing.value,
    finishTopPull: topPull.finish,
  }
}

export function useAppShellRuntime(options: {
  clickSuppressionDuration: number
  closeNavigation: () => void
  syncViewportSize: () => void
}) {
  const clickSuppression = useClickSuppression(options.clickSuppressionDuration)

  return {
    handleClickCapture: (event: MouseEvent) => clickSuppression.consume(event),
    suppressFollowingClick: () => clickSuppression.suppressNext(),
    handleKeydown: (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        options.closeNavigation()
      }
    },
    handleResize: () => options.syncViewportSize(),
    resetClickSuppression: clickSuppression.reset,
  }
}

export function useAppReaderRouteSyncBinding(
  options: Parameters<typeof useReaderRouteSync>[0] & {
    bindReaderRouteSync: (readerRouteSync: ReturnType<typeof useReaderRouteSync>) => void
  },
) {
  const { bindReaderRouteSync, ...routeSyncOptions } = options
  const readerRouteSync = useReaderRouteSync(routeSyncOptions)
  bindReaderRouteSync(readerRouteSync)
  return readerRouteSync
}

export function useAppMainOutletRuntime(options: {
  topChrome: Parameters<typeof useAppTopChromeOutletState>[0]
  mainOutlet: Omit<Parameters<typeof useAppMainOutletBindings>[0], 'topChrome'>
}) {
  const topChrome = useAppTopChromeOutletState(options.topChrome)
  const mainOutlet = useAppMainOutletBindings({
    ...options.mainOutlet,
    topChrome,
  })
  return {
    topChrome,
    props: mainOutlet.props,
    listeners: mainOutlet.listeners,
  }
}

type DetailOutletHandlers =
  | 'handleDetailFrameLoad'
  | 'handleDetailProgressDragStart'
  | 'handleDetailProgressDragEnd'
  | 'handleDetailProgressChange'

export function useAppReaderStackOutletRuntime(options: {
  detail: Parameters<typeof useAppReaderDetailInteractions>[0]
  outlet: Omit<Parameters<typeof useAppReaderStackOutletBindings>[0], DetailOutletHandlers>
}) {
  const detailInteractions = useAppReaderDetailInteractions(options.detail)
  const outletBindings = useAppReaderStackOutletBindings({
    ...options.outlet,
    handleDetailFrameLoad: detailInteractions.handleDetailFrameLoad,
    handleDetailProgressDragStart: detailInteractions.handleDetailProgressDragStart,
    handleDetailProgressDragEnd: detailInteractions.handleDetailProgressDragEnd,
    handleDetailProgressChange: detailInteractions.handleDetailProgressChange,
  })
  return {
    props: outletBindings.props,
    listeners: outletBindings.listeners,
    syncDetailContainerMetrics: detailInteractions.syncDetailContainerMetrics,
    handleMessage: detailInteractions.handleMessage,
    clearReaderDetailFrames: detailInteractions.clearReaderDetailFrames,
    loadReaderSettings: detailInteractions.loadReaderSettings,
    handleReaderSettingsChanged: detailInteractions.handleReaderSettingsChanged,
  }
}

export function useAppRuntimeEffects(options: {
  windowEvents: Parameters<typeof useAppWindowEventListeners>[0]
  lifecycle: {
    loadReaderSettings: () => void
    loadTheme: () => void
    installVirtualBackGuard: () => void
    uninstallVirtualBackGuard: () => void
    waitForRouterReady: () => Promise<unknown>
    restoreReaderSession: () => Promise<void> | void
    markReaderSessionReady: () => void
    scheduleReaderURLAndHistorySync: () => void
    saveReaderSessionNow: () => void
    clearRuntimeTimers: Array<() => void>
  }
}) {
  const windowEventListeners = useAppWindowEventListeners(options.windowEvents)

  onMounted(() => {
    options.lifecycle.loadReaderSettings()
    options.lifecycle.loadTheme()
    options.lifecycle.installVirtualBackGuard()
    void options.lifecycle
      .waitForRouterReady()
      .then(() => options.lifecycle.restoreReaderSession())
      .finally(() => {
        options.lifecycle.markReaderSessionReady()
        options.lifecycle.scheduleReaderURLAndHistorySync()
      })
    windowEventListeners.installWindowEventListeners()
  })

  onUnmounted(() => {
    options.lifecycle.saveReaderSessionNow()
    options.lifecycle.uninstallVirtualBackGuard()
    windowEventListeners.uninstallWindowEventListeners()
    for (const clearTimer of options.lifecycle.clearRuntimeTimers) {
      clearTimer()
    }
  })
}
