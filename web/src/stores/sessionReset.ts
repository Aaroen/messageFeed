import { useAssistantStore } from '@/stores/assistant'
import { useFeedInteractionStore } from '@/stores/feedInteraction'
import { useFeedListCacheStore } from '@/stores/feedListCache'
import { useLayoutChromeStore } from '@/stores/layoutChrome'

export const authSessionChannelName = 'mf:auth:session'
export const readerSessionStorageKey = 'messagefeed-reader-session-v1'

// 主题偏好 messagefeed-theme 保留，其余均为用户维度数据。
export const userScopedLocalStorageKeys = [
  'mf-feed-list-cache-v1',
  'mf-assistant-selected-model',
  'mf-assistant-web-search-mode',
  'messagefeed-feed-view-mode',
  'messagefeed-source-preload',
] as const

export type AuthSessionMessage = { type: 'logout' }

export function resetAllUserStores() {
  useFeedListCacheStore().$reset()
  useFeedInteractionStore().$reset()
  useAssistantStore().reset()
  useLayoutChromeStore().resetHeaders()
}

export function clearUserScopedStorage() {
  if (typeof sessionStorage !== 'undefined') {
    try {
      sessionStorage.removeItem(readerSessionStorageKey)
    } catch {
      // 忽略隐私模式或存储权限异常。
    }
  }
  if (typeof localStorage !== 'undefined') {
    for (const key of userScopedLocalStorageKeys) {
      try {
        localStorage.removeItem(key)
      } catch {
        // 忽略隐私模式或存储权限异常。
      }
    }
  }
}

export function resetClientSessionState() {
  resetAllUserStores()
  clearUserScopedStorage()
}

export function broadcastAuthSessionMessage(message: AuthSessionMessage) {
  if (typeof BroadcastChannel === 'undefined') return
  const channel = new BroadcastChannel(authSessionChannelName)
  channel.postMessage(message)
  channel.close()
}

export function redirectToLogin() {
  if (typeof window === 'undefined') return
  window.location.replace('/auth/login')
}

export function clearClientSessionAndRedirect() {
  resetClientSessionState()
  redirectToLogin()
}

export function completeClientLogout() {
  resetClientSessionState()
  broadcastAuthSessionMessage({ type: 'logout' })
  redirectToLogin()
}
