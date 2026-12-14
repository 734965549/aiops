import { describe, expect, it } from 'vitest'
import { canDefineReleaseSteps, changeNextStatuses, changeTransitionLabel } from './changeStateMachine'

// 通用流转表覆盖审批后生命周期，与 internal/change/domain/change.go CanTransition 对齐；
// draft/pending_approval 的后端合法流转（提交审批/审批裁决）走专用流程，不进通用按钮。
describe('changeNextStatuses 变更状态机（审批后生命周期）', () => {
  it('approved can schedule or cancel', () => {
    expect(changeNextStatuses('approved')).toEqual(['scheduled', 'cancelled'])
  })

  it('scheduled can start releasing or cancel', () => {
    expect(changeNextStatuses('scheduled')).toEqual(['releasing', 'cancelled'])
  })

  it('releasing can verify or roll back — but never cancel directly', () => {
    // 安全语义：进行中的变更不能凭空消失，必须先回滚。
    expect(changeNextStatuses('releasing')).toEqual(['verifying', 'rolled_back'])
    expect(changeNextStatuses('releasing')).not.toContain('cancelled')
  })

  it('verifying can complete or roll back — but never cancel directly', () => {
    expect(changeNextStatuses('verifying')).toEqual(['done', 'rolled_back'])
    expect(changeNextStatuses('verifying')).not.toContain('cancelled')
  })

  it('draft and pending_approval expose no generic transition buttons', () => {
    // draft -> pending_approval 走提交审批专用流；pending_approval 裁决由审批引擎驱动。
    expect(changeNextStatuses('draft')).toEqual([])
    expect(changeNextStatuses('pending_approval')).toEqual([])
  })

  it('terminal states expose no transitions', () => {
    for (const s of ['done', 'rolled_back', 'cancelled']) {
      expect(changeNextStatuses(s)).toEqual([])
    }
  })

  it('unknown status yields no buttons', () => {
    expect(changeNextStatuses('')).toEqual([])
  })
})

describe('canDefineReleaseSteps 步骤定义窗口', () => {
  it('editable in draft/approved/scheduled only', () => {
    expect(canDefineReleaseSteps('draft')).toBe(true)
    expect(canDefineReleaseSteps('approved')).toBe(true)
    expect(canDefineReleaseSteps('scheduled')).toBe(true)
  })

  it('frozen once releasing starts', () => {
    for (const s of ['pending_approval', 'releasing', 'verifying', 'done', 'rolled_back', 'cancelled', '']) {
      expect(canDefineReleaseSteps(s)).toBe(false)
    }
  })
})

describe('changeTransitionLabel', () => {
  it('labels every reachable transition target', () => {
    expect(changeTransitionLabel('scheduled')).toBe('确认排期')
    expect(changeTransitionLabel('releasing')).toBe('开始发布')
    expect(changeTransitionLabel('verifying')).toBe('进入验证')
    expect(changeTransitionLabel('done')).toBe('验证通过完成')
    expect(changeTransitionLabel('rolled_back')).toBe('执行回滚')
    expect(changeTransitionLabel('cancelled')).toBe('取消变更')
  })

  it('falls back to raw status for unknown targets', () => {
    expect(changeTransitionLabel('other')).toBe('other')
  })
})
