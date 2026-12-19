import { apiClient } from '@/api/client'

interface APIEnvelope<T> {
  code: number
  message?: string
  data: T
}

export interface WeChatContactView {
  external_user_id: string
  user_id: number
  role: 'owner' | 'allowed' | 'pending' | string
  has_context_token: boolean
  first_seen_at: string
  last_seen_at: string
  seen_count: number
}

export interface WeChatSettingsStatus {
  can_save: boolean
  configured: boolean
  enabled: boolean
  status: string
  owner_user_id?: number
  owner_external_user_id?: string
  bot_id_masked?: string
  login_at?: string
  token_expires_at?: string
  last_poll_at?: string
  last_poll_error?: string
  bind_window_open: boolean
  bind_window_expires_at?: string
  warning?: string
  contacts: WeChatContactView[]
}

export interface WeChatUserBindingStatus {
  channel_configured: boolean
  channel_enabled: boolean
  channel_status: string
  bound: boolean
  external_user_id?: string
  role?: string
  has_context_token: boolean
  last_seen_at?: string
  bind_code?: string
  bind_code_expires_at?: string
}

export interface WeChatLoginSessionResponse {
  state: string
  qr_image_uri?: string
  verify_url?: string
  need_code?: boolean
  expires_at?: string
  error?: string
  status_detail?: WeChatSettingsStatus
}

export async function getWeChatSettings() {
  const response = await apiClient.get<APIEnvelope<WeChatSettingsStatus>>('/api/v1/admin/config/wechat')
  return response.data.data
}

export async function startWeChatLogin() {
  const response = await apiClient.post<APIEnvelope<WeChatLoginSessionResponse>>('/api/v1/admin/config/wechat/login/start', undefined, { timeout: 25000 })
  return response.data.data
}

export async function pollWeChatLoginStatus(verifyCode?: string) {
  const response = await apiClient.get<APIEnvelope<WeChatLoginSessionResponse>>('/api/v1/admin/config/wechat/login/status', {
    params: verifyCode?.trim() ? { verify_code: verifyCode.trim() } : undefined,
    timeout: 20000,
  })
  return response.data.data
}

export async function openWeChatBindWindow() {
  const response = await apiClient.post<APIEnvelope<WeChatSettingsStatus>>('/api/v1/admin/config/wechat/bind/open')
  return response.data.data
}

export async function toggleWeChatEnabled(enabled: boolean) {
  const response = await apiClient.post<APIEnvelope<WeChatSettingsStatus>>('/api/v1/admin/config/wechat/toggle', { enabled })
  return response.data.data
}

export async function approveWeChatContact(externalUserID: string, userID?: number) {
  const response = await apiClient.post<APIEnvelope<WeChatSettingsStatus>>('/api/v1/admin/config/wechat/contacts/approve', {
    external_user_id: externalUserID,
    user_id: userID,
  })
  return response.data.data
}

export async function revokeWeChatContact(externalUserID: string) {
  const response = await apiClient.post<APIEnvelope<WeChatSettingsStatus>>('/api/v1/admin/config/wechat/contacts/revoke', {
    external_user_id: externalUserID,
  })
  return response.data.data
}

export async function unbindWeChatOwner() {
  const response = await apiClient.post<APIEnvelope<WeChatSettingsStatus>>('/api/v1/admin/config/wechat/unbind')
  return response.data.data
}

export async function clearWeChatLogin() {
  const response = await apiClient.post<APIEnvelope<WeChatSettingsStatus>>('/api/v1/admin/config/wechat/clear')
  return response.data.data
}

export async function sendWeChatTestPush(message?: string) {
  const response = await apiClient.post<APIEnvelope<{ sent: boolean }>>('/api/v1/admin/config/wechat/test-push', {
    message: message?.trim() ?? '',
  }, { timeout: 25000 })
  return response.data.data
}

export async function getMyWeChatBinding() {
  const response = await apiClient.get<APIEnvelope<WeChatUserBindingStatus>>('/api/v1/wechat/me')
  return response.data.data
}

export async function startMyWeChatBindCode() {
  const response = await apiClient.post<APIEnvelope<WeChatUserBindingStatus>>('/api/v1/wechat/bind/start')
  return response.data.data
}

export async function unbindMyWeChat() {
  const response = await apiClient.post<APIEnvelope<WeChatUserBindingStatus>>('/api/v1/wechat/unbind')
  return response.data.data
}

export async function sendMyWeChatTestPush(message?: string) {
  const response = await apiClient.post<APIEnvelope<{ sent: boolean }>>('/api/v1/wechat/test-push', {
    message: message?.trim() ?? '',
  }, { timeout: 25000 })
  return response.data.data
}
