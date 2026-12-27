<script setup lang="ts">
import ReaderSourceNotice from '@/components/ReaderSourceNotice.vue'
import WeChatRSSPanel from '@/components/WeChatRSSPanel.vue'
import XBrowserPanel from '@/components/XBrowserPanel.vue'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Search, Upload } from '@lucide/vue'

import { formatAPIError } from '@/api/client'
import {
  importCatalogSources,
  importOPMLSource,
  importURLSources,
  listSourceCatalog,
  listSources,
  fetchSource,
  listTimelineItems,
  updateSourceFetchInterval,
  updateSourceStatus,
  type ImportSourcesResult,
  type Source,
  type SourceCatalogEntry,
} from '@/api/feed'
import { useMotionTimings } from '@/composables/useMotionTimings'
import type { PageRefreshOptions } from '@/composables/usePageOutletState'
import { useRefreshLayoutFreeze } from '@/composables/useRefreshLayoutFreeze'
import { useRefreshNoticeSequence } from '@/composables/useRefreshNoticeSequence'
import { useRequestToken } from '@/composables/useRequestToken'
import { useTimedNotice } from '@/composables/useTimedNotice'
import { useFeedListCacheStore } from '@/stores/feedListCache'
import {
  formatSourceFetchErrors,
} from '@/utils/sourceFetchMessages'
import {
  buildSubscriptionRows,
  filterSubscriptionRows,
  formatFetchInterval,
  rowIntervalOptions,
  type SubscriptionSourceRow,
} from '@/utils/subscriptionSources'

const sourcesPageRef = ref<HTMLElement | null>(null)
const sources = ref<Source[]>([])
const catalog = ref<SourceCatalogEntry[]>([])
const knownCatalogUrls = ref<Set<string>>(new Set())
const catalogQuery = ref('')
const catalogFilter = ref<'all' | 'active' | 'inactive'>('all')
const urlInput = ref('')
const opmlFile = ref<File | null>(null)
const loading = ref(false)
const catalogLoading = ref(false)
const actionLoading = ref(false)
const pageRefreshing = ref(false)
const motionTimings = useMotionTimings()
const noticeRuntime = useTimedNotice<'running' | 'success' | 'warning'>({
  duration: motionTimings.noticeDuration,
})
const notice = noticeRuntime.notice
const showNotice = noticeRuntime.show
const clearNotice = noticeRuntime.clear
const refreshNoticeSequence = useRefreshNoticeSequence<'running' | 'success' | 'warning'>({
  show: (type, message) => showNotice(type, message),
})
const refreshLayoutFreeze = useRefreshLayoutFreeze({ targetRef: sourcesPageRef })
const feedListCache = useFeedListCacheStore()
let pageRefreshingToken = 0
let disposed = false
let knownTimelineItemIDs = new Set<number>()
const pageRequestToken = useRequestToken({ isActive: () => !disposed })
const importFetchConcurrency = 3
const timelineSnapshotLimit = 100
const pageBusy = computed(
  () =>
    loading.value ||
    catalogLoading.value ||
    actionLoading.value ||
    pageRefreshing.value ||
    refreshLayoutFreeze.active.value,
)

type ImportFetchSummary = {
  requestedCount: number
  successCount: number
  failureCount: number
  errors: Array<{ source_name?: string; message: string }>
}
type FetchNowResult = {
  success: boolean
  error?: string
}

const emit = defineEmits<{
  'open-source': [source: { id: number; name: string; kind: 'subscriptions' | 'recommendations' }]
}>()

const subscriptionRows = computed(() =>
  buildSubscriptionRows(catalog.value, sources.value, knownCatalogUrls.value),
)
const searchedSubscriptionRows = computed(() =>
  filterSubscriptionRows(subscriptionRows.value, catalogQuery.value),
)
const totalSubscriptionCount = computed(() => searchedSubscriptionRows.value.length)
const activeCatalogCount = computed(
  () => searchedSubscriptionRows.value.filter((row) => row.status === 'active').length,
)
const inactiveCatalogCount = computed(() => totalSubscriptionCount.value - activeCatalogCount.value)
const filteredCatalog = computed(() => {
  if (catalogFilter.value === 'active') {
    return searchedSubscriptionRows.value.filter((row) => row.status === 'active')
  }
  if (catalogFilter.value === 'inactive') {
    return searchedSubscriptionRows.value.filter((row) => row.status !== 'active')
  }
  return searchedSubscriptionRows.value
})

function nextPageRequestToken() {
  return pageRequestToken.next()
}

function invalidatePageRequests() {
  pageRequestToken.invalidate()
}

function pageRequestIsCurrent(token?: number) {
  return pageRequestToken.isCurrent(token)
}

function beginPageRefresh(token: number) {
  pageRefreshingToken = token
  pageRefreshing.value = true
}

function finishPageRefresh(token: number) {
  if (pageRefreshingToken !== token) {
    return
  }
  pageRefreshingToken = 0
  pageRefreshing.value = false
}

function invalidateSubscriptionFeedCaches(sourceIDs: number[] = []) {
  feedListCache.invalidate('subscriptions:subscriptions:0:0')
  for (const sourceID of sourceIDs) {
    if (sourceID > 0) {
      feedListCache.invalidate(`source:subscriptions:${sourceID}:0`)
    }
  }
}

function timelineItemIDSet(items: Array<{ id: number }>) {
  return new Set(items.map((item) => item.id).filter((id) => id > 0))
}

async function loadTimelineItemIDSnapshot(token: number) {
  const result = await listTimelineItems({
    limit: timelineSnapshotLimit,
    offset: 0,
    order: 'desc',
  })
  if (!pageRequestIsCurrent(token)) {
    return null
  }
  return timelineItemIDSet(result.items)
}

function sourceContentRefreshNotice(previousItemIDs: Set<number>, nextItemIDs: Set<number>) {
  let updatedCount = 0
  for (const id of nextItemIDs) {
    if (!previousItemIDs.has(id)) {
      updatedCount += 1
    }
  }

  return {
    type: 'success' as const,
    message: updatedCount > 0 ? `已更新 ${updatedCount} 条内容` : '暂无更新内容',
  }
}

function scrollPageContentToTop() {
  const root = sourcesPageRef.value?.closest('.app-content')
  if (root instanceof HTMLElement) {
    root.scrollTo({ top: 0, behavior: 'auto' })
  }
}

function releaseRefreshLayoutAfterSettled(release?: () => void) {
  release?.()
  scrollPageContentToTop()
  window.requestAnimationFrame(() => {
    scrollPageContentToTop()
    window.requestAnimationFrame(scrollPageContentToTop)
  })
}

async function loadSources(options: { silent?: boolean; notify?: boolean; token?: number } = {}) {
  if (!options.silent) {
    loading.value = true
  }
  try {
    const nextSources = await listSources()
    if (!pageRequestIsCurrent(options.token)) {
      return
    }
    sources.value = nextSources
  } catch (err) {
    if (pageRequestIsCurrent(options.token) && options.notify !== false) {
      showNotice('warning', `刷新失败：订阅源列表加载失败。详细原因：${formatAPIError(err)}`)
    }
    throw err
  } finally {
    if (pageRequestIsCurrent(options.token) && !options.silent) {
      loading.value = false
    }
  }
}

async function loadCatalog(
  options: { silent?: boolean; notify?: boolean; token?: number; failurePrefix?: string } = {},
) {
  if (!options.silent) {
    catalogLoading.value = true
  }
  try {
    const result = await listSourceCatalog({ q: catalogQuery.value || undefined, limit: 200, offset: 0 })
    if (!pageRequestIsCurrent(options.token)) {
      return
    }
    const nextKnownCatalogUrls = new Set(knownCatalogUrls.value)
    for (const entry of result.entries) {
      nextKnownCatalogUrls.add(entry.normalized_url)
    }
    knownCatalogUrls.value = nextKnownCatalogUrls
    catalog.value = result.entries
  } catch (err) {
    if (pageRequestIsCurrent(options.token) && options.notify !== false) {
      showNotice(
        'warning',
        `${options.failurePrefix ?? '刷新失败'}：推荐源目录加载失败。详细原因：${formatAPIError(err)}`,
      )
    }
    throw err
  } finally {
    if (pageRequestIsCurrent(options.token) && !options.silent) {
      catalogLoading.value = false
    }
  }
}

async function handleCatalogSearch() {
  if (pageBusy.value) {
    return
  }

  const token = nextPageRequestToken()
  try {
    await loadCatalog({ failurePrefix: '搜索失败', token })
  } catch {
    // loadCatalog has already surfaced the user-facing failure notice.
  }
}

async function refreshPage(options: PageRefreshOptions = {}) {
  if (pageBusy.value) {
    return
  }
  const token = nextPageRequestToken()
  beginPageRefresh(token)
  const sequencesRefreshNotice = Boolean(options.onRefreshReleased || options.onRefreshSettled)
  const shouldNotifyRefresh = sequencesRefreshNotice || !options.suppressStartNotice
  const previousTimelineItemIDs = new Set(knownTimelineItemIDs)
  let releaseRefreshLayoutFreeze: (() => void) | undefined
  if (sequencesRefreshNotice) {
    refreshNoticeSequence.begin()
  }
  if (options.onRefreshReleased) {
    options.onRefreshReleased(() => {
      refreshNoticeSequence.completeRefreshRelease()
    })
  }
  if (options.onRefreshSettled) {
    releaseRefreshLayoutFreeze = refreshLayoutFreeze.capture()
    options.onRefreshSettled(() => {
      if (!options.onRefreshReleased) {
        refreshNoticeSequence.completeRefreshRelease()
      }
      releaseRefreshLayoutAfterSettled(releaseRefreshLayoutFreeze)
    })
  }
  const query = catalogQuery.value.trim()
  try {
    if (!options.suppressStartNotice) {
      showNotice(
        'running',
        query ? `更新中：正在更新“${query}”的推荐源搜索结果` : '更新中：正在更新订阅管理数据',
      )
    }
    const [nextTimelineItemIDs] = await Promise.all([
      loadTimelineItemIDSnapshot(token),
      loadSources({ silent: true, notify: false, token }),
      loadCatalog({ silent: true, notify: false, token }),
    ])
    if (!pageRequestIsCurrent(token)) {
      return
    }
    if (nextTimelineItemIDs) {
      knownTimelineItemIDs = nextTimelineItemIDs
      const notice = sourceContentRefreshNotice(previousTimelineItemIDs, nextTimelineItemIDs)
      if (notice.message !== '暂无更新内容') {
        invalidateSubscriptionFeedCaches()
      }
      if (shouldNotifyRefresh) {
        refreshNoticeSequence.showAfterRefreshReleased(notice)
      }
    }
  } catch (err) {
    if (pageRequestIsCurrent(token)) {
      refreshNoticeSequence.showAfterRefreshReleased({
        type: 'warning',
        message: `刷新异常：订阅管理数据未完整更新。详细原因：${formatAPIError(err)}`,
      })
    }
  } finally {
    if (!pageRequestIsCurrent(token)) {
      if (sequencesRefreshNotice) {
        refreshNoticeSequence.cancel()
      }
      releaseRefreshLayoutFreeze?.()
      finishPageRefresh(token)
      return
    }
    finishPageRefresh(token)
  }
}

async function fetchImportedSources(importedSources: Source[], token: number): Promise<ImportFetchSummary> {
  const activeSources = importedSources.filter((source) => source.status === 'active')
  const summary: ImportFetchSummary = {
    requestedCount: activeSources.length,
    successCount: 0,
    failureCount: 0,
    errors: [],
  }
  if (!activeSources.length) {
    return summary
  }

  let cursor = 0
  const workerCount = Math.min(importFetchConcurrency, activeSources.length)
  await Promise.all(
    Array.from({ length: workerCount }, async () => {
      while (pageRequestIsCurrent(token) && cursor < activeSources.length) {
        const source = activeSources[cursor]
        cursor += 1
        try {
          await fetchSource(source.id)
          if (!pageRequestIsCurrent(token)) {
            return
          }
          summary.successCount += 1
        } catch (err) {
          if (!pageRequestIsCurrent(token)) {
            return
          }
          summary.failureCount += 1
          summary.errors.push({
            source_name: source.name,
            message: formatAPIError(err),
          })
        }
      }
    }),
  )
  return summary
}

function importNoticeType(result: ImportSourcesResult, fetchSummary: ImportFetchSummary) {
  return result.failure_count > 0 || fetchSummary.failureCount > 0 ? 'warning' : 'success'
}

function importNoticeMessage(prefix: string, result: ImportSourcesResult, fetchSummary: ImportFetchSummary) {
  const parts = [`${prefix} ${result.success_count} 个来源`]
  if (result.failure_count > 0) {
    const importErrors = result.errors.map((item) => ({
      source_name: item.reference,
      message: item.message,
    }))
    const reason = importErrors.length ? `。导入失败原因：${formatSourceFetchErrors(importErrors)}` : ''
    parts.push(`${result.failure_count} 个导入失败${reason}`)
  }
  if (fetchSummary.requestedCount > 0) {
    parts.push(`已抓取 ${fetchSummary.successCount} 个`)
  }
  if (fetchSummary.failureCount > 0) {
    const reason = fetchSummary.errors.length
      ? `。抓取失败原因：${formatSourceFetchErrors(fetchSummary.errors)}`
      : ''
    parts.push(`${fetchSummary.failureCount} 个抓取失败${reason}`)
  }
  return parts.join('，')
}

function importFailureDetail(result: ImportSourcesResult, fallbackName: string) {
  const details = result.errors
    .map((item) => {
      const name = item.reference?.trim() || fallbackName
      const message = item.message?.trim()
      return message ? `${name}：${message}` : name
    })
    .filter(Boolean)
    .slice(0, 3)
  if (!details.length) {
    return '服务未返回具体错误原因'
  }
  const overflow = result.errors.length > details.length ? `；另有 ${result.errors.length - details.length} 个失败来源` : ''
  return `${details.join('；')}${overflow}`
}

async function handleImportURLs() {
  if (pageBusy.value) {
    return
  }
  const urls = urlInput.value
    .split(/\r?\n/)
    .map((item) => item.trim())
    .filter(Boolean)
  if (!urls.length) {
    return
  }
  const token = nextPageRequestToken()
  actionLoading.value = true
  let importCompleted = false
  try {
    const result = await importURLSources(urls)
    if (!pageRequestIsCurrent(token)) {
      return
    }
    const fetchSummary = await fetchImportedSources(result.sources, token)
    if (!pageRequestIsCurrent(token)) {
      return
    }
    invalidateSubscriptionFeedCaches(result.sources.map((source) => source.id))
    importCompleted = true
    await Promise.all([
      loadSources({ silent: true, notify: false, token }),
      loadCatalog({ silent: true, notify: false, token }),
    ])
    if (!pageRequestIsCurrent(token)) {
      return
    }
    showNotice(importNoticeType(result, fetchSummary), importNoticeMessage('已导入', result, fetchSummary))
    urlInput.value = ''
  } catch (err) {
    if (pageRequestIsCurrent(token)) {
      showNotice(
        'warning',
        importCompleted
          ? `导入已完成，但订阅管理数据刷新失败。详细原因：${formatAPIError(err)}`
          : `导入失败：${formatAPIError(err)}`,
      )
    }
  } finally {
    if (pageRequestIsCurrent(token)) {
      actionLoading.value = false
    }
  }
}

async function handleImportOPML(event: Event) {
  if (pageBusy.value) {
    return
  }
  const input = event.target as HTMLInputElement
  const file = input.files?.[0] ?? null
  if (!file) {
    return
  }
  const token = nextPageRequestToken()
  opmlFile.value = file
  actionLoading.value = true
  let importCompleted = false
  try {
    const result = await importOPMLSource(file)
    if (!pageRequestIsCurrent(token)) {
      return
    }
    const fetchSummary = await fetchImportedSources(result.sources, token)
    if (!pageRequestIsCurrent(token)) {
      return
    }
    invalidateSubscriptionFeedCaches(result.sources.map((source) => source.id))
    importCompleted = true
    await Promise.all([
      loadSources({ silent: true, notify: false, token }),
      loadCatalog({ silent: true, notify: false, token }),
    ])
    if (!pageRequestIsCurrent(token)) {
      return
    }
    showNotice(importNoticeType(result, fetchSummary), importNoticeMessage('已从 OPML 导入', result, fetchSummary))
  } catch (err) {
    if (pageRequestIsCurrent(token)) {
      showNotice(
        'warning',
        importCompleted
          ? `导入已完成，但订阅管理数据刷新失败。详细原因：${formatAPIError(err)}`
          : `导入失败：${formatAPIError(err)}`,
      )
    }
  } finally {
    if (pageRequestIsCurrent(token)) {
      actionLoading.value = false
      input.value = ''
    }
  }
}

function catalogHealthLabel(status: SourceCatalogEntry['health_status']) {
  if (status === 'healthy') {
    return '健康'
  }
  if (status === 'degraded') {
    return '不稳定'
  }
  if (status === 'unreachable') {
    return '不可达'
  }
  return '未知'
}

function rowToggleLabel(row: SubscriptionSourceRow) {
  return row.status === 'active' ? '关闭' : '开启'
}

function openSubscriptionRow(row: SubscriptionSourceRow) {
  emit('open-source', {
    id: row.openID,
    name: row.name,
    kind: row.openKind,
  })
}

function rowFetchIntervalValue(row: SubscriptionSourceRow) {
  return String(row.fetchIntervalSeconds > 0 ? row.fetchIntervalSeconds : 3600)
}

async function handleFetchIntervalChange(row: SubscriptionSourceRow, event: Event) {
  const select = event.target as HTMLSelectElement
  const nextInterval = Number(select.value)
  if (!row.sourceID || !Number.isFinite(nextInterval) || nextInterval <= 0) {
    return
  }
  if (nextInterval === row.fetchIntervalSeconds) {
    return
  }
  if (pageBusy.value) {
    select.value = rowFetchIntervalValue(row)
    return
  }
  const token = nextPageRequestToken()
  actionLoading.value = true
  try {
    const updated = await updateSourceFetchInterval(row.sourceID, nextInterval)
    if (!pageRequestIsCurrent(token)) {
      return
    }
    await loadSources({ silent: true, notify: false, token })
    if (!pageRequestIsCurrent(token)) {
      return
    }
    showNotice('success', `「${updated.name || row.name}」抓取频率已更新为 ${formatFetchInterval(nextInterval)}`)
  } catch (err) {
    if (pageRequestIsCurrent(token)) {
      select.value = rowFetchIntervalValue(row)
      showNotice('warning', `抓取频率更新失败：${row.name}。详细原因：${formatAPIError(err)}`)
    }
  } finally {
    if (pageRequestIsCurrent(token)) {
      actionLoading.value = false
    }
  }
}

async function fetchNow(source: Source, token: number): Promise<FetchNowResult> {
  if (!pageRequestIsCurrent(token)) {
    return { success: false, error: '页面状态已更新，本次抓取已取消' }
  }
  showNotice('running', `抓取中：正在抓取 ${source.name} 的最新内容`)
  try {
    await fetchSource(source.id)
    return { success: true }
  } catch (err) {
    return { success: false, error: formatAPIError(err) }
  }
}

async function toggleSubscriptionRow(row: SubscriptionSourceRow) {
  if (pageBusy.value) {
    return
  }
  const token = nextPageRequestToken()
  actionLoading.value = true
  let sourceStatusUpdated = false
  try {
    const existing = row.source
    if (existing) {
      const nextStatus = existing.status === 'active' ? 'inactive' : 'active'
      const updated = await updateSourceStatus(existing.id, nextStatus)
      if (!pageRequestIsCurrent(token)) {
        return
      }
      sourceStatusUpdated = true
      let fetchResult: FetchNowResult = { success: true }
      if (updated.status === 'active') {
        fetchResult = await fetchNow(updated, token)
        if (!pageRequestIsCurrent(token)) {
          return
        }
      }
      invalidateSubscriptionFeedCaches([updated.id])
      const displayName = updated.name || row.name
      const noticeType = updated.status === 'active' && !fetchResult.success ? 'warning' : 'success'
      const noticeMessage =
        updated.status === 'active' && !fetchResult.success
          ? `${displayName} 已开启，但抓取失败。详细原因：${fetchResult.error || '服务未返回具体错误原因'}`
          : `${displayName} 已${updated.status === 'active' ? '开启并抓取最新内容' : '关闭'}`
      await Promise.all([
        loadSources({ silent: true, notify: false, token }),
        loadCatalog({ silent: true, notify: false, token }),
      ])
      if (!pageRequestIsCurrent(token)) {
        return
      }
      showNotice(noticeType, noticeMessage)
      return
    }

    if (row.isCustom || !row.entry) {
      throw new Error('订阅源信息缺失')
    }
    const entry = row.entry
    const result = await importCatalogSources([entry.id])
    if (!pageRequestIsCurrent(token)) {
      return
    }
    const imported = result.sources[0]
    if (!imported || result.success_count <= 0) {
      throw new Error(importFailureDetail(result, entry.name))
    }
    sourceStatusUpdated = true
    let fetchResult: FetchNowResult = { success: true }
    fetchResult = await fetchNow(imported, token)
    if (!pageRequestIsCurrent(token)) {
      return
    }
    invalidateSubscriptionFeedCaches(imported ? [imported.id] : [])
    const noticeType = !fetchResult.success ? 'warning' : 'success'
    const noticeMessage = !fetchResult.success
      ? `${entry.name} 已开启，但抓取失败。详细原因：${fetchResult.error || '服务未返回具体错误原因'}`
      : `${entry.name} 已开启并抓取最新内容`
    await Promise.all([
      loadSources({ silent: true, notify: false, token }),
      loadCatalog({ silent: true, notify: false, token }),
    ])
    if (!pageRequestIsCurrent(token)) {
      return
    }
    showNotice(noticeType, noticeMessage)
  } catch (err) {
    if (pageRequestIsCurrent(token)) {
      showNotice(
        'warning',
        sourceStatusUpdated
          ? `操作已完成，但订阅管理数据刷新失败。详细原因：${formatAPIError(err)}`
          : `操作失败：${row.name} 状态未更新。详细原因：${formatAPIError(err)}`,
      )
    }
  } finally {
    if (pageRequestIsCurrent(token)) {
      actionLoading.value = false
    }
  }
}

onMounted(() => {
  void refreshPage({ suppressStartNotice: true }).catch(() => undefined)
})

onUnmounted(() => {
  disposed = true
  invalidatePageRequests()
  finishPageRefresh(pageRefreshingToken)
  noticeRuntime.dispose()
  refreshLayoutFreeze.release()
  refreshNoticeSequence.cancel()
})

defineExpose({ refreshPage, clearNotice })
</script>

<template>
  <section ref="sourcesPageRef" class="sources-page" :style="refreshLayoutFreeze.style.value">
    <ReaderSourceNotice :notice="notice" />

    <div class="sources-integrations">
      <WeChatRSSPanel @subscribed="loadSources({ silent: true, notify: false })" @open-source="emit('open-source', $event)" />
      <XBrowserPanel
        :following-subscribed="sources.some((source) => source.normalized_url === 'https://x.com/home' && source.status === 'active')"
        @subscribed="loadSources({ silent: true, notify: false })"
        @open-source="emit('open-source', $event)"
      />
    </div>

    <section class="sources-panel sources-catalog-panel">
      <div class="sources-catalog-toolbar">
        <div class="settings-tabs" role="tablist" aria-label="订阅状态筛选" data-horizontal-scroll>
          <button type="button" class="settings-tab" :class="{ 'is-active': catalogFilter === 'all' }" @click="catalogFilter = 'all'">
            全部 ({{ totalSubscriptionCount }})
          </button>
          <button type="button" class="settings-tab" :class="{ 'is-active': catalogFilter === 'active' }" @click="catalogFilter = 'active'">
            已开启 ({{ activeCatalogCount }})
          </button>
          <button type="button" class="settings-tab" :class="{ 'is-active': catalogFilter === 'inactive' }" @click="catalogFilter = 'inactive'">
            未开启 ({{ inactiveCatalogCount }})
          </button>
        </div>
        <form class="sources-search-form" role="search" @submit.prevent="handleCatalogSearch">
          <input v-model="catalogQuery" class="sources-input" type="search" aria-label="搜索订阅源" placeholder="搜索订阅源名称、分类或地址" />
          <button class="sources-button" type="submit" :disabled="pageBusy">
            <Search />
            <span>搜索</span>
          </button>
        </form>
      </div>

      <div v-if="catalogLoading || loading || (pageRefreshing && !subscriptionRows.length)" class="sources-empty">加载中…</div>
      <div v-else-if="!filteredCatalog.length" class="sources-empty">没有符合条件的订阅源</div>
      <div v-else class="sources-list sources-list--divided">
        <div
          v-for="row in filteredCatalog"
          :key="row.key"
          class="source-row source-row--catalog"
        >
          <button class="source-row__open" type="button" @click="openSubscriptionRow(row)">
            <div class="source-row__head">
              <span class="source-row__title">{{ row.name }}</span>
              <span v-if="row.isCustom" class="source-badge source-badge--custom">自定义</span>
              <span v-if="row.category" class="source-badge">{{ row.category }}</span>
              <span class="source-health" :class="`is-${row.healthStatus || 'unknown'}`">
                <span class="source-health__dot" aria-hidden="true" />
                {{ catalogHealthLabel(row.healthStatus) }}
              </span>
            </div>
            <div class="source-row__meta">{{ row.feedUrl }}</div>
          </button>
          <div class="source-row__actions">
            <select
              v-if="row.canConfigureInterval"
              class="source-interval-select"
              :aria-label="`${row.name} 抓取频率`"
              :value="rowFetchIntervalValue(row)"
              :disabled="pageBusy"
              @change="handleFetchIntervalChange(row, $event)"
            >
              <option v-for="seconds in rowIntervalOptions(row)" :key="seconds" :value="String(seconds)">
                {{ formatFetchInterval(seconds) }}
              </option>
            </select>
            <span class="source-toggle-label">{{ row.status === 'active' ? '已开启' : '未开启' }}</span>
            <label class="settings-switch" :aria-label="`${rowToggleLabel(row)} ${row.name}`">
              <input
                type="checkbox"
                :checked="row.status === 'active'"
                :disabled="pageBusy"
                @change="toggleSubscriptionRow(row)"
              />
              <span />
            </label>
          </div>
        </div>
      </div>
    </section>

    <section class="sources-layout sources-layout--imports">
      <article class="sources-panel">
        <div class="sources-import-head">
          <h2>导入订阅文件</h2>
          <p class="sources-import-meta">支持标准 OPML / XML 订阅导出文件</p>
        </div>
        <label class="sources-button sources-button--file">
          <Upload />
          <span>导入 OPML</span>
          <input type="file" accept=".opml,.xml" hidden :disabled="pageBusy" @change="handleImportOPML" />
        </label>
      </article>

      <article class="sources-panel">
        <div class="sources-import-head">
          <h2>导入订阅地址</h2>
          <p class="sources-import-meta">每行粘贴一个 RSS / Atom 订阅链接</p>
        </div>
        <textarea v-model="urlInput" class="sources-textarea" rows="4" aria-label="订阅地址" placeholder="https://example.com/feed.xml"></textarea>
        <div class="sources-import-actions">
          <button class="sources-button sources-button--active" type="button" :disabled="pageBusy" @click="handleImportURLs">
            导入 URL
          </button>
        </div>
      </article>
    </section>
  </section>
</template>
