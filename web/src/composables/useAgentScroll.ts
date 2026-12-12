import { onBeforeUnmount, onMounted, ref, type Ref } from 'vue'

const documentScrollQuery = '(max-width: 799px)'

function documentScrollMode() {
  return typeof window !== 'undefined' && window.matchMedia(documentScrollQuery).matches
}

function scrollingRoot() {
  return document.scrollingElement || document.documentElement
}

export function useAgentScroll(element: Ref<HTMLElement | null>) {
  const followBottom = ref(true)
  let frame = 0

  function metrics() {
    const area = element.value
    if (area && !documentScrollMode()) {
      return { scrollTop: area.scrollTop, scrollHeight: area.scrollHeight, clientHeight: area.clientHeight }
    }
    const root = scrollingRoot()
    return { scrollTop: root.scrollTop, scrollHeight: root.scrollHeight, clientHeight: root.clientHeight }
  }

  function handleScroll() {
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
      const area = element.value
      if (area && !documentScrollMode()) {
        area.scrollTop = area.scrollHeight
        return
      }
      window.scrollTo(0, scrollingRoot().scrollHeight)
    })
  }

  onMounted(() => window.addEventListener('scroll', handleScroll, { passive: true }))
  onBeforeUnmount(() => {
    cancelAnimationFrame(frame)
    window.removeEventListener('scroll', handleScroll)
  })

  return { followBottom, handleScroll, scrollBottom, readScrollHeight, shiftScrollTop }
}
