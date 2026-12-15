<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'

import { formatAPIError, isBackendUnavailableError, markBackendMaintenance } from '@/api/client'
import { type FeedItem, getFeedItem } from '@/api/feed'
import AppAlert from '@/components/AppAlert.vue'
import FeedItemTime from '@/components/FeedItemTime.vue'
import FluidLoader from '@/components/FluidLoader.vue'
import ReaderDetailActionBar from '@/components/ReaderDetailActionBar.vue'
import { useItemStateActions } from '@/composables/useItemStateActions'
import { useThemeState } from '@/composables/useThemeState'
import { useFeedListCacheStore } from '@/stores/feedListCache'
import { buildDetailDocument, detailItemBodyHTML } from '@/utils/readerContent'

const route = useRoute()
const { dark } = useThemeState()
const feedListCache = useFeedListCacheStore()
const item = ref<FeedItem | null>(null)
const offlineCached = ref(false)
const loading = ref(false)
const error = ref('')
const itemActions = useItemStateActions({
  item,
  setItem: (next) => {
    item.value = next
  },
})
const actionBusy = itemActions.busyKey
const actionError = itemActions.error

const itemID = computed(() => Number.parseInt(route.params.id?.toString() ?? '0', 10))
const detailSrcdoc = computed(() =>
  buildDetailDocument({
    body: detailItemBodyHTML(item.value),
    dark: dark.value,
  }),
)

async function loadItem() {
  if (!Number.isFinite(itemID.value) || itemID.value < 1) {
    error.value = '条目不存在。'
    item.value = null
    return
  }
  loading.value = true
  error.value = ''
  offlineCached.value = false
  try {
    item.value = await getFeedItem(itemID.value, { silentMaintenance: true })
  } catch (err) {
    const cached = feedListCache.findItemByID(itemID.value)
    if (cached) {
      item.value = cached
      offlineCached.value = true
      error.value = ''
    } else {
      if (isBackendUnavailableError(err)) {
        markBackendMaintenance()
      }
      item.value = null
      error.value = formatAPIError(err)
    }
  } finally {
    loading.value = false
  }
}

onMounted(loadItem)
watch(itemID, loadItem)
</script>

<template>
  <section class="item-detail-page">
    <section v-if="item" class="item-detail-page__surface">
      <div class="item-detail-page__meta">
        <span>{{ item.source_name || '未知来源' }}</span>
        <FeedItemTime :item="item" />
        <span v-if="offlineCached" class="feed-offline-badge">离线缓存</span>
      </div>
      <h1>{{ item.title }}</h1>
      <ReaderDetailActionBar
        :item="item"
        :busy-key="actionBusy"
        :floating="false"
        @toggle-read="itemActions.toggleRead"
        @toggle-favorite="itemActions.toggleFavorite"
        @toggle-hidden="itemActions.toggleHidden"
      />
      <AppAlert v-if="actionError" type="warning" show-icon :content="actionError" />
      <iframe class="item-detail-page__frame" title="条目正文" sandbox="allow-popups" :srcdoc="detailSrcdoc" />
    </section>
    <section v-else class="empty-surface">
      <FluidLoader v-if="loading" :size="68" />
      <template v-else>
        <div class="empty-surface__mark">读</div>
        <h2>未找到条目</h2>
        <p>{{ error || '请稍候。' }}</p>
      </template>
    </section>
  </section>
</template>
