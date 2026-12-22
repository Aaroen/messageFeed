import { createApp, h, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { useAgentScroll } from '@/composables/useAgentScroll'

type MetricsState = { scrollTop: number; scrollHeight: number; clientHeight: number }

class FakeResizeObserver {
  static instances: FakeResizeObserver[] = []
  observed: Element[] = []
  private readonly callback: ResizeObserverCallback

  constructor(callback: ResizeObserverCallback) {
    this.callback = callback
    FakeResizeObserver.instances.push(this)
  }

  observe(target: Element) {
    this.observed.push(target)
  }

  unobserve(target: Element) {
    this.observed = this.observed.filter((entry) => entry !== target)
  }

  disconnect() {
    this.observed = []
  }

  trigger() {
    this.callback([], this as unknown as ResizeObserver)
  }
}

let rafSeq = 0
const rafQueue = new Map<number, FrameRequestCallback>()

function flushRaf(rounds = 4) {
  for (let index = 0; index < rounds; index += 1) {
    if (!rafQueue.size) return
    const entries = [...rafQueue.entries()]
    rafQueue.clear()
    for (const [, callback] of entries) callback(0)
  }
}

function defineMetrics(target: Element, state: MetricsState) {
  Object.defineProperty(target, 'scrollTop', {
    configurable: true,
    get: () => state.scrollTop,
    set: (value: number) => { state.scrollTop = Math.max(0, value) },
  })
  Object.defineProperty(target, 'scrollHeight', { configurable: true, get: () => state.scrollHeight })
  Object.defineProperty(target, 'clientHeight', { configurable: true, get: () => state.clientHeight })
}

function stubMatchMedia(mobile: boolean) {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: mobile && query === '(max-width: 799px)',
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  }))
}

function stubDocumentScroll(docState: MetricsState) {
  defineMetrics(document.documentElement, docState)
  vi.stubGlobal('scrollTo', vi.fn((options: ScrollToOptions | number) => {
    const top = typeof options === 'number' ? options : (options.top ?? 0)
    docState.scrollTop = Math.max(0, top)
  }))
}

function stubVisualViewport(height: number) {
  const listeners = new Map<string, Set<() => void>>()
  const viewport = {
    height,
    offsetTop: 0,
    addEventListener: (type: string, listener: () => void) => {
      if (!listeners.has(type)) listeners.set(type, new Set())
      listeners.get(type)!.add(listener)
    },
    removeEventListener: (type: string, listener: () => void) => {
      listeners.get(type)?.delete(listener)
    },
  }
  Object.defineProperty(window, 'visualViewport', { configurable: true, value: viewport })
  return {
    setHeight(next: number) { viewport.height = next },
    notify(type: 'resize' | 'scroll') { listeners.get(type)?.forEach((listener) => listener()) },
  }
}

function mountComposable(options: { mobile?: boolean; elementState?: MetricsState } = {}) {
  stubMatchMedia(Boolean(options.mobile))
  const element = document.createElement('div')
  const content = document.createElement('div')
  const elementState = options.elementState ?? { scrollTop: 0, scrollHeight: 1000, clientHeight: 400 }
  const contentState = { scrollTop: 0, scrollHeight: 600, clientHeight: 600 }
  defineMetrics(element, elementState)
  defineMetrics(content, contentState)
  const elementRef = ref<HTMLElement | null>(null)
  const contentRef = ref<HTMLElement | null>(content)
  let api!: ReturnType<typeof useAgentScroll>
  const app = createApp({
    setup() {
      elementRef.value = element
      api = useAgentScroll(elementRef, { content: contentRef })
      return () => h('div')
    },
  })
  const root = document.createElement('div')
  document.body.appendChild(root)
  app.mount(root)
  return { app, api: () => api, element, elementState, content }
}

describe('useAgentScroll', () => {
  beforeEach(() => {
    rafSeq = 0
    rafQueue.clear()
    FakeResizeObserver.instances = []
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
      rafSeq += 1
      rafQueue.set(rafSeq, callback)
      return rafSeq
    })
    vi.stubGlobal('cancelAnimationFrame', (id: number) => { rafQueue.delete(id) })
    vi.stubGlobal('ResizeObserver', FakeResizeObserver)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    document.body.innerHTML = ''
  })

  it('桌面容器模式 scrollBottom(true) 贴底并合并同帧连续请求', () => {
    const mounted = mountComposable()
    mounted.api().scrollBottom(true)
    flushRaf()
    expect(mounted.elementState.scrollTop).toBe(600)

    mounted.elementState.scrollHeight = 1200
    mounted.api().scrollBottom()
    mounted.api().scrollBottom()
    flushRaf()
    expect(mounted.elementState.scrollTop).toBe(800)
    mounted.app.unmount()
  })

  it('followBottom 为 true 时 ResizeObserver 驱动的连续高度增长持续贴底', () => {
    const mounted = mountComposable()
    const observer = FakeResizeObserver.instances[FakeResizeObserver.instances.length - 1]!
    expect(observer.observed).toContain(mounted.content)

    mounted.elementState.scrollHeight = 1400
    observer.trigger()
    flushRaf()
    expect(mounted.elementState.scrollTop).toBe(1000)

    mounted.elementState.scrollHeight = 1800
    observer.trigger()
    flushRaf()
    expect(mounted.elementState.scrollTop).toBe(1400)
    mounted.app.unmount()
  })

  it('用户上滑超过 2px 立即停止跟随，后续增长不强拉', () => {
    const mounted = mountComposable()
    mounted.api().scrollBottom(true)
    flushRaf()
    expect(mounted.elementState.scrollTop).toBe(600)

    mounted.elementState.scrollTop = 594
    window.dispatchEvent(new Event('scroll'))
    expect(mounted.api().followBottom.value).toBe(false)

    mounted.elementState.scrollHeight = 1500
    FakeResizeObserver.instances[FakeResizeObserver.instances.length - 1]!.trigger()
    flushRaf()
    expect(mounted.elementState.scrollTop).toBe(594)
    mounted.app.unmount()
  })

  it('点击查看最新消息调用 scrollBottom(true) 强制恢复跟随并贴底', () => {
    const mounted = mountComposable()
    mounted.api().scrollBottom(true)
    flushRaf()
    mounted.elementState.scrollTop = 520
    window.dispatchEvent(new Event('scroll'))
    expect(mounted.api().followBottom.value).toBe(false)

    mounted.api().scrollBottom(true)
    flushRaf()
    expect(mounted.api().followBottom.value).toBe(true)
    expect(mounted.elementState.scrollTop).toBe(600)
    mounted.app.unmount()
  })

  it('用户滚回底部附近时自动恢复 followBottom', () => {
    const mounted = mountComposable()
    mounted.api().scrollBottom(true)
    flushRaf()
    mounted.elementState.scrollTop = 500
    window.dispatchEvent(new Event('scroll'))
    expect(mounted.api().followBottom.value).toBe(false)

    mounted.elementState.scrollTop = 594
    window.dispatchEvent(new Event('scroll'))
    expect(mounted.api().followBottom.value).toBe(true)
    mounted.app.unmount()
  })

  it('滚轮向上意图立即停止跟随', () => {
    const mounted = mountComposable()
    mounted.api().scrollBottom(true)
    flushRaf()
    window.dispatchEvent(new WheelEvent('wheel', { deltaY: -12 }))
    expect(mounted.api().followBottom.value).toBe(false)
    mounted.app.unmount()
  })

  it('移动端文档滚动结合 visualViewport 贴底并在键盘收起后重新贴底', () => {
    const docState: MetricsState = { scrollTop: 0, scrollHeight: 2000, clientHeight: 800 }
    stubDocumentScroll(docState)
    const viewport = stubVisualViewport(400)
    const mounted = mountComposable({ mobile: true })

    mounted.api().scrollBottom(true)
    flushRaf()
    expect(docState.scrollTop).toBe(1600)

    viewport.setHeight(800)
    viewport.notify('resize')
    flushRaf()
    expect(docState.scrollTop).toBe(1200)
    mounted.app.unmount()
  })

  it('移动端用户上滑后 visualViewport 变化不抢滚动', () => {
    const docState: MetricsState = { scrollTop: 0, scrollHeight: 2000, clientHeight: 800 }
    stubDocumentScroll(docState)
    const viewport = stubVisualViewport(400)
    const mounted = mountComposable({ mobile: true })

    mounted.api().scrollBottom(true)
    flushRaf()
    docState.scrollTop = 1500
    window.dispatchEvent(new Event('scroll'))
    expect(mounted.api().followBottom.value).toBe(false)

    viewport.setHeight(800)
    viewport.notify('resize')
    flushRaf()
    expect(docState.scrollTop).toBe(1500)
    mounted.app.unmount()
  })
})
