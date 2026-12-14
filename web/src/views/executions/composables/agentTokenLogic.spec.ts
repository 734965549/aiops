import { describe, expect, it } from 'vitest'
import {
  activeTokenCount,
  assessRevokeRisk,
  buildRevokeConfirmContent,
  formatTokenTime,
  revokeFeedback,
  tokenStatusColor,
  tokenStatusLabel
} from './agentTokenLogic'
import type { AgentToken } from '@/api/execution-resources'

function token(ref: string, status: string, extra: Partial<AgentToken> = {}): AgentToken {
  return {
    token_ref_id: ref,
    agent_id: 'agent-1',
    status,
    issued_at: 1700000000,
    expires_at: 1700000000 + 30 * 24 * 3600,
    ...extra
  } as AgentToken
}

describe('token 状态映射', () => {
  it('maps known statuses to labels and colors', () => {
    expect(tokenStatusLabel('active')).toBe('有效')
    expect(tokenStatusLabel('superseded')).toBe('已被轮换')
    expect(tokenStatusLabel('revoked')).toBe('已吊销')
    expect(tokenStatusColor('active')).toBe('green')
    expect(tokenStatusColor('superseded')).toBe('orange')
    expect(tokenStatusColor('revoked')).toBe('red')
  })

  it('falls back to raw status for unknown values', () => {
    expect(tokenStatusLabel('weird')).toBe('weird')
    expect(tokenStatusColor('weird')).toBe('gray')
  })
})

describe('activeTokenCount', () => {
  it('counts only active tokens', () => {
    const tokens = [token('a', 'active'), token('b', 'superseded'), token('c', 'active'), token('d', 'revoked')]
    expect(activeTokenCount(tokens)).toBe(2)
  })
})

describe('assessRevokeRisk', () => {
  it('rates already-revoked token as low risk idempotent retry', () => {
    const tokens = [token('a', 'revoked')]
    const risk = assessRevokeRisk(tokens[0], tokens)
    expect(risk.level).toBe('low')
    expect(risk.detail).toContain('幂等')
  })

  it('rates the sole active token as high risk with lockout warning', () => {
    const tokens = [token('a', 'active'), token('b', 'superseded')]
    const risk = assessRevokeRisk(tokens[0], tokens)
    expect(risk.level).toBe('high')
    expect(risk.detail).toContain('唯一有效凭证')
    expect(risk.detail).toContain('锁定')
  })

  it('rates non-sole active token as medium risk', () => {
    const tokens = [token('a', 'active'), token('b', 'active')]
    const risk = assessRevokeRisk(tokens[0], tokens)
    expect(risk.level).toBe('medium')
    expect(risk.detail).toContain('1')
  })

  it('does not count the target itself as another active token', () => {
    const tokens = [token('a', 'active')]
    expect(assessRevokeRisk(tokens[0], tokens).level).toBe('high')
  })

  it('rates superseded token as medium risk with grace fallback wording', () => {
    const tokens = [token('a', 'superseded'), token('b', 'active')]
    const risk = assessRevokeRisk(tokens[0], tokens)
    expect(risk.level).toBe('medium')
    expect(risk.detail).toContain('宽限')
  })
})

describe('buildRevokeConfirmContent', () => {
  it('includes token ref and risk detail', () => {
    const tokens = [token('agtok-x', 'active')]
    const text = buildRevokeConfirmContent(tokens[0], tokens)
    expect(text).toContain('agtok-x')
    expect(text).toContain('不可恢复')
    expect(text).toContain('唯一有效凭证')
  })
})

describe('revokeFeedback', () => {
  it('warns when no active credentials remain', () => {
    const fb = revokeFeedback(0)
    expect(fb.type).toBe('warning')
    expect(fb.text).toContain('没有其他有效凭证')
  })

  it('succeeds with remaining count when others exist', () => {
    const fb = revokeFeedback(2)
    expect(fb.type).toBe('success')
    expect(fb.text).toContain('2')
  })
})

describe('formatTokenTime', () => {
  it('renders dash for empty and locale string for epoch seconds', () => {
    expect(formatTokenTime(undefined)).toBe('—')
    expect(formatTokenTime(0)).toBe('—')
    expect(formatTokenTime(1700000000)).not.toBe('—')
  })
})
