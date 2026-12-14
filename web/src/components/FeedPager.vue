<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch, type StyleValue } from 'vue'
import { useRoute } from 'vue-router'

import type { FeedItem } from '@/api/feed'
import { isMobileDocumentScrollViewport, mobileAgentParkedScroll, mobileFeedTabScrollPositions } from '@/composables/useMobileTabScroll'
import AgentPlanView from '@/views/AgentPlanView.vue'
import AgentWorkspaceView from '@/views/AgentWorkspaceView.vue'
import SubscriptionFeedView from '@/views/SubscriptionFeedView.vue'

type FeedSourceKind = 'subscriptions' | 'recommendations'

const props = withDefaults(
  defineProps<{
    activeKey?: string | symbol | null
    detailReaderOpen?: boolean
    sourceReaderOpen?: boolean
    feedTrackStyle?: StyleValue
    feedScrollTop?: number
    topChromeProgress?: number
    topChromeContentCollapsed?: boolean
    feedHeaderHeight?: number
    freezeBodyDuringTopRefresh?: boolean
    morphingItemId?: number | null
    morphingHeightLockItemId?: number | null
    morphingItemHeight?: number | null
    feedItemPreviewProgress?: number
  }>(),
  {
    activeKey: null,
    detailReaderOpen: false,
    sourceReaderOpen: false,
    feedTrackStyle: undefined,
    feedScrollTop: 0,
    topChromeProgress: 1,
    topChromeContentCollapsed: false,
    feedHeaderHeight: 86,
    freezeBodyDuringTopRefresh: false,
    morphingItemId: null,
    morphingHeightLockItemId: null,
    morphingItemHeight: null,
    feedItemPreviewProgress: 0,
  },
)

const emit = defineEmits<{
  (event: 'top-pull-start', startedWithVisibleChrome: boolean): void
  (event: 'top-pull-move', distance: number): void
  (event: 'top-pull-end', shouldRefresh: boolean): void
  (event: 'open-item', item: FeedItem, sourceKind: FeedSourceKind, originRect?: DOMRect): void
}>()

const readerClosed = computed(() => !props.detailReaderOpen && !props.sourceReaderOpen)
const route = useRoute()
const conversationMode = computed(() => route.name === 'agent' && !['turn_id', 'turnID', 'plan_id', 'planID', 'run_id', 'runID', 'scheduled_task_id', 'task_id'].some((key) => route.query[key]))
const subscriptionsLayoutActive = computed(() => props.activeKey === 'subscriptions')
const recommendationsLayoutActive = computed(() => props.activeKey === 'recommendations')
const subscriptionsActive = computed(() => subscriptionsLayoutActive.value && readerClosed.value)
const recommendationsActive = computed(() => recommendationsLayoutActive.value && readerClosed.value)
const agentLayoutActive = computed(() => props.activeKey === 'agent')
const agentActive = computed(() => agentLayoutActive.value && readerClosed.value)
const agentVisited = ref(false)
const agentPreloaded = ref(false)
let agentPreloadTimer = 0
const workspaceMounted = computed(() => (agentVisited.value || agentPreloaded.value) && (conversationMode.value || !agentActive.value))
watch(agentActive, (active) => { if (active) agentVisited.value = true }, { immediate: true })
onMounted(() => {
  if (agentVisited.value) return
  agentPreloadTimer = window.setTimeout(() => {
    agentPreloadTimer = 0
    agentPreloaded.value = true
  }, 120)
})
onBeforeUnmount(() => {
  if (agentPreloadTimer) {
    window.clearTimeout(agentPreloadTimer)
    agentPreloadTimer = 0
  }
})

const subscriptionsPaneRef = ref<HTMLElement | null>(null)
const recommendationsPaneRef = ref<HTMLElement | null>(null)
const subscriptionsScrollTop = ref(0)
const recommendationsScrollTop = ref(0)

// 激活列不读响应式位置，避免滚动时触发重渲染；停放列读位置即时更新
const subscriptionsParkedStyle = computed<StyleValue>(() =>
  subscriptionsLayoutActive.value ? undefined : { '--parked-scroll-y': `${mobileFeedTabScrollPositions.subscriptions}px` },
)
const recommendationsParkedStyle = computed<StyleValue>(() =>
  recommendationsLayoutActive.value ? undefined : { '--parked-scroll-y': `${mobileFeedTabScrollPositions.recommendations}px` },
)
const agentParkedStyle = computed<StyleValue>(() =>
  agentLayoutActive.value ? undefined : { '--parked-scroll-y': `${mobileAgentParkedScroll.y}px` },
)

function handlePaneScroll(tab: FeedSourceKind, event: Event) {
  const target = event.currentTarget as HTMLElement | null
  if (!target) return
  const y = target.scrollTop
  if (tab === 'subscriptions') {
    subscriptionsScrollTop.value = y
  } else {
    recommendationsScrollTop.value = y
  }
  window.dispatchEvent(new CustomEvent('mf:pane-scroll', { detail: { tab, scrollTop: y } }))
}

function handleScrollPaneToTopEvent(event: Event) {
  const tab = (event as CustomEvent<{ tab?: string }>).detail?.tab
  if (isMobileDocumentScrollViewport()) {
    window.scrollTo({ top: 0, behavior: 'smooth' })
    return
  }
  const pane = tab === 'subscriptions' ? subscriptionsPaneRef.value : tab === 'recommendations' ? recommendationsPaneRef.value : null
  pane?.scrollTo({ top: 0, behavior: 'smooth' })
}

onMounted(() => {
  window.addEventListener('mf:scroll-pane-top', handleScrollPaneToTopEvent as EventListener)
})

onBeforeUnmount(() => {
  window.removeEventListener('mf:scroll-pane-top', handleScrollPaneToTopEvent as EventListener)
})

function handleOpenItem(item: FeedItem, sourceKind: FeedSourceKind, originRect?: DOMRect) {
  emit('open-item', item, sourceKind, originRect)
}
</script>

<template>
  <div class="feed-stage" :class="{ 'feed-stage--assistant': conversationMode }">
    <div class="feed-track" :style="feedTrackStyle">
      <section
        ref="subscriptionsPaneRef"
        class="feed-pane feed-pane--scroll"
        :class="{ 'feed-pane--layout-active': subscriptionsLayoutActive }"
        :style="subscriptionsParkedStyle"
        :aria-hidden="!subscriptionsActive"
        :inert="!subscriptionsActive"
        @scroll.passive="(event) => handlePaneScroll('subscriptions', event)"
      >
        <SubscriptionFeedView
          mode="subscriptions"
          :active="subscriptionsActive"
          preload
          :scroll-top="subscriptionsScrollTop"
          :top-chrome-progress="topChromeProgress"
          :top-chrome-content-collapsed="topChromeContentCollapsed"
          :header-height="feedHeaderHeight"
          :freeze-body-during-top-refresh="freezeBodyDuringTopRefresh"
          :morphing-item-id="morphingItemId"
          :morphing-height-lock-item-id="morphingHeightLockItemId"
          :morphing-item-height="morphingItemHeight"
          :morphing-preview-progress="feedItemPreviewProgress"
          @top-pull-start="emit('top-pull-start', $event)"
          @top-pull-move="emit('top-pull-move', $event)"
          @top-pull-end="emit('top-pull-end', $event)"
          @open-item="handleOpenItem"
        />
      </section>
      <section
        ref="recommendationsPaneRef"
        class="feed-pane feed-pane--scroll"
        :class="{ 'feed-pane--layout-active': recommendationsLayoutActive }"
        :style="recommendationsParkedStyle"
        :aria-hidden="!recommendationsActive"
        :inert="!recommendationsActive"
        @scroll.passive="(event) => handlePaneScroll('recommendations', event)"
      >
        <SubscriptionFeedView
          mode="recommendations"
          :active="recommendationsActive"
          preload
          :scroll-top="recommendationsScrollTop"
          :top-chrome-progress="topChromeProgress"
          :top-chrome-content-collapsed="topChromeContentCollapsed"
          :header-height="feedHeaderHeight"
          :freeze-body-during-top-refresh="freezeBodyDuringTopRefresh"
          :morphing-item-id="morphingItemId"
          :morphing-height-lock-item-id="morphingHeightLockItemId"
          :morphing-item-height="morphingItemHeight"
          :morphing-preview-progress="feedItemPreviewProgress"
          @top-pull-start="emit('top-pull-start', $event)"
          @top-pull-move="emit('top-pull-move', $event)"
          @top-pull-end="emit('top-pull-end', $event)"
          @open-item="handleOpenItem"
        />
      </section>
      <section class="feed-pane feed-pane--agent" :class="{ 'is-parked': !agentActive, 'feed-pane--layout-active': agentLayoutActive }" :style="agentParkedStyle" :aria-hidden="!agentActive" :inert="!agentActive">
        <AgentWorkspaceView v-if="workspaceMounted" :active="agentActive && conversationMode" />
        <AgentPlanView v-else-if="agentActive" />
      </section>
    </div>
  </div>
</template>

<style>
.app-content--feed:has(.feed-stage--assistant) { --app-content-top-offset: 0px; padding-bottom: 0; }
.feed-stage { height: 100%; }
.feed-track { height: 100%; grid-template-rows: minmax(0, 1fr); }
.feed-pane--scroll { height: 100%; min-height: 0; overflow-y: auto; overflow-x: hidden; overscroll-behavior-y: contain; -webkit-overflow-scrolling: touch; }
.feed-pane--agent { height: 100%; min-height: 0; overflow: hidden; padding: 0 !important; }
.app-main--feed:has(.feed-stage--assistant) > .app-header { box-shadow: none; }
</style>
