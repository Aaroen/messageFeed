import { getCurrentAuth } from '@/api/auth'
import {
  authSessionChannelName,
  clearClientSessionAndRedirect,
  type AuthSessionMessage,
} from '@/stores/sessionReset'

function isLoginPage() {
  return typeof window !== 'undefined' && window.location.pathname.startsWith('/auth/login')
}

export function installAuthSessionGuard() {
  if (typeof window === 'undefined') return () => {}

  let channel: BroadcastChannel | null = null
  if (typeof BroadcastChannel !== 'undefined') {
    channel = new BroadcastChannel(authSessionChannelName)
    channel.onmessage = (event: MessageEvent<AuthSessionMessage>) => {
      if (event.data?.type === 'logout') {
        clearClientSessionAndRedirect()
      }
    }
  }

  const handlePageShow = (event: PageTransitionEvent) => {
    if (!event.persisted || isLoginPage()) return
    void getCurrentAuth({ force: true, silent: true })
      .then((auth) => {
        if (!auth.authenticated) clearClientSessionAndRedirect()
      })
      .catch(() => {
        clearClientSessionAndRedirect()
      })
  }
  window.addEventListener('pageshow', handlePageShow)

  return () => {
    window.removeEventListener('pageshow', handlePageShow)
    channel?.close()
  }
}
