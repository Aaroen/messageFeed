import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { FeedItem } from '@/api/feed'
import { readerSourceForItem } from '@/composables/useReaderSession'
import { resolveSourceTitleProgressState, useReaderStackState } from '@/composables/useReaderStackState'

const readerStackItem: FeedItem = {
  id: 7,
  source_id: 3,
  subscription_id: 3,
  source_kind: 'subscriptions',
  source_name: '测试来源',
  title: '测试条目',
  url: 'https://example.com/item',
  summary: '摘要',
  fetched_at: '2024-01-01T00:00:00Z',
  is_read: false,
  is_favorite: false,
  is_hidden: false,
}

const swipeMetrics = { startX: 350, width: 390 }

function dragMetrics(currentX: number) {
  return { ...swipeMetrics, currentX }
}

function openDetailPage(stack: ReturnType<typeof useReaderStackState>) {
  stack.openItemReaderWithTransition(readerStackItem, 'subscriptions', {
    openedFromSourceReader: false,
    originRect: null,
    detailEntryDelay: 0,
    headerSwapDelay: 0,
  })
  stack.beginReaderBackSwipeCandidateState('detail')
}

function actionHandlers(stack: ReturnType<typeof useReaderStackState>) {
  return {
    restoreItemExpansion: () => stack.restoreItemReaderExpansionWithDelay(0),
    restoreDetailFromSourceSwipe: () => stack.restoreDetailFromSourceSwipeWithDelay(0),
    restoreParkedSource: () => stack.restoreParkedSourceReaderWithDelay(0),
    completeDetailToSource: () => stack.completeDetailToSourceReaderWithDelay(0),
    collapseDetail: () => stack.collapseItemReaderWithDelay(0),
    restoreDetailFromParkedSource: () => stack.restoreDetailFromParkedSourceWithDelay(0),
    dismissSourceReader: () => stack.dismissSourceReaderWithDelay(0, swipeMetrics.width),
    returnPage: () => undefined,
    reset: () => stack.resetReaderBackSwipeDragState(),
  }
}

beforeEach(() => {
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('useReaderStackState 详情页左滑预览订阅源', () => {
  it('反拉跨过起点后保持 source 意图，取消时恢复详情并关闭未提交的订阅源', () => {
    const stack = useReaderStackState()
    openDetailPage(stack)

    const beginAction = stack.beginReaderBackSwipeDragState(-60)
    expect(beginAction.type).toBe('detail-source')

    const lockedUpdate = stack.updateReaderBackSwipeDragState(-60, dragMetrics(290))
    expect(lockedUpdate.intentAction).toBeNull()
    expect(stack.detailSourceExitProgress.value).toBeCloseTo(60 / 220)

    stack.updateReaderBackSwipeDragState(-20, dragMetrics(330))
    expect(stack.detailSourceExitProgress.value).toBeCloseTo(20 / 220)

    stack.updateReaderBackSwipeDragState(40, dragMetrics(390))
    expect(stack.detailSourceExitProgress.value).toBe(0)
    expect(stack.sourceReaderVisible.value).toBe(false)

    const finish = stack.readerBackSwipeFinishResult(40, 108, 0, 0.4)
    expect(finish.committed).toBe(false)
    expect(finish.action).toBe('restore-detail-from-source-swipe')
    expect(stack.readerBackSwipeFinishResult(-160, 108, 0, -0.3).action).toBe(
      'complete-detail-to-source',
    )

    stack.applyReaderBackSwipeAction(finish.action, actionHandlers(stack))
    vi.advanceTimersByTime(400)

    expect(stack.sourceReaderVisible.value).toBe(false)
    expect(stack.detailSourceExitProgress.value).toBe(0)
    expect(stack.detailReaderOpen.value).toBe(true)
  })
})

describe('useReaderStackState 详情页右滑缩回', () => {
  it('反拉跨过起点后保持 back 意图，取消时恢复详情展开', () => {
    const stack = useReaderStackState()
    openDetailPage(stack)

    const beginAction = stack.beginReaderBackSwipeDragState(60)
    if (beginAction.type !== 'right-swipe') {
      throw new Error(`右滑应锁定 right-swipe 意图，实际为 ${beginAction.type}`)
    }
    expect(beginAction.intent).toBe('back')

    stack.updateReaderBackSwipeDragState(60, dragMetrics(410))
    expect(stack.detailBackExitProgress.value).toBeCloseTo(60 / 220)

    stack.updateReaderBackSwipeDragState(-30, dragMetrics(320))
    expect(stack.detailBackExitProgress.value).toBe(0)
    expect(stack.detailSourceExitProgress.value).toBe(0)

    const finish = stack.readerBackSwipeFinishResult(-30, 108, 0, -0.4)
    expect(finish.committed).toBe(false)
    expect(finish.action).toBe('restore-item-expansion')
    expect(stack.readerBackSwipeFinishResult(160, 108, 0, 0).action).toBe('collapse-detail')
  })

  it('松手瞬间反向回甩强制取消提交', () => {
    const stack = useReaderStackState()
    openDetailPage(stack)

    stack.beginReaderBackSwipeDragState(140)
    stack.updateReaderBackSwipeDragState(140, dragMetrics(490))
    expect(stack.detailBackExitProgress.value).toBeCloseTo(140 / 220)
    expect(stack.readerBackSwipeFinishResult(140, 108, 0, 0).committed).toBe(true)
    expect(stack.readerBackSwipeFinishResult(140, 108, 0, -0.5).committed).toBe(false)
  })

  it('正向轻甩在未过拖拽阈值时也能提交', () => {
    const stack = useReaderStackState()
    openDetailPage(stack)

    stack.beginReaderBackSwipeDragState(20)
    expect(stack.readerBackSwipeFinishResult(20, 108, 0, 0).committed).toBe(false)
    expect(stack.readerBackSwipeFinishResult(20, 108, 0, 0.3).committed).toBe(true)
  })
})

describe('useReaderStackState 订阅源页右滑返回', () => {
  it('有挂起详情时实时跟手退回原详情，绝不进入 blocked', () => {
    const stack = useReaderStackState()
    stack.openItemReaderWithTransition(readerStackItem, 'subscriptions', {
      openedFromSourceReader: false,
      originRect: null,
      detailEntryDelay: 0,
      headerSwapDelay: 0,
    })
    stack.openSourceReaderState(readerSourceForItem(readerStackItem, 'subscriptions')!, {
      visible: true,
    })
    stack.completeDetailToSourceReaderWithDelay(0)
    vi.advanceTimersByTime(100)
    expect(stack.hasDetailParkedBehindSource()).toBe(true)

    stack.beginReaderBackSwipeCandidateState('source')
    const beginAction = stack.beginReaderBackSwipeDragState(50)
    expect(beginAction.type).toBe('source-return')

    stack.updateReaderBackSwipeDragState(50, dragMetrics(400))
    expect(stack.sourceReaderBlockedBackSwipeActive.value).toBe(false)
    expect(stack.detailSourceExitProgress.value).toBeCloseTo(1 - 50 / 220)
    expect(stack.readerBackSwipeFinishResult(50, 108, 0, 0).isBlocked).toBe(false)
    expect(stack.readerBackSwipeFinishResult(160, 108, 0, 0).action).toBe(
      'restore-detail-from-parked-source',
    )
  })

  it('无挂起详情时实时跟手平移订阅源浮层，提交后滑出并关闭订阅源', () => {
    const stack = useReaderStackState()
    stack.openSourceReaderState({ id: 3, name: '测试来源', kind: 'subscriptions' }, { visible: true })
    expect(stack.detailReaderOpen.value).toBe(false)

    stack.beginReaderBackSwipeCandidateState('source')
    const beginAction = stack.beginReaderBackSwipeDragState(50)
    if (beginAction.type !== 'right-swipe') {
      throw new Error(`订阅源右滑应锁定 right-swipe 意图，实际为 ${beginAction.type}`)
    }
    expect(beginAction.intent).toBe('back')

    stack.updateReaderBackSwipeDragState(50, dragMetrics(400))
    expect(stack.sourceReaderBlockedBackSwipeActive.value).toBe(false)
    expect(stack.sourceReaderOffset.value).toBe(50)
    expect(stack.sourceReaderDismissProgress.value).toBeCloseTo(50 / 390)

    const cancel = stack.readerBackSwipeFinishResult(50, 108, 0, 0)
    expect(cancel.isBlocked).toBe(false)
    expect(cancel.committed).toBe(false)
    expect(cancel.action).toBe('reset')

    const commit = stack.readerBackSwipeFinishResult(160, 108, 0, 0.3)
    expect(commit.committed).toBe(true)
    expect(commit.action).toBe('dismiss-source-reader')

    const afterFinish = vi.fn()
    const handlers = actionHandlers(stack)
    stack.applyReaderBackSwipeAction(commit.action, {
      ...handlers,
      dismissSourceReader: () => stack.dismissSourceReaderWithDelay(340, 390, afterFinish),
    })
    vi.advanceTimersByTime(100)
    expect(stack.sourceReaderOffset.value).toBe(390)
    expect(stack.sourceReaderDismissProgress.value).toBe(1)

    vi.advanceTimersByTime(400)
    expect(afterFinish).toHaveBeenCalledTimes(1)
    expect(stack.sourceReaderVisible.value).toBe(false)
    expect(stack.sourceReaderOffset.value).toBe(0)
  })
})

describe('resolveSourceTitleProgressState', () => {
  it('keeps source title fully visible when detail/source transition is inactive', () => {
    expect(
      resolveSourceTitleProgressState({
        detailReaderOpen: false,
        sourceReaderVisible: true,
        detailCommittedListReturn: false,
        detailRestoringFromSourceReader: false,
        sourceNameMorphProgress: 0.2,
      }),
    ).toBe(1)
  })

  it('uses raw morph progress during normal source title morphing', () => {
    expect(
      resolveSourceTitleProgressState({
        detailReaderOpen: true,
        sourceReaderVisible: true,
        detailCommittedListReturn: false,
        detailRestoringFromSourceReader: false,
        sourceNameMorphProgress: 0.42,
      }),
    ).toBe(0.42)
  })

  it('delays title reveal while restoring detail from source reader', () => {
    expect(
      resolveSourceTitleProgressState({
        detailReaderOpen: true,
        sourceReaderVisible: true,
        detailCommittedListReturn: false,
        detailRestoringFromSourceReader: true,
        sourceNameMorphProgress: 0.74,
      }),
    ).toBe(0)
    expect(
      resolveSourceTitleProgressState({
        detailReaderOpen: true,
        sourceReaderVisible: true,
        detailCommittedListReturn: false,
        detailRestoringFromSourceReader: true,
        sourceNameMorphProgress: 0.87,
      }),
    ).toBeCloseTo(0.5)
    expect(
      resolveSourceTitleProgressState({
        detailReaderOpen: true,
        sourceReaderVisible: true,
        detailCommittedListReturn: false,
        detailRestoringFromSourceReader: true,
        sourceNameMorphProgress: 1,
      }),
    ).toBe(1)
  })
})
