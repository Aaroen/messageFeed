import { createApp, h, nextTick, type App } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { KeenableSettingsStatus, KeenableSettingsUpdateInput } from '@/api/keenable'
import SettingsKeenableSection from '@/components/settings/SettingsKeenableSection.vue'

const api = vi.hoisted(() => ({
  getKeenableSettings: vi.fn(),
  updateKeenableSettings: vi.fn(),
}))

vi.mock('@/api/keenable', () => api)

function makeStatus(overrides: Partial<KeenableSettingsStatus> = {}): KeenableSettingsStatus {
  return {
    can_save: true,
    configured: true,
    has_api_key: true,
    enabled: true,
    api_key_hint: 'abcd****wxyz',
    daily_call_limit: 100,
    rps_limit: 2,
    enrichment_enabled: true,
    enrichment_daily_limit: 30,
    discovery_enabled: false,
    discovery_keywords: ['AI', 'Golang'],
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
      total_calls: 4,
      search_calls: 2,
      fetch_calls: 1,
      enrichment_calls: 1,
      discovery_calls: 0,
      agent_calls: 0,
      credits_spent: 3.25,
    },
    ...overrides,
  }
}

let app: App | undefined
let root: HTMLDivElement | undefined

async function mountSection() {
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp({ render: () => h(SettingsKeenableSection) })
  app.mount(root)
  await vi.waitFor(() => expect(root?.textContent).not.toContain('正在读取配置'))
  return root
}

function setInputValue(input: HTMLInputElement | HTMLTextAreaElement, value: string) {
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
}

beforeEach(() => {
  Object.values(api).forEach((fn) => fn.mockReset())
})

afterEach(() => {
  app?.unmount()
  app = undefined
  root?.remove()
  root = undefined
  document.body.innerHTML = ''
})

describe('SettingsKeenableSection', () => {
  it('shows masked key status and keeps the key input empty', async () => {
    api.getKeenableSettings.mockResolvedValue(makeStatus())
    const element = await mountSection()

    expect(element.textContent).toContain('已配置（abcd****wxyz）')
    expect(element.textContent).toContain('今日已用 / 每日上限')
    expect(element.textContent).toContain('4 / 100')
    expect(element.textContent).toContain('12.50')
    const keyInput = element.querySelector('#keenable-api-key') as HTMLInputElement
    expect(keyInput.getAttribute('type')).toBe('password')
    expect(keyInput.getAttribute('autocomplete')).toBe('off')
    expect(keyInput.value).toBe('')
  })

  it('shows unconfigured state and disables clear key action', async () => {
    api.getKeenableSettings.mockResolvedValue(makeStatus({
      configured: false,
      has_api_key: false,
      enabled: false,
      api_key_hint: '',
      credits_remaining: null,
    }))
    const element = await mountSection()

    expect(element.textContent).toContain('未配置（自动禁用）')
    expect(element.textContent).toContain('未配置（功能自动禁用）')
    const clearButton = element.querySelector('[data-testid="keenable-clear-key"]') as HTMLButtonElement
    expect(clearButton.disabled).toBe(true)
  })

  it('saves form fields, clears the key input and never echoes plaintext', async () => {
    api.getKeenableSettings.mockResolvedValue(makeStatus())
    api.updateKeenableSettings.mockResolvedValue(makeStatus({
      api_key_hint: 'newk****-key',
      rps_limit: 3,
      daily_call_limit: 50,
      enrichment_enabled: false,
      discovery_enabled: true,
      discovery_keywords: ['alpha', 'beta'],
      discovery_interval_minutes: 60,
      discovery_max_results: 4,
    }))
    const element = await mountSection()

    setInputValue(element.querySelector('#keenable-api-key') as HTMLInputElement, 'new-secret-api-key')
    setInputValue(element.querySelector('#keenable-rps-limit') as HTMLInputElement, '3')
    setInputValue(element.querySelector('#keenable-daily-call-limit') as HTMLInputElement, '50')
    ;(element.querySelector('#keenable-enrichment-enabled') as HTMLInputElement).click()
    ;(element.querySelector('#keenable-discovery-enabled') as HTMLInputElement).click()
    setInputValue(element.querySelector('#keenable-discovery-keywords') as HTMLTextAreaElement, 'alpha\nbeta, ALPHA')
    setInputValue(element.querySelector('#keenable-discovery-interval') as HTMLInputElement, '60')
    setInputValue(element.querySelector('#keenable-discovery-max-results') as HTMLInputElement, '4')
    await nextTick()

    const form = element.querySelector('form') as HTMLFormElement
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(api.updateKeenableSettings).toHaveBeenCalledTimes(1))

    const expected: KeenableSettingsUpdateInput = {
      enabled: true,
      api_key: 'new-secret-api-key',
      rps_limit: 3,
      daily_call_limit: 50,
      enrichment_enabled: false,
      enrichment_daily_limit: 30,
      discovery_enabled: true,
      discovery_keywords: ['alpha', 'beta'],
      discovery_interval_minutes: 60,
      discovery_max_results: 4,
    }
    expect(api.updateKeenableSettings).toHaveBeenCalledWith(expected)
    await vi.waitFor(() => expect(element.textContent).toContain('已保存'))
    const keyInput = element.querySelector('#keenable-api-key') as HTMLInputElement
    expect(keyInput.value).toBe('')
    expect(element.textContent).toContain('已配置（newk****-key）')
    expect(element.textContent).not.toContain('new-secret-api-key')
  })

  it('auto-enables the toggle when entering a first API key and saves enabled=true', async () => {
    api.getKeenableSettings.mockResolvedValue(makeStatus({
      configured: false,
      has_api_key: false,
      enabled: false,
      api_key_hint: '',
      credits_remaining: null,
    }))
    api.updateKeenableSettings.mockResolvedValue(makeStatus({
      configured: true,
      has_api_key: true,
      enabled: true,
      api_key_hint: 'newk****-key',
    }))
    const element = await mountSection()

    const keyInput = element.querySelector('#keenable-api-key') as HTMLInputElement
    const enabledInput = element.querySelector('#keenable-enabled') as HTMLInputElement
    expect(enabledInput.checked).toBe(false)

    setInputValue(keyInput, 'new-secret-api-key')
    await nextTick()
    expect(enabledInput.checked).toBe(true)

    const form = element.querySelector('form') as HTMLFormElement
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(api.updateKeenableSettings).toHaveBeenCalledTimes(1))

    expect(api.updateKeenableSettings).toHaveBeenCalledWith(expect.objectContaining({
      api_key: 'new-secret-api-key',
      enabled: true,
    }))
    await vi.waitFor(() => expect(element.textContent).toContain('已保存并启用'))
    expect(element.textContent).not.toContain('new-secret-api-key')
  })

  it('respects manual toggle-off after auto-enable and saves enabled=false', async () => {
    api.getKeenableSettings.mockResolvedValue(makeStatus({
      configured: false,
      has_api_key: false,
      enabled: false,
      api_key_hint: '',
      credits_remaining: null,
    }))
    api.updateKeenableSettings.mockResolvedValue(makeStatus({
      configured: true,
      has_api_key: true,
      enabled: false,
      api_key_hint: 'newk****-key',
    }))
    const element = await mountSection()

    const keyInput = element.querySelector('#keenable-api-key') as HTMLInputElement
    const enabledInput = element.querySelector('#keenable-enabled') as HTMLInputElement
    setInputValue(keyInput, 'new-secret-api-key')
    await nextTick()
    expect(enabledInput.checked).toBe(true)

    enabledInput.click()
    await nextTick()
    expect(enabledInput.checked).toBe(false)

    setInputValue(keyInput, 'rotated-key-456')
    await nextTick()
    expect(enabledInput.checked).toBe(false)

    const form = element.querySelector('form') as HTMLFormElement
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(api.updateKeenableSettings).toHaveBeenCalledTimes(1))

    expect(api.updateKeenableSettings).toHaveBeenCalledWith(expect.objectContaining({
      api_key: 'rotated-key-456',
      enabled: false,
    }))
    await vi.waitFor(() => expect(element.textContent).toContain('已保存（当前未启用）'))
  })

  it('keeps an already configured disabled key disabled until manually enabled', async () => {
    api.getKeenableSettings.mockResolvedValue(makeStatus({
      configured: true,
      has_api_key: true,
      enabled: false,
      api_key_hint: 'abcd****wxyz',
    }))
    api.updateKeenableSettings.mockResolvedValue(makeStatus({
      configured: true,
      has_api_key: true,
      enabled: false,
      api_key_hint: 'abcd****wxyz',
    }))
    const element = await mountSection()

    const enabledInput = element.querySelector('#keenable-enabled') as HTMLInputElement
    expect(enabledInput.checked).toBe(false)
    const form = element.querySelector('form') as HTMLFormElement
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(api.updateKeenableSettings).toHaveBeenCalledTimes(1))
    expect(api.updateKeenableSettings).toHaveBeenCalledWith(expect.objectContaining({ enabled: false }))
    expect(api.updateKeenableSettings.mock.calls[0][0]).not.toHaveProperty('api_key')
    await vi.waitFor(() => expect(element.textContent).toContain('已保存（当前未启用）'))
  })

  it('auto-enables when entering a replacement key for a configured but disabled account', async () => {
    api.getKeenableSettings.mockResolvedValue(makeStatus({
      configured: true,
      has_api_key: true,
      enabled: false,
      api_key_hint: 'abcd****wxyz',
    }))
    api.updateKeenableSettings.mockResolvedValue(makeStatus({
      configured: true,
      has_api_key: true,
      enabled: true,
      api_key_hint: 'newk****-key',
    }))
    const element = await mountSection()

    const enabledInput = element.querySelector('#keenable-enabled') as HTMLInputElement
    expect(enabledInput.checked).toBe(false)
    setInputValue(element.querySelector('#keenable-api-key') as HTMLInputElement, 'replacement-key')
    await nextTick()
    expect(enabledInput.checked).toBe(true)

    const form = element.querySelector('form') as HTMLFormElement
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(api.updateKeenableSettings).toHaveBeenCalledTimes(1))
    expect(api.updateKeenableSettings).toHaveBeenCalledWith(expect.objectContaining({
      api_key: 'replacement-key',
      enabled: true,
    }))
  })

  it('clears API key and reflects disabled state', async () => {
    api.getKeenableSettings.mockResolvedValue(makeStatus())
    api.updateKeenableSettings.mockResolvedValue(makeStatus({
      configured: false,
      has_api_key: false,
      enabled: false,
      api_key_hint: '',
    }))
    const element = await mountSection()

    const clearButton = element.querySelector('[data-testid="keenable-clear-key"]') as HTMLButtonElement
    expect(clearButton.disabled).toBe(false)
    clearButton.click()
    await vi.waitFor(() => expect(api.updateKeenableSettings).toHaveBeenCalledWith({ clear_api_key: true }))
    await vi.waitFor(() => expect(element.textContent).toContain('API Key 已清除'))
    expect(element.textContent).toContain('未配置（自动禁用）')
    expect(clearButton.disabled).toBe(true)
  })
})
