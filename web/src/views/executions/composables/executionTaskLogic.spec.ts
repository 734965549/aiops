import { describe, expect, it } from 'vitest'
import {
  buildExecutionAIContext,
  buildStepOrderById,
  canConfirmStatus,
  canExecuteStatus,
  canOverrideMediumAtConfirm,
  confirmHintText,
  formatDepends,
  formatJsonBrief,
  isConfirmTextValid,
  sourceLabel,
  statusColor,
  statusLabel,
  stepRowClass,
  stepStatusColor,
  taskCommandSpecId,
  taskCurrentMediumId,
  attemptLabel,
  canRetryStep,
  isToleratedFailure,
  retryNeedsConfirm,
  skipReasonLabel,
  toleratedFailureCount
} from './executionTaskLogic'
import type { ExecutionStep, ExecutionTask } from '@/api/execution'

describe('statusLabel/statusColor 状态映射', () => {
  it('covers the full state machine including rollback states', () => {
    expect(statusLabel('pending_approval')).toBe('审批中')
    expect(statusLabel('pending_confirm')).toBe('待确认')
    expect(statusLabel('pending_execute')).toBe('待执行')
    expect(statusLabel('running')).toBe('执行中')
    expect(statusLabel('success')).toBe('成功')
    expect(statusLabel('failed')).toBe('失败')
    expect(statusLabel('cancelled')).toBe('已取消')
    expect(statusLabel('rollback_pending')).toBe('回滚待确认')
    expect(statusLabel('rollback_running')).toBe('回滚中')
    expect(statusLabel('rolled_back')).toBe('已回滚')
    expect(statusLabel('rollback_failed')).toBe('回滚失败')
  })

  it('falls back to raw status for unknown values', () => {
    expect(statusLabel('some_future_status')).toBe('some_future_status')
    expect(statusColor('some_future_status')).toBe('gray')
  })

  it('pins semantic colors for key states', () => {
    expect(statusColor('pending_approval')).toBe('purple')
    expect(statusColor('pending_confirm')).toBe('orangered')
    expect(statusColor('success')).toBe('green')
    expect(statusColor('failed')).toBe('red')
    expect(statusColor('cancelled')).toBe('gray')
  })
})

describe('stepStatusColor', () => {
  it('maps step states and falls back to gray', () => {
    expect(stepStatusColor('pending')).toBe('gray')
    expect(stepStatusColor('running')).toBe('arcoblue')
    expect(stepStatusColor('success')).toBe('green')
    expect(stepStatusColor('failed')).toBe('red')
    expect(stepStatusColor('unknown')).toBe('gray')
  })
})

describe('sourceLabel 来源标签', () => {
  it('truncates alert source_id to 8 chars with ellipsis', () => {
    expect(sourceLabel({ source_type: 'alert', source_id: 'alert-abcdef1234567890' })).toBe('告警 alert-ab…')
  })

  it('degrades to bare alert label when source_id missing', () => {
    expect(sourceLabel({ source_type: 'alert' })).toBe('告警')
  })

  it('returns raw source_type for non-alert sources', () => {
    expect(sourceLabel({ source_type: 'manual' })).toBe('manual')
    expect(sourceLabel({ source_type: 'ai_conversation' })).toBe('ai_conversation')
    expect(sourceLabel({ source_type: 'inspection' })).toBe('inspection')
  })

  it('renders dash for empty source_type', () => {
    expect(sourceLabel({ source_type: '' })).toBe('—')
  })
})

describe('formatDepends 依赖翻译（批次 13）', () => {
  const steps = [
    { id: 'uuid-1', step_order: 1 },
    { id: 'uuid-2', step_order: 2 },
    { id: 'uuid-3', step_order: 3 }
  ] as ExecutionStep[]

  it('translates step_id UUIDs to readable #step_order references', () => {
    const orderById = buildStepOrderById(steps)
    expect(formatDepends(['uuid-1', 'uuid-3'], orderById)).toBe('#1, #3')
  })

  it('renders #? for ids missing from the map instead of leaking UUIDs', () => {
    const orderById = buildStepOrderById(steps)
    expect(formatDepends(['uuid-1', 'uuid-unknown'], orderById)).toBe('#1, #?')
  })

  it('handles empty steps and empty deps', () => {
    expect(buildStepOrderById(undefined)).toEqual({})
    expect(formatDepends([], {})).toBe('')
  })
})

describe('formatJsonBrief', () => {
  it('renders dash for empty or missing objects', () => {
    expect(formatJsonBrief(undefined)).toBe('—')
    expect(formatJsonBrief({})).toBe('—')
  })

  it('renders full json when within 80 chars', () => {
    expect(formatJsonBrief({ a: 1 })).toBe('{"a":1}')
  })

  it('truncates beyond 80 chars with ellipsis', () => {
    const big = { key: 'x'.repeat(100) }
    const out = formatJsonBrief(big)
    expect(out.length).toBe(81)
    expect(out.endsWith('…')).toBe(true)
  })
})

describe('状态门禁 canConfirm/canExecute', () => {
  it('only pending_confirm is confirmable/rejectable', () => {
    expect(canConfirmStatus('pending_confirm')).toBe(true)
    for (const s of ['pending_execute', 'running', 'success', 'failed', 'cancelled', 'rollback_pending', undefined, '']) {
      expect(canConfirmStatus(s)).toBe(false)
    }
  })

  it('only pending_execute is executable', () => {
    expect(canExecuteStatus('pending_execute')).toBe(true)
    for (const s of ['pending_confirm', 'running', 'success', 'failed', undefined, '']) {
      expect(canExecuteStatus(s)).toBe(false)
    }
  })
})

describe('CONFIRM 确认文本校验（大小写敏感）', () => {
  it('accepts exact CONFIRM only', () => {
    expect(isConfirmTextValid('CONFIRM')).toBe(true)
  })

  it('rejects case variants, whitespace padding and empty input', () => {
    for (const bad of ['confirm', 'Confirm', ' CONFIRM', 'CONFIRM ', 'CONFIRMm', '']) {
      expect(isConfirmTextValid(bad)).toBe(false)
    }
  })
})

describe('confirmHintText 风险提示', () => {
  it('uses risk-specific labels for critical/high/medium', () => {
    expect(confirmHintText('critical')).toContain('严重风险')
    expect(confirmHintText('high')).toContain('高风险')
    expect(confirmHintText('medium')).toContain('中风险')
  })

  it('falls back to generic label for low/unknown/missing risk', () => {
    expect(confirmHintText('low')).toContain('待确认')
    expect(confirmHintText(undefined)).toContain('待确认')
    expect(confirmHintText('')).toContain('待确认')
  })

  it('always instructs typing CONFIRM', () => {
    expect(confirmHintText('high')).toContain('输入 CONFIRM')
  })
})

describe('stepRowClass', () => {
  it('marks failed rows only', () => {
    expect(stepRowClass({ status: 'failed' })).toBe('step-row-failed')
    expect(stepRowClass({ status: 'success' })).toBe('')
    expect(stepRowClass({})).toBe('')
  })
})

describe('buildExecutionAIContext（ops/ai-contract.md §10.8）', () => {
  function task(partial: Partial<ExecutionTask>): ExecutionTask {
    return {
      id: 'task-1', name: '重启服务', source_type: 'manual', operation_type: 'script',
      risk_level: 'high', status: 'pending_confirm', parameters: {}, created_at: 0,
      ...partial
    }
  }

  it('carries alert_id only for alert-sourced tasks', () => {
    const ctx = buildExecutionAIContext(task({ source_type: 'alert', source_id: 'alert-9' }))
    expect(ctx?.alert_id).toBe('alert-9')
    expect(ctx?.execution_id).toBe('task-1')
    const manual = buildExecutionAIContext(task({ source_type: 'manual', source_id: 'alert-9' }))
    expect(manual?.alert_id).toBeUndefined()
  })

  it('carries resource coordinates only for resource targets', () => {
    const ctx = buildExecutionAIContext(task({ target_type: 'resource', target_id: 'res-1' }))
    expect(ctx?.resource_id).toBe('res-1')
    expect(ctx?.resource_type).toBe('resource')
    const host = buildExecutionAIContext(task({ target_type: 'host', target_id: 'res-1' }))
    expect(host?.resource_id).toBeUndefined()
    expect(host?.resource_type).toBeUndefined()
  })

  it('never leaks free-text parameters into context', () => {
    const ctx = buildExecutionAIContext(task({ parameters: { password: 'x', command: 'rm' } }))
    expect(JSON.stringify(ctx)).not.toContain('password')
    expect(JSON.stringify(ctx)).not.toContain('rm')
  })

  it('returns null for missing task so caller clears context', () => {
    expect(buildExecutionAIContext(null)).toBeNull()
    expect(buildExecutionAIContext(undefined)).toBeNull()
    expect(buildExecutionAIContext(task({ id: '' }))).toBeNull()
  })

  it('falls back to task id in page title when name missing', () => {
    const ctx = buildExecutionAIContext(task({ name: '' }))
    expect(ctx?.page_title).toBe('执行任务 · task-1')
  })
})

describe('canOverrideMediumAtConfirm 批次 J4 确认时介体选择器边界', () => {
  const baseTask = {
    id: 't-1',
    name: 't',
    source_type: 'manual',
    operation_type: 'command',
    risk_level: 'high',
    status: 'pending_confirm',
    execution_mode: 'agent',
    parameters: { command_spec_id: 'spec-1', medium_id: 'med-a' },
    created_at: 1
  } as unknown as ExecutionTask
  const oneStep = [
    { id: 's-1', task_id: 't-1', step_order: 1, name: 's', action_type: 'command', status: 'pending', medium_id: 'med-a', output: {} }
  ] as unknown as ExecutionStep[]

  it('agent 单步非 Runbook 任务可见', () => {
    expect(canOverrideMediumAtConfirm(baseTask, oneStep)).toBe(true)
  })

  it('非 agent 模式不可见', () => {
    expect(canOverrideMediumAtConfirm({ ...baseTask, execution_mode: 'simulated' }, oneStep)).toBe(false)
  })

  it('Runbook 展开任务不可见', () => {
    expect(canOverrideMediumAtConfirm({ ...baseTask, runbook_template_id: 'tpl-1' }, oneStep)).toBe(false)
  })

  it('多步骤任务不可见', () => {
    const two = [...oneStep, { ...oneStep[0], id: 's-2', step_order: 2 }]
    expect(canOverrideMediumAtConfirm(baseTask, two)).toBe(false)
  })

  it('缺 command_spec_id 物化不可见', () => {
    const noSpec = { ...baseTask, parameters: { medium_id: 'med-a' } } as unknown as ExecutionTask
    expect(canOverrideMediumAtConfirm(noSpec, oneStep)).toBe(false)
  })

  it('rollback 相位步骤不计入单步判定', () => {
    const withRollback = [...oneStep, { ...oneStep[0], id: 's-rb', step_order: 2, phase: 'rollback' }]
    expect(canOverrideMediumAtConfirm(baseTask, withRollback)).toBe(true)
  })
})

describe('taskCommandSpecId/taskCurrentMediumId 批次 J4 物化参数读取', () => {
  it('从 parameters 读取 command_spec_id 与 medium_id', () => {
    const task = { parameters: { command_spec_id: 'spec-1', medium_id: 'med-a' } } as unknown as ExecutionTask
    expect(taskCommandSpecId(task)).toBe('spec-1')
    expect(taskCurrentMediumId(task, [])).toBe('med-a')
  })

  it('medium_id 回退首个 forward 步骤介体', () => {
    const task = { parameters: {} } as unknown as ExecutionTask
    const steps = [
      { id: 's-1', medium_id: 'med-step', status: 'pending' },
      { id: 's-2', medium_id: 'med-other', status: 'pending' }
    ] as unknown as ExecutionStep[]
    expect(taskCurrentMediumId(task, steps)).toBe('med-step')
  })

  it('缺省时返回空串', () => {
    expect(taskCommandSpecId(undefined)).toBe('')
    expect(taskCurrentMediumId(undefined, undefined)).toBe('')
  })
})

describe('批次 L5d/L5e 失败容忍·重试·条件跳过纯逻辑', () => {
  const failedTask = { status: 'failed', execution_mode: 'agent' } as ExecutionTask
  const step = (partial: Partial<ExecutionStep>): ExecutionStep =>
    ({ id: 's', task_id: 't', step_order: 1, name: 'n', action_type: 'command', status: 'pending', output: {}, ...partial }) as ExecutionStep

  it('maps skipped step status to a distinct color', () => {
    expect(stepStatusColor('skipped')).toBe('cyan')
    expect(stepStatusColor('pending')).toBe('gray')
  })

  it('highlights only hard failures, not tolerated ones', () => {
    expect(stepRowClass({ status: 'failed', continue_on_fail: true })).toBe('')
    expect(stepRowClass({ status: 'failed', continue_on_fail: false })).toBe('step-row-failed')
  })

  it('counts tolerated failures in forward phase only', () => {
    const steps = [
      step({ id: 'a', status: 'failed', continue_on_fail: true }),
      step({ id: 'b', status: 'failed' }),
      step({ id: 'c', status: 'failed', continue_on_fail: true, phase: 'rollback' }),
      step({ id: 'd', status: 'success', continue_on_fail: true })
    ]
    expect(isToleratedFailure(steps[0])).toBe(true)
    expect(isToleratedFailure(steps[3])).toBe(false)
    expect(toleratedFailureCount(steps)).toBe(1)
    expect(toleratedFailureCount(undefined)).toBe(0)
  })

  it('labels attempts only after a retry', () => {
    expect(attemptLabel({})).toBe('')
    expect(attemptLabel({ attempt: 1 })).toBe('')
    expect(attemptLabel({ attempt: 3 })).toBe('第 3 次')
  })

  it('explains skip reasons and falls back safely', () => {
    expect(skipReasonLabel(step({ status: 'skipped', output: { skip_reason: 'condition_false' } }))).toBe('条件不满足')
    expect(skipReasonLabel(step({ status: 'skipped', output: { skip_reason: 'eval_error' } }))).toBe('条件求值出错')
    expect(skipReasonLabel(step({ status: 'skipped', output: {} }))).toBe('已跳过')
    expect(skipReasonLabel(step({ status: 'failed', output: { skip_reason: 'condition_false' } }))).toBe('')
  })

  it('shows the retry entry only for hard-failed forward steps of failed non-simulated tasks', () => {
    const hard = step({ status: 'failed' })
    expect(canRetryStep(failedTask, hard)).toBe(true)
    expect(canRetryStep({ ...failedTask, status: 'running' } as ExecutionTask, hard)).toBe(false)
    expect(canRetryStep({ ...failedTask, status: 'rollback_pending' } as ExecutionTask, hard)).toBe(false)
    expect(canRetryStep({ ...failedTask, execution_mode: 'simulated' } as ExecutionTask, hard)).toBe(false)
    expect(canRetryStep(failedTask, step({ status: 'failed', continue_on_fail: true }))).toBe(false)
    expect(canRetryStep(failedTask, step({ status: 'failed', phase: 'rollback' }))).toBe(false)
    expect(canRetryStep(failedTask, step({ status: 'success' }))).toBe(false)
    expect(canRetryStep(failedTask, step({ status: 'skipped' }))).toBe(false)
    expect(canRetryStep(undefined, hard)).toBe(false)
  })

  it('requires CONFIRM for medium and higher risk retries', () => {
    expect(retryNeedsConfirm('low')).toBe(false)
    expect(retryNeedsConfirm(undefined)).toBe(false)
    expect(retryNeedsConfirm('medium')).toBe(true)
    expect(retryNeedsConfirm('high')).toBe(true)
    expect(retryNeedsConfirm('critical')).toBe(true)
  })
})
