import { describe, expect, it } from 'vitest'
import { ref } from 'vue'

import type { FeedItem } from '@/api/feed'
import { useReaderDetailTopBarState } from '@/composables/useReaderDetailTopBarState'

function makeItem(title = '文章标题'): FeedItem {
  return {
    id: 7,
    source_id: 3,
    source_name: '测试来源',
    title,
    url: 'https://example.com/item',
    fetched_at: '2026-01-01T00:00:00Z',
    is_read: false,
    is_favorite: false,
    is_hidden: false,
  }
}

describe('useReaderDetailTopBarState', () => {
  it('详情顶栏标题在滚动超过阈值后才显示', () => {
    const state = useReaderDetailTopBarState({
      item: ref(makeItem()),
      chromeVisible: ref(true),
    })

    expect(state.titleVisible.value).toBe(false)
    state.syncScrollTop(20)
    expect(state.titleVisible.value).toBe(false)
    state.syncScrollTop(37)
    expect(state.titleVisible.value).toBe(true)
    state.syncScrollTop(0)
    expect(state.titleVisible.value).toBe(false)
  })

  it('覆层顶栏隐藏或条目缺少标题时不显示标题胶囊', () => {
    const item = ref<FeedItem | null>(makeItem())
    const chromeVisible = ref(true)
    const state = useReaderDetailTopBarState({ item, chromeVisible })

    state.syncScrollTop(400)
    expect(state.titleVisible.value).toBe(true)

    chromeVisible.value = false
    expect(state.titleVisible.value).toBe(false)

    chromeVisible.value = true
    item.value = makeItem('')
    expect(state.titleVisible.value).toBe(false)

    item.value = null
    expect(state.titleVisible.value).toBe(false)
  })

  it('异常滚动值归零以避免标题胶囊闪烁', () => {
    const state = useReaderDetailTopBarState({
      item: ref(makeItem()),
      chromeVisible: ref(true),
    })

    state.syncScrollTop(Number.NaN)
    expect(state.titleVisible.value).toBe(false)
    state.syncScrollTop(-120)
    expect(state.titleVisible.value).toBe(false)
    state.syncScrollTop(Number.POSITIVE_INFINITY)
    expect(state.titleVisible.value).toBe(false)
  })
})
