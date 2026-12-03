import { describe, expect, it } from 'vitest'
import { failureNotice } from './answerPresentation'
import type { ChatAnswer } from '@/api/ai'

function makeAnswer(overrides: Partial<ChatAnswer>): ChatAnswer {
  return {
    summary: '',
    evidence: [],
    impact: [],
    recommendations: [],
    risk_level: 'info',
    require_confirm: false,
    actions: [],
    rollback: '',
    uncertainties: [],
    ...overrides
  } as ChatAnswer
}

describe('failureNotice', () => {
  it('优先展示服务端消毒后的模型失败细节', () => {
    const answer = makeAnswer({
      degraded: true,
      degraded_reason: 'model_failed',
      uncertainties: ['模型调用失败：model provider returned status 401', '请检查配置后重试']
    })
    expect(failureNotice(answer)).toBe('模型调用失败：model provider returned status 401')
  })

  it('输出校验失败的细节同样优先', () => {
    const answer = makeAnswer({
      degraded: true,
      degraded_reason: 'model_output_invalid',
      uncertainties: ['模型输出无法通过平台结构校验：unexpected end of JSON input']
    })
    expect(failureNotice(answer)).toContain('unexpected end of JSON input')
  })

  it('输出校验失败无细节时按 model_output_invalid 兜底', () => {
    const answer = makeAnswer({ degraded: true, degraded_reason: 'model_output_invalid', uncertainties: [] })
    expect(failureNotice(answer)).toContain('模型输出未通过平台结构校验')
  })

  it('预算类原因有兜底文案', () => {
    for (const reason of ['agent_loop_exhausted', 'turn_budget_exceeded', 'prompt_budget_exceeded']) {
      expect(failureNotice(makeAnswer({ degraded: true, degraded_reason: reason, uncertainties: [] }))).not.toBe('')
    }
  })

  it('无细节时按 degraded_reason 兜底', () => {
    const answer = makeAnswer({ degraded: true, degraded_reason: 'model_failed', uncertainties: [] })
    expect(failureNotice(answer)).toContain('模型调用失败')
    expect(failureNotice(answer)).not.toContain('：')
  })

  it('限流保持恢复时间语义', () => {
    const answer = makeAnswer({
      degraded: true,
      degraded_reason: 'provider_rate_limited',
      uncertainties: ['模型服务当前限流，预计 30s 后恢复']
    })
    expect(failureNotice(answer)).toContain('恢复')
  })

  it('未知原因或无回答返回空串交给下层兜底', () => {
    expect(failureNotice(makeAnswer({ degraded_reason: 'something_new' }))).toBe('')
    expect(failureNotice(undefined)).toBe('')
    expect(failureNotice(null)).toBe('')
  })
})
