import { ref, watch } from 'vue'

import { formatAPIError } from '@/api/client'
import {
  type FeedItem,
  setItemFavorite,
  setItemHidden,
  setItemRead,
} from '@/api/feed'
import { useFeedListCacheStore } from '@/stores/feedListCache'

export type ItemStateKey = 'read' | 'favorite' | 'hidden'

type ReadableRef<T> = {
  readonly value: T
}

type ItemStateActionsOptions = {
  item: ReadableRef<FeedItem | null>
  setItem: (item: FeedItem) => void
}

export function useItemStateActions(options: ItemStateActionsOptions) {
  const feedListCache = useFeedListCacheStore()
  const busyKey = ref<ItemStateKey | ''>('')
  const error = ref('')

  watch(
    () => options.item.value?.id,
    () => {
      busyKey.value = ''
      error.value = ''
    },
  )

  function commit(item: FeedItem) {
    options.setItem(item)
    feedListCache.updateItem(item)
  }

  async function run(key: ItemStateKey, apply: (current: FeedItem) => Promise<FeedItem>) {
    const current = options.item.value
    if (!current || busyKey.value) {
      return
    }
    busyKey.value = key
    error.value = ''
    try {
      commit(await apply(current))
    } catch (err) {
      error.value = `状态更新失败：${formatAPIError(err)}`
    } finally {
      busyKey.value = ''
    }
  }

  function toggleRead() {
    return run('read', async (current) => {
      const state = await setItemRead(current.id, !current.is_read)
      return { ...current, is_read: state.is_read }
    })
  }

  function toggleFavorite() {
    return run('favorite', async (current) => {
      const state = await setItemFavorite(current.id, !current.is_favorite)
      return { ...current, is_favorite: state.is_favorite }
    })
  }

  function toggleHidden() {
    return run('hidden', async (current) => {
      const state = await setItemHidden(current.id, !current.is_hidden)
      return { ...current, is_hidden: state.is_hidden }
    })
  }

  return {
    busyKey,
    error,
    toggleRead,
    toggleFavorite,
    toggleHidden,
  }
}
