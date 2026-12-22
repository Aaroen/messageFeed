import { onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'

import { isMobileTabSwitching } from '@/composables/useMobileTabScroll'

const documentScrollQuery = '(max-width: 799px)'
const nearBottomThreshold = 80
const userScrollUpThreshold = 2
const userTouchUpThreshold = 6
const programmaticWindowMs = 150

export type AgentScrollPosition = { scrollTop: number; followBottom: boolean }

type UseAgentScrollOptions = {
  isActive?: () => boolean
  content?: Ref<HTMLElement | null>
}

function documentScrollMode() {
  // 移动端与推荐/订阅一致走主文档滚动，浏览器才能在上下滑动时自动收起地址栏
  return typeof window !== 'undefined' && window.matchMedia(documentScrollQuery).matches
}

function scrollingRoot() {
  return document.scrollingElement || document.documentElement
}

function visibleViewportHeight() {
  if (typeof window === 'undefined') return 0
  const viewport = window.visualViewport
  if (viewport && Number.isFinite(viewport.height) && viewport.height > 0) return viewport.height
  return window.innerHeight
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
  let pendingFrame = false
  let restoreFrame = 0
  let restoring = false
  let lastScrollTop = 0
  let programmaticScrollTop: number | null = null
  let programmaticTimer: ReturnType<typeof setTimeout> | null = null
  let observer: ResizeObserver | null = null
  let touchStartY: number | null = null

  function metrics() {
    const area = element.value
    if (area && !documentScrollMode()) {
      return { scrollTop: area.scrollTop, scrollHeight: area.scrollHeight, clientHeight: area.clientHeight }
    }
    const root = scrollingRoot()
    const viewportHeight = visibleViewportHeight()
    // 软键盘弹出时可见高度小于滚动根高度，取较小值才能把最后一条消息留在键盘上方
    const clientHeight = viewportHeight > 0 ? Math.min(root.clientHeight || viewportHeight, viewportHeight) : root.clientHeight
    return { scrollTop: root.scrollTop, scrollHeight: root.scrollHeight, clientHeight }
  }

  function maxScrollTop() {
    const { scrollHeight, clientHeight } = metrics()
    return Math.max(0, scrollHeight - clientHeight)
  }

  function markProgrammatic(value: number) {
    programmaticScrollTop = Math.max(0, value)
    if (programmaticTimer) clearTimeout(programmaticTimer)
    programmaticTimer = setTimeout(() => {
      programmaticScrollTop = null
      programmaticTimer = null
    }, programmaticWindowMs)
  }

  function applyScrollTop(value: number) {
    const target = Math.max(0, value)
    const area = element.value
    markProgrammatic(target)
    if (area && !documentScrollMode()) {
      area.scrollTop = target
      lastScrollTop = area.scrollTop
      return
    }
    scrollWindowInstantRaw(target)
    lastScrollTop = target
  }

  function handleScroll() {
    const { scrollTop, scrollHeight, clientHeight } = metrics()
    const previous = lastScrollTop
    lastScrollTop = scrollTop
    if (restoring || isMobileTabSwitching()) return
    if (options?.isActive && !options.isActive()) return
    const programmatic = programmaticScrollTop !== null && Math.abs(scrollTop - programmaticScrollTop) <= 4
    if (!programmatic && previous - scrollTop > userScrollUpThreshold) {
      // 用户主动上滑时立即停止跟随，避免流式输出把阅读位置拉回底部
      followBottom.value = false
      return
    }
    followBottom.value = scrollHeight - scrollTop - clientHeight <= nearBottomThreshold
  }

  function acceptsPointerIntent(target: EventTarget | null) {
    if (!(target instanceof Node)) return true
    if (target instanceof Element && target.closest('dialog')) return false
    const area = element.value
    if (area && area.contains(target)) return true
    return documentScrollMode()
  }

  function handleWheel(event: WheelEvent) {
    if (!acceptsPointerIntent(event.target)) return
    if (event.deltaY < 0) followBottom.value = false
  }

  function handleTouchStart(event: TouchEvent) {
    touchStartY = acceptsPointerIntent(event.target) ? (event.touches[0]?.clientY ?? null) : null
  }

  function handleTouchMove(event: TouchEvent) {
    if (touchStartY === null) return
    if (!acceptsPointerIntent(event.target)) return
    const current = event.touches[0]?.clientY
    if (current === undefined) return
    // 手指下滑对应内容上移，视为用户要往前阅读
    if (current - touchStartY > userTouchUpThreshold) followBottom.value = false
  }

  function handleTouchEnd() {
    touchStartY = null
  }

  function handleViewportChange() {
    if (!documentScrollMode()) return
    if (options?.isActive && !options.isActive()) return
    if (!followBottom.value) return
    scrollBottom()
  }

  function readScrollHeight() {
    return metrics().scrollHeight
  }

  function shiftScrollTop(delta: number) {
    const area = element.value
    if (area && !documentScrollMode()) {
      area.scrollTop += delta
      lastScrollTop = area.scrollTop
      return
    }
    window.scrollBy(0, delta)
    lastScrollTop = metrics().scrollTop
  }

  function scrollBottom(force = false) {
    if (force) followBottom.value = true
    if (!followBottom.value) return
    if (frame) {
      // 同一帧内连续请求时记录待补帧，执行时再读取最新高度
      pendingFrame = true
      return
    }
    frame = requestAnimationFrame(() => {
      frame = 0
      const again = pendingFrame
      pendingFrame = false
      if (!followBottom.value) return
      if (options?.isActive && !options.isActive()) return
      applyScrollTop(maxScrollTop())
      if (again) scrollBottom()
    })
  }

  function attachContentObserver() {
    observer?.disconnect()
    observer = null
    if (typeof ResizeObserver === 'undefined') return
    const content = options?.content?.value
    const area = element.value
    if (!content && !area) return
    observer = new ResizeObserver(() => { scrollBottom() })
    if (content) observer.observe(content)
    if (area && area !== content) observer.observe(area)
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
    pendingFrame = false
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

  watch(() => options?.content?.value ?? null, () => { attachContentObserver() }, { flush: 'post' })

  onMounted(() => {
    lastScrollTop = metrics().scrollTop
    window.addEventListener('scroll', handleScroll, { passive: true })
    window.addEventListener('wheel', handleWheel, { passive: true })
    window.addEventListener('touchstart', handleTouchStart, { passive: true })
    window.addEventListener('touchmove', handleTouchMove, { passive: true })
    window.addEventListener('touchend', handleTouchEnd, { passive: true })
    window.addEventListener('touchcancel', handleTouchEnd, { passive: true })
    window.visualViewport?.addEventListener('resize', handleViewportChange)
    window.visualViewport?.addEventListener('scroll', handleViewportChange)
    attachContentObserver()
  })

  onBeforeUnmount(() => {
    cancelAnimationFrame(frame)
    cancelAnimationFrame(restoreFrame)
    frame = 0
    restoreFrame = 0
    pendingFrame = false
    observer?.disconnect()
    observer = null
    if (programmaticTimer) clearTimeout(programmaticTimer)
    programmaticTimer = null
    window.removeEventListener('scroll', handleScroll)
    window.removeEventListener('wheel', handleWheel)
    window.removeEventListener('touchstart', handleTouchStart)
    window.removeEventListener('touchmove', handleTouchMove)
    window.removeEventListener('touchend', handleTouchEnd)
    window.removeEventListener('touchcancel', handleTouchEnd)
    window.visualViewport?.removeEventListener('resize', handleViewportChange)
    window.visualViewport?.removeEventListener('scroll', handleViewportChange)
  })

  return { followBottom, handleScroll, scrollBottom, readScrollHeight, shiftScrollTop, saveScrollPosition, savedScrollPosition, restoreScrollPosition }
}
