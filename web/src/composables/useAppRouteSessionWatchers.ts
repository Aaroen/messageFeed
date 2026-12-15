import { nextTick, watch } from 'vue'
import type { RouteLocationNormalizedLoaded } from 'vue-router'

import type { FeedItem } from '@/api/feed'
import type { FeedSourceKind, ReaderSource } from '@/composables/useReaderSession'

type ReadableRef<T> = {
  readonly value: T
}

type AppRouteSessionWatchersOptions = {
  route: RouteLocationNormalizedLoaded
  isFeedRoute: ReadableRef<boolean>
  navigationVisible: ReadableRef<boolean>
  sourceReaderVisible: ReadableRef<boolean>
  readerSource: ReadableRef<ReaderSource | null>
  detailItem: ReadableRef<FeedItem | null>
  detailSourceKind: ReadableRef<FeedSourceKind>
  detailOpenedFromSourceReader: ReadableRef<boolean>
  detailListReturnCommitted: ReadableRef<boolean>
  sourceReaderReturnMode: ReadableRef<'detail' | null>
  sourceReaderBackDetailItemId: ReadableRef<number | null>
  parkedDetailStackDepth: ReadableRef<number>
  detailSourceExitProgress: ReadableRef<number>
  topChromeProgress: ReadableRef<number>
  feedContentCollapsed: ReadableRef<boolean>
  feedScrollTop: ReadableRef<number>
  sourceReaderScrollTop: ReadableRef<number>
  detailScrollTop: ReadableRef<number>
  viewSwipeCandidateActive: ReadableRef<boolean>
  viewSwipeActive: ReadableRef<boolean>
  resetGestureTracking: () => void
  resetBackSwipeOffset: () => void
  resetPageTopPullTracking: () => void
  finishFeedTopPull: () => void
  resetRefreshCompletion: () => void
  resetPagePullMotion: () => void
  resetFeedPagerTransition: () => void
  resetSwipeTransition: () => void
  setTopChromeVisible: (visible: boolean) => void
  currentFeedScrollTop: () => number
  updateFeedScrollTop: (scrollTop: number) => void
  currentPageScrollTop: () => number
  rememberFeedScrollTop: (scrollTop: number) => void
  rememberPageScrollTop: (scrollTop: number) => void
  scheduleReaderSessionSave: () => void
  scheduleReaderURLAndHistorySync: () => void
}

export function useAppRouteSessionWatchers(options: AppRouteSessionWatchersOptions) {
  let routeChangeToken = 0

  function routeNameIsFeed(name: unknown) {
    return (
      name === 'subscriptions' ||
      name === 'recommendations' ||
      name === 'agent' ||
      name === 'agent-plans' ||
      name === 'agent-plan' ||
      name === 'agent-evidence-detail'
    )
  }

  function routeNameIsFeedPagerPage(name: unknown) {
    return name === 'subscriptions' || name === 'recommendations' || name === 'agent'
  }

  watch(
    () => options.route.name,
    (nextName, previousName) => {
      routeChangeToken += 1
      const token = routeChangeToken
      const nextIsFeedRoute = routeNameIsFeed(nextName)
      const previousWasFeedRoute = routeNameIsFeed(previousName)
      const activeSwipeGesture = options.viewSwipeCandidateActive.value || options.viewSwipeActive.value
      const switchingFeedPagerPages = routeNameIsFeedPagerPage(nextName) && routeNameIsFeedPagerPage(previousName)
      const keepActiveSwipeGesture = activeSwipeGesture && switchingFeedPagerPages
      if (!keepActiveSwipeGesture) {
        options.resetGestureTracking()
      }
      options.resetBackSwipeOffset()
      options.resetPageTopPullTracking()
      options.finishFeedTopPull()
      options.resetRefreshCompletion()
      options.resetPagePullMotion()
      if (!keepActiveSwipeGesture) {
        options.resetFeedPagerTransition()
      }
      options.resetSwipeTransition()
      if (nextIsFeedRoute) {
        if (!previousWasFeedRoute) {
          options.setTopChromeVisible(true)
        }
        nextTick(() => {
          if (token !== routeChangeToken || !options.isFeedRoute.value) {
            return
          }
          const current = options.currentFeedScrollTop()
          options.updateFeedScrollTop(current)
          options.rememberFeedScrollTop(current)
        })
      } else {
        options.setTopChromeVisible(true)
        nextTick(() => {
          if (token !== routeChangeToken || options.isFeedRoute.value) {
            return
          }
          options.rememberPageScrollTop(options.currentPageScrollTop())
        })
      }
      options.scheduleReaderSessionSave()
      options.scheduleReaderURLAndHistorySync()
    },
  )

  watch(
    () => [
      options.route.fullPath,
      options.navigationVisible.value,
      options.sourceReaderVisible.value,
      options.readerSource.value?.id ?? 0,
      options.readerSource.value?.kind ?? '',
      options.detailItem.value?.id ?? 0,
      options.detailSourceKind.value,
      options.detailOpenedFromSourceReader.value,
      options.detailListReturnCommitted.value,
      options.sourceReaderReturnMode.value,
      options.sourceReaderBackDetailItemId.value,
      options.parkedDetailStackDepth.value,
    ],
    () => {
      options.scheduleReaderSessionSave()
      options.scheduleReaderURLAndHistorySync()
    },
  )

  watch(
    () => [
      options.detailSourceExitProgress.value,
      options.topChromeProgress.value,
      options.feedContentCollapsed.value,
      options.feedScrollTop.value,
      options.sourceReaderScrollTop.value,
      options.detailScrollTop.value,
    ],
    () => {
      options.scheduleReaderSessionSave()
    },
  )
}
