export type MobileFeedTabKey = 'subscriptions' | 'recommendations'

const tabScrollPositions = new Map<MobileFeedTabKey, number>()
let switching = false
let switchingReleaseFrame = 0
let activeAgentSaveHook: (() => void) | null = null

export function asMobileFeedTabKey(name: unknown): MobileFeedTabKey | null {
  return name === 'subscriptions' || name === 'recommendations' ? name : null
}

export function isMobileDocumentScrollViewport(): boolean {
  return typeof window !== 'undefined' && window.innerWidth < 800
}

export function isMobileTabSwitching(): boolean {
  return switching
}

export function beginMobileTabSwitch(): void {
  if (typeof window !== 'undefined' && switchingReleaseFrame !== 0) {
    window.cancelAnimationFrame(switchingReleaseFrame)
    switchingReleaseFrame = 0
  }
  switching = true
}

export function endMobileTabSwitchSoon(): void {
  if (typeof window === 'undefined') {
    switching = false
    return
  }
  if (switchingReleaseFrame !== 0) {
    window.cancelAnimationFrame(switchingReleaseFrame)
  }
  switchingReleaseFrame = window.requestAnimationFrame(() => {
    switchingReleaseFrame = 0
    switching = false
  })
}

export function saveMobileFeedTabScroll(tab: MobileFeedTabKey, scrollTop?: number): void {
  if (switching && scrollTop === undefined) {
    return
  }
  const raw = scrollTop !== undefined ? scrollTop : typeof window !== 'undefined' ? window.scrollY : 0
  const clamped = Math.max(0, Number.isFinite(raw) ? raw : 0)
  tabScrollPositions.set(tab, clamped)
}

export function getMobileFeedTabScroll(tab: MobileFeedTabKey): number {
  return tabScrollPositions.get(tab) ?? 0
}

export function registerAgentScrollSaveHook(hook: () => void): () => void {
  activeAgentSaveHook = hook
  return () => {
    if (activeAgentSaveHook === hook) {
      activeAgentSaveHook = null
    }
  }
}

export function captureActiveAgentScroll(): void {
  activeAgentSaveHook?.()
}

export function scrollWindowInstant(top: number): number {
  const target = Math.max(0, Number.isFinite(top) ? top : 0)
  beginMobileTabSwitch()
  if (typeof window !== 'undefined' && typeof window.scrollTo === 'function') {
    try {
      window.scrollTo({ top: target, left: 0, behavior: 'instant' as ScrollBehavior })
    } catch {
      window.scrollTo(0, target)
    }
  }
  endMobileTabSwitchSoon()
  return target
}

export function resetMobileTabScrollStateForTests(): void {
  if (typeof window !== 'undefined' && switchingReleaseFrame !== 0) {
    window.cancelAnimationFrame(switchingReleaseFrame)
    switchingReleaseFrame = 0
  }
  tabScrollPositions.clear()
  switching = false
  activeAgentSaveHook = null
}
