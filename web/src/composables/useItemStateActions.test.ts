import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, ref } from 'vue'

import type { FeedItem } from '@/api/feed'
import { useItemStateActions } from '@/composables/useItemStateActions'
import { useFeedListCacheStore } from '@/stores/feedListCache'

const api = vi.hoisted(() => ({
  setItemRead: vi.fn(),
  setItemFavorite: vi.fn(),
  setItemHidden: vi.fn(),
}))

vi.mock('@/api/feed', () => ({
  setItemRead: api.setItemRead,
  setItemFavorite: api.setItemFavorite,
  setItemHidden: api.setItemHidden,
}))

function makeItem(id = 7, extra: Partial<FeedItem> = {}): FeedItem {
  return {
    id,
    source_id: 3,
    source_name: '测试来源',
    title: '测试条目',
    url: 'https://example.com/item',
    fetched_at: '2026-01-01T00:00:00Z',
    is_read: false,
    is_favorite: false,
    is_hidden: false,
    ...extra,
  }
}

function mountActions() {
  const item = ref<FeedItem | null>(makeItem())
  const actions = useItemStateActions({
    item,
    setItem: (next) => {
      item.value = next
    },
  })
  return { item, actions }
}

beforeEach(() => {
  setActivePinia(createPinia())
  Object.values(api).forEach((fn) => fn.mockReset())
})

describe('useItemStateActions', () => {
  it('更新详情条目的已读状态并同步列表缓存', async () => {
    const cache = useFeedListCacheStore()
    cache.set('subscriptions:all', {
      items: [makeItem(), makeItem(9)],
      total: 2,
      nextOffset: 2,
      reachedEnd: true,
      lastUpdatedAt: '10:00:00',
      cachedAt: 1,
    })
    api.setItemRead.mockResolvedValue({ is_read: true })

    const { item, actions } = mountActions()
    await actions.toggleRead()

    expect(api.setItemRead).toHaveBeenCalledWith(7, true)
    expect(item.value?.is_read).toBe(true)
    expect(cache.findItemByID(7)?.is_read).toBe(true)
    expect(cache.findItemByID(9)?.is_read).toBe(false)
    expect(actions.busyKey.value).toBe('')
  })

  it('收藏与隐藏切换使用后端返回的状态并跳过重复点击', async () => {
    const { item, actions } = mountActions()
    api.setItemFavorite.mockResolvedValue({ is_favorite: true })
    api.setItemHidden.mockResolvedValue({ is_hidden: true })

    const favorite = actions.toggleFavorite()
    const duplicated = actions.toggleHidden()
    await Promise.all([favorite, duplicated])

    expect(api.setItemFavorite).toHaveBeenCalledTimes(1)
    expect(api.setItemHidden).not.toHaveBeenCalled()
    expect(item.value?.is_favorite).toBe(true)

    await actions.toggleHidden()
    expect(api.setItemHidden).toHaveBeenCalledWith(7, true)
    expect(item.value?.is_hidden).toBe(true)
  })

  it('状态更新失败时保留条目状态并记录错误', async () => {
    const { item, actions } = mountActions()
    api.setItemRead.mockRejectedValue(new Error('boom'))

    await actions.toggleRead()

    expect(item.value?.is_read).toBe(false)
    expect(actions.error.value.startsWith('状态更新失败：')).toBe(true)
    expect(actions.busyKey.value).toBe('')
  })

  it('切换条目时清空上一次的错误与忙碌状态', async () => {
    const { item, actions } = mountActions()
    api.setItemRead.mockRejectedValue(new Error('boom'))
    await actions.toggleRead()
    expect(actions.error.value).not.toBe('')

    item.value = makeItem(11)
    await nextTick()

    expect(actions.error.value).toBe('')
    expect(actions.busyKey.value).toBe('')
  })
})
