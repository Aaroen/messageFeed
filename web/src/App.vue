<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, onMounted, provide, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { getCurrentAuth } from '@/api/auth'
import { getFeedItem } from '@/api/feed'
import AppMainOutlet from '@/components/AppMainOutlet.vue'
import AppNavigationLayer from '@/components/AppNavigationLayer.vue'
const AppReaderStackOutlet = defineAsyncComponent(() => import('@/components/AppReaderStackOutlet.vue'))
import BackendMaintenanceBanner from '@/components/BackendMaintenanceBanner.vue'
import LiquidGlassDefs from '@/components/LiquidGlassDefs.vue'
import { useAgentTopBarBridge } from '@/composables/useAgentTopBarBridge'
import { createShellHeadroom } from '@/composables/useShellHeadroom'
import {
  asMobileFeedTabKey,
  beginMobileTabSwitch,
  captureActiveAgentScroll,
  endMobileTabSwitchSoon,
  getMobileFeedTabScroll,
  isMobileDocumentScrollViewport,
  isMobileTabSwitching,
  saveMobileFeedTabScroll,
  scrollWindowInstant,
} from '@/composables/useMobileTabScroll'
import { useChromeState } from '@/composables/useChromeState'
import {
  type FeedSourceKind,
  type ReaderSessionSnapshot,
  type ReaderSource,
} from '@/composables/useReaderSession'
import { useNavigationDrawer } from '@/composables/useNavigationDrawer'
import { useViewportSize } from '@/composables/useViewportSize'
import { useThemeState } from '@/composables/useThemeState'
import { useFeedScrollState } from '@/composables/useFeedScrollState'
import { usePageOutletState } from '@/composables/usePageOutletState'
import { useFeedContentState } from '@/composables/useFeedContentState'
import { useScrollHistory } from '@/composables/useScrollHistory'
import { useDoubleBackGuard } from '@/composables/useDoubleBackGuard'
import { useGestureOriginState } from '@/composables/useGestureOriginState'
import { useNavigationGestureState } from '@/composables/useNavigationGestureState'
import { useRouteRuntimeState } from '@/composables/useRouteRuntimeState'
import { useMotionTimings } from '@/composables/useMotionTimings'
import { useAppRoutePageRuntime } from '@/composables/useAppRoutePageRuntime'
import { appAskAgentKey, appPushRouteKey } from '@/composables/useAppNavigationActions'
import {
  useAppFeedPullInteractionRuntime,
  useAppMainOutletRuntime,
  useAppReaderRouteSyncBinding,
  useAppReaderStackOutletRuntime,
  useAppRuntimeEffects,
  useAppShellRuntime,
} from '@/composables/useAppRuntimeGlue'
import { useAppNavigationRuntime } from '@/composables/useAppNavigationRuntime'
import { useAppChromeRuntime } from '@/composables/useAppChromeRuntime'
import { useAppElementRefs } from '@/composables/useAppElementRefs'
import { useAppReaderSessionRuntime } from '@/composables/useAppReaderSessionRuntime'
import { useAppSwipeGestureRuntime } from '@/composables/useAppSwipeGestureRuntime'
import { useAppReaderStackRuntime } from '@/composables/useAppReaderStackRuntime'
import { useAppReaderPresentationRuntime } from '@/composables/useAppReaderPresentationRuntime'
import { useAppVirtualBackGuard } from '@/composables/useAppVirtualBackGuard'
import { useAppFeedChromeScrollRuntime } from '@/composables/useAppFeedChromeScrollRuntime'
import { useAppReaderNavigationRuntime } from '@/composables/useAppReaderNavigationRuntime'
import { useAppGestureInteractionRuntime } from '@/composables/useAppGestureInteractionRuntime'
import { useAppRuntimeCleanup } from '@/composables/useAppRuntimeCleanup'
import { chromeStyleIsInteractive } from '@/composables/chromeStyleInteractivity'

type SwipeSurface =
  | 'feed:subscriptions'
  | 'feed:recommendations'
  | 'feed:agent'
  | 'reader:detail'
  | 'reader:source'
  | 'page:management'

const route = useRoute()
const router = useRouter()
const currentUserRole = ref('')
const feedContent = useFeedContentState()
const pageOutlet = usePageOutletState()
const scrollHistory = useScrollHistory()
const gestureOrigin = useGestureOriginState()
const navigationGesture = useNavigationGestureState()
const routeRuntime = useRouteRuntimeState()
const readerStackRuntime = useAppReaderStackRuntime()
const {
  sourceReaderContentRef,
  detailContentRef,
  detailFrameRef,
  detailInlineSourceRef,
  sourceReaderScrollTop,
  readerBackDragging,
  readerSource,
  sourceReaderVisible,
  detailItem,
  detailLoading,
  detailError,
  detailSourceKind,
  morphingItemId,
  morphingHeightLockItemId,
  morphingItemHeight,
  detailOpenedFromSourceReader,
  detailHeaderPreviousTitle,
  detailSourceExitProgress,
  detailReturningToFeed,
  detailListReturnCommitted,
  sourceReaderReturnMode,
  detailScrollTop,
  parkedDetailStackDepth,
  sourceReaderBackDetailItemId,
  sourceNotice,
  sourceSubscription,
  sourceTimelinePreloadEnabled,
  detailTransitionRectsLocked,
  detailFeedOriginLocked,
  sourceReaderMounted,
  sourceReaderOpen,
  detailReaderOpen,
  sourceReaderUnderDetail,
  detailSurfaceProgress,
  detailScrollMax,
  detailReadingProgress,
  detailProgressVisible,
  feedItemPreviewProgress,
  detailFeedHeaderReturnProgress,
  detailParkedBehindSource,
  detailChromeVisible,
  detailCommittedListReturn,
  hasDetailParkedBehindSource,
  hasParkedDetailSourceState,
  sourceReaderShouldReturnToDetail,
  sourceReaderCanRestoreReturnOnCancel,
  createReaderStackSessionSnapshot,
  applyReaderStackSessionSnapshot,
  pushParkedDetailSnapshot,
  restorePreviousParkedDetail: restoreReaderStackPreviousParkedDetail,
  restorePreviousParkedDetailIfReaderClosed,
  restoreSourceReaderBackTargetState,
  prepareSourceReaderReturnDragState,
  clearHiddenSourceCleanupTimer,
  scheduleHiddenSourceReaderCleanupWithDelay,
  openSourceReaderState,
  closeVisibleSourceReaderState,
  clearSourceReaderState,
  clearDetailEntryTimer,
  openItemReaderWithTransition,
  finishOpenItemReaderLoad,
  applyDetailFeedOriginRectState,
  applyDetailSourceTransitionRectsState,
  applyVisibleSourceReturnTargetState,
  clearMorphingHeightUnlockTimer,
  restoreMorphingItemContentWithDelay,
  revealSourceReaderUnderDetailState,
  clearReaderStackTimers,
  updateSourceReaderScrollTopState,
  updateDetailScrollMetricsState,
  updateDetailScrollTopState,
  updateDetailFrameContentHeightState,
  setDetailProgressDraggingState,
  closeItemReaderWithTransition,
  collapseItemReaderWithDelay,
  restoreItemReaderExpansionWithDelay,
  restoreDetailFromSourceSwipeWithDelay,
  completeDetailToSourceReaderWithDelay,
  restoreParkedSourceReaderWithDelay,
  restoreDetailFromParkedSourceWithDelay,
  dismissSourceReaderWithDelay,
  readerBackSwipeCandidateActive,
  readerBackSwipeTrackingActive,
  resetReaderBackSwipeDragState,
  resetReaderBackSwipeCandidateState,
  beginReaderBackSwipeCandidateState,
  updateReaderBackSwipeDragState,
  readerBackSwipeFinishResult,
  readerBackSwipeCancelResult,
  applyReaderBackSwipeAction,
  readerBackSwipeTransitionBeginPayload,
  readerBackSwipeTransitionUpdatePayload,
  beginReaderBackSwipeDragState,
  detailBlocksGestures,
  setSourceReaderContentElement: setSourceReaderContentElementState,
  setDetailContentElement: setDetailContentElementState,
  setDetailInlineSourceElement: setDetailInlineSourceElementState,
  setDetailFrameElement: setDetailFrameElementState,
  scrollSourceReaderContentTo: scrollSourceReaderContentElementTo,
  scrollDetailContentTo: scrollDetailContentElementTo,
  setSourceTimelinePreloadEnabledState,
  clearReaderStretchAnchorsIfIdle,
  setSourceCatalogEntryState,
  setSourceSubscriptionState,
  setSourceSubscriptionLoadingState,
  setSourceNoticeState,
  sourceToggleLabel,
  sourceToggleActive,
  sourceToggleDisabled,
  clearSourceSubscriptionRuntime,
  resetSourceSubscriptionState,
  loadSourceReaderSubscription,
  toggleSourceReaderSubscription,
} = readerStackRuntime
const feedScroll = useFeedScrollState()
const feedScrollTop = feedScroll.scrollTop
const sourceTimelineId = computed(() => {
  const source = readerSource.value
  const subscription = sourceSubscription.value
  if (!source || source.kind !== 'recommendations' || subscription?.status !== 'active') {
    return 0
  }
  return subscription.id
})
const activeTopTabKey = computed(() => (route.meta.section === 'agent' ? 'agent' : route.name))

function syncFeedScrollTop(scrollTop: number) {
  feedScroll.update(scrollTop)
  scrollHistory.set('feed', scrollTop)
}

function syncMountedSurfaceScroll(
  surface: 'feed' | 'page' | 'source' | 'detail',
  element: HTMLElement | null,
) {
  if (!element || typeof window === 'undefined') {
    return
  }

  window.requestAnimationFrame(() => {
    feedChromeScrollRuntime.syncSurfaceScroll(surface, element)
  })
}

function setFeedContentElementSynced(element: HTMLElement | null) {
  feedContent.setContentElement(element)
  if (element) {
    syncFeedScrollTop(element.scrollTop)
    syncMountedSurfaceScroll('feed', element)
  }
}

function scrollFeedContentToSynced(scrollTop: number) {
  if (isMobileDocumentScrollViewport() && !agentRouteActive.value) {
    const restored = scrollWindowInstant(scrollTop)
    const activeTab = asMobileFeedTabKey(route.name)
    if (activeTab) {
      saveMobileFeedTabScroll(activeTab, restored)
    }
    syncFeedScrollTop(restored)
    return
  }
  feedContent.scrollTo(scrollTop)
  syncFeedScrollTop(feedContent.currentScrollTop())
}

function setSourceReaderContentElementSynced(element: HTMLElement | null) {
  setSourceReaderContentElementState(element)
  if (element) {
    scrollHistory.set('source', sourceReaderScrollTop.value)
    syncMountedSurfaceScroll('source', element)
  }
}

function setPageContentElementSynced(element: HTMLElement | null) {
  pageOutlet.setContentElement(element)
  if (element) {
    syncMountedSurfaceScroll('page', element)
  }
}

function setDetailContentElementSynced(element: HTMLElement | null) {
  setDetailContentElementState(element)
  if (element) {
    scrollHistory.set('detail', detailScrollTop.value)
    syncMountedSurfaceScroll('detail', element)
  }
}

function scrollSourceReaderContentToSynced(scrollTop: number) {
  const restored = scrollSourceReaderContentElementTo(scrollTop)
  if (restored) {
    scrollHistory.set('source', sourceReaderScrollTop.value)
  }
  return restored
}

function scrollDetailContentToSynced(scrollTop: number) {
  const restored = scrollDetailContentElementTo(scrollTop)
  if (restored) {
    scrollHistory.set('detail', detailScrollTop.value)
  }
  return restored
}

const chromeState = useChromeState()
const topChromeProgress = chromeState.progress
const topChromePhase = chromeState.phase
const feedContentCollapsed = chromeState.contentCollapsed
const feedChromeSettling = chromeState.settling
const viewportSize = useViewportSize({ defaultWidth: 1440, defaultHeight: 900 })
const windowWidth = viewportSize.width
const windowHeight = viewportSize.height
const motionTimings = useMotionTimings()
const clickSuppressionDuration = motionTimings.clickSuppressionDuration
const motionQuickDuration = motionTimings.quickDuration
const motionNormalDuration = motionTimings.normalDuration
const motionStretchAnchorClearDuration = motionTimings.stretchAnchorClearDuration
const motionHeaderSwapDuration = motionTimings.headerSwapDuration
const motionReaderDuration = motionTimings.readerDuration
const topChromeSettleDuration = motionTimings.topChromeSettleDuration
const topRefreshSettleDuration = motionTimings.topRefreshSettleDuration
const navigationDrawerSettleDuration = motionTimings.navigationDrawerSettleDuration
const sourceReaderCloseCleanupDelay = motionTimings.sourceReaderCloseCleanupDelay
const topRefreshNoticeDelay = motionTimings.topRefreshNoticeDelay
const detailFrameMetricsInitialDelay = motionTimings.detailFrameMetricsInitialDelay
const detailFrameMetricsSettledDelay = motionTimings.detailFrameMetricsSettledDelay
const readerScrollRestoreRetryDelay = motionTimings.readerScrollRestoreRetryDelay
const readerScrollRestoreSettledDelay = motionTimings.readerScrollRestoreSettledDelay
const readerMorphDuration = motionTimings.readerMorphDuration
const readerRectRetryDelay = motionTimings.readerRectRetryDelay
const motionDelay = motionTimings.delay
const navigationDrawer = useNavigationDrawer({
  windowWidth,
  resolveDelay: motionDelay,
  settleDuration: navigationDrawerSettleDuration,
})
const navigationOpen = navigationDrawer.open
const navigationProgress = navigationDrawer.progress
const navigationWidth = navigationDrawer.width
const navigationVisible = navigationDrawer.visible
const navigationPanelStyle = navigationDrawer.panelStyle
const navigationScrimStyle = navigationDrawer.scrimStyle
const themeState = useThemeState()
const darkTheme = themeState.dark
const toggleTheme = themeState.toggle
const feedPullInteraction = useAppFeedPullInteractionRuntime()
const feedTopPull = feedPullInteraction.topPull
const finishFeedTopPull = feedPullInteraction.finishTopPull
const homeBackGuard = useDoubleBackGuard(motionTimings.homeExitDoubleBackTimeout)
const {
  bindReaderRouteSync,
  scheduleReaderURLAndHistorySync,
  rememberSourceScrollTop,
  rememberDetailScrollTop,
  clearReaderSessionScrollRestoreTimers,
  readerSession,
  saveReaderSessionNow,
  scheduleReaderSessionSave,
  restoreReaderSession,
} = useAppReaderSessionRuntime({
  feedScrollTop,
  topChromeProgress,
  feedContentCollapsed,
  scrollRestoreRetryDelay: readerScrollRestoreRetryDelay,
  scrollRestoreSettledDelay: readerScrollRestoreSettledDelay,
  createReaderStackSessionSnapshot,
  restoreFeedScrollTop: (scrollTop) => {
    syncFeedScrollTop(scrollTop)
  },
  restoreChromeSnapshot: (snapshot) => {
    chromeState.restoreSnapshot(snapshot)
  },
  applyReaderStackSessionSnapshot,
  loadSourceReaderSubscription,
  scrollFeedContentTo: (scrollTop) => {
    scrollFeedContentToSynced(scrollTop)
  },
  scrollSourceReaderContentTo: scrollSourceReaderContentToSynced,
  scrollDetailContentTo: scrollDetailContentToSynced,
  syncDetailContainerMetrics: () => {
    syncDetailContainerMetrics()
  },
  getRouteFullPath: () => route.fullPath,
  rememberScrollTop: (surface, scrollTop) => {
    scrollHistory.set(surface, scrollTop)
  },
  canSaveReaderSession: routeRuntime.canSaveReaderSession,
})

const routePageRuntime = useAppRoutePageRuntime(route)
const {
  selectedKeys,
  pageTitle,
  isFeedRoute,
  cornerButtonLabel,
  pagePullState,
  pagePullOffset,
  pagePullRefreshing,
  pagePullProgress,
  pageContentInnerStyle,
  pagePullStatusText,
  pagePullStatusMeta,
} = routePageRuntime
const virtualBackGuard = useAppVirtualBackGuard({
  route,
  router,
  navigationVisible,
  sourceReaderOpen,
  detailReaderOpen,
  detailOpenedFromSourceReader,
  isFeedRoute,
  homeBackGuard,
  hasParkedDetailSourceState,
  detailCommittedListReturn,
  sourceReaderShouldReturnToDetail,
  closeNavigation: () => closeNavigation(),
  collapseItemReader: () => collapseItemReader(),
  restoreSourceReaderBackTarget: () => restoreSourceReaderBackTarget(),
  closeSourceReader: () => closeSourceReader(),
  goHome: (options) => goHome(options),
  getRouteFullPath: () => route.fullPath,
  canHandleNavigation: routeRuntime.canHandleNavigation,
  onBackConsumed: () => {
    scheduleReaderSessionSave()
    if (
      !isFeedRoute.value &&
      !navigationVisible.value &&
      !sourceReaderOpen.value &&
      !detailReaderOpen.value &&
      !hasParkedDetailSourceState()
    ) {
      return
    }
    scheduleReaderURLAndHistorySync(true)
  },
})
const readerRouteSync = useAppReaderRouteSyncBinding({
  bindReaderRouteSync,
  route,
  router,
  canSync: () => routeRuntime.canSyncReaderRoute(readerSession.restoring.value || readerRouteQueryRestore.restoring.value),
  getReaderSource: () => readerSource.value,
  isSourceReaderOpen: () => sourceReaderOpen.value,
  getDetailItemID: () => detailItem.value?.id,
  getDetailCatalogID: () => detailItem.value?.catalog_id,
  getDetailSourceKind: () => detailSourceKind.value,
  setProgrammaticRouteNavigation: routeRuntime.setProgrammaticNavigation,
  syncVirtualHistoryState: virtualBackGuard.syncHistoryState,
})
const {
  swipePhase,
  swipeDirection,
  swipeProgress,
  swipeIsBlocked,
  beginSwipeTransition,
  updateSwipeTransition,
  settleSwipeTransition,
  scheduleSwipeReset,
  resetSwipeTransition,
  feedPagerTransition,
  viewDragOffset,
  viewSwipeCandidateActive,
  viewSwipeActive,
  activeFeedIndex,
  activeFeedSurface,
  feedTabLensStyle,
  feedVisualActiveKey,
  feedTrackStyle,
  resetFeedViewSwipeTracking,
  clearFeedViewStartedWithHiddenChrome,
  resetFeedPagerTransition,
  isHorizontalSwipe,
  isViewHorizontalSwipe,
  isNavigationDrag,
  isBackHorizontalSwipe,
  shouldCancelTopPull,
  shouldWaitForTopPull,
  canStartViewSwipe,
  canStartNavigationOpen,
  isScrollableSwipeTarget,
} = useAppSwipeGestureRuntime<SwipeSurface>({
  getActiveKey: () => activeTopTabKey.value,
  windowWidth,
  isFeedRoute,
  detailReaderOpen,
  navigationVisible,
  sourceReaderOpen,
  isSubscriptionsRoute: () => route.name === 'subscriptions',
  detailBlocksGestures,
  feedPullBusy: feedPullInteraction.feedPullBusy,
})
const chromeRuntime = useAppChromeRuntime({
  feed: {
    pullActivity: {
      isFeedRoute,
      pagePullRefreshing,
      pagePullOffset,
      sourceReaderOpen,
    },
    layout: {
      isFeedRoute,
      feedScrollTop,
      topChromePhase,
      topChromeProgress,
      viewSwipeActive,
      detailReaderOpen,
      feedContentCollapsed,
      detailFeedHeaderReturnProgress,
    },
    shellMotion: {
      detailSurfaceProgress,
      feedChromeSettling,
      readerBackDragging,
      detailReaderOpen,
      detailReturningToFeed,
    },
    visibility: {
      isFeedRoute,
      topChromeProgress,
      detailReaderOpen,
      sourceReaderOpen,
      detailChromeVisible,
    },
  },
  feedPull: feedPullInteraction,
  visual: {
    pagePullRefreshing,
    pagePullProgress,
    detailReaderOpen,
    readerBackDragging,
    detailBlocksGestures,
    sourceReaderVisible,
    sourceReaderUnderDetail,
    topChromeProgress,
    feedChromeSettling,
  },
  feedRefreshCompletion: {
    isFeedRoute,
    detailReaderOpen,
    sourceReaderOpen,
    sourceReaderVisible,
    sourceReaderUnderDetail,
    navigationVisible,
  },
  mainClass: {
    isFeedRoute,
    isAgentRoute: computed(() => route.name === 'agent'),
  },
  topChromeActions: {
    sourceReaderOpen,
    sourceReaderScrollTop,
    isFeedRoute,
    feedScrollTop,
    topChromeSettleDuration,
    resolveDelay: motionDelay,
    setChromeVisible: chromeState.setVisible,
    setChromeCollapsedHidden: chromeState.setCollapsedHidden,
    setChromeOverlayProgress: chromeState.setOverlayProgress,
    currentPageScrollTop: pageOutlet.currentScrollTop,
    settlePagePullOffset: pagePullState.settleOffset,
  },
})
const feedPullActive = chromeRuntime.feedPullActive
const feedPullRefreshing = chromeRuntime.feedPullRefreshing
const feedRefreshCompletionRuntime = chromeRuntime.feedRefreshCompletion
const pagePullActive = chromeRuntime.pagePullActive
const foregroundSourcePullActive = chromeRuntime.foregroundSourcePullActive
const sourcePullRefreshing = chromeRuntime.sourcePullRefreshing
const feedOrSourcePullActive = chromeRuntime.feedOrSourcePullActive
const pullProgress = chromeRuntime.pullProgress
const sourcePullProgress = chromeRuntime.sourcePullProgress
const feedHeaderHeight = chromeRuntime.feedHeaderHeight
const feedHeaderProgress = chromeRuntime.feedHeaderProgress
const freezeFeedBodyDuringTopRefresh = chromeRuntime.freezeFeedBodyDuringTopRefresh
const feedHeaderReturnProgress = chromeRuntime.feedHeaderReturnProgress
const mainStyle = chromeRuntime.mainStyle
const feedContentStyle = chromeRuntime.feedContentStyle
const pageContentStyle = chromeRuntime.pageContentStyle
const detailHeaderVisible = chromeRuntime.detailHeaderVisible
const pullStatusText = chromeRuntime.pullStatusText
const pullStatusMeta = chromeRuntime.pullStatusMeta
const pullStatusStyle = chromeRuntime.pullStatusStyle
const pullIconStyle = chromeRuntime.pullIconStyle
const pagePullStatusStyle = chromeRuntime.pagePullStatusStyle
const pagePullIconStyle = chromeRuntime.pagePullIconStyle
const feedTabsLayerStyle = chromeRuntime.feedTabsLayerStyle
const sourcePullStatusStyle = chromeRuntime.sourcePullStatusStyle
const sourcePullIconStyle = chromeRuntime.sourcePullIconStyle
const sourceHeaderStyle = chromeRuntime.sourceHeaderStyle
const detailHeaderLayerStyle = chromeRuntime.detailHeaderLayerStyle
const pageTitleLayerStyle = chromeRuntime.pageTitleLayerStyle
const sourceMainLayerStyle = chromeRuntime.sourceMainLayerStyle
const headerClass = chromeRuntime.headerClass
const headerStyle = chromeRuntime.headerStyle
const topChromeInteractive = computed(() => chromeStyleIsInteractive(headerStyle.value))
const navOpenButtonStyle = chromeRuntime.navOpenButtonStyle
const navOpenButtonInteractive = computed(() => chromeStyleIsInteractive(navOpenButtonStyle.value))
const mainClass = chromeRuntime.mainClass
const topChromeActions = chromeRuntime.topChromeActions
type TopChromeGestureReturnOptions = Parameters<typeof chromeState.beginGestureReturn>[0]

function syncFeedChromeScrollTopFromContent() {
  if (!isFeedRoute.value || !feedContent.contentElement.value) {
    return
  }

  syncFeedScrollTop(feedContent.currentScrollTop())
}

function setTopChromeVisible(visible: boolean) {
  if (visible) {
    syncFeedChromeScrollTopFromContent()
  }
  topChromeActions.setTopChromeVisible(visible)
}

const hideTopChromeForScroll = topChromeActions.hideTopChromeForScroll
function showTopChromeOverlay() {
  syncFeedChromeScrollTopFromContent()
  topChromeActions.showTopChromeOverlay()
}

const hideTopChromeOverlay = topChromeActions.hideTopChromeOverlay
function setTopChromeOverlayProgress(progress: number) {
  if (progress > 0.01) {
    syncFeedChromeScrollTopFromContent()
  }
  topChromeActions.setTopChromeOverlayProgress(progress)
}

function beginTopChromeGestureReturn(options?: TopChromeGestureReturnOptions) {
  syncFeedChromeScrollTopFromContent()
  chromeState.beginGestureReturn(options)
}

function showTopChromeForVerticalSwipe() {
  if (topChromeProgress.value >= 0.99 && !feedContentCollapsed.value) {
    return
  }

  beginTopChromeGestureReturn({
    settleDelayMS: motionDelay(topChromeSettleDuration),
    preserveContentCollapsed: true,
  })
}

const collapseTopChrome = topChromeActions.collapseTopChrome
const currentContentScrollTop = topChromeActions.currentContentScrollTop
const settlePagePullOffset = topChromeActions.settlePagePullOffset
const readerPresentationRuntime = useAppReaderPresentationRuntime({
  readerStack: readerStackRuntime,
  viewport: {
    windowWidth,
    windowHeight,
  },
  chrome: {
    feedHeaderHeight,
    topChromePhase,
    topChromeProgress,
    feedContentCollapsed,
    feedChromeSettling,
    detailHeaderVisible,
    detailHeaderLayerStyle,
  },
  theme: {
    darkTheme,
  },
  source: {
    foregroundPullActive: foregroundSourcePullActive,
  },
  timings: {
    resolveDelay: motionDelay,
    detailFrameMetricsInitialDelay,
    detailFrameMetricsSettledDelay,
  },
})
const readerMotionState = readerPresentationRuntime.readerMotion
const detailFrameId = readerMotionState.detailFrameId
const readerMorphVisibilityState = readerPresentationRuntime.readerMorph
const readerDetailHeaderState = readerPresentationRuntime.readerDetailHeader

const {
  managementItems,
  feedTabs,
  resetGestureTracking,
  pushRoute,
  replaceRoute,
  settleNavigation,
  closeNavigation,
  handleMenuClick,
  goHome,
  handleCornerButtonClick,
  navigateTo,
} = useAppNavigationRuntime({
  router,
  routeRuntime,
  navigationDrawer,
  feedPagerTransition,
  clearGesturePointer: gestureOrigin.clearActivePointer,
  resetNavigationGesture: navigationGesture.reset,
  resetFeedViewSwipeTracking,
  resetFeedViewPointerTracking: feedPagerTransition.endPointerTracking,
  clearFeedViewStartedWithHiddenChrome,
  resetReaderBackSwipeCandidate: resetReaderBackSwipeCandidateState,
  setChromeStableVisible: chromeState.setStableVisible,
  motionDelay,
  motionNormalDuration,
})

provide(appPushRouteKey, pushRoute)
provide(appAskAgentKey, (itemID: number) => {
  if (detailReaderOpen.value) collapseItemReader()
  if (sourceReaderOpen.value) closeSourceReader()
  void pushRoute(`/agent?feed_item=${itemID}`)
})

const visibleManagementItems = computed(() =>
  managementItems.filter((item) => !item.ownerOnly || currentUserRole.value === 'owner'),
)

async function refreshNavigationAuth() {
  try {
    const auth = await getCurrentAuth({ silent: true })
    currentUserRole.value = auth.authenticated ? auth.user?.role || '' : ''
  } catch {
    currentUserRole.value = ''
  }
}

onMounted(() => {
  void refreshNavigationAuth()
})

const feedTabKeys = new Set(['subscriptions', 'recommendations', 'agent'])

watch(
  () => route.name,
  (name, previousName) => {
    if (feedTabKeys.has(String(name)) && feedTabKeys.has(String(previousName))) {
      return
    }
    void refreshNavigationAuth()
  },
)

const {
  handleClickCapture,
  suppressFollowingClick,
  handleKeydown,
  handleResize,
  resetClickSuppression,
} = useAppShellRuntime({
  clickSuppressionDuration,
  closeNavigation,
  syncViewportSize: () => viewportSize.sync(),
})

const {
  setSourceReaderContentElement,
  setFeedContentElement,
  setPageContentElement,
  setPageViewInstance,
  detailFrameViewportOffset,
  setDetailContentElement,
  setDetailInlineSourceElement,
  setDetailFrameElement,
} = useAppElementRefs({
  detailFrameRef,
  setSourceReaderContentElement: setSourceReaderContentElementSynced,
  setFeedContentElement: setFeedContentElementSynced,
  setPageContentElement: setPageContentElementSynced,
  setPageViewInstance: pageOutlet.setViewInstance,
  setDetailContentElement: setDetailContentElementSynced,
  setDetailInlineSourceElement: setDetailInlineSourceElementState,
  setDetailFrameElement: setDetailFrameElementState,
})

const readerNavigationRuntime = useAppReaderNavigationRuntime({
  transitionRects: {
    sourceReaderContentRef,
    detailInlineSourceRef,
    detailItem,
    detailFeedOriginLocked,
    detailTransitionRectsLocked,
    retryDelay: readerRectRetryDelay,
    activeFeedIndex,
    findFeedItemElement: feedContent.findItemElement,
    applyDetailFeedOriginRectState,
    applyDetailSourceTransitionRectsState,
    applyVisibleSourceReturnTargetState,
  },
  stackActions: {
    quickDuration: motionQuickDuration,
    restoreMorphingItemContentWithDelay,
    scheduleHiddenSourceReaderCleanupWithDelay,
    restorePreviousParkedDetail: restoreReaderStackPreviousParkedDetail,
    rememberDetailScrollTop,
  },
  open: {
    sourceOpen: {
      openSourceReaderState,
      getReaderSource: () => readerSource.value,
      clearHiddenSourceCleanupTimer,
      setTopChromeVisible,
      loadSourceReaderSubscription,
      resetSourceSubscriptionState,
      rememberSourceScrollTop,
      scrollSourceReaderContentElementTo: scrollSourceReaderContentToSynced,
    },
    sourceReveal: {
      detailItem,
      detailSourceKind,
      readerSource,
      setTopChromeVisible,
      revealSourceReaderUnderDetailState,
    },
    itemOpen: {
      detailItem,
      detailSourceKind,
      sourceReaderOpen,
      readerSource,
      headerSwapDuration: motionHeaderSwapDuration,
      detailEntryDuration: readerMorphDuration,
      resolveDelay: motionDelay,
      openItemReaderWithTransition,
      loadFeedItem: getFeedItem,
      finishOpenItemReaderLoad,
      setChromeStableVisible: chromeState.setStableVisible,
      finishFeedTopPull,
      rememberDetailScrollTop,
      scrollDetailContentElementTo: scrollDetailContentToSynced,
      scheduleReaderSessionSave,
    },
  },
  sourceClose: {
    parkedRestore: {
      detailReaderOpen,
      readerDuration: motionReaderDuration,
      resolveDelay: motionDelay,
      suppressFollowingClick,
      restoreDetailFromParkedSourceWithDelay,
      clearMorphingHeightUnlockTimer,
      setTopChromeVisible,
    },
    sourceClose: {
      sourceReaderOpen,
      detailReaderOpen,
      isFeedRoute,
      sourceReaderCloseCleanupDelay,
      sourceReaderShouldReturnToDetail,
      hasDetailParkedBehindSource,
      restorePreviousParkedDetailIfReaderClosed,
      restoreSourceReaderBackTargetState,
      closeVisibleSourceReaderState,
      clearSourceReaderState,
      resetSourceSubscriptionState,
      rememberDetailScrollTop,
      setTopChromeVisible,
    },
  },
  close: {
    backSwipeReset: {
      readerBackDragging,
      stretchAnchorClearDuration: motionStretchAnchorClearDuration,
      resetReaderBackSwipeDragState,
      resetPageSideMotion: pagePullState.resetSideMotion,
      clearReaderStretchAnchorsIfIdle,
      clearPageStretchAnchorIfIdle: pagePullState.clearStretchAnchorIfIdle,
    },
    itemClose: {
      detailReaderOpen,
      isFeedRoute,
      readerDuration: motionReaderDuration,
      resolveDelay: motionDelay,
      detailCommittedListReturn,
      hasDetailParkedBehindSource,
      clearDetailEntryTimer,
      closeItemReaderWithTransition,
      collapseItemReaderWithDelay,
      setTopChromeVisible,
      suppressFollowingClick,
      scheduleReaderURLAndHistorySync,
    },
    restoreActions: {
      normalDuration: motionNormalDuration,
      readerDuration: motionReaderDuration,
      resolveDelay: motionDelay,
      restoreParkedSourceReaderWithDelay,
      restoreItemReaderExpansionWithDelay,
      restoreDetailFromSourceSwipeWithDelay,
      completeDetailToSourceReaderWithDelay,
      setTopChromeVisible,
    },
  },
})
const openSourceReader = readerNavigationRuntime.openSourceReader
const showSourceReaderUnderDetail = readerNavigationRuntime.showSourceReaderUnderDetail
const openItemReader = readerNavigationRuntime.openItemReader

const readerRouteQueryRestore = readerNavigationRuntime.installRouteQueryRestore({
  route,
  restoreReaderSession,
})
const restoreReaderStateOnLoad = readerRouteQueryRestore.restoreReaderStateOnLoad

const restoreDetailFromParkedSource = readerNavigationRuntime.restoreDetailFromParkedSource
const restoreSourceReaderBackTarget = readerNavigationRuntime.restoreSourceReaderBackTarget
const closeSourceReader = readerNavigationRuntime.closeSourceReader
const finishCommittedListReturnForGesture = readerNavigationRuntime.finishCommittedListReturnForGesture
const closeItemReader = readerNavigationRuntime.closeItemReader
const collapseItemReader = readerNavigationRuntime.collapseItemReader
const readerBackLabel = computed(() => {
  if (!detailReaderOpen.value && !sourceReaderOpen.value) return undefined
  if (detailReaderOpen.value && detailOpenedFromSourceReader.value) return '返回来源'
  if (sourceReaderShouldReturnToDetail()) return '返回文章'
  if (route.name === 'subscriptions') return '返回订阅'
  if (route.name === 'recommendations') return '返回推荐'
  return '返回列表'
})

watch(() => route.fullPath, (_path, previousPath) => {
  if (!routeRuntime.canHandleNavigation()) return
  const previous = router.resolve(previousPath)
  const wasReadingFeed = (previous.name === 'subscriptions' || previous.name === 'recommendations') &&
    Boolean(previous.query.item || previous.query.source)
  if (wasReadingFeed && !route.query.item && detailReaderOpen.value) closeItemReader()
  if (wasReadingFeed && !route.query.source && sourceReaderOpen.value) closeSourceReader()
  if ((route.name === 'subscriptions' || route.name === 'recommendations') &&
    (route.query.item !== previous.query.item || route.query.source !== previous.query.source) &&
    (route.query.item || route.query.source)) {
    void readerRouteQueryRestore.restoreReaderRouteQueryState().finally(() => scheduleReaderURLAndHistorySync())
  }
}, { flush: 'sync' })
const resetBackSwipeOffset = readerNavigationRuntime.resetBackSwipeOffset
const clearBackSwipeStretchAnchorTimer = readerNavigationRuntime.clearBackSwipeStretchAnchorTimer
const restoreParkedSourceReader = readerNavigationRuntime.restoreParkedSourceReader
const restoreItemReaderExpansion = readerNavigationRuntime.restoreItemReaderExpansion
const restoreDetailFromSourceSwipe = readerNavigationRuntime.restoreDetailFromSourceSwipe
const completeDetailToSourceReader = readerNavigationRuntime.completeDetailToSourceReader
const refreshDetailFeedOriginRect = readerNavigationRuntime.refreshDetailFeedOriginRect
const captureDetailSourceTransitionRects = readerNavigationRuntime.captureDetailSourceTransitionRects
const captureVisibleSourceReturnTarget = readerNavigationRuntime.captureVisibleSourceReturnTarget
const clearDetailSourceTransitionRectCapture =
  readerNavigationRuntime.clearDetailSourceTransitionRectCapture

const gestureInteractionRuntime = useAppGestureInteractionRuntime<SwipeSurface, typeof activeFeedSurface.value>({
  feedView: {
    topChromeProgress,
    feedContentCollapsed,
    feedScrollTop,
    feedHeaderHeight,
    motionNormalDuration,
    resolveDelay: motionDelay,
    beginSwipeTransition,
    updateSwipeTransition,
    settleSwipeTransition,
    scheduleSwipeReset,
    swipeTransitionBeginPayload: feedPagerTransition.swipeTransitionBeginPayload,
    swipeTransitionUpdatePayload: feedPagerTransition.swipeTransitionUpdatePayload,
    finishSwipeResult: feedPagerTransition.finishSwipeResult,
    settleFinishedSwipe: feedPagerTransition.settleFinishedSwipe,
    markStartedWithHiddenChrome: feedPagerTransition.markStartedWithHiddenChrome,
    beginTopChromeGestureReturn,
    hideTopChromeOverlay,
    pushRoute,
    topChromeGestureSettleDelayMS: motionDelay(topChromeSettleDuration),
  },
  readerBackSwipe: {
    pagePull: pagePullState,
    transition: {
      activeFeedSurface,
      pageReturnSurface: 'feed:recommendations',
      beginSwipeTransition,
      updateSwipeTransition,
      transitionBeginPayload: readerBackSwipeTransitionBeginPayload,
      transitionUpdatePayload: readerBackSwipeTransitionUpdatePayload,
    },
    drag: {
      topChromeProgress,
      feedContentCollapsed,
      navigationProgress,
      sourceTimelinePreloadEnabled,
      detailItem,
      readerSource,
      detailSourceKind,
      readerBackSwipeCandidateActive,
      readerBackSwipeTrackingActive,
      windowWidth,
      chromeSettleDuration: topChromeSettleDuration,
      resolveDelay: motionDelay,
      gestureOrigin,
      resetGestureTracking,
      beginReaderBackSwipeCandidateState,
      prepareSourceReaderReturnDragState,
      rememberDetailScrollTop,
      captureVisibleSourceReturnTarget,
      openSourceReader,
      beginReaderBackSwipeDragState,
      updateReaderBackSwipeDragState,
      cancelNavigationCandidates: navigationGesture.cancelCandidates,
      cancelViewSwipeCandidate: feedPagerTransition.cancelViewSwipeCandidate,
      isBackHorizontalSwipe,
      suppressFollowingClick,
      beginTopChromeGestureReturn,
      refreshDetailFeedOriginRect,
      captureDetailSourceTransitionRects,
      showSourceReaderUnderDetail,
    },
    completion: {
      finishResult: readerBackSwipeFinishResult,
      cancelResult: readerBackSwipeCancelResult,
      settleTransition: settleSwipeTransition,
      suppressFollowingClick,
      applyAction: applyReaderBackSwipeAction,
      restoreItemExpansion: restoreItemReaderExpansion,
      restoreDetailFromSourceSwipe: restoreDetailFromSourceSwipe,
      restoreParkedSource: restoreParkedSourceReader,
      completeDetailToSource: completeDetailToSourceReader,
      collapseDetail: collapseItemReader,
      restoreDetailFromParkedSource: restoreDetailFromParkedSource,
      dismissSourceReader: () =>
        dismissSourceReaderWithDelay(
          motionDelay(sourceReaderCloseCleanupDelay),
          windowWidth.value,
          () => closeSourceReader(),
        ),
      returnPage: () => goHome({ closePanel: false }),
      reset: resetBackSwipeOffset,
    },
    transitionResetDuration: motionReaderDuration,
  },
  pointer: {
    touch: {
      navigationVisible,
      navigationOpen,
      navigationProgress,
      sourceReaderOpen,
      isFeedRoute,
      viewSwipeCandidateActive,
      viewSwipeActive,
      viewDragOffset,
      topChromeRevealThreshold: feedHeaderHeight,
      readerBackSwipeCandidateActive,
      readerBackSwipeTrackingActive,
      gestureOrigin,
      navigationGesture,
      navigationDrawer,
      feedPagerTransition,
      finishCommittedListReturnForGesture,
      resetGestureTracking,
      detailBlocksGestures,
      beginReaderBackSwipeCandidateState,
      resetReaderBackSwipeCandidateState,
      canStartNavigationOpen,
      canStartViewSwipe,
      isScrollableSwipeTarget,
      isHorizontalSwipe,
      isViewHorizontalSwipe,
      isNavigationDrag,
      settleNavigation,
      showTopChromeForVerticalSwipe,
      suppressFollowingClick,
    },
    navigationPointer: {
      navigationOpen,
      navigationProgress,
      viewSwipeActive,
      gestureOrigin,
      navigationGesture,
      navigationDrawer,
      finishCommittedListReturnForGesture,
      canStartNavigationOpen,
      cancelViewSwipeCandidate: feedPagerTransition.cancelViewSwipeCandidate,
      isNavigationDrag,
      isHorizontalSwipe,
      isViewHorizontalSwipe,
      settleNavigation,
      resetGestureTracking,
    },
    feedPointer: {
      isFeedRoute,
      navigationVisible,
      navigationProgress,
      viewSwipeCandidateActive,
      viewSwipeActive,
      viewDragOffset,
      gestureOrigin,
      navigationGesture,
      feedPagerTransition,
      canStartViewSwipe,
      finishCommittedListReturnForGesture,
      isViewHorizontalSwipe,
      suppressFollowingClick,
    },
  },
})
const beginDetailGestureCandidate = gestureInteractionRuntime.beginDetailGestureCandidate
const updateBackSwipe = gestureInteractionRuntime.updateBackSwipe
const finishBackSwipe = gestureInteractionRuntime.finishBackSwipe
const cancelBackSwipe = gestureInteractionRuntime.cancelBackSwipe
const handleTouchStart = gestureInteractionRuntime.handleTouchStart
const handleTouchMove = gestureInteractionRuntime.handleTouchMove
const handleTouchEnd = gestureInteractionRuntime.handleTouchEnd
const handleTouchCancel = gestureInteractionRuntime.handleTouchCancel
const handleWindowPointerDown = gestureInteractionRuntime.handleWindowPointerDown
const handleWindowPointerMove = gestureInteractionRuntime.handleWindowPointerMove
const handleWindowPointerUp = gestureInteractionRuntime.handleWindowPointerUp
const handleWindowPointerCancel = gestureInteractionRuntime.handleWindowPointerCancel
const handleFeedPointerDown = gestureInteractionRuntime.handleFeedPointerDown
const handleFeedPointerMove = gestureInteractionRuntime.handleFeedPointerMove
const handleFeedPointerUp = gestureInteractionRuntime.handleFeedPointerUp
const handleFeedPointerCancel = gestureInteractionRuntime.handleFeedPointerCancel

const feedChromeScrollRuntime = useAppFeedChromeScrollRuntime({
  feedChrome: {
    topPull: {
      isFeedRoute,
      topPull: feedTopPull,
      topChromeProgress,
      feedContentCollapsed,
      feedHeaderHeight,
      currentContentScrollTop,
      beginRefreshingChrome: chromeState.beginRefreshing,
      setRefreshingProgress: chromeState.setRefreshingProgress,
      commitRefreshingChrome: chromeState.commitRefreshing,
      recordRefreshStartedWithChrome: feedRefreshCompletionRuntime.recordRefreshStartedWithChrome,
      collapseTopChrome,
      setTopChromeVisible,
      showTopChromeOverlay,
    },
    feedPull: feedPullInteraction,
    scroll: {
      topChromeProgress,
      feedPullActive,
      sourcePullActive: foregroundSourcePullActive,
      feedChromeSettling,
      feedContentCollapsed,
      detailReaderOpen,
      detailScrollMax,
      feedHeaderHeight,
      isFeedRoute,
      hideTopChromeForScroll,
      showTopChromeOverlay,
      setTopChromeOverlayProgress,
    },
    refreshCompletion: {
      installWatcher: feedRefreshCompletionRuntime.installRefreshCompletionWatcher,
      feedOrSourcePullActive,
      settleDelayMS: () => motionDelay(topRefreshSettleDuration) + motionTimings.motionCleanupBuffer,
      settleSourceContentAfterRefresh: () => {
        readerMotionState.settleSourceContentAfterRefresh(topRefreshSettleDuration)
      },
    },
  },
  scroll: {
    scrollHistory,
    updateFeedScrollTop: feedScroll.update,
    updateSourceReaderScrollTop: updateSourceReaderScrollTopState,
    updateDetailScrollMetrics: updateDetailScrollMetricsState,
    scheduleReaderSessionSave,
  },
})
const handleFeedTopPullStart = feedChromeScrollRuntime.handleFeedTopPullStart
const handleFeedTopPullMove = feedChromeScrollRuntime.handleFeedTopPullMove
const handleFeedTopPullEnd = feedChromeScrollRuntime.handleFeedTopPullEnd
const paneScrollPositions: Record<'subscriptions' | 'recommendations', number> = {
  subscriptions: 0,
  recommendations: 0,
}

const feedHeadroom = createShellHeadroom({
  onChange: (hidden) => setFeedHeaderHidden(hidden),
})

function resetDesktopFeedHeadroom() {
  if (isMobileDocumentScrollViewport() && !agentRouteActive.value) {
    feedHeadroom.reset(typeof window !== 'undefined' ? window.scrollY : 0)
    return
  }
  const activeTab = route.name === 'subscriptions' ? 'subscriptions' : route.name === 'recommendations' ? 'recommendations' : null
  feedHeadroom.reset(activeTab ? paneScrollPositions[activeTab] : 0)
}

function handlePaneScrollEvent(event: Event) {
  const detail = (event as CustomEvent<{ tab?: 'subscriptions' | 'recommendations'; scrollTop?: number }>).detail
  if (!detail?.tab || typeof detail.scrollTop !== 'number') return
  paneScrollPositions[detail.tab] = detail.scrollTop
  if (isMobileDocumentScrollViewport()) return
  if (
    !isFeedRoute.value ||
    agentRouteActive.value ||
    detailReaderOpen.value ||
    sourceReaderOpen.value ||
    route.name !== detail.tab
  ) {
    return
  }
  syncFeedScrollTop(detail.scrollTop)
  if (feedPullActive.value) {
    feedHeadroom.reset(detail.scrollTop)
    return
  }
  feedHeadroom.onScroll(detail.scrollTop)
}

function handleFeedContentScroll(event: Event) {
  if (isFeedRoute.value && !detailReaderOpen.value && !sourceReaderOpen.value) {
    return
  }
  feedChromeScrollRuntime.handleFeedContentScroll(event)
}
const handlePageContentScroll = feedChromeScrollRuntime.handlePageContentScroll
const handleSourceReaderScroll = feedChromeScrollRuntime.handleSourceReaderScroll
const handleDetailContentScroll = feedChromeScrollRuntime.handleDetailContentScroll

const readerStackOutletRuntime = useAppReaderStackOutletRuntime({
  detail: {
    progress: {
      detailReaderOpen,
      detailItemID: computed(() => detailItem.value?.id ?? null),
      detailContentRef,
      detailScrollMax,
      detailScrollTop,
      updateDetailScrollMetrics: updateDetailScrollMetricsState,
      updateDetailScrollTop: updateDetailScrollTopState,
      rememberDetailScrollTop,
      scrollDetailContentElementTo: scrollDetailContentToSynced,
      suppressFollowingClick,
      setDetailProgressDragging: setDetailProgressDraggingState,
    },
    message: {
      detailReaderOpen,
      detailFrameId,
      navigationVisible,
      readerBackSwipeTrackingActive,
      topChromeRevealThreshold: feedHeaderHeight,
      detailCommittedListReturn,
      isCurrentDetailFrameMessageSource: (source) => source === detailFrameRef.value?.contentWindow,
      updateDetailFrameContentHeight: updateDetailFrameContentHeightState,
      detailFrameViewportOffset,
      beginDetailGestureCandidate,
      updateBackSwipe,
      finishBackSwipe,
      cancelBackSwipe,
      resetGestureTracking,
      showTopChromeForVerticalSwipe,
    },
    settings: {
      setSourceTimelinePreloadEnabled: setSourceTimelinePreloadEnabledState,
    },
  },
  outlet: {
    sourceReaderMounted,
    sourceReaderUnderDetail,
    readerMotion: readerMotionState,
    readerSource,
    sourceTimelineId,
    sourceToggleActive,
    detailItem,
    readerMorph: readerMorphVisibilityState,
    detailReaderOpen,
    detailParkedBehindSource,
    sourceNotice,
    topChromePhase,
    topChromeProgress,
    feedContentCollapsed,
    sourceHeaderStyle,
    sourceMainLayerStyle,
    sourcePullStatusStyle,
    sourcePullIconStyle,
    sourcePullActive: foregroundSourcePullActive,
    sourcePullRefreshing: () => sourcePullRefreshing.value,
    pullStatusText,
    pullStatusMeta,
    sourceToggleLabel,
    sourceToggleDisabled,
    sourceReaderScrollTop,
    feedHeaderHeight,
    morphingItemId,
    morphingHeightLockItemId,
    morphingItemHeight,
    feedItemPreviewProgress,
    sourceReaderVisible,
    detailLoading,
    detailError,
    detailProgressVisible,
    detailReadingProgress,
    setSourceReaderContentElement,
    handleSourceReaderScroll,
    closeSourceReader,
    toggleSourceReaderSubscription,
    handleFeedTopPullStart,
    handleFeedTopPullMove,
    handleFeedTopPullEnd,
    openItemReader,
    setDetailContentElement,
    handleDetailContentScroll,
    setDetailInlineSourceElement,
    setDetailFrameElement,
  },
})
const syncDetailContainerMetrics = readerStackOutletRuntime.syncDetailContainerMetrics
const handleMessage = readerStackOutletRuntime.handleMessage
const clearReaderDetailFrames = readerStackOutletRuntime.clearReaderDetailFrames
const loadReaderSettings = readerStackOutletRuntime.loadReaderSettings
const handleReaderSettingsChanged = readerStackOutletRuntime.handleReaderSettingsChanged
const readerStackOutletProps = readerStackOutletRuntime.props
const readerStackOutletListeners = readerStackOutletRuntime.listeners

const pagePullInteractions = routePageRuntime.installPagePullInteractions({
  topRefreshNoticeDelay,
  pullStartTopOffset: feedHeaderHeight,
  currentRefreshPage: pageOutlet.currentRefreshPage,
  clearCurrentPageNotice: pageOutlet.clearCurrentNotice,
  hasRefreshPage: pageOutlet.hasRefreshPage,
  currentContentScrollTop,
  shouldCancelTopPull,
  shouldWaitForTopPull,
  setTopChromeVisible,
  finishFeedTopPull,
  settlePullOffset: settlePagePullOffset,
  collapseTopChrome,
})
const resetPageTopPullTracking = pagePullInteractions.resetPageTopPullTracking
const invalidatePagePullRefreshCompletion = pagePullInteractions.invalidateRefreshCompletion
const handlePageTouchStart = pagePullInteractions.handlePageTouchStart
const handlePageTouchMove = pagePullInteractions.handlePageTouchMove
const handlePageTouchEnd = pagePullInteractions.handlePageTouchEnd
const handlePageTouchCancel = pagePullInteractions.handlePageTouchCancel
const mainOutletRuntime = useAppMainOutletRuntime({
  topChrome: {
    phase: topChromePhase,
    progress: feedHeaderProgress,
    interactive: topChromeInteractive,
    rootClass: headerClass,
    rootStyle: headerStyle,
    isFeedRoute,
    readerDetailHeader: readerDetailHeaderState,
    feedTabs,
    activeKey: () => activeTopTabKey.value,
    visualActiveKey: feedVisualActiveKey,
    tabLensStyle: feedTabLensStyle,
    feedTabsLayerStyle,
    feedPullActive,
    feedPullRefreshing,
    pullStatusStyle,
    pullIconStyle,
    pullStatusText,
    pullStatusMeta,
    pageTitle,
    pagePullActive,
    pageTitleLayerStyle,
    pagePullStatusStyle,
    pagePullRefreshing,
    pagePullIconStyle,
    pagePullStatusText,
    pagePullStatusMeta,
  },
  mainOutlet: {
    mainClass,
    mainStyle,
    swipePhase,
    swipeDirection,
    swipeProgress,
    swipeIsBlocked,
    sourceReaderOpen,
    feedContentStyle,
    pageContentStyle,
    feedTrackStyle,
    feedScrollTop,
    topChromeProgress,
    feedContentCollapsed,
    feedHeaderHeight,
    freezeFeedBodyDuringTopRefresh,
    morphingItemId,
    morphingHeightLockItemId,
    morphingItemHeight,
    feedItemPreviewProgress,
    pageContentInnerStyle,
    navigateTo: handleTopTabNavigate,
    setFeedContentElement,
    handleFeedContentScroll,
    handleFeedPointerDown,
    handleFeedPointerMove,
    handleFeedPointerUp,
    handleFeedPointerCancel,
    handleFeedTopPullStart,
    handleFeedTopPullMove,
    handleFeedTopPullEnd,
    openItemReader,
    setPageContentElement,
    setPageViewInstance,
    handlePageContentScroll,
    handlePageTouchStart,
    handlePageTouchMove,
    handlePageTouchEnd,
    handlePageTouchCancel,
    openSourceReader,
  },
})
const {
  setAgentHeaderHidden,
  triggerAgentToggleSessions,
} = useAgentTopBarBridge()
// 依据已落地的路由判定助理页，横滑过程中不切换主导航布局的类名
const agentRouteActive = computed(() => activeTopTabKey.value === 'agent')

function handleTopTabNavigate(path: string) {
  if (
    route.path === path &&
    (path === '/subscriptions' || path === '/recommendations') &&
    !detailReaderOpen.value &&
    !sourceReaderOpen.value
  ) {
    const activeTab = asMobileFeedTabKey(route.name)
    if (activeTab) {
      saveMobileFeedTabScroll(activeTab, 0)
    }
    feedHeadroom.reset(0)
    setFeedHeaderHidden(false)
    if (typeof window !== 'undefined') {
      const tab = path === '/subscriptions' ? 'subscriptions' : 'recommendations'
      window.dispatchEvent(new CustomEvent('mf:scroll-pane-top', { detail: { tab } }))
    }
    return
  }
  navigateTo(path)
}

let mobileHeadroomLastY = 0
let mobileHeadroomUp = 0
let mobileHeadroomDown = 0
let feedHeadroomHidden = false
let mobileAgentHeadroomHidden = false
let mobileScrollRaf = 0

function setFeedHeaderHidden(hidden: boolean) {
  if (feedHeadroomHidden === hidden && typeof document !== 'undefined') {
    if (document.documentElement.classList.contains('feed-header-hidden') === hidden) {
      return
    }
  }
  feedHeadroomHidden = hidden
  if (typeof document !== 'undefined') {
    document.documentElement.classList.toggle('feed-header-hidden', hidden)
  }
}

function setMobileAgentHeaderHidden(hidden: boolean) {
  if (mobileAgentHeadroomHidden === hidden && typeof document !== 'undefined') {
    if (document.documentElement.classList.contains('agent-header-hidden') === hidden) {
      return
    }
  }
  mobileAgentHeadroomHidden = hidden
  if (typeof document !== 'undefined') {
    document.documentElement.classList.toggle('agent-header-hidden', hidden)
  }
  setAgentHeaderHidden(hidden)
}

function resetMobileHeadroomBaseline() {
  mobileHeadroomUp = 0
  mobileHeadroomDown = 0
  mobileHeadroomLastY = typeof window !== 'undefined' ? window.scrollY : 0
  resetDesktopFeedHeadroom()
}

function flushMobileWindowScroll() {
  mobileScrollRaf = 0
  const mobileActive =
    windowWidth.value < 800 &&
    isFeedRoute.value &&
    !detailReaderOpen.value &&
    !sourceReaderOpen.value
  if (!mobileActive) {
    setFeedHeaderHidden(false)
    setMobileAgentHeaderHidden(false)
    return
  }
  if (isMobileTabSwitching()) {
    resetMobileHeadroomBaseline()
    return
  }

  const y = window.scrollY
  const isAgent = route.name === 'agent'

  if (!isAgent) {
    setMobileAgentHeaderHidden(false)
    const activeTab = asMobileFeedTabKey(route.name)
    if (activeTab) {
      saveMobileFeedTabScroll(activeTab, y)
    }
    syncFeedScrollTop(y)
    if (feedPullActive.value) {
      feedHeadroom.reset(y)
      return
    }
    feedHeadroom.onScroll(y)
    return
  }

  setFeedHeaderHidden(false)
  const delta = y - mobileHeadroomLastY
  mobileHeadroomLastY = y
  if (y <= 48) {
    mobileHeadroomUp = 0
    mobileHeadroomDown = 0
    setMobileAgentHeaderHidden(false)
    return
  }
  if (delta > 0) {
    mobileHeadroomUp = 0
    mobileHeadroomDown += delta
    if (mobileHeadroomDown >= 8) {
      setMobileAgentHeaderHidden(true)
    }
  } else if (delta < 0) {
    mobileHeadroomDown = 0
    mobileHeadroomUp -= delta
    if (mobileHeadroomUp >= 10) {
      setMobileAgentHeaderHidden(false)
    }
  }
}

function handleMobileWindowScroll() {
  if (mobileScrollRaf || typeof window === 'undefined') {
    return
  }
  mobileScrollRaf = window.requestAnimationFrame(flushMobileWindowScroll)
}

const removeMobileScrollBeforeEach = router.beforeEach((to, from) => {
  if (!isMobileDocumentScrollViewport() || to.name === from.name) {
    return
  }
  const fromFeedTab = asMobileFeedTabKey(from.name)
  const toFeedTab = asMobileFeedTabKey(to.name)
  if (fromFeedTab && !detailReaderOpen.value && !sourceReaderOpen.value) {
    saveMobileFeedTabScroll(fromFeedTab, window.scrollY)
  } else if (from.name === 'agent') {
    captureActiveAgentScroll()
  }
  if (fromFeedTab || from.name === 'agent' || toFeedTab || to.name === 'agent') {
    beginMobileTabSwitch()
  }
})

watch(
  () => route.name,
  (nextName) => {
    setFeedHeaderHidden(false)
    setMobileAgentHeaderHidden(false)
    resetMobileHeadroomBaseline()
    const nextFeedTab = asMobileFeedTabKey(nextName)
    if (!isMobileDocumentScrollViewport()) {
      if (nextFeedTab && !detailReaderOpen.value && !sourceReaderOpen.value) {
        syncFeedScrollTop(paneScrollPositions[nextFeedTab])
      }
      endMobileTabSwitchSoon()
      return
    }
    if (nextFeedTab && !detailReaderOpen.value && !sourceReaderOpen.value) {
      void nextTick(() => {
        const targetY = getMobileFeedTabScroll(nextFeedTab)
        scrollWindowInstant(targetY)
        resetMobileHeadroomBaseline()
        syncFeedScrollTop(typeof window !== 'undefined' ? window.scrollY : targetY)
      })
      return
    }
    if (nextName !== 'agent') {
      endMobileTabSwitchSoon()
    }
  },
)

watch(
  () => [windowWidth.value < 800, detailReaderOpen.value, sourceReaderOpen.value],
  () => {
    resetMobileHeadroomBaseline()
    setFeedHeaderHidden(false)
    setMobileAgentHeaderHidden(false)
  },
)

watch(feedPullActive, (pulling) => {
  if (pulling) {
    feedHeadroom.show()
    setFeedHeaderHidden(false)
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
  setFeedHeaderHidden(false)
  setMobileAgentHeaderHidden(false)
})

const mainOutletProps = mainOutletRuntime.props
const mainOutletListeners = mainOutletRuntime.listeners

routeRuntime.installRouteSessionWatchers({
  route,
  isFeedRoute,
  navigationVisible,
  sourceReaderVisible,
  readerSource,
  detailItem,
  detailSourceKind,
  detailOpenedFromSourceReader,
  detailListReturnCommitted,
  sourceReaderReturnMode,
  sourceReaderBackDetailItemId,
  parkedDetailStackDepth,
  detailSourceExitProgress,
  topChromeProgress,
  feedContentCollapsed,
  feedScrollTop,
  sourceReaderScrollTop,
  detailScrollTop,
  viewSwipeCandidateActive,
  viewSwipeActive,
  resetGestureTracking,
  resetBackSwipeOffset,
  resetPageTopPullTracking,
  finishFeedTopPull,
  resetRefreshCompletion: feedRefreshCompletionRuntime.resetRefreshCompletion,
  resetPagePullMotion: () => {
    invalidatePagePullRefreshCompletion()
    pagePullState.reset()
  },
  resetFeedPagerTransition,
  resetSwipeTransition,
  setTopChromeVisible,
  currentFeedScrollTop: () => (isMobileDocumentScrollViewport() && !agentRouteActive.value ? window.scrollY : feedContent.currentScrollTop()),
  updateFeedScrollTop: feedScroll.update,
  currentPageScrollTop: pageOutlet.currentScrollTop,
  rememberFeedScrollTop: (scrollTop) => {
    scrollHistory.set('feed', scrollTop)
  },
  rememberPageScrollTop: (scrollTop) => {
    scrollHistory.set('page', scrollTop)
  },
  scheduleReaderSessionSave,
  scheduleReaderURLAndHistorySync,
})

const runtimeCleanup = useAppRuntimeCleanup({
  swipe: {
    resetFeedPagerTransition,
    resetSwipeTransition,
  },
  navigation: {
    reset: navigationDrawer.reset,
  },
  feedRefresh: {
    resetRefreshCompletion: feedRefreshCompletionRuntime.resetRefreshCompletion,
  },
  chrome: {
    reset: chromeState.reset,
  },
  route: {
    clearTimer: routeRuntime.clearTimer,
  },
  readerRouteSync: {
    clearTimer: readerRouteSync.clearTimer,
  },
  readerMotion: {
    resetSourceContentMotion: readerMotionState.resetSourceContentMotion,
  },
  detailSourceTransition: {
    clearRectCapture: clearDetailSourceTransitionRectCapture,
  },
  pagePull: {
    invalidateRefreshCompletion: invalidatePagePullRefreshCompletion,
    reset: pagePullState.reset,
  },
  shell: {
    resetClickSuppression,
  },
  sourceSubscription: {
    clearRuntime: clearSourceSubscriptionRuntime,
  },
  readerDetailFrames: {
    clear: clearReaderDetailFrames,
  },
  readerSessionScrollRestore: {
    clearTimers: clearReaderSessionScrollRestoreTimers,
  },
  readerStack: {
    clearTimers: clearReaderStackTimers,
    clearBackSwipeStretchAnchorTimer,
  },
  readerSession: {
    clearTimer: readerSession.clearTimer,
  },
})

useAppRuntimeEffects({
  windowEvents: {
    handleKeydown,
    handleResize,
    handleMessage,
    handleReaderSettingsChanged,
    handlePopState: virtualBackGuard.handlePopState,
    saveReaderSessionNow,
    handleWindowPointerDown,
    handleWindowPointerMove,
    handleWindowPointerUp,
    handleWindowPointerCancel,
    handleTouchStart,
    handleTouchMove,
    handleTouchEnd,
    handleTouchCancel,
  },
  lifecycle: {
    loadReaderSettings,
    loadTheme: () => themeState.load(),
    installVirtualBackGuard: () => virtualBackGuard.installRouterGuard(),
    uninstallVirtualBackGuard: () => virtualBackGuard.uninstallRouterGuard(),
    waitForRouterReady: () => router.isReady(),
    restoreReaderSession: restoreReaderStateOnLoad,
    markReaderSessionReady: () => routeRuntime.markReaderSessionReady(),
    scheduleReaderURLAndHistorySync,
    saveReaderSessionNow,
    clearRuntimeTimers: runtimeCleanup.clearRuntimeTimers,
  },
})
</script>

<template>
  <div class="app-shell" @click.capture="handleClickCapture">
    <LiquidGlassDefs />
    <BackendMaintenanceBanner />
    <AppNavigationLayer
      :navigation-visible="navigationVisible"
      :detail-chrome-visible="detailChromeVisible"
      :nav-open-button-style="navOpenButtonStyle"
      :nav-open-button-interactive="navOpenButtonInteractive"
      :reader-back-label="readerBackLabel"
      :corner-button-label="cornerButtonLabel"
      :navigation-scrim-style="navigationScrimStyle"
      :navigation-panel-style="navigationPanelStyle"
      :management-items="visibleManagementItems"
      :selected-keys="selectedKeys"
      :dark-theme="darkTheme"
      :settings-active="route.meta.section === 'settings'"
      :agent-route-active="agentRouteActive"
      @corner-click="handleCornerButtonClick"
      @agent-toggle-sessions="triggerAgentToggleSessions"
      @reader-back="virtualBackGuard.runVirtualBackAnimation()"
      @close-navigation="closeNavigation"
      @go-home="goHome({ closePanel: true })"
      @menu-click="handleMenuClick"
      @toggle-theme="toggleTheme"
      @open-settings="pushRoute('/settings/account'); closeNavigation()"
    />

    <AppMainOutlet v-bind="mainOutletProps" v-on="mainOutletListeners" />

    <AppReaderStackOutlet v-if="isFeedRoute || readerStackOutletProps.sourceMounted || readerStackOutletProps.detailOpen" v-bind="readerStackOutletProps" v-on="readerStackOutletListeners" />
  </div>
</template>
