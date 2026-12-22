import { apiClient } from '@/api/client'

interface APIEnvelope<T> {
  code: number
  message?: string
  data: T
}

export interface KeenableTodayUsage {
  usage_date: string
  total_calls: number
  search_calls: number
  fetch_calls: number
  enrichment_calls: number
  discovery_calls: number
  agent_calls: number
  credits_spent: number
}

export interface KeenableSettingsStatus {
  can_save: boolean
  configured: boolean
  has_api_key: boolean
  enabled: boolean
  api_key_hint: string
  daily_call_limit: number
  rps_limit: number
  enrichment_enabled: boolean
  enrichment_daily_limit: number
  discovery_enabled: boolean
  discovery_keywords: string[]
  discovery_interval_minutes: number
  discovery_max_results: number
  last_discovery_at?: string | null
  credits_remaining?: number | null
  credits_updated_at?: string | null
  backoff_until?: string | null
  consecutive_failures: number
  last_error: string
  today_usage?: KeenableTodayUsage
}

export interface KeenableSettingsUpdateInput {
  enabled?: boolean
  api_key?: string
  clear_api_key?: boolean
  daily_call_limit?: number
  rps_limit?: number
  enrichment_enabled?: boolean
  enrichment_daily_limit?: number
  discovery_enabled?: boolean
  discovery_keywords?: string[]
  discovery_interval_minutes?: number
  discovery_max_results?: number
}

export async function getKeenableSettings() {
  const response = await apiClient.get<APIEnvelope<KeenableSettingsStatus>>('/api/v1/keenable/settings')
  return response.data.data
}

export async function updateKeenableSettings(input: KeenableSettingsUpdateInput) {
  const response = await apiClient.put<APIEnvelope<KeenableSettingsStatus>>('/api/v1/keenable/settings', input)
  return response.data.data
}
