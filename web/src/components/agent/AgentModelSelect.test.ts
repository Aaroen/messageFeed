import { createApp, h, nextTick, reactive } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { AgentModel } from '@/api/agentModels'
import AgentModelSelect from '@/components/agent/AgentModelSelect.vue'

const api = vi.hoisted(() => {
  const cache = new Map<string, string[]>()
  const key = (model: Pick<AgentModel, 'config_id' | 'model'>) => JSON.stringify([model.config_id, model.model])
  return {
    cache,
    key,
    getCachedModelReasoningLevels: vi.fn((model: Pick<AgentModel, 'config_id' | 'model'>) => cache.get(key(model))),
    getModelReasoningLevels: vi.fn(async (model: Pick<AgentModel, 'config_id' | 'model'>) => {
      const levels = ['low', 'high']
      cache.set(key(model), levels)
      return levels
    }),
  }
})

vi.mock('@/api/agentModels', () => ({
  getCachedModelReasoningLevels: api.getCachedModelReasoningLevels,
  getModelReasoningLevels: api.getModelReasoningLevels,
  modelSelectionKey: api.key,
}))

const models: AgentModel[] = [
  { config_id: 1, provider_name: 'Magpie', model: 'group/deepseek-flash', display_name: 'deepseek', icon: '', enabled: true, guest_enabled: false },
  { config_id: 1, provider_name: 'Magpie', model: 'group/other-one', display_name: 'other-one', icon: '', enabled: true, guest_enabled: false },
  { config_id: 1, provider_name: 'Magpie', model: 'group/other-two', display_name: 'other-two', icon: '', enabled: true, guest_enabled: false },
]

async function flush() {
  await nextTick()
  await Promise.resolve()
  await nextTick()
  await Promise.resolve()
}

describe('AgentModelSelect', () => {
  beforeEach(() => {
    api.cache.clear()
    api.getCachedModelReasoningLevels.mockClear()
    api.getModelReasoningLevels.mockClear()
    HTMLDialogElement.prototype.showModal = vi.fn(function (this: HTMLDialogElement) {
      this.setAttribute('open', '')
    })
    HTMLDialogElement.prototype.close = vi.fn(function (this: HTMLDialogElement) {
      this.removeAttribute('open')
    })
  })

  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('首屏只加载当前选中模型，展开模型面板后再加载其余模型', async () => {
    const state = reactive({ model: api.key(models[0]), effort: '', open: false })
    const app = createApp({
      render: () => h(AgentModelSelect, {
        models,
        modelValue: state.model,
        'onUpdate:modelValue': (value: string) => { state.model = value },
        effort: state.effort,
        'onUpdate:effort': (value: string) => { state.effort = value },
        open: state.open,
        'onUpdate:open': (value: boolean) => { state.open = value },
      }),
    })
    const root = document.createElement('div')
    document.body.appendChild(root)
    app.mount(root)
    await flush()

    expect(api.getModelReasoningLevels).toHaveBeenCalledTimes(1)
    expect(api.getModelReasoningLevels.mock.calls[0][0]).toMatchObject({ model: models[0].model })

    const trigger = root.querySelector('button.model-trigger') as HTMLButtonElement
    trigger.click()
    await flush()

    expect(api.getModelReasoningLevels).toHaveBeenCalledTimes(3)
    const requested = api.getModelReasoningLevels.mock.calls.map((call) => (call[0] as AgentModel).model).sort()
    expect(requested).toEqual(models.map((model) => model.model).sort())
    app.unmount()
  })
})
