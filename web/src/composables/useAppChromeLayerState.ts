import { computed } from 'vue'

import { useChromeLayerMotion } from '@/composables/useChromeLayerMotion'

type ReadableRef<T> = {
  readonly value: T
}

type AppChromeLayerStateOptions = {
  feedPullActive: ReadableRef<boolean>
  feedPullRefreshing: () => boolean
  pullProgress: ReadableRef<number>
  pagePullActive: ReadableRef<boolean>
  pagePullRefreshing: ReadableRef<boolean>
  pagePullProgress: ReadableRef<number>
  detailReaderOpen: ReadableRef<boolean>
  feedHeaderReturnProgress: ReadableRef<number>
  readerBackDragging: ReadableRef<boolean>
  detailBlocksGestures: () => boolean
  feedHeaderProgress: ReadableRef<number>
  sourcePullActive: ReadableRef<boolean>
  sourcePullRefreshing: () => boolean
  sourcePullProgress: ReadableRef<number>
  topChromeProgress: ReadableRef<number>
  feedHeaderHeight: ReadableRef<number>
  feedChromeSettling: ReadableRef<boolean>
  feedRefreshSettling: ReadableRef<boolean>
  feedTopPulling: ReadableRef<boolean>
  feedCornerHidden: ReadableRef<boolean>
  navOpenButtonPinned: ReadableRef<boolean>
}

export function useAppChromeLayerState(options: AppChromeLayerStateOptions) {
  const chromeLayerMotion = useChromeLayerMotion({
    isSettling: () =>
      (options.feedChromeSettling.value || options.feedRefreshSettling.value) &&
      !options.readerBackDragging.value,
  })

  const pullStatusStyle = computed(() =>
    chromeLayerMotion.refreshStatusStyle(options.feedPullActive.value, options.pullProgress.value),
  )
  const pullIconStyle = computed(() =>
    chromeLayerMotion.refreshIconStyle(options.feedPullRefreshing(), options.pullProgress.value),
  )
  const pagePullStatusStyle = computed(() =>
    chromeLayerMotion.refreshStatusStyle(options.pagePullActive.value, options.pagePullProgress.value),
  )
  const pagePullIconStyle = computed(() =>
    chromeLayerMotion.refreshIconStyle(options.pagePullRefreshing.value, options.pagePullProgress.value),
  )
  const feedTabsLayerStyle = computed(() =>
    chromeLayerMotion.feedTabsStyle({
      detailReaderOpen: options.detailReaderOpen.value,
      returnProgress: options.feedHeaderReturnProgress.value,
      readerBackDragging: options.readerBackDragging.value,
      detailBlocksGestures: options.detailBlocksGestures(),
      feedPullActive: options.feedPullActive.value,
      headerProgress: options.feedHeaderProgress.value,
    }),
  )
  const sourcePullStatusStyle = computed(() =>
    chromeLayerMotion.refreshStatusStyle(options.sourcePullActive.value, options.sourcePullProgress.value),
  )
  const sourcePullIconStyle = computed(() =>
    chromeLayerMotion.refreshIconStyle(options.sourcePullRefreshing(), options.sourcePullProgress.value),
  )
  const sourceHeaderStyle = computed(() =>
    chromeLayerMotion.sourceHeaderStyle(
      options.topChromeProgress.value,
      options.feedHeaderHeight.value,
      options.feedChromeSettling.value && !options.readerBackDragging.value,
    ),
  )
  const pageTitleLayerStyle = computed(() =>
    chromeLayerMotion.layerStyle(!options.pagePullActive.value, options.feedHeaderProgress.value),
  )
  const sourceMainLayerStyle = computed(() =>
    chromeLayerMotion.layerStyle(!options.sourcePullActive.value, options.topChromeProgress.value),
  )
  const headerInactive = computed(
    () =>
      options.feedHeaderProgress.value <= 0.01 &&
      !options.feedChromeSettling.value &&
      !options.feedTopPulling.value,
  )
  const headerStyle = computed(() =>
    chromeLayerMotion.headerStyle({
      progress: options.feedHeaderProgress.value,
      headerHeight: options.feedHeaderHeight.value,
      refreshing: options.feedPullActive.value || options.pagePullActive.value,
      inactive: headerInactive.value,
    }),
  )
  const navOpenButtonStyle = computed(() => {
    const pinned = options.navOpenButtonPinned.value
    return chromeLayerMotion.navOpenButtonStyle(
      options.feedHeaderProgress.value,
      options.feedHeaderHeight.value,
      pinned || !options.feedCornerHidden.value,
      pinned,
    )
  })

  return {
    pullStatusStyle,
    pullIconStyle,
    pagePullStatusStyle,
    pagePullIconStyle,
    feedTabsLayerStyle,
    sourcePullStatusStyle,
    sourcePullIconStyle,
    sourceHeaderStyle,
    pageTitleLayerStyle,
    sourceMainLayerStyle,
    headerStyle,
    navOpenButtonStyle,
  }
}
