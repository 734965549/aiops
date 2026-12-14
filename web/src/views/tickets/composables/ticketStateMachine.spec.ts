import { describe, expect, it } from 'vitest'
import { ticketNextStatuses, ticketTransitionLabel } from './ticketStateMachine'

// 表内容必须与 internal/ticket/domain/ticket.go validTransitions 逐条一致；
// 若后端状态机演进，本测试失败即为前后端漂移信号。
describe('ticketNextStatuses 工单状态机（对齐后端 validTransitions）', () => {
  it('open can start progress or close directly', () => {
    expect(ticketNextStatuses('open')).toEqual(['in_progress', 'closed'])
  })

  it('in_progress can resolve or fall back to open', () => {
    expect(ticketNextStatuses('in_progress')).toEqual(['resolved', 'open'])
  })

  it('resolved can be rejected back to in_progress or closed', () => {
    expect(ticketNextStatuses('resolved')).toEqual(['in_progress', 'closed'])
  })

  it('closed is terminal with no transitions', () => {
    expect(ticketNextStatuses('closed')).toEqual([])
  })

  it('unknown status yields no buttons rather than leaking invalid actions', () => {
    expect(ticketNextStatuses('')).toEqual([])
    expect(ticketNextStatuses('nonexistent')).toEqual([])
  })
})

describe('ticketTransitionLabel', () => {
  it('labels every reachable transition target', () => {
    expect(ticketTransitionLabel('in_progress')).toBe('开始处理')
    expect(ticketTransitionLabel('resolved')).toBe('标记解决')
    expect(ticketTransitionLabel('closed')).toBe('关闭')
    expect(ticketTransitionLabel('open')).toBe('退回未开始')
  })

  it('falls back to raw status for unknown targets', () => {
    expect(ticketTransitionLabel('other')).toBe('other')
  })
})
