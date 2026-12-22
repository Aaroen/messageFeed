import { AxiosHeaders } from 'axios'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import { apiClient } from '@/api/client'
import { getKeenableSettings, updateKeenableSettings, type KeenableSettingsStatus } from '@/api/keenable'

const originalAdapter = apiClient.defaults.adapter

function makeStatus(overrides: Partial<KeenableSettingsStatus> = {}): KeenableSettingsStatus {
  return {
    can_save: true,
    configured: true,
    has_api_key: true,
    enabled: true,
    api_key_hint: 'abcd****wxyz',
    daily_call_limit: 100,
    rps_limit: 2,
    enrichment_enabled: false,
    enrichment_daily_limit: 30,
    discovery_enabled: false,
    discovery_keywords: [],
    discovery_interval_minutes: 120,
    discovery_max_results: 5,
    last_discovery_at: null,
    credits_remaining: 12.5,
    credits_updated_at: '2026-12-22T12:00:00Z',
    backoff_until: null,
    consecutive_failures: 0,
    last_error: '',
    today_usage: {
      usage_date: '2026-12-22',
      total_calls: 3,
      search_calls: 1,
      fetch_calls: 1,
      enrichment_calls: 1,
      discovery_calls: 0,
      agent_calls: 0,
      credits_spent: 2.5,
    },
    ...overrides,
  }
}

describe('keenable api', () => {
  beforeEach(() => {
    apiClient.defaults.adapter = originalAdapter
  })

  afterEach(() => {
    apiClient.defaults.adapter = originalAdapter
  })

  it('loads keenable settings from the user settings endpoint', async () => {
    const status = makeStatus()
    apiClient.defaults.adapter = async (config) => {
      expect(config.method).toBe('get')
      expect(config.url).toBe('/api/v1/keenable/settings')
      return {
        data: { code: 0, message: 'ok', data: status },
        status: 200,
        statusText: 'OK',
        headers: new AxiosHeaders(),
        config,
      }
    }
    await expect(getKeenableSettings()).resolves.toEqual(status)
  })

  it('updates keenable settings with PUT and returns the masked status', async () => {
    const payload = {
      enabled: true,
      api_key: 'secret-key',
      rps_limit: 3,
      daily_call_limit: 50,
      enrichment_enabled: true,
      enrichment_daily_limit: 20,
      discovery_enabled: true,
      discovery_keywords: ['AI', 'Golang'],
      discovery_interval_minutes: 60,
      discovery_max_results: 4,
    }
    const updated = makeStatus({ api_key_hint: 'secr****-key', rps_limit: 3, daily_call_limit: 50 })
    apiClient.defaults.adapter = async (config) => {
      expect(config.method).toBe('put')
      expect(config.url).toBe('/api/v1/keenable/settings')
      expect(JSON.parse(String(config.data))).toEqual(payload)
      return {
        data: { code: 0, message: 'ok', data: updated },
        status: 200,
        statusText: 'OK',
        headers: new AxiosHeaders(),
        config,
      }
    }
    await expect(updateKeenableSettings(payload)).resolves.toEqual(updated)
  })

  it('supports clear_api_key update payload', async () => {
    const cleared = makeStatus({ configured: false, has_api_key: false, enabled: false, api_key_hint: '' })
    apiClient.defaults.adapter = async (config) => {
      expect(config.method).toBe('put')
      expect(JSON.parse(String(config.data))).toEqual({ clear_api_key: true })
      return {
        data: { code: 0, message: 'ok', data: cleared },
        status: 200,
        statusText: 'OK',
        headers: new AxiosHeaders(),
        config,
      }
    }
    await expect(updateKeenableSettings({ clear_api_key: true })).resolves.toEqual(cleared)
  })
})
