<script setup lang="ts">
import type { StyleValue } from 'vue'

import AppFeedHeaderContent from '@/components/AppFeedHeaderContent.vue'
import AppPageHeaderContent from '@/components/AppPageHeaderContent.vue'
import TopChrome from '@/components/TopChrome.vue'
import type { ChromePhase } from '@/composables/useChromeState'

type FeedTab = {
  key: string
  label: string
  path: string
}

type TopChromeChromeProps = {
  phase?: ChromePhase
  progress?: number
  interactive?: boolean
  rootStyle?: StyleValue
}

type TopChromeFeedProps = {
  active?: boolean
  isFeedRoute?: boolean
  feedTabs?: FeedTab[]
  activeKey?: string | symbol | null
  visualActiveKey?: string | symbol | null
  tabLensStyle?: StyleValue
  feedTabsLayerStyle?: StyleValue
  feedPullActive?: boolean
  pullStatusStyle?: StyleValue
  pullRefreshing?: boolean
  pullIconStyle?: StyleValue
  pullStatusText?: string
  pullStatusMeta?: string
}

type TopChromePageProps = {
  title?: string
  pullActive?: boolean
  titleLayerStyle?: StyleValue
  pullStatusStyle?: StyleValue
  pullRefreshing?: boolean
  pullIconStyle?: StyleValue
  pullStatusText?: string
  pullStatusMeta?: string
}

withDefaults(
  defineProps<{
    chrome?: TopChromeChromeProps
    feed?: TopChromeFeedProps
    page?: TopChromePageProps
  }>(),
  {
    chrome: () => ({}),
    feed: () => ({}),
    page: () => ({}),
  },
)

const emit = defineEmits<{
  (event: 'navigate', path: string): void
}>()
</script>

<template>
  <TopChrome
    :phase="chrome.phase"
    :progress="chrome.progress"
    :root-style="chrome.rootStyle"
  >
    <div class="app-header-slot" :class="{ 'app-header-slot--feed': feed.active }">
      <AppFeedHeaderContent
        v-if="feed.active"
        :chrome-interactive="chrome.interactive"
        :is-feed-route="feed.isFeedRoute"
        :feed-tabs="feed.feedTabs"
        :active-key="feed.activeKey"
        :visual-active-key="feed.visualActiveKey"
        :tab-lens-style="feed.tabLensStyle"
        :feed-tabs-layer-style="feed.feedTabsLayerStyle"
        :feed-pull-active="feed.feedPullActive"
        :pull-status-style="feed.pullStatusStyle"
        :pull-refreshing="feed.pullRefreshing"
        :pull-icon-style="feed.pullIconStyle"
        :pull-status-text="feed.pullStatusText"
        :pull-status-meta="feed.pullStatusMeta"
        @navigate="(path) => emit('navigate', path)"
      />
      <AppPageHeaderContent
        v-else
        :page-title="page.title"
        :chrome-interactive="chrome.interactive"
        :page-pull-active="page.pullActive"
        :page-title-layer-style="page.titleLayerStyle"
        :page-pull-status-style="page.pullStatusStyle"
        :page-pull-refreshing="page.pullRefreshing"
        :page-pull-icon-style="page.pullIconStyle"
        :page-pull-status-text="page.pullStatusText"
        :page-pull-status-meta="page.pullStatusMeta"
      />
    </div>
  </TopChrome>
</template>
