import { createApp, h, nextTick, type App } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { CurrentAuth, SlackSettingsStatus } from '@/api/auth'
import SettingsSlackSection from '@/components/settings/SettingsSlackSection.vue'

const api = vi.hoisted(() => ({
  getSlackSettings: vi.fn(),
  saveSlackSettings: vi.fn(),
  deleteSlackSettings: vi.fn(),
  testSlackSettings: vi.fn(),
  bindSlackAccount: vi.fn(),
  disableAuthBinding: vi.fn(),
  listUsers: vi.fn(),
}))

vi.mock('@/api/auth', () => api)

function makeAuth(role = 'user'): CurrentAuth {
  return {
    authenticated: true,
    login_enabled: true,
    registration_enabled: false,
    user: {
      id: 2,
      username: 'member',
      display_name: '成员',
      role,
      status: 'active',
      password_configured: true,
    },
    bindings: [],
  }
}

function makeStatus(overrides: Partial<SlackSettingsStatus> = {}): SlackSettingsStatus {
  return {
    can_save: true,
    configured: false,
    enabled: false,
    ...overrides,
  }
}

let app: App | undefined
let root: HTMLDivElement | undefined

async function mountSection(options: { isOwner?: boolean } = {}) {
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp({
    render: () => h(SettingsSlackSection, {
      authStatus: makeAuth(options.isOwner ? 'owner' : 'user'),
      isOwner: options.isOwner ?? false,
    }),
  })
  app.mount(root)
  await vi.waitFor(() => expect(api.getSlackSettings).toHaveBeenCalledTimes(1))
  await nextTick()
  return root
}

function setInputValue(input: HTMLInputElement, value: string) {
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

describe('SettingsSlackSection', () => {
  it('shows self-service settings and OAuth scopes for non-owner without binding panel', async () => {
    api.getSlackSettings.mockResolvedValue(makeStatus({
      configured: true,
      enabled: true,
      team_id: 'T1',
      bot_user_id: 'UBOT',
      default_channel_id: 'C1',
      bot_token_masked: 'xoxb-••••abcd',
      app_token_masked: 'xapp-••••wxyz',
      source: 'user',
    }))
    const element = await mountSection()

    expect(api.listUsers).not.toHaveBeenCalled()
    expect(element.textContent).toContain('个人配置 · 已启用 · 工作区 T1')
    expect(element.textContent).toContain('xoxb-••••abcd')
    expect(element.textContent).toContain('xapp-••••wxyz')
    expect(element.textContent).toContain('Slack App OAuth Scope 清单')
    for (const scope of ['files:read', 'files:write', 'chat:write', 'im:history', 'app_mentions:read', 'channels:read', 'channels:history', 'reactions:write', 'connections:write']) {
      expect(element.textContent).toContain(scope)
    }
    expect(element.textContent).toContain('Reinstall to Workspace')
    expect(element.textContent).not.toContain('绑定 Slack 成员')
    const form = element.querySelector('form') as HTMLFormElement
    expect(form.getAttribute('action')).toBe('/api/v1/settings/slack')
    expect((element.querySelector('#slack-default-channel') as HTMLInputElement).value).toBe('C1')
    expect((element.querySelector('#slack-enabled') as HTMLInputElement).checked).toBe(true)
  })

  it('saves tokens, default channel and enabled switch then clears token inputs', async () => {
    api.getSlackSettings.mockResolvedValue(makeStatus())
    api.saveSlackSettings.mockResolvedValue(makeStatus({
      configured: true,
      enabled: false,
      team_id: 'T1',
      bot_user_id: 'UBOT',
      default_channel_id: 'C9',
      bot_token_masked: 'xoxb-••••1111',
      app_token_masked: 'xapp-••••2222',
      source: 'user',
    }))
    const element = await mountSection()

    setInputValue(element.querySelector('#slack-bot-token') as HTMLInputElement, 'xoxb-test-token-1111')
    setInputValue(element.querySelector('#slack-app-token') as HTMLInputElement, 'xapp-test-token-2222')
    setInputValue(element.querySelector('#slack-default-channel') as HTMLInputElement, 'C9')
    await nextTick()

    const form = element.querySelector('form') as HTMLFormElement
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(api.saveSlackSettings).toHaveBeenCalledTimes(1))

    expect(api.saveSlackSettings).toHaveBeenCalledWith({
      bot_token: 'xoxb-test-token-1111',
      app_token: 'xapp-test-token-2222',
      default_channel_id: 'C9',
      enabled: false,
    })
    await vi.waitFor(() => expect(element.textContent).toContain('Slack 配置已保存'))
    expect((element.querySelector('#slack-bot-token') as HTMLInputElement).value).toBe('')
    expect((element.querySelector('#slack-app-token') as HTMLInputElement).value).toBe('')
    expect(element.textContent).not.toContain('xoxb-test-token-1111')
    expect(element.textContent).not.toContain('xapp-test-token-2222')
  })

  it('tests the connection and deletes personal settings', async () => {
    const configured = makeStatus({
      configured: true,
      enabled: true,
      team_id: 'T1',
      bot_user_id: 'UBOT',
      bot_token_masked: 'xoxb-••••abcd',
      app_token_masked: 'xapp-••••wxyz',
      source: 'user',
    })
    api.getSlackSettings.mockResolvedValue(configured)
    api.testSlackSettings.mockResolvedValue({ ...configured, team_id: 'T2' })
    api.deleteSlackSettings.mockResolvedValue(makeStatus())
    const element = await mountSection()

    ;(element.querySelector('[data-testid="slack-test-connection"]') as HTMLButtonElement).click()
    await vi.waitFor(() => expect(api.testSlackSettings).toHaveBeenCalledTimes(1))
    await vi.waitFor(() => expect(element.textContent).toContain('连接测试成功，工作区 T2'))

    const deleteButton = element.querySelector('[data-testid="slack-delete-settings"]') as HTMLButtonElement
    expect(deleteButton.disabled).toBe(false)
    deleteButton.click()
    await vi.waitFor(() => expect(api.deleteSlackSettings).toHaveBeenCalledTimes(1))
    await vi.waitFor(() => expect(element.textContent).toContain('个人 Slack 配置已删除'))
    expect(element.textContent).toContain('尚未配置')
  })

  it('keeps member binding panel visible only for owner', async () => {
    api.getSlackSettings.mockResolvedValue(makeStatus({
      configured: true,
      enabled: true,
      team_id: 'T1',
      bot_user_id: 'UBOT',
      source: 'user',
    }))
    api.listUsers.mockResolvedValue([
      { id: 2, username: 'member', display_name: '成员', email: '', role: 'user', status: 'active', password_configured: true, restorable: false, created_at: '', updated_at: '' },
    ])
    const element = await mountSection({ isOwner: true })

    expect(api.listUsers).toHaveBeenCalledTimes(1)
    expect(element.textContent).toContain('绑定 Slack 成员')
    setInputValue(element.querySelector('#slack-member-id') as HTMLInputElement, 'U12345')
    await nextTick()
    const form = element.querySelector('form[action$="/slack-binding"]') as HTMLFormElement
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(api.bindSlackAccount).toHaveBeenCalledWith(2, {
      team_id: 'T1',
      bot_user_id: 'UBOT',
      slack_user_id: 'U12345',
    }))
  })
})
