import { describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import type { AgentActivity, AgentStreamItem, AgentWorkspace } from '@/api/assistant'
import AgentComposer from '@/components/agent/AgentComposer.vue'
import AgentReasoningStream from '@/components/agent/AgentReasoningStream.vue'
import AgentTurnActivity from '@/components/agent/AgentTurnActivity.vue'
import { applyStreamEvent, assistantErrorMessage, flattenRuns, isProactiveTurn, liveTurnText, readableActivityText, runLabel, runRoleLabel, subagentRuns , extractApprovalTokens, formatCompactDuration, isReasoningStreamItem, stripApprovalURLs, withoutProactiveTurns } from './assistant'

describe('助理事件与执行树', () => {
  it('以用户可读提示展示模型繁忙和核验失败', () => {
    expect(assistantErrorMessage('最终回答质量校验未通过。: 模型流式调用失败：{"response":{"error":{"message":"This model is currently experiencing high demand."}}}')).toBe('所选模型当前繁忙，本次回答未能完成，请稍后再次发送。')
    expect(assistantErrorMessage('最终回答质量校验未通过。: evaluation citation is absent from complete source body')).toBe('回答未能通过资料或格式核验，请重新发送或补充要求。')
    expect(assistantErrorMessage('当前 IP 今日已达到 20 次游客请求额度')).toBe('当前 IP 今日已达到 20 次游客请求额度')
  })

  it('侧栏只包含子代理任务', () => {
    const runs = [
      { id: 1, parent_run_id: 0, kind: 'controller' },
      { id: 2, parent_run_id: 1, kind: 'model', stage: 'route' },
      { id: 3, parent_run_id: 1, kind: 'tool', capability: 'web.search' },
      { id: 4, parent_run_id: 1, kind: 'subagent', title: '独立收集资料' },
      { id: 5, parent_run_id: 6, kind: 'model', stage: 'generation' },
      { id: 6, parent_run_id: 4, kind: 'tool', capability: 'web.search' },
    ] as AgentActivity[]
    expect(subagentRuns(runs).map((run) => run.id)).toEqual([4])
    expect(subagentRuns(runs.slice(0, 3))).toEqual([])
    expect(runLabel(runs[2]!)).toBe('搜索网页')
    expect(readableActivityText('{"task_packet":{"stage":"route"}}')).toBe('')
    expect(readableActivityText('```json\n{"route":"direct"}\n```')).toBe('')
    expect(readableActivityText('已经读取相关资讯。')).toBe('已经读取相关资讯。')
    expect(readableActivityText('资讯标题\nEvidence ref：item:123\n发布时间：2026-11-17')).toBe('资讯标题\n发布时间：2026-11-17')
  })

  it('区分主代理、模型阶段、工具调用和子代理', () => {
    const run = { kind: 'controller' } as AgentActivity
    expect(runRoleLabel(run)).toBe('主代理')
    run.kind = 'model'
    expect(runRoleLabel(run)).toBe('模型调用')
    run.kind = 'tool'
    expect(runRoleLabel(run)).toBe('工具调用')
    run.kind = 'subagent'
    expect(runRoleLabel(run)).toBe('子代理')
  })

  it('将完整条目替换增量并隔离不同运行', () => {
    const items: AgentStreamItem[] = []
    applyStreamEvent(items, { id: 1, session_id: 1, turn_id: 2, run_id: 3, kind: 'text', item_id: 'message', name: '', delta: '片段', metadata: { stage: 'generation' } })
    applyStreamEvent(items, { id: 2, session_id: 1, turn_id: 2, run_id: 3, kind: 'text', item_id: 'message', name: '', delta: '完整回答', metadata: { replace: true, phase: 'final_answer' } })
    applyStreamEvent(items, { id: 3, session_id: 1, turn_id: 4, run_id: 5, kind: 'text', item_id: 'message', name: '', delta: '其他回合', metadata: { stage: 'generation' } })
    applyStreamEvent(items, { id: 4, session_id: 1, turn_id: 2, run_id: 6, kind: 'text', item_id: 'message', name: '', delta: '{"should_capture":false}', metadata: { stage: 'repair' } })
    expect(liveTurnText(items, 2)).toBe('完整回答')
    expect(items).toHaveLength(3)
  })

  it('识别并过滤主动引擎轮次及其运行记录、计划和事件项', () => {
    expect(isProactiveTurn({ input_text: '[主动引擎 · 每日早报]' })).toBe(true)
    expect(isProactiveTurn({ input_text: '  [主动引擎 · 每日晚报]' })).toBe(true)
    expect(isProactiveTurn({ input_text: '普通提问' })).toBe(false)
    const workspace = {
      session: { id: 1 },
      turns: [
        { id: 1, input_text: '普通提问' },
        { id: 2, input_text: '[主动引擎 · 每日早报]' },
      ],
      runs: [{ id: 10, turn_id: 1 }, { id: 11, turn_id: 2 }],
      plans: [{ id: 20, turn_id: 1 }, { id: 21, turn_id: 2 }],
      items: [{ turn_id: 1, item_id: 'answer' }, { turn_id: 2, item_id: 'digest' }],
      cursor: 9,
      has_more: false,
    } as unknown as AgentWorkspace
    const filtered = withoutProactiveTurns(workspace)
    expect(filtered.turns.map((turn) => turn.id)).toEqual([1])
    expect(filtered.runs.map((run) => run.id)).toEqual([10])
    expect(filtered.plans.map((plan) => plan.id)).toEqual([20])
    expect(filtered.items.map((item) => item.item_id)).toEqual(['answer'])
    expect(withoutProactiveTurns(filtered)).toBe(filtered)
  })

  it('在执行树中保留父子关系并处理缺失父节点和循环', () => {
    const runs = [{ id: 2, parent_run_id: 1 }, { id: 1, parent_run_id: 0 }, { id: 3, parent_run_id: 99 }, { id: 4, parent_run_id: 5 }, { id: 5, parent_run_id: 4 }] as AgentActivity[]
    const tree = flattenRuns(runs)
    expect(tree.map((entry) => entry.run.id)).toEqual([1, 2, 3, 4, 5])
    expect(tree[1]?.depth).toBe(1)
  })

  it('长思考收起后持续显示最新片段并保留手动展开状态', async () => {
    const props = reactive({ content: '正在核验资料。', active: true })
    const element = document.createElement('div')
    const app = createApp({ render: () => h(AgentReasoningStream, props) })
    app.mount(element)
    try {
      const details = element.querySelector('details')!
      expect(details.open).toBe(true)
      props.content = '资料核验过程。'.repeat(120) + '最新思考片段。'
      await nextTick()
      expect(details.open).toBe(false)
      expect(element.querySelector('.reasoning-tail')?.textContent).toContain('最新思考片段。')
      props.content += '继续读取正文。'
      await nextTick()
      expect(element.querySelector('.reasoning-tail')?.textContent).toContain('继续读取正文。')
      element.querySelector('summary')!.click()
      expect(details.open).toBe(true)
      await vi.waitFor(() => expect(element.querySelector('.reasoning-tail')).toBeNull())
      expect(element.querySelector('.reasoning-content')?.textContent).toContain('资料核验过程。'.repeat(120))
      props.active = false
      await nextTick()
      expect(details.open).toBe(true)
    } finally { app.unmount() }
  })

  it('执行过程默认折叠仅展示工作耗时，展开后才可见工具步骤与思考内容', async () => {
    const runs: AgentActivity[] = Array.from({ length: 7 }, (_, index) => ({
      id: index + 1, parent_run_id: 0, turn_id: 1, kind: 'model', status: 'succeeded', stage: 'planning',
      started_at: '2026-11-17T00:00:00Z', completed_at: '2026-11-17T00:00:04Z', updated_at: '2026-11-17T00:00:04Z',
    }))
    const items = [{ run_id: 7, turn_id: 1, item_id: 'turn-1-thinking', kind: 'thinking', content: '正在制定检索计划。', stage: 'generation', name: 'reasoning', phase: '', model_key: '' }] as AgentStreamItem[]
    const element = document.createElement('div')
    const app = createApp({ render: () => h(AgentTurnActivity, { runs, items, status: 'completed', replying: false }) })
    app.mount(element)
    try {
      await nextTick()
      const trigger = element.querySelector('.agy-trace-trigger') as HTMLButtonElement
      expect(trigger).toBeTruthy()
      expect(trigger.textContent).toContain('已用时 4s')
      expect(trigger.textContent).toContain('7 步骤')
      expect(element.querySelector('.agy-trace-body')).toBeNull()
      expect(element.textContent).not.toContain('正在制定检索计划。')

      trigger.click()
      await nextTick()
      expect(element.querySelector('.agy-trace-body')).toBeTruthy()
      expect(element.textContent).toContain('正在制定检索计划。')
      const durations = element.querySelectorAll('.agy-dur')
      expect(durations.length).toBe(7)
      expect(durations[0]?.textContent).toBe('4s')

      const thoughtBtn = element.querySelector('.agy-trace-body .agy-step-row .agy-step-head') as HTMLButtonElement
      expect(thoughtBtn.textContent).toContain('思考')
      thoughtBtn.click()
      await nextTick()
      expect(element.textContent).not.toContain('正在制定检索计划。')
    } finally { app.unmount() }
  })

  it('从对话文本中提取去重后的审批令牌、移除裸审批链接并识别 thinking 事件', () => {
    const text = '请确认：\nhttps://aroen.eu.cc/agent/approvals/-2EDHnoBF5KQOjcM5vb9ZbDJVLOZ8Vqhqu7oAw66xQM\n或点击[审批链接](/agent/approvals/-2EDHnoBF5KQOjcM5vb9ZbDJVLOZ8Vqhqu7oAw66xQM)'
    expect(extractApprovalTokens(text)).toEqual(['-2EDHnoBF5KQOjcM5vb9ZbDJVLOZ8Vqhqu7oAw66xQM'])
    expect(stripApprovalURLs(text)).not.toContain('/agent/approvals/')
    expect(isReasoningStreamItem({ kind: 'thinking' })).toBe(true)
    expect(isReasoningStreamItem({ kind: 'reasoning' })).toBe(true)
    expect(isReasoningStreamItem({ kind: 'text' })).toBe(false)
    expect(formatCompactDuration('2026-12-11T10:00:00Z', '2026-12-11T10:00:47Z')).toBe('47s')
    expect(formatCompactDuration('2026-12-11T10:00:00Z', '2026-12-11T10:06:00Z')).toBe('6m')
    expect(formatCompactDuration('2026-12-11T10:00:00Z', '2026-12-11T10:02:15Z')).toBe('2m 15s')
  })

  it('确认输入法候选词时保留草稿，支持键盘调节输入高度', async () => {
    const element = document.createElement('div')
    let submissions = 0
    const app = createApp({ render: () => h(AgentComposer, { label: '发送消息', modelValue: '草稿', onSubmit: () => { submissions += 1 } }) })
    app.mount(element)
    try {
      const input = element.querySelector('textarea')!
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', isComposing: true, bubbles: true }))
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', keyCode: 229, bubbles: true }))
      expect(submissions).toBe(0)
      expect(input.value).toBe('草稿')
      const handle = element.querySelector('[role="separator"]')!
      handle.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true }))
      await nextTick()
      expect(handle.getAttribute('aria-valuenow')).toBe('42')
      handle.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
      await nextTick()
      expect(handle.getAttribute('aria-valuenow')).toBe('26')
    } finally { app.unmount() }
  })
})
