import { readonly, ref } from 'vue'

type AgentTopBarHandlers = {
  toggleSessions: () => void
}

const agentHeaderHidden = ref(false)
const agentSessionsOpen = ref(false)
let activeHandlers: AgentTopBarHandlers | null = null

export function setAgentHeaderHidden(hidden: boolean) {
  agentHeaderHidden.value = hidden
}

export function syncAgentPanelStates(sessions: boolean) {
  agentSessionsOpen.value = sessions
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

export function useAgentTopBarBridge() {
  return {
    agentHeaderHidden: readonly(agentHeaderHidden),
    agentSessionsOpen: readonly(agentSessionsOpen),
    setAgentHeaderHidden,
    syncAgentPanelStates,
    registerAgentTopBarHandlers,
    triggerAgentToggleSessions,
  }
}
