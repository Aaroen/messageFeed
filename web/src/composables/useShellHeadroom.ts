export interface ShellHeadroomOptions {
  topRevealThreshold?: number
  hideDistance?: number
  showDistance?: number
  onChange?: (hidden: boolean) => void
}

export interface ShellHeadroomController {
  readonly isHidden: () => boolean
  onScroll: (scrollTop: number) => boolean
  reset: (scrollTop?: number) => void
  show: () => void
}

export function createShellHeadroom(options: ShellHeadroomOptions = {}): ShellHeadroomController {
  const topRevealThreshold = options.topRevealThreshold ?? 48
  const hideDistance = options.hideDistance ?? 10
  const showDistance = options.showDistance ?? 12

  let hidden = false
  let lastY = 0
  let accumDown = 0
  let accumUp = 0

  function setHidden(next: boolean) {
    if (hidden === next) {
      return
    }
    hidden = next
    options.onChange?.(next)
  }

  function onScroll(rawScrollTop: number): boolean {
    const y = Math.max(0, Number.isFinite(rawScrollTop) ? rawScrollTop : 0)
    const delta = y - lastY
    lastY = y

    if (y <= topRevealThreshold) {
      accumDown = 0
      accumUp = 0
      setHidden(false)
      return hidden
    }

    if (delta > 0) {
      accumUp = 0
      accumDown += delta
      if (accumDown >= hideDistance) {
        setHidden(true)
      }
    } else if (delta < 0) {
      accumDown = 0
      accumUp -= delta
      if (accumUp >= showDistance) {
        setHidden(false)
      }
    }

    return hidden
  }

  function reset(scrollTop = 0) {
    lastY = Math.max(0, Number.isFinite(scrollTop) ? scrollTop : 0)
    accumDown = 0
    accumUp = 0
    setHidden(false)
  }

  function show() {
    accumDown = 0
    accumUp = 0
    setHidden(false)
  }

  return {
    isHidden: () => hidden,
    onScroll,
    reset,
    show,
  }
}
