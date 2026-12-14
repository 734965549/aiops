import { describe, expect, it } from 'vitest'
import { useMfaChallenge } from './mfaChallenge'

describe('useMfaChallenge', () => {
  it('passes through plain token pairs', () => {
    const { mfaToken, applyResult } = useMfaChallenge()
    expect(applyResult({ access_token: 'a', refresh_token: 'r' })).toBe(false)
    expect(mfaToken.value).toBe('')
  })

  it('captures mfa challenge token', () => {
    const { mfaToken, applyResult } = useMfaChallenge()
    expect(applyResult({ mfa_required: true, mfa_token: 'challenge-1' })).toBe(true)
    expect(mfaToken.value).toBe('challenge-1')
  })

  it('rejects malformed challenge shapes', () => {
    const { mfaToken, applyResult } = useMfaChallenge()
    expect(applyResult({ mfa_required: true })).toBe(false)
    expect(applyResult({ mfa_required: true, mfa_token: '' })).toBe(false)
    expect(applyResult(null)).toBe(false)
    expect(applyResult('mfa_required')).toBe(false)
    expect(mfaToken.value).toBe('')
  })

  it('reset clears pending challenge', () => {
    const { mfaToken, applyResult, reset } = useMfaChallenge()
    applyResult({ mfa_required: true, mfa_token: 'x' })
    reset()
    expect(mfaToken.value).toBe('')
  })
})
