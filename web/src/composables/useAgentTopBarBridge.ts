import { readonly, ref } from 'vue'

type AgentTopBarHandlers = {
  toggleSessions: () => void
  toggleDetails: () => void
}

const agentHeaderHidden = ref(false)
const agentSessionsOpen = ref(false)
const agentDetailsOpen = ref(false)
let activeHandlers: AgentTopBarHandlers | null = null

export function setAgentHeaderHidden(hidden: boolean) {
  agentHeaderHidden.value = hidden
}

export function syncAgentPanelStates(sessions: boolean, details: boolean) {
  agentSessionsOpen.value = sessions
  agentDetailsOpen.value = details
}

export function registerAgentTopBarHandlers(handlers: AgentTopBarHandlers) {
  activeHandlers = handlers
  return () => {
    if (activeHandlers === handlers) {
      activeHandlers = null
    }
  }
}

export function triggerAgentToggleSessions() {
  activeHandlers?.toggleSessions()
}

export function triggerAgentToggleDetails() {
  activeHandlers?.toggleDetails()
}

export function useAgentTopBarBridge() {
  return {
    agentHeaderHidden: readonly(agentHeaderHidden),
    agentSessionsOpen: readonly(agentSessionsOpen),
    agentDetailsOpen: readonly(agentDetailsOpen),
    setAgentHeaderHidden,
    syncAgentPanelStates,
    registerAgentTopBarHandlers,
    triggerAgentToggleSessions,
    triggerAgentToggleDetails,
  }
}
