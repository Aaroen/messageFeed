import type { Component } from 'vue'
import { Activity, BookOpen, History, LayoutDashboard, SlidersHorizontal, Sparkles, Star, User, UserRound } from '@lucide/vue'

export type AppManagementItem = {
  key: string
  label: string
  path: string
  icon: Component
  ownerOnly?: boolean
}

export type AppFeedTab = {
  key: string
  label: string
  path: string
}

export function useAppNavigationConfig() {
  const managementItems: AppManagementItem[] = [
    { key: 'sources', label: '订阅管理', path: '/sources', icon: BookOpen },
    { key: 'favorites', label: '收藏', path: '/favorites', icon: Star },
    { key: 'history', label: '阅读历史', path: '/history', icon: History },
    { key: 'settings-account', label: '账户与安全', path: '/settings/account', icon: User },
    { key: 'settings-preferences', label: '阅读与通知', path: '/settings/preferences', icon: SlidersHorizontal },
    { key: 'settings-model', label: '模型与 Agent', path: '/settings/model', icon: Sparkles },
    { key: 'settings-persona', label: '人设与记忆', path: '/settings/persona', icon: UserRound },
    { key: 'settings-usage', label: '用量与上下文', path: '/settings/usage', icon: Activity },
    { key: 'settings-overview', label: '系统管理', path: '/settings/overview', icon: LayoutDashboard, ownerOnly: true },
  ]
  const feedTabs: AppFeedTab[] = [
    { key: 'subscriptions', label: '订阅', path: '/subscriptions' },
    { key: 'recommendations', label: '推荐', path: '/recommendations' },
    { key: 'agent', label: '助理', path: '/agent' },
  ]

  return {
    managementItems,
    feedTabs,
  }
}
