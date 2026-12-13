<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch, type StyleValue } from 'vue'
import { useRoute } from 'vue-router'

import type { FeedItem } from '@/api/feed'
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
const subscriptionsActive = computed(() => props.activeKey === 'subscriptions' && readerClosed.value)
const recommendationsActive = computed(() => props.activeKey === 'recommendations' && readerClosed.value)
const agentActive = computed(() => props.activeKey === 'agent' && readerClosed.value)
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

function handleOpenItem(item: FeedItem, sourceKind: FeedSourceKind, originRect?: DOMRect) {
  emit('open-item', item, sourceKind, originRect)
}
</script>

<template>
  <div class="feed-stage" :class="{ 'feed-stage--assistant': conversationMode }">
    <div class="feed-track" :style="feedTrackStyle">
      <section class="feed-pane" :aria-hidden="!subscriptionsActive" :inert="!subscriptionsActive">
        <SubscriptionFeedView
          mode="subscriptions"
          :active="subscriptionsActive"
          preload
          :scroll-top="feedScrollTop"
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
      <section class="feed-pane" :aria-hidden="!recommendationsActive" :inert="!recommendationsActive">
        <SubscriptionFeedView
          mode="recommendations"
          :active="recommendationsActive"
          preload
          :scroll-top="feedScrollTop"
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
      <section class="feed-pane feed-pane--agent" :class="{ 'is-parked': !agentActive }" :aria-hidden="!agentActive" :inert="!agentActive">
        <AgentWorkspaceView v-if="workspaceMounted" :active="agentActive && conversationMode" />
        <AgentPlanView v-else-if="agentActive" />
      </section>
    </div>
  </div>
</template>

<style>
.app-content--feed:has(.feed-stage--assistant) { --app-content-top-offset: 0px; padding-bottom: 0; }
.feed-stage--assistant { height: 100%; }
.feed-stage--assistant .feed-track { height: 100%; grid-template-rows: minmax(0, 1fr); }
.feed-stage--assistant .feed-pane { height: 100%; min-height: 0; overflow: hidden; }
.feed-stage--assistant .feed-pane--agent { padding-inline: 0; }
.feed-stage:not(:has(.feed-track[style*='transition'])) .feed-pane--agent.is-parked { display: none; }
.app-main--feed:has(.feed-stage--assistant) > .app-header { box-shadow: none; }

@media (max-width: 799px) {
  .app-main--feed .feed-stage:not(:has(.feed-track[style*='translate3d'])),
  .app-main--agent-mobile .feed-stage:not(:has(.feed-track[style*='translate3d'])),
  .app-main--agent-mobile .feed-stage--assistant:not(:has(.feed-track[style*='translate3d'])) { height: auto !important; width: 100% !important; margin: 0 !important; overflow: visible !important; transform: none !important; will-change: auto !important; }
  .app-main--feed .feed-stage:not(:has(.feed-track[style*='translate3d'])) .feed-track,
  .app-main--agent-mobile .feed-stage--assistant:not(:has(.feed-track[style*='translate3d'])) .feed-track { display: block !important; height: auto !important; transform: none !important; will-change: auto !important; }
  .app-main--feed .feed-stage:not(:has(.feed-track[style*='translate3d'])) .feed-pane[aria-hidden='true'],
  .app-main--agent-mobile .feed-stage--assistant:not(:has(.feed-track[style*='translate3d'])) .feed-pane:not(.feed-pane--agent) { display: none !important; }
  .app-main--agent-mobile .feed-stage--assistant:not(:has(.feed-track[style*='translate3d'])) .feed-pane--agent { height: auto !important; min-height: 0; overflow: visible !important; padding: 0 !important; }
}
</style>
