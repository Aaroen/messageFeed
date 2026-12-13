export interface ShellHeadroomOptions {
  topRevealThreshold?: number
  hideDistance?: number
  showDistance?: number
  minVisibleMs?: number
  now?: () => number
  onChange?: (hidden: boolean) => void
}

export interface ShellHeadroomController {
  readonly isHidden: () => boolean
  onScroll: (scrollTop: number) => boolean
  reset: (scrollTop?: number) => void
  show: () => void
  dispose: () => void
}

export function createShellHeadroom(options: ShellHeadroomOptions = {}): ShellHeadroomController {
  const topRevealThreshold = options.topRevealThreshold ?? 48
  const hideDistance = options.hideDistance ?? 10
  const showDistance = options.showDistance ?? 12
  const minVisibleMs = options.minVisibleMs ?? 3000
  const now = options.now ?? (() => Date.now())

  let hidden = false
  let lastY = 0
  let accumDown = 0
  let accumUp = 0
  let shownAt = now()
  let pendingHideTimer: ReturnType<typeof setTimeout> | null = null

  function setHidden(next: boolean) {
    if (hidden === next) {
      return
    }
    hidden = next
    options.onChange?.(next)
  }

  function clearPendingHide() {
    if (pendingHideTimer === null) {
      return
    }
    clearTimeout(pendingHideTimer)
    pendingHideTimer = null
  }

  function showImmediate(refreshShownAt = false) {
    clearPendingHide()
    if (hidden || refreshShownAt) {
      shownAt = now()
    }
    setHidden(false)
  }

  function requestHide() {
    if (hidden) {
      return
    }
    const remaining = minVisibleMs - (now() - shownAt)
    if (remaining <= 0) {
      clearPendingHide()
      setHidden(true)
      return
    }
    if (pendingHideTimer !== null) {
      return
    }
    pendingHideTimer = setTimeout(() => {
      pendingHideTimer = null
      if (!hidden && lastY > topRevealThreshold) {
        setHidden(true)
      }
    }, remaining)
  }

  function onScroll(rawScrollTop: number): boolean {
    const y = Math.max(0, Number.isFinite(rawScrollTop) ? rawScrollTop : 0)
    const delta = y - lastY
    lastY = y

    if (y <= topRevealThreshold) {
      accumDown = 0
      accumUp = 0
      showImmediate()
      return hidden
    }

    if (delta > 0) {
      accumUp = 0
      accumDown += delta
      if (accumDown >= hideDistance) {
        requestHide()
      }
    } else if (delta < 0) {
      accumDown = 0
      accumUp -= delta
      if (accumUp >= showDistance) {
        clearPendingHide()
        if (hidden) {
          showImmediate()
        }
      }
    }

    return hidden
  }

  function reset(scrollTop = 0) {
    lastY = Math.max(0, Number.isFinite(scrollTop) ? scrollTop : 0)
    accumDown = 0
    accumUp = 0
    showImmediate(true)
  }

  function show() {
    accumDown = 0
    accumUp = 0
    showImmediate(true)
  }

  function dispose() {
    clearPendingHide()
  }

  return {
    isHidden: () => hidden,
    onScroll,
    reset,
    show,
    dispose,
  }
}
