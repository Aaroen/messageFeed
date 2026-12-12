import { onBeforeUnmount, onMounted, ref, type Ref } from 'vue'

const documentScrollQuery = '(max-width: 799px)'

export type AgentScrollPosition = { scrollTop: number; followBottom: boolean }

function documentScrollMode() {
  return typeof window !== 'undefined' && window.matchMedia(documentScrollQuery).matches
}

function scrollingRoot() {
  return document.scrollingElement || document.documentElement
}

export function useAgentScroll(element: Ref<HTMLElement | null>) {
  const followBottom = ref(true)
  const positions = new Map<number, AgentScrollPosition>()
  let frame = 0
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
      area.scrollTop = value
      return
    }
    window.scrollTo(0, value)
  }

  function handleScroll() {
    if (restoring) return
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
      applyScrollTop(maxScrollTop())
    })
  }

  function saveScrollPosition(id: number) {
    positions.set(id, { scrollTop: metrics().scrollTop, followBottom: followBottom.value })
  }

  function savedScrollPosition(id: number) {
    return positions.get(id)
  }

  function restoreScrollPosition(id: number) {
    const saved = positions.get(id)
    cancelAnimationFrame(frame)
    frame = 0
    restoring = true
    if (saved && !saved.followBottom) {
      followBottom.value = false
      applyScrollTop(saved.scrollTop)
    } else {
      followBottom.value = true
      applyScrollTop(maxScrollTop())
    }
    requestAnimationFrame(() => {
      if (saved && !saved.followBottom) {
        applyScrollTop(Math.min(saved.scrollTop, maxScrollTop()))
      } else {
        applyScrollTop(maxScrollTop())
      }
      followBottom.value = saved ? saved.followBottom : true
      restoring = false
    })
  }

  onMounted(() => window.addEventListener('scroll', handleScroll, { passive: true }))
  onBeforeUnmount(() => {
    cancelAnimationFrame(frame)
    window.removeEventListener('scroll', handleScroll)
  })

  return { followBottom, handleScroll, scrollBottom, readScrollHeight, shiftScrollTop, saveScrollPosition, savedScrollPosition, restoreScrollPosition }
}
