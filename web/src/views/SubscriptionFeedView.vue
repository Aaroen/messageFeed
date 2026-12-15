<script setup lang="ts">
import AppAlert from '@/components/AppAlert.vue'
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { FileText, ExternalLink, RefreshCw } from '@lucide/vue'

import { formatAPIError, isBackendUnavailableError, markBackendMaintenance } from '@/api/client'
import { getCurrentAuth } from '@/api/auth'
import {
  fetchEdgeFeedSnapshot,
  fetchSource,
  type FeedItem,
  listRecommendationItems,
  listTimelineItems,
  setItemFavorite,
  setItemHidden,
  setItemRead,
} from '@/api/feed'
import ActionBar from '@/components/ActionBar.vue'
import FeedItemTime from '@/components/FeedItemTime.vue'
import ReaderSourceNotice from '@/components/ReaderSourceNotice.vue'
import { plainPreviewText } from '@/utils/readerContent'
import type { PageRefreshOptions } from '@/composables/usePageOutletState'
import { clampProgress, feedVisibleContentTopOffset } from '@/composables/feedChromeMetrics'
import { useFeedPullRefreshCompletionAction } from '@/composables/useFeedPullRefreshCompletionAction'
import { useMotionTimings } from '@/composables/useMotionTimings'
import { usePullRefresh } from '@/composables/usePullRefresh'
import { useRefreshLayoutFreeze } from '@/composables/useRefreshLayoutFreeze'
import { useRefreshNoticeSequence } from '@/composables/useRefreshNoticeSequence'
import { useRequestToken } from '@/composables/useRequestToken'
import { useTimedNotice } from '@/composables/useTimedNotice'
import { useFeedInteractionStore } from '@/stores/feedInteraction'
import { type FeedListCacheEntry, useFeedListCacheStore } from '@/stores/feedListCache'

type FeedMode = 'subscriptions' | 'recommendations' | 'source' | 'favorites' | 'history'
type SourceKind = 'subscriptions' | 'recommendations'
type FeedNoticeType = 'success' | 'warning'
type FeedNotice = { type: FeedNoticeType; message: string }
type ItemStateKey = 'read' | 'favorite' | 'hidden'

const props = withDefaults(
  defineProps<{
    mode?: FeedMode
    sourceKind?: SourceKind
    sourceId?: number
    sourceTimelineId?: number
    active?: boolean
    scrollTop?: number
    topChromeProgress?: number
    topChromeContentCollapsed?: boolean
    headerHeight?: number
    freezeBodyDuringTopRefresh?: boolean
    morphingItemId?: number | null
    morphingHeightLockItemId?: number | null
    morphingItemHeight?: number | null
    morphingPreviewProgress?: number
    backgroundRefresh?: boolean
    preload?: boolean
  }>(),
  {
    mode: 'subscriptions',
    sourceKind: 'subscriptions',
    sourceId: 0,
    sourceTimelineId: 0,
    active: true,
    scrollTop: 0,
    topChromeProgress: 1,
    topChromeContentCollapsed: false,
    headerHeight: 86,
    freezeBodyDuringTopRefresh: false,
    morphingItemId: null,
    morphingHeightLockItemId: null,
    morphingItemHeight: null,
    morphingPreviewProgress: 0,
    backgroundRefresh: false,
    preload: false,
  },
)

const emit = defineEmits<{
  'top-pull-start': [startedWithVisibleChrome: boolean]
  'top-pull-move': [distance: number]
  'top-pull-end': [shouldRefresh: boolean]
  'open-item': [item: FeedItem, sourceKind: SourceKind, originRect?: DOMRect]
}>()

const feedInteraction = useFeedInteractionStore()

const feedListCache = useFeedListCacheStore()
const motionTimings = useMotionTimings()
const items = ref<FeedItem[]>([])
const loading = ref(false)
const loadingMore = ref(false)
const buttonRefreshing = ref(false)
const error = ref('')
const backgroundRefreshing = ref(false)
const lastUpdatedAt = ref('')
const totalCount = ref(0)
const nextOffset = ref(0)
const nextCursor = ref<string>()
const generation = ref<string>()
const reachedEnd = ref(false)
const offlineCachedAt = ref('')
const feedPageRef = ref<HTMLElement | null>(null)
const feedBodyRef = ref<HTMLElement | null>(null)
const itemActionBusy = ref<Record<number, ItemStateKey | ''>>({})

const pullThreshold = 58
const pullMaxOffset = 104
const emptyPullMaxOffset = 84
const pullRefresh = usePullRefresh({
  threshold: pullThreshold,
  maxOffset: pullMaxOffset,
  emptyMaxOffset: emptyPullMaxOffset,
})
const pullOffset = pullRefresh.offset
const pullDragging = pullRefresh.dragging
const pullSettling = pullRefresh.settling
const refreshing = pullRefresh.refreshing
const pullStartedWithVisibleChrome = pullRefresh.startedWithVisibleChrome
const trackingPullCandidate = pullRefresh.gestureCandidate
const trackingPull = pullRefresh.gestureTracking
const pageSize = 50
const loadMorePreloadMargin = 240
const cacheTTLMS = 5 * 60 * 1000
const feedNoticeRuntime = useTimedNotice<FeedNoticeType>({
  duration: motionTimings.noticeDuration,
  canShow: () => !props.backgroundRefresh,
})
const feedNotice = feedNoticeRuntime.notice
const refreshNoticeSequence = useRefreshNoticeSequence<FeedNoticeType>({ show: showFeedNotice })
let touchStartChromeDistance = 0
let loadMoreSyncTimer = 0
let loadMoreSyncToken = 0
const loadRequestToken = useRequestToken({ isActive: () => !disposed })
const backgroundRefreshRequestToken = useRequestToken()
let topPullStartedNotified = false
let disposed = false
let loadMoreObserver: IntersectionObserver | null = null

const viewKey = computed(
  () => `${props.mode}:${props.sourceKind}:${props.sourceId}:${props.sourceTimelineId}`,
)
const cacheRevision = computed(() => feedListCache.revisions[viewKey.value] ?? 0)
const hasItems = computed(() => items.value.length > 0)
const canLoadMore = computed(
  () =>
    props.active &&
    !props.backgroundRefresh &&
    hasItems.value &&
    !loading.value &&
    !refreshing.value &&
    !buttonRefreshing.value &&
    !backgroundRefreshing.value &&
    !loadingMore.value &&
    !reachedEnd.value,
)
const isRecommendations = computed(() => props.mode === 'recommendations')
const isMainFeed = computed(() => props.mode === 'subscriptions' || isRecommendations.value)
const feedTitle = computed(() => isRecommendations.value ? '推荐' : '订阅')
const isSourceMode = computed(() => props.mode === 'source')
const isFavoritesMode = computed(() => props.mode === 'favorites')
const isHistoryMode = computed(() => props.mode === 'history')
const usesPageShellPull = computed(() => isFavoritesMode.value || isHistoryMode.value)
const usesGlobalPullState = computed(() => !props.backgroundRefresh)
const shouldRefreshVisibleSource = computed(() => isSourceMode.value && !props.backgroundRefresh)
const effectiveSourceKind = computed<SourceKind>(() => {
  if (isSourceMode.value) {
    if (props.sourceKind === 'recommendations' && props.sourceTimelineId > 0) {
      return 'subscriptions'
    }
    return props.sourceKind
  }
  return props.mode === 'recommendations' ? 'recommendations' : 'subscriptions'
})
const effectiveSourceId = computed(() => {
  if (isSourceMode.value && props.sourceKind === 'recommendations' && props.sourceTimelineId > 0) {
    return props.sourceTimelineId
  }
  return props.sourceId
})
const copy = computed(() => {
  if (isSourceMode.value) {
    return {
      mark: '源',
      loadingTitle: '抓取中',
      emptyTitle: '暂无来源内容',
      emptyDescription: '该来源暂时没有返回可展示内容。',
    }
  }
  if (isRecommendations.value || effectiveSourceKind.value === 'recommendations') {
    return {
      mark: '荐',
      loadingTitle: '正在加载推荐内容',
      emptyTitle: '暂无推荐内容',
      emptyDescription: '官方源暂时没有返回可展示内容。',
    }
  }
  if (isHistoryMode.value) {
    return {
      mark: '史',
      loadingTitle: '正在加载阅读历史',
      emptyTitle: '暂无阅读历史',
      emptyDescription: '标记已读后的内容会显示在这里。',
    }
  }
  if (isFavoritesMode.value) {
    return {
      mark: '藏',
      loadingTitle: '正在加载收藏内容',
      emptyTitle: '暂无收藏内容',
      emptyDescription: '收藏后的内容会显示在这里。',
    }
  }
  return {
    mark: '订',
    loadingTitle: '正在加载订阅内容',
    emptyTitle: '暂无订阅内容',
    emptyDescription: '请先在订阅管理中启用来源并执行抓取。',
  }
})
const pullProgress = pullRefresh.progress
const pullActive = pullRefresh.active
const safeTopChromeProgress = computed(() => clampProgress(props.topChromeProgress))
const pullStatusText = computed(() => {
  if (refreshing.value) {
    return '正在刷新'
  }
  return pullProgress.value >= 1 ? '释放刷新' : '下拉刷新'
})
const pullStatusMeta = computed(() => (lastUpdatedAt.value ? `最近更新 ${lastUpdatedAt.value}` : '尚未更新'))
const errorMessage = computed(() => error.value.trim())
const pageClass = computed(() => ({
  'feed-list-page--reading': isMainFeed.value,
  'feed-list-page--pulling': pullActive.value,
  'feed-list-page--empty': !hasItems.value && !loading.value,
}))
const freezeBodyForTopChromePull = computed(
  () => props.freezeBodyDuringTopRefresh || pullStartedWithVisibleChrome.value,
)
function isMobileNativeFeedScroll() {
  return typeof window !== 'undefined' && window.innerWidth < 800 && isMainFeed.value
}
const feedBodyPullFeedbackActive = computed(
  () => pullDragging.value && !refreshing.value && (isMobileNativeFeedScroll() || !freezeBodyForTopChromePull.value),
)
const feedBodyShift = computed(() => {
  if (!feedBodyPullFeedbackActive.value) {
    return 0
  }

  const shiftRatio = hasItems.value ? 0.34 : 0.2
  const maxShift = hasItems.value ? 38 : 18
  return Math.min(pullOffset.value * shiftRatio, maxShift)
})
const refreshLayoutFreeze = useRefreshLayoutFreeze({ targetRef: feedBodyRef })
const feedBodyStyle = computed(() => {
  const shift = feedBodyShift.value
  // 静止时不挂任何 transform，避免整条列表被提升成巨大的合成层
  if (shift === 0 && !feedBodyPullFeedbackActive.value) {
    return refreshLayoutFreeze.style.value
  }
  return {
    transform: `translate3d(0, ${cssPx(shift)}, 0)`,
    transition: feedBodyPullFeedbackActive.value ? 'none' : 'transform var(--motion-fast) var(--ease-standard)',
    ...refreshLayoutFreeze.style.value,
  }
})
const safeMorphingPreviewProgress = computed(() => clampProgress(props.morphingPreviewProgress))

const feedPullRefreshCompletion = useFeedPullRefreshCompletionAction({
  usesGlobalPullState,
  active: computed(() => props.active),
  viewKey,
  lastUpdatedAt,
  pullOffset,
  pullActive,
  pullSettling,
  refreshing,
  pullStartedWithVisibleChrome,
  trackingPull,
  pullStatusText,
  pullStatusMeta,
  isSourceMode,
  feedInteraction,
  pullRefresh,
})
const clearPullState = feedPullRefreshCompletion.clearPullState

function itemSummary(item: FeedItem) {
  return plainPreviewText(item.summary, item.content_snippet, item.content_text, item.content_html) || '暂无摘要。'
}

function cssPx(value: number) {
  return `${(Number.isFinite(value) ? value : 0).toFixed(2)}px`
}

function mergeItems(currentItems: FeedItem[], nextItems: FeedItem[]) {
  const itemMap = new Map<number, FeedItem>()
  for (const item of currentItems) {
    itemMap.set(item.id, item)
  }
  for (const item of nextItems) {
    itemMap.set(item.id, item)
  }
  return Array.from(itemMap.values())
}

function currentFiltersMatch(item: FeedItem) {
  if (isFavoritesMode.value) {
    return item.is_favorite && !item.is_hidden
  }
  if (isHistoryMode.value) {
    return item.is_read && !item.is_hidden
  }
  return true
}

function cacheEntryIsFresh(entry: FeedListCacheEntry) {
  return Date.now() - entry.cachedAt <= cacheTTLMS
}

function restoreItemsFromCache() {
  const entry = feedListCache.get(viewKey.value)
  if (!entry) {
    return null
  }

  items.value = entry.items
  totalCount.value = entry.total
  nextOffset.value = entry.nextOffset
  nextCursor.value = entry.cursor
  generation.value = entry.generation
  reachedEnd.value = entry.reachedEnd
  lastUpdatedAt.value = entry.lastUpdatedAt
  offlineCachedAt.value = entry.fromOfflineSnapshot ? entry.lastUpdatedAt || '离线快照' : ''
  error.value = ''
  scheduleLoadMoreObserver()
  return entry
}

function writeItemsToCache(cacheKey = viewKey.value, fromOfflineSnapshot = false) {
  feedListCache.set(cacheKey, {
    items: items.value,
    total: totalCount.value,
    nextOffset: nextOffset.value,
    cursor: nextCursor.value,
    generation: generation.value,
    reachedEnd: reachedEnd.value,
    lastUpdatedAt: lastUpdatedAt.value,
    cachedAt: Date.now(),
    fromOfflineSnapshot,
  })
}

function formatSnapshotTime(raw: string) {
  const parsed = raw ? new Date(raw) : null
  if (!parsed || Number.isNaN(parsed.getTime())) {
    return new Date().toLocaleTimeString('zh-CN', { hour12: false })
  }
  return parsed.toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

function shouldRefreshCache(entry: FeedListCacheEntry | null) {
  return !entry || !cacheEntryIsFresh(entry)
}

function resetListState() {
  items.value = []
  totalCount.value = 0
  nextOffset.value = 0
  nextCursor.value = undefined
  generation.value = undefined
  reachedEnd.value = false
  lastUpdatedAt.value = ''
}

function loadInitialItems() {
  const restored = restoreItemsFromCache()
  if (!props.active && !props.preload) {
    return
  }
  const background = !props.active && props.preload
  if (!restored) {
    void loadItems({ background })
    return
  }
  if (props.active && shouldRefreshVisibleSource.value) {
    void loadItems({ background: true })
    return
  }
  if (shouldRefreshCache(restored)) {
    void loadItems({ background: true })
  }
}

function nextLoadRequestToken() {
  return loadRequestToken.next()
}

function invalidateLoadRequests() {
  loadRequestToken.invalidate()
  clearBackgroundRefresh()
}

function loadRequestIsCurrent(token: number, requestViewKey: string) {
  return loadRequestToken.isCurrent(token) && requestViewKey === viewKey.value
}

function refreshStaleCacheInBackground() {
  if (!props.active || loading.value || refreshing.value || loadingMore.value || backgroundRefreshing.value) {
    return
  }
  const entry = feedListCache.get(viewKey.value)
  if (!entry || cacheEntryIsFresh(entry)) {
    return
  }
  void loadItems({ refresh: true, background: true })
}

function beginBackgroundRefresh(token: number) {
  backgroundRefreshRequestToken.set(token)
  backgroundRefreshing.value = true
}

function clearBackgroundRefresh(token?: number) {
  if (!backgroundRefreshRequestToken.isCurrent(token)) {
    return
  }
  backgroundRefreshRequestToken.set(0)
  backgroundRefreshing.value = false
}

function handleVisibilityRefresh() {
  if (document.visibilityState === 'visible') {
    refreshStaleCacheInBackground()
  }
}

function refreshVisibleSourceIfEmpty() {
  if (
    !shouldRefreshVisibleSource.value ||
    backgroundRefreshing.value ||
    hasItems.value ||
    loading.value ||
    refreshing.value ||
    loadingMore.value
  ) {
    return
  }

  void loadItems({ refresh: true })
}

function feedItemStyle(item: FeedItem) {
  const style: Record<string, string> = {}
  const locksHeight =
    (props.morphingItemId === item.id || props.morphingHeightLockItemId === item.id) && props.morphingItemHeight

  if (locksHeight && props.morphingItemHeight) {
    style.height = cssPx(props.morphingItemHeight)
  }

  return Object.keys(style).length > 0 ? style : undefined
}

function feedItemPreviewStyle(item: FeedItem) {
  if (props.morphingItemId !== item.id) {
    return undefined
  }

  const progress = safeMorphingPreviewProgress.value
  return {
    filter: `blur(${((1 - progress) * 2.4).toFixed(2)}px)`,
    opacity: progress.toFixed(3),
    pointerEvents: 'none' as const,
    transform: `translate3d(0, ${cssPx((1 - progress) * 6)}, 0)`,
  }
}

function clearFeedNotice() {
  feedNoticeRuntime.clear()
}

function showFeedNotice(type: FeedNotice['type'], message: string, delayMS = 0) {
  feedNoticeRuntime.show(type, message, undefined, delayMS)
}

function currentItemIDSet() {
  return new Set(items.value.map((item) => item.id))
}

function localRefreshNotice(previousItemIDs: Set<number>, nextItems: FeedItem[]): FeedNotice {
  const addedItems = nextItems.filter((item) => !previousItemIDs.has(item.id))
  if (!addedItems.length) {
    return { type: 'success', message: '暂无更新内容' }
  }

  if (isSourceMode.value || effectiveSourceKind.value === 'recommendations') {
    return { type: 'success', message: `已更新 ${addedItems.length} 条内容` }
  }

  const sourceIDs = new Set(addedItems.map((item) => item.source_id).filter((sourceID) => sourceID > 0))
  const sourceCount = Math.max(sourceIDs.size, 1)
  return {
    type: 'success',
    message: `已更新 ${sourceCount} 个订阅源的 ${addedItems.length} 条内容`,
  }
}

function shouldMarkReachedEnd(nextItems: FeedItem[], nextOffsetValue: number, responseTotal: number) {
  if (nextItems.length < pageSize) {
    return true
  }
  if (!Number.isFinite(responseTotal) || responseTotal <= 0) {
    return false
  }
  return nextOffsetValue >= responseTotal
}

function scrollRefreshContainerToTop() {
  if (isMobileNativeFeedScroll()) {
    if (typeof window !== 'undefined') {
      window.scrollTo({ top: feedVisibleContentTopOffset(props.headerHeight), behavior: 'auto' })
    }
    return
  }
  const root = feedPageRef.value?.closest('.app-content, .reader-overlay__content')
  if (root instanceof HTMLElement) {
    root.scrollTo({ top: usesPageShellPull.value ? 0 : feedVisibleContentTopOffset(props.headerHeight), behavior: 'auto' })
  }
}

function releaseRefreshLayoutAfterSettled(release?: () => void) {
  release?.()
  scrollRefreshContainerToTop()
  window.requestAnimationFrame(() => {
    scrollRefreshContainerToTop()
    window.requestAnimationFrame(scrollRefreshContainerToTop)
  })
}

function completeBlockedForegroundRefresh() {
  if (!pullActive.value || refreshing.value) {
    return
  }

  feedPullRefreshCompletion.completeLoad({
    isRefresh: true,
    isBackgroundRefresh: false,
  })
}

async function loadItems(
  options: { refresh?: boolean; append?: boolean; background?: boolean; fromButton?: boolean } = {},
) {
  const isRefresh = Boolean(options.refresh)
  const isAppend = Boolean(options.append)
  const isBackground = Boolean(options.background)
  const isBackgroundRefresh = isBackground || props.backgroundRefresh
  const isButtonRefresh = isRefresh && !isBackgroundRefresh && Boolean(options.fromButton)
  const sequencesRefreshNotice = isRefresh && !isBackgroundRefresh
  if (
    loading.value ||
    refreshing.value ||
    buttonRefreshing.value ||
    loadingMore.value ||
    (isBackgroundRefresh && backgroundRefreshing.value) ||
    (isAppend && !canLoadMore.value)
  ) {
    if (isRefresh && !isBackgroundRefresh) {
      completeBlockedForegroundRefresh()
    }
    return
  }
  const requestViewKey = viewKey.value
  const requestToken = nextLoadRequestToken()
  if (isBackgroundRefresh) {
    beginBackgroundRefresh(requestToken)
  } else {
    clearBackgroundRefresh()
  }
  const releaseRefreshLayoutFreeze =
    isRefresh && !isBackgroundRefresh && !isButtonRefresh ? refreshLayoutFreeze.capture() : undefined
  if (sequencesRefreshNotice) {
    refreshNoticeSequence.begin()
  }
  const previousItemIDs = isRefresh && !isAppend ? currentItemIDSet() : new Set<number>()
  error.value = ''
  if (isButtonRefresh) {
    buttonRefreshing.value = true
    clearFeedNotice()
  } else if (isAppend) {
    loadingMore.value = true
  } else if (isRefresh && !isBackgroundRefresh) {
    if (shouldRefreshVisibleSource.value && pullOffset.value <= 0) {
      pullRefresh.commitRefreshOffset()
    }
    clearFeedNotice()
    pullRefresh.beginRefreshing()
  } else if (!isBackgroundRefresh) {
    loading.value = true
  }
  try {
    const usesRecommendations = effectiveSourceKind.value === 'recommendations'
    const isExplicitUserRefresh = (isRefresh && !isBackgroundRefresh) || isAppend
    const silentMaintenance = !isExplicitUserRefresh
    const requestOffset = isAppend ? nextOffset.value : 0
    const params = {
      limit: pageSize,
      order: 'desc' as const,
      ...(isFavoritesMode.value ? { is_favorite: true, is_hidden: false } : {}),
      ...(isHistoryMode.value ? { is_read: true, is_hidden: false } : {}),
      ...(isSourceMode.value && effectiveSourceId.value > 0 ? { source_id: effectiveSourceId.value } : {}),
    }
    const loadPage = () => usesRecommendations
      ? listRecommendationItems({ ...params, offset: requestOffset, generation: isAppend ? generation.value : undefined, refresh: isRefresh && !isAppend && !isBackgroundRefresh }, { silentMaintenance })
      : listTimelineItems({ ...params, cursor: isAppend ? nextCursor.value : 'start' }, { silentMaintenance })
    if (isSourceMode.value && !usesRecommendations && isRefresh && !isBackgroundRefresh && effectiveSourceId.value > 0) {
      const auth = await getCurrentAuth({ silent: silentMaintenance })
      if (!loadRequestIsCurrent(requestToken, requestViewKey)) return
      if (auth.authenticated) await fetchSource(effectiveSourceId.value)
    }
    let result = await loadPage()
    if (!loadRequestIsCurrent(requestToken, requestViewKey)) {
      return
    }
    if (usesRecommendations && result.refresh_status === 'running' && result.generation && !isAppend) {
      if (!hasItems.value && result.items.length) items.value = result.items
      if (!hasItems.value) loading.value = true
      const pendingGeneration = result.generation
      const deadline = Date.now() + 25000
      while (result.refresh_status === 'running' && Date.now() < deadline) {
        await new Promise(resolve => window.setTimeout(resolve, 850))
        if (!loadRequestIsCurrent(requestToken, requestViewKey)) return
        result = await listRecommendationItems({ ...params, generation: pendingGeneration }, { silentMaintenance })
        if (!loadRequestIsCurrent(requestToken, requestViewKey)) return
      }
    }
    if (result.refresh_status === 'failed') throw new Error('来源抓取失败，请重试。')
    if (result.refresh_status === 'running') throw new Error('来源还在抓取，请稍后刷新。')
    const nextItems = result.items
    const nextTotal = result.total

    items.value = isAppend ? mergeItems(items.value, nextItems) : nextItems
    nextOffset.value = requestOffset + nextItems.length
    totalCount.value = Math.max(nextTotal, nextOffset.value)
    nextCursor.value = result.next_cursor
    generation.value = result.generation
    reachedEnd.value = usesRecommendations ? shouldMarkReachedEnd(nextItems, nextOffset.value, nextTotal) : !result.next_cursor
    lastUpdatedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
    offlineCachedAt.value = ''
    writeItemsToCache(requestViewKey, false)
    if (sequencesRefreshNotice) {
      refreshNoticeSequence.showAfterRefreshReleased(localRefreshNotice(previousItemIDs, items.value))
    }
  } catch (err) {
    if (!loadRequestIsCurrent(requestToken, requestViewKey)) {
      return
    }
    const isExplicitUserRefresh = (isRefresh && !isBackgroundRefresh) || isAppend
    if (isBackendUnavailableError(err) && !isExplicitUserRefresh) {
      if (hasItems.value) {
        offlineCachedAt.value = lastUpdatedAt.value || '本地缓存'
        return
      }
      if (!isFavoritesMode.value && !isHistoryMode.value && !isSourceMode.value) {
        const snapshotKind = effectiveSourceKind.value === 'recommendations' ? 'recommendations' : 'subscriptions'
        const snapshot = await fetchEdgeFeedSnapshot(snapshotKind)
        if (!loadRequestIsCurrent(requestToken, requestViewKey)) return
        if (snapshot && snapshot.items.length > 0) {
          items.value = snapshot.items
          totalCount.value = snapshot.total
          nextOffset.value = snapshot.items.length
          nextCursor.value = undefined
          generation.value = undefined
          reachedEnd.value = true
          lastUpdatedAt.value = formatSnapshotTime(snapshot.updated_at)
          offlineCachedAt.value = lastUpdatedAt.value
          writeItemsToCache(requestViewKey, true)
          return
        }
      }
      markBackendMaintenance()
    }
    const message = formatAPIError(err)
    if (isRefresh) {
      if (isBackgroundRefresh) {
        if (!hasItems.value) {
          error.value = `刷新失败：${message}`
        }
      } else if (hasItems.value) {
        refreshNoticeSequence.showAfterRefreshReleased({ type: 'warning', message: `刷新失败：${message}` })
      } else {
        error.value = `刷新失败：${message}`
      }
    } else if (isAppend) {
      showFeedNotice('warning', `加载更多失败：${message}`)
    } else {
      error.value = `加载失败：${message}`
    }
  } finally {
    if (isBackgroundRefresh) {
      clearBackgroundRefresh(requestToken)
    }
    if (!loadRequestIsCurrent(requestToken, requestViewKey)) {
      if (sequencesRefreshNotice) {
        refreshNoticeSequence.cancel()
      }
      releaseRefreshLayoutFreeze?.()
      return
    }
    loading.value = false
    loadingMore.value = false
    if (isButtonRefresh) buttonRefreshing.value = false
    scheduleLoadMoreObserver()

    if (isButtonRefresh) {
      refreshNoticeSequence.completeRefreshRelease()
    } else {
      feedPullRefreshCompletion.completeLoad({
        isRefresh,
        isBackgroundRefresh,
        afterRelease: sequencesRefreshNotice
          ? () => refreshNoticeSequence.completeRefreshRelease()
          : undefined,
        afterSettled: sequencesRefreshNotice
          ? () => releaseRefreshLayoutAfterSettled(releaseRefreshLayoutFreeze)
          : releaseRefreshLayoutFreeze,
      })
    }
  }
}

function updateCachedItemState(itemID: number, patch: Partial<Pick<FeedItem, 'is_read' | 'is_favorite' | 'is_hidden'>>) {
  const previousLength = items.value.length
  const nextItems = items.value
    .map((item) => (item.id === itemID ? { ...item, ...patch } : item))
    .filter(currentFiltersMatch)
  items.value = nextItems
  if (items.value.length < previousLength) {
    totalCount.value = Math.max(items.value.length, totalCount.value - (previousLength - items.value.length))
  }
  writeItemsToCache()
}

function restoreCachedItemState(
  item: FeedItem,
  patch: Partial<Pick<FeedItem, 'is_read' | 'is_favorite' | 'is_hidden'>>,
  previousIndex: number,
) {
  const restoredItem = { ...item, ...patch }
  let restored = false
  const nextItems = items.value.map((current) => {
    if (current.id !== item.id) {
      return current
    }
    restored = true
    return restoredItem
  })
  if (!restored && currentFiltersMatch(restoredItem)) {
    nextItems.splice(previousIndex, 0, restoredItem)
  }
  items.value = nextItems.filter(currentFiltersMatch)
  totalCount.value = Math.max(totalCount.value, items.value.length)
  writeItemsToCache()
}

async function updateItemState(item: FeedItem, key: ItemStateKey) {
  if (itemActionBusy.value[item.id]) {
    return
  }
  itemActionBusy.value = { ...itemActionBusy.value, [item.id]: key }
  const previousIndex = items.value.findIndex(current => current.id === item.id)
  const previousState = {
    is_read: item.is_read,
    is_favorite: item.is_favorite,
    is_hidden: item.is_hidden,
  }
  try {
    if (key === 'read') {
      const nextValue = !item.is_read
      updateCachedItemState(item.id, { is_read: nextValue })
      const state = await setItemRead(item.id, nextValue)
      updateCachedItemState(item.id, { is_read: state.is_read })
      return
    }
    if (key === 'favorite') {
      const nextValue = !item.is_favorite
      updateCachedItemState(item.id, { is_favorite: nextValue })
      const state = await setItemFavorite(item.id, nextValue)
      updateCachedItemState(item.id, { is_favorite: state.is_favorite })
      return
    }
    const nextValue = !item.is_hidden
    updateCachedItemState(item.id, { is_hidden: nextValue })
    const state = await setItemHidden(item.id, nextValue)
    updateCachedItemState(item.id, { is_hidden: state.is_hidden })
  } catch (err) {
    restoreCachedItemState(item, previousState, previousIndex)
    showFeedNotice('warning', `状态更新失败：${formatAPIError(err)}`)
  } finally {
    itemActionBusy.value = { ...itemActionBusy.value, [item.id]: '' }
  }
}

function loadMoreRoot() {
  if (isMobileNativeFeedScroll()) {
    return null
  }
  const root = feedPageRef.value?.closest('.app-content, .reader-overlay__content')
  return root instanceof HTMLElement ? root : null
}

function loadMoreTriggerElement() {
  return feedPageRef.value?.querySelector<HTMLElement>('[data-load-more-trigger="true"]') ?? null
}

function stopLoadMoreObserver() {
  loadMoreObserver?.disconnect()
  loadMoreObserver = null
}

function clearLoadMoreSyncTimer() {
  window.clearTimeout(loadMoreSyncTimer)
  loadMoreSyncTimer = 0
  loadMoreSyncToken += 1
}

function maybeLoadMoreFromTrigger() {
  if (!canLoadMore.value) {
    return
  }
  const trigger = loadMoreTriggerElement()
  if (!trigger) {
    return
  }

  const root = loadMoreRoot()
  const triggerRect = trigger.getBoundingClientRect()
  const rootRect = root?.getBoundingClientRect()
  const viewportBottom = rootRect?.bottom ?? window.innerHeight
  if (triggerRect.top <= viewportBottom + loadMorePreloadMargin) {
    void loadItems({ append: true })
  }
}

function syncLoadMoreObserver() {
  if (disposed) {
    return
  }

  stopLoadMoreObserver()
  if (!canLoadMore.value || typeof IntersectionObserver === 'undefined') {
    return
  }

  const trigger = loadMoreTriggerElement()
  if (!trigger) {
    return
  }

  loadMoreObserver = new IntersectionObserver(
    (entries) => {
      if (!disposed && canLoadMore.value && entries.some((entry) => entry.isIntersecting)) {
        void loadItems({ append: true })
      }
    },
    {
      root: loadMoreRoot(),
      rootMargin: `${loadMorePreloadMargin}px 0px`,
      threshold: 0.01,
    },
  )
  loadMoreObserver.observe(trigger)
  maybeLoadMoreFromTrigger()
}

function scheduleLoadMoreObserver() {
  clearLoadMoreSyncTimer()
  const syncToken = loadMoreSyncToken + 1
  loadMoreSyncToken = syncToken
  loadMoreSyncTimer = window.setTimeout(() => {
    loadMoreSyncTimer = 0
    if (disposed || syncToken !== loadMoreSyncToken) {
      return
    }
    void nextTick(() => {
      if (disposed || syncToken !== loadMoreSyncToken) {
        return
      }
      syncLoadMoreObserver()
    })
  }, 0)
}

function openItem(item: FeedItem, event: MouseEvent) {
  const target = event.currentTarget
  const originRect = target instanceof HTMLElement ? target.closest('.feed-item')?.getBoundingClientRect() : undefined
  emit('open-item', item, effectiveSourceKind.value, originRect)
}

function resetPullTracking() {
  pullRefresh.finishGestureTracking()
}

function resetPullGesture(force = false) {
  pullRefresh.cancelGesture()
  clearPullState(force)
  topPullStartedNotified = false
}

function cancelPullGesture(force = false) {
  const shouldNotifyTopPullEnd = topPullStartedNotified
  resetPullGesture(force)
  if (shouldNotifyTopPullEnd) {
    emit('top-pull-end', false)
  }
}

function notifyTopPullEndIfStarted() {
  if (!topPullStartedNotified) {
    return
  }

  topPullStartedNotified = false
  emit('top-pull-end', false)
}

function notifyTopPullStart() {
  if (topPullStartedNotified) {
    return
  }
  topPullStartedNotified = true
  emit('top-pull-start', pullStartedWithVisibleChrome.value)
}

function resetTransientLoadState(
  options: {
    clearList?: boolean
    clearNotice?: boolean
    pullOwnerViewKey?: string
    keepLoadRequests?: boolean
  } = {},
) {
  notifyTopPullEndIfStarted()
  if (!options.keepLoadRequests) {
    invalidateLoadRequests()
    loading.value = false
    loadingMore.value = false
    buttonRefreshing.value = false
  }
  error.value = ''
  pullRefresh.reset()
  refreshLayoutFreeze.release()
  refreshNoticeSequence.cancel()
  clearLoadMoreSyncTimer()
  stopLoadMoreObserver()
  clearPullState(true, options.pullOwnerViewKey)
  if (options.clearList) {
    resetListState()
  }
  if (options.clearNotice) {
    clearFeedNotice()
  }
}

let pendingTopLatch = false

function readLivePaneScrollTop() {
  if (isMobileNativeFeedScroll()) {
    return typeof window !== 'undefined' ? window.scrollY : 0
  }
  const pane = feedPageRef.value?.closest('.feed-pane--scroll')
  if (pane instanceof HTMLElement) {
    return pane.scrollTop
  }
  return props.scrollTop
}

function feedIsAtPullStart() {
  return readLivePaneScrollTop() <= 2
}

function handleTouchStart(event: TouchEvent) {
  if (usesPageShellPull.value) return
  pendingTopLatch = false
  if (
    !props.active ||
    event.touches.length !== 1 ||
    loading.value ||
    refreshing.value ||
    buttonRefreshing.value ||
    loadingMore.value
  ) {
    cancelPullGesture()
    return
  }

  const touch = event.touches[0]
  topPullStartedNotified = false
  touchStartChromeDistance = 0

  if (!feedIsAtPullStart()) {
    pendingTopLatch = true
    return
  }

  pullRefresh.begin(true)
  pullRefresh.beginGestureCandidate(touch.clientX, touch.clientY)
}

function handleTouchMove(event: TouchEvent) {
  if (usesPageShellPull.value) return
  if (!props.active || event.touches.length !== 1) {
    pendingTopLatch = false
    if (trackingPullCandidate.value || trackingPull.value) {
      cancelPullGesture()
    }
    return
  }

  const touch = event.touches[0]

  if (pendingTopLatch) {
    if (!feedIsAtPullStart()) {
      return
    }
    pendingTopLatch = false
    topPullStartedNotified = false
    touchStartChromeDistance = 0
    pullRefresh.begin(true)
    pullRefresh.beginGestureCandidate(touch.clientX, touch.clientY)
    return
  }

  if (!trackingPullCandidate.value && !trackingPull.value) {
    return
  }

  if (!feedIsAtPullStart()) {
    cancelPullGesture()
    return
  }

  const { deltaX, deltaY } = pullRefresh.gestureDelta(touch.clientX, touch.clientY)

  if (!trackingPull.value) {
    if (Math.hypot(deltaX, deltaY) < 6) {
      return
    }

    if (deltaY < -4 || Math.abs(deltaX) > Math.abs(deltaY) * 1.25) {
      cancelPullGesture()
      return
    }

    if (deltaY < 6 || deltaY < Math.abs(deltaX)) {
      return
    }

    pullRefresh.beginGestureTracking()
    notifyTopPullStart()
    clearFeedNotice()
  }

  if (trackingPull.value) {
    if (deltaY <= 0) {
      pullRefresh.setGestureOffset(0)
      clearPullState()
      return
    }
    if (event.cancelable) {
      event.preventDefault()
    }
    emit('top-pull-move', deltaY)
    const refreshDistance = Math.max(0, deltaY - touchStartChromeDistance)
    pullRefresh.setGestureOffset(pullRefresh.rubberBandDistance(refreshDistance, hasItems.value))
  }
}

function handleTouchEnd() {
  if (usesPageShellPull.value) return
  pendingTopLatch = false
  if (!trackingPull.value) {
    const shouldNotifyTopPullEnd = topPullStartedNotified
    resetPullGesture()
    if (shouldNotifyTopPullEnd) {
      emit('top-pull-end', false)
    }
    return
  }

  const shouldRefresh = pullOffset.value >= pullThreshold
  resetPullTracking()

  if (shouldRefresh) {
    pullRefresh.commitRefreshOffset()
    emit('top-pull-end', true)
    topPullStartedNotified = false
    void loadItems({ refresh: true })
    return
  }

  resetPullGesture()
  emit('top-pull-end', false)
}

function handleTouchCancel() {
  if (usesPageShellPull.value) return
  pendingTopLatch = false
  const shouldNotifyTopPullEnd = topPullStartedNotified
  resetPullGesture()
  if (shouldNotifyTopPullEnd) {
    emit('top-pull-end', false)
  }
}

onMounted(() => {
  loadInitialItems()
  window.addEventListener('focus', refreshStaleCacheInBackground)
  document.addEventListener('visibilitychange', handleVisibilityRefresh)
})

onUnmounted(() => {
  disposed = true
  notifyTopPullEndIfStarted()
  invalidateLoadRequests()
  pullRefresh.reset()
  refreshLayoutFreeze.release()
  refreshNoticeSequence.cancel()
  clearLoadMoreSyncTimer()
  feedNoticeRuntime.dispose()
  stopLoadMoreObserver()
  window.removeEventListener('focus', refreshStaleCacheInBackground)
  document.removeEventListener('visibilitychange', handleVisibilityRefresh)
  clearPullState(true)
})

watch(
  () => props.active,
  (active) => {
    if (!active) {
      // 主三列切走时保留进行中的加载与预加载，只清理瞬态交互状态
      resetTransientLoadState({ clearNotice: true, keepLoadRequests: isMainFeed.value })
      return
    }
    if (!hasItems.value) {
      restoreItemsFromCache()
    }
    if (!hasItems.value && !loading.value) {
      void loadItems()
      return
    }
    if (isMainFeed.value) {
      return
    }
    if (shouldRefreshVisibleSource.value) {
      void loadItems({ background: true })
      return
    }
    if (shouldRefreshCache(feedListCache.get(viewKey.value))) {
      void loadItems({ refresh: true, background: true })
    }
  },
)

watch(
  viewKey,
  (_nextViewKey, previousViewKey) => {
    resetTransientLoadState({
      clearList: true,
      clearNotice: true,
      pullOwnerViewKey: previousViewKey,
    })
    if (props.active || props.preload) {
      loadInitialItems()
    }
  },
)

watch(
  cacheRevision,
  () => {
    if (
      (!props.active && !props.preload) ||
      loading.value ||
      refreshing.value ||
      loadingMore.value ||
      backgroundRefreshing.value
    ) {
      return
    }
    if (!hasItems.value) {
      void loadItems({ refresh: isSourceMode.value, background: !props.active && props.preload })
      return
    }
    void loadItems({ refresh: true, background: true })
  },
)

watch(
  () => props.scrollTop,
  () => {
    maybeLoadMoreFromTrigger()
  },
)

watch(
  [
    () => items.value.length,
    () => props.active,
    () => props.backgroundRefresh,
    loading,
    refreshing,
    loadingMore,
    reachedEnd,
  ],
  () => {
    scheduleLoadMoreObserver()
  },
  { flush: 'post' },
)

watch(
  [() => props.backgroundRefresh, backgroundRefreshing],
  () => {
    refreshVisibleSourceIfEmpty()
  },
)

watch(
  () => props.backgroundRefresh,
  (backgroundRefresh) => {
    if (backgroundRefresh) {
      clearFeedNotice()
      clearPullState(true)
    }
  },
)

watch(
  [pullOffset, refreshing, lastUpdatedAt, () => props.active],
  () => {
    feedPullRefreshCompletion.syncPullState()
  },
  { immediate: true },
)

async function refreshPage(_options: PageRefreshOptions = {}) {
  await loadItems({ refresh: true, fromButton: true })
}

// 供订阅源覆层顶栏与收藏/历史页面壳层复用列表自身的刷新链路
defineExpose({
  refreshSource: () => loadItems({ refresh: true, fromButton: true }),
  refreshPage,
  clearNotice: clearFeedNotice,
  sourceRefreshing: computed(() => buttonRefreshing.value || refreshing.value),
})
</script>

<template>
  <section
    ref="feedPageRef"
    class="feed-list-page"
    :class="pageClass"
    :data-feed-mode="mode"
    @touchstart.passive="handleTouchStart"
    @touchmove="handleTouchMove"
    @touchend.passive="handleTouchEnd"
    @touchcancel.passive="handleTouchCancel"
  >
    <ReaderSourceNotice :notice="feedNotice" />

    <div ref="feedBodyRef" class="feed-list-body feed-reading" :class="{ 'management-reading': isFavoritesMode || isHistoryMode }" :style="feedBodyStyle">
      <header v-if="isMainFeed" class="feed-heading">
        <div class="feed-title-row">
          <h1>{{ feedTitle }}</h1>
          <span v-if="refreshing || buttonRefreshing" class="feed-refresh-notice" role="status">正在刷新</span>
          <span v-else-if="offlineCachedAt" class="feed-offline-badge" role="status">离线缓存 · {{ offlineCachedAt }}</span>
          <span v-else class="feed-refresh-notice" role="status" />
          <button class="feed-refresh-button" type="button" :disabled="loading || loadingMore || refreshing || buttonRefreshing" :aria-label="`刷新${feedTitle}`" :title="`刷新${feedTitle}`" @click="loadItems({ refresh: true, fromButton: true })"><RefreshCw aria-hidden="true" /></button>
        </div>
        <p>{{ isRecommendations ? '值得继续阅读的内容' : '来自已关注来源的文章' }}</p>
      </header>
      <AppAlert v-if="errorMessage && hasItems" class="feed-alert" type="warning" :content="errorMessage" show-icon />

      <section v-if="loading && !hasItems" class="feed-skeleton-list" :aria-label="copy.loadingTitle" aria-busy="true">
        <div v-for="slot in 4" :key="slot" class="feed-skeleton-card" aria-hidden="true">
          <div class="feed-skeleton-meta">
            <span class="feed-skeleton-bar feed-skeleton-bar--source" />
            <span class="feed-skeleton-bar feed-skeleton-bar--time" />
          </div>
          <div class="feed-skeleton-bar feed-skeleton-bar--title" />
          <div class="feed-skeleton-bar feed-skeleton-bar--line" />
          <div class="feed-skeleton-bar feed-skeleton-bar--line feed-skeleton-bar--short" />
          <div class="feed-skeleton-footer">
            <span class="feed-skeleton-pill" />
            <span class="feed-skeleton-pill" />
          </div>
        </div>
      </section>

      <section v-else-if="errorMessage && !hasItems" class="empty-surface">
        <h2>暂时无法加载内容</h2>
        <p>{{ errorMessage }}</p>
        <button class="sources-button" type="button" @click="loadItems({ refresh: true, fromButton: true })">重试</button>
      </section>

      <section v-else-if="!hasItems" class="empty-surface">
        <div class="empty-surface__mark">{{ copy.mark }}</div>
        <h2>{{ copy.emptyTitle }}</h2>
        <p>{{ copy.emptyDescription }}</p>
      </section>

      <div v-else class="feed-articles">
        <article
          v-for="item in items"
          :key="item.id"
          class="feed-item feed-article"
          :class="{ 'feed-item--morphing': morphingItemId === item.id }"
          :data-feed-item-id="item.id"
          :style="feedItemStyle(item)"
        >
          <div class="feed-item__meta feed-article-meta" :style="feedItemPreviewStyle(item)">
            <FileText aria-hidden="true" />
            <span class="feed-item__source">
              {{ item.source_name || '未知来源' }}
            </span>
            <FeedItemTime :item="item" class="feed-item__time" />
          </div>
          <button
            class="feed-item__read-target"
            type="button"
            :style="feedItemPreviewStyle(item)"
            @click="openItem(item, $event)"
          >
            <h2>{{ item.title }}</h2>
            <p>{{ itemSummary(item) }}</p>
          </button>
          <div
            class="feed-item__actions feed-article-footer"
            :style="feedItemPreviewStyle(item)"
            @pointerdown.stop
            @touchstart.stop
          >
            <ActionBar
              compact
              :is-read="item.is_read"
              :is-favorite="item.is_favorite"
              :is-hidden="item.is_hidden"
              :busy-key="itemActionBusy[item.id]"
              @toggle-read="updateItemState(item, 'read')"
              @toggle-favorite="updateItemState(item, 'favorite')"
              @toggle-hidden="updateItemState(item, 'hidden')"
            />
            <div class="feed-article-links"><a :href="item.url" target="_blank" rel="noreferrer">阅读原文<ExternalLink aria-hidden="true" /></a></div>
          </div>
        </article>
        <div v-if="loadingMore" class="feed-load-more" role="status" aria-label="加载更多">
          <span class="feed-loading-dots" aria-hidden="true">
            <span />
            <span />
            <span />
          </span>
        </div>
        <button
          v-else-if="canLoadMore"
          class="feed-load-more feed-load-more--button"
          type="button"
          data-load-more-trigger="true"
          @click="loadItems({ append: true })"
        >
          加载更多
        </button>
        <div
          v-else-if="reachedEnd && hasItems"
          class="feed-load-more feed-load-more--end"
          role="status"
          aria-live="polite"
        >
          已加载全部
        </div>
      </div>
    </div>
  </section>
</template>
