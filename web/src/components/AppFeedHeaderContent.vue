<script setup lang="ts">
import { computed, type StyleValue } from 'vue'
import { LayoutGrid, BookOpen, Compass } from '@lucide/vue'

import RefreshStatusLayer from '@/components/RefreshStatusLayer.vue'

type FeedTab = {
  key: string
  label: string
  path: string
}

const tabIcons = { subscriptions: BookOpen, recommendations: Compass, agent: LayoutGrid }

const props = withDefaults(
  defineProps<{
    detailReaderOpen?: boolean
    detailHeaderLayerStyle?: StyleValue
    detailTitle?: string
    detailHeaderTitleStyle?: StyleValue
    detailHeaderPreviousTitle?: string
    detailHeaderPreviousTextStyle?: StyleValue
    detailHeaderCurrentTextStyle?: StyleValue
    chromeInteractive?: boolean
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
  }>(),
  {
    detailReaderOpen: false,
    detailHeaderLayerStyle: undefined,
    detailTitle: '',
    detailHeaderTitleStyle: undefined,
    detailHeaderPreviousTitle: '',
    detailHeaderPreviousTextStyle: undefined,
    detailHeaderCurrentTextStyle: undefined,
    chromeInteractive: true,
    isFeedRoute: false,
    feedTabs: () => [],
    activeKey: null,
    visualActiveKey: null,
    tabLensStyle: undefined,
    feedTabsLayerStyle: undefined,
    feedPullActive: false,
    pullStatusStyle: undefined,
    pullRefreshing: false,
    pullIconStyle: undefined,
    pullStatusText: '',
    pullStatusMeta: '',
  },
)

const emit = defineEmits<{
  (event: 'navigate', path: string): void
}>()

const effectiveActiveKey = computed(() => props.visualActiveKey ?? props.activeKey)
const resolvedTabLensStyle = computed<StyleValue>(() => {
  if (props.tabLensStyle) return props.tabLensStyle
  const idx = Math.max(0, props.feedTabs.findIndex((tab) => tab.key === effectiveActiveKey.value))
  return {
    transform: `translate3d(${idx * 100}%, 0, 0)`,
    transition: 'transform var(--motion-normal) cubic-bezier(0.22, 1, 0.36, 1)',
  }
})
</script>

<template>
  <div class="app-header-feed-stack">
    <div
      v-if="detailReaderOpen"
      class="feed-header-layer feed-header-layer--detail"
      :style="detailHeaderLayerStyle"
      :aria-hidden="chromeInteractive ? undefined : 'true'"
    >
      <div v-if="detailTitle" class="detail-header-title" :style="detailHeaderTitleStyle">
        <span
          v-if="detailHeaderPreviousTitle"
          class="detail-header-title__text detail-header-title__text--previous"
          :style="detailHeaderPreviousTextStyle"
          aria-hidden="true"
        >
          {{ detailHeaderPreviousTitle }}
        </span>
        <span class="detail-header-title__text" :style="detailHeaderCurrentTextStyle">
          {{ detailTitle }}
        </span>
      </div>
    </div>
    <div
      v-if="isFeedRoute"
      class="feed-header-layer feed-header-layer--tabs"
      :style="feedTabsLayerStyle"
      :aria-hidden="!chromeInteractive || detailReaderOpen || feedPullActive ? 'true' : undefined"
    >
      <button class="feed-header-brand" type="button" aria-label="MessageFeed 推荐" :tabindex="!chromeInteractive || detailReaderOpen || feedPullActive ? -1 : undefined" @pointerdown.stop @click="emit('navigate', '/recommendations')">
        <LayoutGrid aria-hidden="true" /> MessageFeed
      </button>
      <div class="feed-tabs" role="tablist" aria-label="阅读视图">
        <span class="feed-tab-lens" :style="resolvedTabLensStyle" aria-hidden="true" />
        <button
          v-for="tab in feedTabs"
          :key="tab.key"
          class="feed-tab"
          :class="{ 'feed-tab--active': effectiveActiveKey === tab.key }"
          type="button"
          role="tab"
          :aria-selected="effectiveActiveKey === tab.key"
          :tabindex="!chromeInteractive || detailReaderOpen || feedPullActive ? -1 : undefined"
          @pointerdown.stop
          @click="emit('navigate', tab.path)"
        >
          <component :is="tabIcons[tab.key as keyof typeof tabIcons]" aria-hidden="true" />
          {{ tab.label }}
        </button>
      </div>
    </div>
    <RefreshStatusLayer
      v-if="isFeedRoute"
      root-class="feed-header-layer feed-header-layer--refresh"
      :hidden="detailReaderOpen || !feedPullActive"
      :root-style="pullStatusStyle"
      :refreshing="pullRefreshing"
      :icon-style="pullIconStyle"
      :title="pullStatusText"
      :meta="pullStatusMeta"
    />
  </div>
</template>
