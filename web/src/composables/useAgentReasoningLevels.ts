import { ref } from 'vue'

import { getCachedModelReasoningLevels, getModelReasoningLevels, modelSelectionKey, type AgentModel } from '@/api/agentModels'

export function useAgentReasoningLevels(options: { guest: () => boolean }) {
  const levelsMap = ref<Record<string, string[]>>({})
  const loadingMap = ref<Record<string, boolean>>({})
  const unavailableMap = ref<Record<string, boolean>>({})

  async function load(model: AgentModel, force = false) {
    const key = modelSelectionKey(model)
    const guest = options.guest()
    if (!force) {
      const cached = getCachedModelReasoningLevels(model, guest)
      if (cached) {
        levelsMap.value = { ...levelsMap.value, [key]: cached }
        loadingMap.value = { ...loadingMap.value, [key]: false }
        unavailableMap.value = { ...unavailableMap.value, [key]: false }
        return
      }
    }
    if (loadingMap.value[key]) return
    loadingMap.value = { ...loadingMap.value, [key]: true }
    unavailableMap.value = { ...unavailableMap.value, [key]: false }
    try {
      const result = await getModelReasoningLevels(model, guest, undefined, force)
      levelsMap.value = { ...levelsMap.value, [key]: result }
    } catch {
      unavailableMap.value = { ...unavailableMap.value, [key]: true }
    } finally {
      loadingMap.value = { ...loadingMap.value, [key]: false }
    }
  }

  return { levelsMap, loadingMap, unavailableMap, load }
}
