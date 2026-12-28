import { createApp, h, nextTick, reactive } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'

import AgentComposer from '@/components/agent/AgentComposer.vue'

type ComposerProps = {
  draft?: string
  expand?: boolean
  disabled?: boolean
  onSubmit?: () => void
}

function mountComposer(initial: ComposerProps = {}) {
  const state = reactive({
    draft: initial.draft ?? '',
    expand: initial.expand ?? false,
  })
  const onSubmit = initial.onSubmit ?? vi.fn()
  const root = document.createElement('div')
  document.body.appendChild(root)
  const app = createApp({
    render: () => h(AgentComposer, {
      label: '发送给助理的消息',
      modelValue: state.draft,
      'onUpdate:modelValue': (value: string) => { state.draft = value },
      expand: state.expand,
      disabled: initial.disabled ?? false,
      onSubmit: () => {
        onSubmit()
      },
    }, {
      default: () => h('button', { type: 'button', class: 'toolbar-control' }, '模型'),
      send: () => h('button', { type: 'submit', class: 'test-send' }, '发送'),
    }),
  })
  app.mount(root)
  const form = root.querySelector('form.agent-composer') as HTMLFormElement
  const textarea = root.querySelector('textarea') as HTMLTextAreaElement
  const handle = root.querySelector('[role="separator"]') as HTMLElement
  return { app, root, form, textarea, handle, state, onSubmit }
}

async function flush() {
  await nextTick()
  await Promise.resolve()
  await nextTick()
}

describe('AgentComposer', () => {
  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('提交后失焦、清除展开状态并重置拖拽高度', async () => {
    const mounted = mountComposer({
      draft: '你好',
      onSubmit: () => { mounted.state.draft = '' },
    })
    const { form, textarea, handle, state } = mounted
    textarea.focus()
    handle.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true }))
    await flush()
    expect(form.classList.contains('is-expanded')).toBe(true)
    expect(handle.getAttribute('aria-valuenow')).toBe('42')

    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flush()

    expect(state.draft).toBe('')
    expect(form.classList.contains('is-expanded')).toBe(false)
    expect(form.classList.contains('is-drawer-interactive')).toBe(false)
    expect(document.activeElement).not.toBe(textarea)
    expect(handle.getAttribute('aria-valuenow')).toBe('26')
    mounted.app.unmount()
  })

  it('点击发送按钮提交后不会残留 interacting 展开状态', async () => {
    const mounted = mountComposer({
      draft: '点击发送',
      onSubmit: () => { mounted.state.draft = '' },
    })
    const { form, textarea } = mounted
    textarea.focus()
    await flush()
    expect(form.classList.contains('is-expanded')).toBe(true)

    const send = form.querySelector('button.test-send') as HTMLButtonElement
    send.click()
    await flush()

    expect(form.classList.contains('is-expanded')).toBe(false)
    expect(form.classList.contains('is-drawer-interactive')).toBe(false)
    expect(document.activeElement).not.toBe(textarea)
    mounted.app.unmount()
  })

  it('紧凑态点击输入区重新展开并聚焦 textarea', async () => {
    const mounted = mountComposer({
      draft: '再次输入',
      onSubmit: () => { mounted.state.draft = '' },
    })
    const { app, form, textarea } = mounted
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flush()
    expect(form.classList.contains('is-expanded')).toBe(false)

    const field = form.querySelector('.agent-composer-field') as HTMLElement
    field.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flush()

    expect(form.classList.contains('is-expanded')).toBe(true)
    expect(document.activeElement).toBe(textarea)
    app.unmount()
  })

  it('expand 为 true 时提交后保持展开，清空后自动折叠', async () => {
    const mounted = mountComposer({
      draft: '带附件',
      expand: true,
      onSubmit: () => { mounted.state.draft = '' },
    })
    const { app, form, state } = mounted
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flush()
    expect(form.classList.contains('is-expanded')).toBe(true)

    state.expand = false
    await flush()
    expect(form.classList.contains('is-expanded')).toBe(false)
    app.unmount()
  })

  it('发送失败恢复草稿后自然展开但不主动聚焦', async () => {
    const mounted = mountComposer({
      draft: '失败消息',
      onSubmit: () => { mounted.state.draft = '失败消息' },
    })
    const { app, form, textarea } = mounted
    textarea.focus()
    await flush()
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flush()

    expect(mounted.state.draft).toBe('失败消息')
    expect(form.classList.contains('is-expanded')).toBe(true)
    expect(document.activeElement).not.toBe(textarea)
    app.unmount()
  })

  it('未点击聚焦直接拉高输入框时立即切换为展开圆角与工具栏样式', async () => {
    const mounted = mountComposer({ draft: '' })
    const { app, form, textarea, handle } = mounted
    expect(form.classList.contains('is-expanded')).toBe(false)
    expect(document.activeElement).not.toBe(textarea)

    // 1. 键盘直接拉高（不先聚焦 textarea）
    handle.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true }))
    await flush()
    expect(handle.getAttribute('aria-valuenow')).toBe('42')
    expect(form.classList.contains('is-expanded')).toBe(true)
    expect(form.querySelector('.agent-composer-toolbar-send')).not.toBeNull()
    expect(form.querySelector('.agent-composer-inline-send')).toBeNull()

    // 点击外部失焦后，只要高度仍大于最小高度，保持展开圆角形态避免回退为大椭圆
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await flush()
    expect(form.classList.contains('is-expanded')).toBe(true)

    // 拉回最小高度后收起回紧凑胶囊
    handle.dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true }))
    await flush()
    expect(handle.getAttribute('aria-valuenow')).toBe('26')
    expect(form.classList.contains('is-expanded')).toBe(false)

    // 2. 指针直接拖拽把手（不先聚焦 textarea）
    const PointerCtor = typeof PointerEvent !== 'undefined' ? PointerEvent : MouseEvent
    const down = new PointerCtor('pointerdown', { button: 0, clientY: 200, bubbles: true })
    Object.defineProperty(down, 'pointerId', { value: 7 })
    handle.dispatchEvent(down)
    await flush()
    expect(form.classList.contains('is-expanded')).toBe(true)

    const up = new PointerCtor('pointerup', { button: 0, clientY: 140, bubbles: true })
    Object.defineProperty(up, 'pointerId', { value: 7 })
    handle.dispatchEvent(up)
    await flush()
    expect(handle.getAttribute('aria-valuenow')).toBe('86')
    expect(form.classList.contains('is-expanded')).toBe(true)
    expect(form.querySelector('.agent-composer-toolbar-send')).not.toBeNull()
    expect(form.querySelector('.agent-composer-inline-send')).toBeNull()
    expect(document.activeElement).toBe(textarea)

    // 拖回最小高度并失焦后自然收起回紧凑胶囊
    textarea.blur()
    const down2 = new PointerCtor('pointerdown', { button: 0, clientY: 140, bubbles: true })
    Object.defineProperty(down2, 'pointerId', { value: 8 })
    handle.dispatchEvent(down2)
    const up2 = new PointerCtor('pointerup', { button: 0, clientY: 240, bubbles: true })
    Object.defineProperty(up2, 'pointerId', { value: 8 })
    handle.dispatchEvent(up2)
    await flush()
    expect(handle.getAttribute('aria-valuenow')).toBe('26')
    expect(form.classList.contains('is-expanded')).toBe(false)
    app.unmount()
  })
})
