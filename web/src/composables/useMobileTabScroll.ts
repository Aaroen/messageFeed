import { reactive } from 'vue'

export type MobileFeedTabKey = 'subscriptions' | 'recommendations'

/** 移动端列表 Tab 的保存位置，驱动停放列的 --parked-scroll-y，横滑过程中即可看到上次阅读位置 */
export const mobileFeedTabScrollPositions = reactive<Record<MobileFeedTabKey, number>>({
  subscriptions: 0,
  recommendations: 0,
})

/** 助理列停放时的同类位置，登录态与游客态共用 */
export const mobileAgentParkedScroll = reactive({ y: 0 })

let switching = false
let switchingReleaseFrame = 0
let switchingFallbackTimer: ReturnType<typeof setTimeout> | null = null
let activeAgentSaveHook: (() => void) | null = null

// 切换锁的安全兜底：首屏直接挂载助理页时没有任何 watch 会释放锁，超时后强制复位
const switchingFallbackDelay = 450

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
  clearSwitchingFallback()
  switching = true
  switchingFallbackTimer = setTimeout(() => {
    switchingFallbackTimer = null
    switching = false
  }, switchingFallbackDelay)
}

export function endMobileTabSwitchSoon(): void {
  clearSwitchingFallback()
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

function clearSwitchingFallback(): void {
  if (switchingFallbackTimer !== null) {
    clearTimeout(switchingFallbackTimer)
    switchingFallbackTimer = null
  }
}

export function saveMobileFeedTabScroll(tab: MobileFeedTabKey, scrollTop?: number): void {
  if (switching && scrollTop === undefined) {
    return
  }
  const raw = scrollTop !== undefined ? scrollTop : typeof window !== 'undefined' ? window.scrollY : 0
  mobileFeedTabScrollPositions[tab] = Math.max(0, Number.isFinite(raw) ? raw : 0)
}

export function getMobileFeedTabScroll(tab: MobileFeedTabKey): number {
  return mobileFeedTabScrollPositions[tab]
}

export function saveMobileAgentParkedScroll(scrollTop?: number): void {
  const raw = scrollTop !== undefined ? scrollTop : typeof window !== 'undefined' ? window.scrollY : 0
  mobileAgentParkedScroll.y = Math.max(0, Number.isFinite(raw) ? raw : 0)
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
  clearSwitchingFallback()
  if (typeof window !== 'undefined' && switchingReleaseFrame !== 0) {
    window.cancelAnimationFrame(switchingReleaseFrame)
    switchingReleaseFrame = 0
  }
  mobileFeedTabScrollPositions.subscriptions = 0
  mobileFeedTabScrollPositions.recommendations = 0
  mobileAgentParkedScroll.y = 0
  switching = false
  activeAgentSaveHook = null
}
