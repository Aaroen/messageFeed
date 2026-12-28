import { computed } from 'vue'
import type { RouteLocationNormalizedLoaded } from 'vue-router'

const settingsSelectedKeyMap: Record<string, string> = {
  'settings-account': 'settings-account',
  'settings-profile': 'settings-account',
  'settings-security': 'settings-account',
  'settings-preferences': 'settings-preferences',
  'settings-notifications': 'settings-preferences',
  'settings-model': 'settings-model',
  'settings-keenable': 'settings-model',
  'settings-persona': 'settings-model',
  'settings-agent-policy': 'settings-model',
  'settings-usage': 'settings-model',
  'settings-overview': 'settings-overview',
  'settings-invites': 'settings-overview',
  'settings-users': 'settings-overview',
  'settings-runtime': 'settings-overview',
  'settings-tests': 'settings-overview',
}

export function useAppRouteState(route: RouteLocationNormalizedLoaded) {
  const selectedKeys = computed(() => {
    const name = route.name?.toString() ?? 'subscriptions'
    return [settingsSelectedKeyMap[name] ?? name]
  })
  const pageTitle = computed(() => route.meta.title?.toString() ?? '订阅')
  const isFeedRoute = computed(() =>
    ['subscriptions', 'recommendations', 'agent', 'agent-plans', 'agent-plan', 'agent-evidence-detail'].includes(
      route.name?.toString() ?? '',
    ),
  )
  const cornerButtonLabel = computed(() => '打开导航')

  return {
    selectedKeys,
    pageTitle,
    isFeedRoute,
    cornerButtonLabel,
  }
}
