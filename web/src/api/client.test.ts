import { AxiosError, AxiosHeaders } from 'axios'
import { beforeEach, describe, expect, it } from 'vitest'

import {
  apiClient,
  apiUrl,
  backendMaintenanceState,
  formatAPIError,
  isBackendUnavailableError,
  markBackendMaintenance,
  markBackendOnline,
} from '@/api/client'

function makeAxiosError(options: { status?: number; code?: string; message?: string }) {
  const headers = new AxiosHeaders()
  const config = { headers }
  const response = options.status
    ? {
        status: options.status,
        statusText: 'Error',
        headers: {},
        config,
        data: {},
      }
    : undefined
  return new AxiosError(options.message || 'error', options.code, config, undefined, response)
}

describe('api client helpers', () => {
  beforeEach(() => {
    markBackendOnline()
  })

  it('builds URLs with or without VITE_API_BASE_URL', () => {
    expect(apiUrl('/api/v1/feed/recommendations', 'https://api.aroen.eu.cc/')).toBe(
      'https://api.aroen.eu.cc/api/v1/feed/recommendations',
    )
    expect(apiUrl('api/v1/sources', 'https://api.aroen.eu.cc')).toBe('https://api.aroen.eu.cc/api/v1/sources')
    expect(apiUrl('/api/v1/sources', '')).toBe('/api/v1/sources')
    expect(apiUrl('https://other.example/path', 'https://api.aroen.eu.cc')).toBe('https://other.example/path')
  })

  it('detects backend outage / maintenance errors accurately', () => {
    expect(isBackendUnavailableError(makeAxiosError({ status: 502 }))).toBe(true)
    expect(isBackendUnavailableError(makeAxiosError({ status: 503 }))).toBe(true)
    expect(isBackendUnavailableError(makeAxiosError({ status: 530 }))).toBe(true)
    expect(isBackendUnavailableError(makeAxiosError({ code: 'ERR_NETWORK', message: 'Network Error' }))).toBe(true)
    expect(isBackendUnavailableError(new TypeError('Failed to fetch'))).toBe(true)

    expect(isBackendUnavailableError(makeAxiosError({ status: 401 }))).toBe(false)
    expect(isBackendUnavailableError(makeAxiosError({ status: 404 }))).toBe(false)
    expect(isBackendUnavailableError(makeAxiosError({ status: 500 }))).toBe(false)
    expect(isBackendUnavailableError(makeAxiosError({ code: 'ERR_CANCELED' }))).toBe(false)
    expect(isBackendUnavailableError(makeAxiosError({ code: 'ECONNABORTED' }))).toBe(false)
    expect(formatAPIError(makeAxiosError({ code: 'ECONNABORTED' }))).toBe('请求超时')
  })

  it('formats maintenance errors and updates reactive state', () => {
    const err530 = makeAxiosError({ status: 530 })
    expect(formatAPIError(err530)).toBe('后端服务维护中，请稍后重试')

    markBackendMaintenance()
    expect(backendMaintenanceState.unavailable).toBe(true)
    expect(backendMaintenanceState.since).toBeTruthy()

    markBackendOnline()
    expect(backendMaintenanceState.unavailable).toBe(false)
    expect(backendMaintenanceState.since).toBeNull()
  })

  it('skips marking backend maintenance when silentMaintenance is true', async () => {
    await expect(
      apiClient.get('/api/v1/auth/me', {
        silentMaintenance: true,
        adapter: async (config) => {
          throw new AxiosError('Service Unavailable', undefined, config, undefined, {
            status: 530,
            statusText: 'Origin Error',
            headers: {},
            config,
            data: {},
          })
        },
      }),
    ).rejects.toThrow()
    expect(backendMaintenanceState.unavailable).toBe(false)
  })
})
