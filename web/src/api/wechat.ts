import { apiClient } from '@/api/client'

interface APIEnvelope<T> {
  code: number
  message?: string
  data: T
}

export interface WeChatUserStatus {
  user_id?: number
  can_save: boolean
  configured: boolean
  enabled: boolean
  status: string
  owner_user_id?: number
  owner_external_user_id?: string
  bot_id_masked?: string
  external_user_id?: string
  has_context_token: boolean
  login_at?: string
  token_expires_at?: string
  last_poll_at?: string
  last_poll_error?: string
  last_send_error?: string
  last_send_error_at?: string
  consecutive_send_failures?: number
  send_healthy?: boolean
  bind_window_open: boolean
  bind_window_expires_at?: string
  warning?: string
}

export type WeChatSettingsStatus = WeChatUserStatus

export interface WeChatLoginSessionResponse {
  state: string
  qr_image_uri?: string
  verify_url?: string
  need_code?: boolean
  expires_at?: string
  error?: string
  status_detail?: WeChatUserStatus
}

export async function getMyWeChatStatus() {
  const response = await apiClient.get<APIEnvelope<WeChatUserStatus>>('/api/v1/wechat/me')
  return response.data.data
}

export async function startMyWeChatLogin() {
  const response = await apiClient.post<APIEnvelope<WeChatLoginSessionResponse>>('/api/v1/wechat/login/start', undefined, { timeout: 25000 })
  return response.data.data
}

export async function pollMyWeChatLoginStatus(verifyCode?: string) {
  const response = await apiClient.get<APIEnvelope<WeChatLoginSessionResponse>>('/api/v1/wechat/login/status', {
    params: verifyCode?.trim() ? { verify_code: verifyCode.trim() } : undefined,
    timeout: 25000,
    silentMaintenance: true,
  })
  return response.data.data
}

export async function toggleMyWeChatEnabled(enabled: boolean) {
  const response = await apiClient.post<APIEnvelope<WeChatUserStatus>>('/api/v1/wechat/toggle', { enabled })
  return response.data.data
}

export async function openMyWeChatBindWindow() {
  const response = await apiClient.post<APIEnvelope<WeChatUserStatus>>('/api/v1/wechat/bind/open')
  return response.data.data
}

export async function unbindMyWeChat() {
  const response = await apiClient.post<APIEnvelope<WeChatUserStatus>>('/api/v1/wechat/unbind')
  return response.data.data
}

export async function clearMyWeChatLogin() {
  const response = await apiClient.post<APIEnvelope<WeChatUserStatus>>('/api/v1/wechat/clear')
  return response.data.data
}

export async function sendMyWeChatTestPush(message?: string) {
  const response = await apiClient.post<APIEnvelope<{ sent: boolean }>>('/api/v1/wechat/test-push', {
    message: message?.trim() ?? '',
  }, { timeout: 25000 })
  return response.data.data
}

export async function getWeChatSettings() {
  const response = await apiClient.get<APIEnvelope<WeChatUserStatus>>('/api/v1/admin/config/wechat')
  return response.data.data
}

export async function startWeChatLogin() {
  const response = await apiClient.post<APIEnvelope<WeChatLoginSessionResponse>>('/api/v1/admin/config/wechat/login/start', undefined, { timeout: 25000 })
  return response.data.data
}

export async function pollWeChatLoginStatus(verifyCode?: string) {
  const response = await apiClient.get<APIEnvelope<WeChatLoginSessionResponse>>('/api/v1/admin/config/wechat/login/status', {
    params: verifyCode?.trim() ? { verify_code: verifyCode.trim() } : undefined,
    timeout: 25000,
    silentMaintenance: true,
  })
  return response.data.data
}

export async function openWeChatBindWindow() {
  const response = await apiClient.post<APIEnvelope<WeChatUserStatus>>('/api/v1/admin/config/wechat/bind/open')
  return response.data.data
}

export async function toggleWeChatEnabled(enabled: boolean) {
  const response = await apiClient.post<APIEnvelope<WeChatUserStatus>>('/api/v1/admin/config/wechat/toggle', { enabled })
  return response.data.data
}

export async function unbindWeChatOwner() {
  const response = await apiClient.post<APIEnvelope<WeChatUserStatus>>('/api/v1/admin/config/wechat/unbind')
  return response.data.data
}

export async function clearWeChatLogin() {
  const response = await apiClient.post<APIEnvelope<WeChatUserStatus>>('/api/v1/admin/config/wechat/clear')
  return response.data.data
}

export async function sendWeChatTestPush(message?: string) {
  const response = await apiClient.post<APIEnvelope<{ sent: boolean }>>('/api/v1/admin/config/wechat/test-push', {
    message: message?.trim() ?? '',
  }, { timeout: 25000 })
  return response.data.data
}
