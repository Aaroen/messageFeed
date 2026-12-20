import axios, { AxiosError } from 'axios'
import { reactive, readonly } from 'vue'

declare module 'axios' {
  export interface AxiosRequestConfig {
    silentMaintenance?: boolean
  }
}

export const API_BASE_URL = ((import.meta as { env?: Record<string, string | undefined> }).env?.VITE_API_BASE_URL ?? '')
  .trim()
  .replace(/\/+$/, '')

export function apiUrl(path: string, baseURL = API_BASE_URL): string {
  const trimmed = path.trim()
  if (/^https?:\/\//i.test(trimmed)) {
    return trimmed
  }
  const normalizedBase = baseURL.trim().replace(/\/+$/, '')
  if (!normalizedBase) {
    return trimmed
  }
  return `${normalizedBase}${trimmed.startsWith('/') ? trimmed : `/${trimmed}`}`
}

export const apiClient = axios.create({
  baseURL: API_BASE_URL,
  timeout: 20000,
  withCredentials: true,
})

const maintenanceState = reactive({
  unavailable: false,
  message: '',
  since: null as string | null,
})

export const backendMaintenanceState = readonly(maintenanceState)

const maintenanceStatusCodes = new Set([502, 503, 504, 520, 521, 522, 523, 524, 525, 526, 530])

export function isBackendUnavailableError(error: unknown): boolean {
  if (error instanceof AxiosError) {
    if (error.code === 'ERR_CANCELED') {
      return false
    }
    const status = error.response?.status
    if (status !== undefined) {
      return maintenanceStatusCodes.has(status)
    }
    return error.code === 'ERR_NETWORK' || error.message === 'Network Error'
  }
  if (error instanceof TypeError) {
    const msg = error.message.toLowerCase()
    return msg.includes('failed to fetch') || msg.includes('load failed') || msg.includes('networkerror')
  }
  return false
}

export function isMaintenanceStatusCode(status: number): boolean {
  return maintenanceStatusCodes.has(status)
}

export function markBackendMaintenance(message = '后端服务维护中，请稍后重试') {
  if (!maintenanceState.unavailable) {
    maintenanceState.since = new Date().toISOString()
  }
  maintenanceState.unavailable = true
  maintenanceState.message = message
}

export function markBackendOnline() {
  maintenanceState.unavailable = false
  maintenanceState.message = ''
  maintenanceState.since = null
}

let backendRecoveryProbe: Promise<boolean> | null = null

export async function checkBackendRecovery(): Promise<boolean> {
  try {
    await apiClient.get('/healthz', { timeout: 5000, silentMaintenance: true })
    markBackendOnline()
    return true
  } catch (error) {
    if (isBackendUnavailableError(error)) {
      markBackendMaintenance()
    }
    return false
  }
}

function checkBackendRecoveryDedup(): Promise<boolean> {
  if (!backendRecoveryProbe) {
    backendRecoveryProbe = checkBackendRecovery().finally(() => {
      backendRecoveryProbe = null
    })
  }
  return backendRecoveryProbe
}

apiClient.interceptors.response.use(
  (response) => {
    markBackendOnline()
    return response
  },
  async (error) => {
    if (!error?.config?.silentMaintenance && isBackendUnavailableError(error)) {
      const status = error?.response?.status
      if (status !== undefined && isMaintenanceStatusCode(status)) {
        markBackendMaintenance()
      } else if (status === undefined) {
        if (typeof document === 'undefined' || document.visibilityState !== 'hidden') {
          await checkBackendRecoveryDedup()
        }
      } else {
        markBackendMaintenance()
      }
    }
    return Promise.reject(error)
  },
)

function readErrorData(data: unknown) {
  if (!data || typeof data !== 'object') {
    return { message: '' }
  }

  const record = data as Record<string, unknown>
  return {
    message: typeof record.message === 'string' ? record.message : '',
  }
}

function friendlyErrorMessage(message: string) {
  const cleaned = message.replace(/\s*\(request_id:[^)]+\)\s*$/i, '').trim()
  const normalized = cleaned.toLowerCase()
  if (normalized === 'username and password are required') {
    return '请输入账号和密码'
  }
  if (normalized === 'username is required') {
    return '请输入账号'
  }
  if (normalized === 'password is required') {
    return '请输入密码'
  }
  if (normalized === 'invite code is required') {
    return '请输入邀请码'
  }
  if (normalized === 'invite code does not exist') {
    return '邀请码不存在'
  }
  if (normalized === 'invite code has been revoked') {
    return '邀请码已撤销'
  }
  if (normalized === 'invite code has expired') {
    return '邀请码已过期'
  }
  if (normalized === 'invite code has already been used') {
    return '邀请码已使用'
  }
  if (normalized === 'username already exists') {
    return '账号已存在'
  }
  if (normalized === 'invalid username or password') {
    return '账号或密码错误'
  }
  if (normalized === 'too many authentication attempts; try again later') {
    return '登录尝试过多，请稍后重试'
  }
  if (normalized === 'authentication required') {
    return '请先登录'
  }
  if (normalized === 'user is not deleted') {
    return '账号未处于删除状态'
  }
  if (normalized === 'user restore window has expired') {
    return '账号恢复期限已过'
  }
  if (normalized === 'owner account cannot be deleted from this endpoint') {
    return '管理员账号不能在此处删除'
  }
  if (normalized === 'current password is invalid') {
    return '当前登录密码不正确'
  }
  if (normalized === 'invalid request body') {
    return '提交内容不完整，请检查后重试'
  }
  if (normalized === 'api key is required') {
    return '请输入 API Key'
  }
  if (normalized === 'name is required') {
    return '请输入配置名称'
  }
  if (normalized === 'provider is invalid') {
    return 'Provider 格式不正确'
  }
  if (normalized === 'model is required') {
    return '请输入模型名称'
  }
  if (normalized === 'base url is invalid') {
    return 'Base URL 格式不正确'
  }
  return cleaned
}

export function formatAPIError(error: unknown): string {
  if (isBackendUnavailableError(error)) {
    return '后端服务维护中，请稍后重试'
  }
  if (error instanceof AxiosError) {
    const { message } = readErrorData(error.response?.data)
    if (message) {
      return friendlyErrorMessage(message)
    }
    if (error.code === 'ECONNABORTED') {
      return '请求超时'
    }
    if (error.code === 'ERR_NETWORK' || error.message === 'Network Error') {
      return '网络请求失败，请检查网络连接或服务可用性'
    }
    if (error.code === 'ERR_CANCELED') {
      return '请求已取消'
    }
    if (error.response?.status === 404) {
      return '请求路径不存在或服务未更新，请刷新页面并确认后端已重启'
    }
    if (error.response?.status) {
      return `请求失败（HTTP ${error.response.status}）`
    }
    return friendlyErrorMessage(error.message)
  }
  if (error instanceof Error) {
    return friendlyErrorMessage(error.message)
  }
  return '未知错误'
}
