import { computed } from 'vue'
import type { StyleValue } from 'vue'

import type { ChromePhase } from '@/composables/useChromeState'

type ReadableRef<T> = {
  readonly value: T
}

type FeedTab = {
  key: string
  label: string
  path: string
}

type AppTopChromeOutletStateOptions = {
  phase: ReadableRef<ChromePhase>
  progress: ReadableRef<number>
  interactive: ReadableRef<boolean>
  rootStyle: ReadableRef<StyleValue>
  isFeedRoute: ReadableRef<boolean>
  feedTabs: FeedTab[]
  activeKey: () => string | symbol | null | undefined
  visualActiveKey?: ReadableRef<string | symbol | null>
  tabLensStyle?: ReadableRef<StyleValue>
  feedTabsLayerStyle: ReadableRef<StyleValue>
  feedPullActive: ReadableRef<boolean>
  feedPullRefreshing: ReadableRef<boolean>
  pullStatusStyle: ReadableRef<StyleValue>
  pullIconStyle: ReadableRef<StyleValue>
  pullStatusText: ReadableRef<string>
  pullStatusMeta: ReadableRef<string>
  pageTitle: ReadableRef<string>
  pagePullActive: ReadableRef<boolean>
  pageTitleLayerStyle: ReadableRef<StyleValue>
  pagePullStatusStyle: ReadableRef<StyleValue>
  pagePullRefreshing: ReadableRef<boolean>
  pagePullIconStyle: ReadableRef<StyleValue>
  pagePullStatusText: ReadableRef<string>
  pagePullStatusMeta: ReadableRef<string>
}

export type AppTopChromeOutletState = {
  chrome: {
    phase: ReadableRef<ChromePhase>
    progress: ReadableRef<number>
    interactive: ReadableRef<boolean>
    rootStyle: ReadableRef<StyleValue>
  }
  feed: {
    active: ReadableRef<boolean>
    isFeedRoute: ReadableRef<boolean>
    feedTabs: FeedTab[]
    activeKey: ReadableRef<string | symbol | null>
    visualActiveKey: ReadableRef<string | symbol | null>
    tabLensStyle: ReadableRef<StyleValue>
    feedTabsLayerStyle: ReadableRef<StyleValue>
    feedPullActive: ReadableRef<boolean>
    pullRefreshing: ReadableRef<boolean>
    pullStatusStyle: ReadableRef<StyleValue>
    pullIconStyle: ReadableRef<StyleValue>
    pullStatusText: ReadableRef<string>
    pullStatusMeta: ReadableRef<string>
  }
  page: {
    title: ReadableRef<string>
    pullActive: ReadableRef<boolean>
    titleLayerStyle: ReadableRef<StyleValue>
    pullStatusStyle: ReadableRef<StyleValue>
    pullRefreshing: ReadableRef<boolean>
    pullIconStyle: ReadableRef<StyleValue>
    pullStatusText: ReadableRef<string>
    pullStatusMeta: ReadableRef<string>
  }
}

export function useAppTopChromeOutletState(
  options: AppTopChromeOutletStateOptions,
): AppTopChromeOutletState {
  const activeKey = computed(() => options.activeKey() ?? null)
  const visualActiveKey = computed(() => options.visualActiveKey?.value ?? activeKey.value)
  const tabLensStyle = computed<StyleValue>(() => options.tabLensStyle?.value)

  return {
    chrome: {
      phase: options.phase,
      progress: options.progress,
      interactive: options.interactive,
      rootStyle: options.rootStyle,
    },
    feed: {
      active: options.isFeedRoute,
      isFeedRoute: options.isFeedRoute,
      feedTabs: options.feedTabs,
      activeKey,
      visualActiveKey,
      tabLensStyle,
      feedTabsLayerStyle: options.feedTabsLayerStyle,
      feedPullActive: options.feedPullActive,
      pullRefreshing: options.feedPullRefreshing,
      pullStatusStyle: options.pullStatusStyle,
      pullIconStyle: options.pullIconStyle,
      pullStatusText: options.pullStatusText,
      pullStatusMeta: options.pullStatusMeta,
    },
    page: {
      title: options.pageTitle,
      pullActive: options.pagePullActive,
      titleLayerStyle: options.pageTitleLayerStyle,
      pullStatusStyle: options.pagePullStatusStyle,
      pullRefreshing: options.pagePullRefreshing,
      pullIconStyle: options.pagePullIconStyle,
      pullStatusText: options.pagePullStatusText,
      pullStatusMeta: options.pagePullStatusMeta,
    },
  }
}
