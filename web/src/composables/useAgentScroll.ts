import { onBeforeUnmount, onMounted, ref, type Ref } from 'vue'

import { isMobileTabSwitching } from '@/composables/useMobileTabScroll'

const documentScrollQuery = '(max-width: 799px)'

export type AgentScrollPosition = { scrollTop: number; followBottom: boolean }

type UseAgentScrollOptions = {
  isActive?: () => boolean
}

function documentScrollMode() {
  // 移动端与推荐/订阅一致走主文档滚动，浏览器才能在上下滑动时自动收起地址栏
  return typeof window !== 'undefined' && window.matchMedia(documentScrollQuery).matches
}

function scrollingRoot() {
  return document.scrollingElement || document.documentElement
}

function scrollWindowInstantRaw(value: number) {
  const target = Math.max(0, Number.isFinite(value) ? value : 0)
  if (typeof window === 'undefined' || typeof window.scrollTo !== 'function') return
  try {
    window.scrollTo({ top: target, left: 0, behavior: 'instant' as ScrollBehavior })
  } catch {
    window.scrollTo(0, target)
  }
}

export function useAgentScroll(element: Ref<HTMLElement | null>, options?: UseAgentScrollOptions) {
  const followBottom = ref(true)
  const positions = new Map<number, AgentScrollPosition>()
  let frame = 0
  let restoreFrame = 0
  let restoring = false

  function metrics() {
    const area = element.value
    if (area && !documentScrollMode()) {
      return { scrollTop: area.scrollTop, scrollHeight: area.scrollHeight, clientHeight: area.clientHeight }
    }
    const root = scrollingRoot()
    return { scrollTop: root.scrollTop, scrollHeight: root.scrollHeight, clientHeight: root.clientHeight }
  }

  function maxScrollTop() {
    const { scrollHeight, clientHeight } = metrics()
    return Math.max(0, scrollHeight - clientHeight)
  }

  function applyScrollTop(value: number) {
    const area = element.value
    if (area && !documentScrollMode()) {
      area.scrollTop = Math.max(0, value)
      return
    }
    scrollWindowInstantRaw(value)
  }

  function handleScroll() {
    if (restoring || isMobileTabSwitching()) return
    if (options?.isActive && !options.isActive()) return
    const { scrollTop, scrollHeight, clientHeight } = metrics()
    followBottom.value = scrollHeight - scrollTop - clientHeight < 80
  }

  function readScrollHeight() {
    return metrics().scrollHeight
  }

  function shiftScrollTop(delta: number) {
    const area = element.value
    if (area && !documentScrollMode()) {
      area.scrollTop += delta
      return
    }
    window.scrollBy(0, delta)
  }

  function scrollBottom(force = false) {
    if (force) followBottom.value = true
    if (!followBottom.value || frame) return
    frame = requestAnimationFrame(() => {
      frame = 0
      if (!followBottom.value) return
      if (options?.isActive && !options.isActive()) return
      applyScrollTop(maxScrollTop())
    })
  }

  function saveScrollPosition(id: number) {
    if (!id || restoring) return
    positions.set(id, { scrollTop: metrics().scrollTop, followBottom: followBottom.value })
  }

  function savedScrollPosition(id: number) {
    return positions.get(id)
  }

  function restoreScrollPosition(id: number, onSettled?: () => void) {
    const saved = positions.get(id)
    cancelAnimationFrame(frame)
    frame = 0
    cancelAnimationFrame(restoreFrame)
    restoreFrame = 0
    restoring = true
    const max = maxScrollTop()
    if (saved && !saved.followBottom) {
      followBottom.value = false
      applyScrollTop(max > 0 ? Math.min(saved.scrollTop, max) : saved.scrollTop)
    } else {
      followBottom.value = true
      applyScrollTop(max)
    }
    restoreFrame = requestAnimationFrame(() => {
      restoreFrame = 0
      if (options?.isActive && !options.isActive()) {
        restoring = false
        onSettled?.()
        return
      }
      const nextMax = maxScrollTop()
      if (saved && !saved.followBottom) {
        applyScrollTop(Math.min(saved.scrollTop, nextMax))
      } else {
        applyScrollTop(nextMax)
      }
      followBottom.value = saved ? saved.followBottom : true
      restoring = false
      onSettled?.()
    })
  }

  onMounted(() => window.addEventListener('scroll', handleScroll, { passive: true }))
  onBeforeUnmount(() => {
    cancelAnimationFrame(frame)
    cancelAnimationFrame(restoreFrame)
    window.removeEventListener('scroll', handleScroll)
  })

  return { followBottom, handleScroll, scrollBottom, readScrollHeight, shiftScrollTop, saveScrollPosition, savedScrollPosition, restoreScrollPosition }
}
