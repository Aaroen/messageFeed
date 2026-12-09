import type { AdminUser } from '@/api/auth'

export function yesNo(value: boolean | undefined) {
  return value ? '是' : '否'
}

export function statusLabel(value: boolean) {
  return value ? '正常' : '待配置'
}

export function protocolModeLabel(value: string) {
  if (value === 'responses') return 'Responses 优先'
  if (value === 'chat_completions') return 'Chat Completions 优先'
  return '自动'
}

export function formatRatio(value: number | undefined) {
  if (typeof value !== 'number' || Number.isNaN(value)) return '0.00%'
  return `${(value * 100).toFixed(2)}%`
}

export function formatTime(value: string | undefined) {
  if (!value) return '尚未检查'
  return new Date(value).toLocaleString('zh-CN', { hour12: false })
}

export function userStatusLabel(status: string) {
  return status === 'deleted' ? 'delete' : status || 'unknown'
}

export function userMeta(user: AdminUser) {
  const base = `${user.role} / ${user.display_name || '无显示名'} / ${user.email || '无邮箱'}`
  if (user.status !== 'deleted') return base
  return `${base} / 删除于 ${formatTime(user.deleted_at)} / 恢复截止 ${formatTime(user.restore_expires_at)}`
}
