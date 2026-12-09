import type { Component } from 'vue'
import { BookOpen, Code2, LayoutDashboard, FlaskConical, History, IdCard, Link, Lock, MessageSquare, Settings, Star, HardDrive, User, Users } from '@lucide/vue'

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
    { key: 'settings-account', label: '账户', path: '/settings/account', icon: User },
    { key: 'settings-profile', label: '资料', path: '/settings/profile', icon: IdCard },
    { key: 'settings-security', label: '安全', path: '/settings/security', icon: Lock },
    { key: 'settings-notifications', label: '即时通知', path: '/settings/notifications', icon: MessageSquare },
    { key: 'settings-preferences', label: '偏好', path: '/settings/preferences', icon: Settings },
    { key: 'settings-model', label: '模型配置', path: '/settings/model', icon: Code2 },
    { key: 'settings-overview', label: '系统概览', path: '/settings/overview', icon: LayoutDashboard, ownerOnly: true },
    { key: 'settings-invites', label: '邀请码', path: '/settings/invites', icon: Link, ownerOnly: true },
    { key: 'settings-users', label: '用户管理', path: '/settings/users', icon: Users, ownerOnly: true },
    { key: 'settings-runtime', label: '运行配置', path: '/settings/runtime', icon: HardDrive, ownerOnly: true },
    { key: 'settings-tests', label: '连通性测试', path: '/settings/tests', icon: FlaskConical, ownerOnly: true },
    { key: 'settings-context', label: '上下文', path: '/settings/context', icon: Code2, ownerOnly: true },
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
