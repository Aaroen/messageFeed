import { describe, expect, it, vi } from 'vitest'

import type { AgentModel } from '@/api/agentModels'
import { useAgentReasoningLevels } from '@/composables/useAgentReasoningLevels'

const api = vi.hoisted(() => ({
  getCachedModelReasoningLevels: vi.fn(),
  getModelReasoningLevels: vi.fn(),
}))

vi.mock('@/api/agentModels', () => ({
  getCachedModelReasoningLevels: api.getCachedModelReasoningLevels,
  getModelReasoningLevels: api.getModelReasoningLevels,
  modelSelectionKey: (model: Pick<AgentModel, 'config_id' | 'model'>) => JSON.stringify([model.config_id, model.model]),
}))

const model: AgentModel = {
  config_id: 1,
  provider_name: 'Magpie',
  model: 'group/deepseek-flash',
  display_name: 'deepseek',
  icon: '',
  enabled: true,
  guest_enabled: false,
}

const key = JSON.stringify([model.config_id, model.model])

describe('useAgentReasoningLevels', () => {
  it('失败时复位加载状态并标记不可用，重试成功后清除标记', async () => {
    api.getCachedModelReasoningLevels.mockReturnValue(undefined)
    api.getModelReasoningLevels.mockRejectedValueOnce(new Error('agent llm config ciphertext is invalid'))
    const levels = useAgentReasoningLevels({ guest: () => false })

    const pending = levels.load(model)
    expect(levels.loadingMap.value[key]).toBe(true)
    await pending

    expect(levels.loadingMap.value[key]).toBe(false)
    expect(levels.unavailableMap.value[key]).toBe(true)
    expect(levels.levelsMap.value[key]).toBeUndefined()

    api.getModelReasoningLevels.mockResolvedValueOnce(['low', 'high', 'max'])
    await levels.load(model, true)

    expect(levels.loadingMap.value[key]).toBe(false)
    expect(levels.unavailableMap.value[key]).toBe(false)
    expect(levels.levelsMap.value[key]).toEqual(['low', 'high', 'max'])
    expect(api.getModelReasoningLevels).toHaveBeenLastCalledWith(model, false, undefined, true)
  })

  it('命中缓存时不发请求且不进入加载状态', async () => {
    api.getCachedModelReasoningLevels.mockReturnValue(['low'])
    api.getModelReasoningLevels.mockClear()
    const levels = useAgentReasoningLevels({ guest: () => true })

    await levels.load(model)

    expect(api.getModelReasoningLevels).not.toHaveBeenCalled()
    expect(levels.loadingMap.value[key]).toBe(false)
    expect(levels.levelsMap.value[key]).toEqual(['low'])
  })
})
