import { describe, expect, it } from 'vitest'
import { incompleteReasonLabel, toolLabel, toolStatusLabel } from './toolReason'

describe('incompleteReasonLabel', () => {
  it('maps known stream interruption reasons', () => {
    expect(incompleteReasonLabel('stream_idle_timeout')).toBe('流式输出空闲超时')
    expect(incompleteReasonLabel('stream_read_error')).toBe('与模型服务的连接中断')
    expect(incompleteReasonLabel('empty_model_response')).toBe('模型未返回最终正文')
    expect(incompleteReasonLabel('output_truncated')).toBe('模型输出达到长度上限')
  })

  it('passes through unknown reasons and empty values', () => {
    expect(incompleteReasonLabel('custom_reason')).toBe('custom_reason')
    expect(incompleteReasonLabel('')).toBe('')
    expect(incompleteReasonLabel()).toBe('')
  })
})

describe('批次 L5h 提议类工具展示', () => {
  it('labels the catalog and proposal tools', () => {
    expect(toolLabel('runbooks.list')).toBe('查询 Runbook 模板')
    expect(toolLabel('alert.cluster.analyze')).toBe('分析相关告警聚合')
    expect(toolLabel('execution.tasks.propose')).toContain('待人工确认')
  })

  it('labels business-rejection statuses instead of leaking raw codes', () => {
    expect(toolStatusLabel('rejected')).toBe('被拒绝（不满足条件）')
    expect(toolStatusLabel('quota_exceeded')).toBe('超出提议配额')
    expect(toolStatusLabel('invalid_argument')).toBe('参数无效')
    expect(toolStatusLabel('ok')).toBe('完成')
  })
})
