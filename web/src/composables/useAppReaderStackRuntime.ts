import { watch } from 'vue'

import { useAppReaderSourceSubscription } from '@/composables/useAppReaderSourceSubscription'
import { useItemStateActions } from '@/composables/useItemStateActions'
import { useReaderStackState } from '@/composables/useReaderStackState'
import { useFeedListCacheStore } from '@/stores/feedListCache'

export function useAppReaderStackRuntime() {
  const readerStackState = useReaderStackState()
  const feedListCache = useFeedListCacheStore()
  function invalidateSubscriptionFeedCaches(sourceID: number) {
    feedListCache.invalidate('subscriptions:subscriptions:0:0')
    if (sourceID > 0) {
      feedListCache.invalidate(`source:subscriptions:${sourceID}:0`)
    }
  }

  const sourceSubscriptionControls = useAppReaderSourceSubscription({
    readerSource: readerStackState.readerSource,
    sourceCatalogEntry: readerStackState.sourceCatalogEntry,
    sourceSubscription: readerStackState.sourceSubscription,
    sourceSubscriptionLoading: readerStackState.sourceSubscriptionLoading,
    sourceNotice: readerStackState.sourceNotice,
    setSourceCatalogEntry: readerStackState.setSourceCatalogEntryState,
    setSourceSubscription: readerStackState.setSourceSubscriptionState,
    setSourceSubscriptionLoading: readerStackState.setSourceSubscriptionLoadingState,
    setSourceNotice: readerStackState.setSourceNoticeState,
    canShowNotice: () =>
      readerStackState.sourceReaderVisible.value && !readerStackState.sourceReaderUnderDetail.value,
    onSubscriptionContentChanged: invalidateSubscriptionFeedCaches,
  })

  const detailItemActions = useItemStateActions({
    item: readerStackState.detailItem,
    setItem: readerStackState.setDetailItemState,
  })

  watch(
    () => readerStackState.sourceReaderVisible.value && !readerStackState.sourceReaderUnderDetail.value,
    (sourceInteractive) => {
      if (!sourceInteractive) {
        readerStackState.setSourceNoticeState(null)
      }
    },
  )

  return {
    ...readerStackState,
    ...sourceSubscriptionControls,
    detailActionBusy: detailItemActions.busyKey,
    detailActionError: detailItemActions.error,
    toggleDetailRead: detailItemActions.toggleRead,
    toggleDetailFavorite: detailItemActions.toggleFavorite,
    toggleDetailHidden: detailItemActions.toggleHidden,
  }
}

export type AppReaderStackRuntime = ReturnType<typeof useAppReaderStackRuntime>
