import { describe, expect, it } from 'vitest'
import {
  beginEnroll,
  cancelEnroll,
  completeEnroll,
  formatBackupCodesForCopy,
  initialMfaFlow
} from './mfaEnrollmentFlow'

describe('mfaEnrollmentFlow', () => {
  it('starts idle without any material', () => {
    const state = initialMfaFlow()
    expect(state.step).toBe('idle')
    expect(state.secretBase32).toBe('')
    expect(state.shownBackupCodes).toEqual([])
  })

  it('beginEnroll holds secret material for verification step', () => {
    const state = beginEnroll(initialMfaFlow(), 'SECRET32', 'otpauth://totp/x')
    expect(state.step).toBe('enrolling')
    expect(state.secretBase32).toBe('SECRET32')
    expect(state.otpauthUrl).toBe('otpauth://totp/x')
  })

  it('completeEnroll drops secret and shows backup codes once', () => {
    const enrolling = beginEnroll(initialMfaFlow(), 'SECRET32', 'otpauth://totp/x')
    const state = completeEnroll(enrolling, ['AAAA-BBBB-CCCC'])
    expect(state.step).toBe('codes_shown')
    expect(state.secretBase32).toBe('')
    expect(state.otpauthUrl).toBe('')
    expect(state.shownBackupCodes).toEqual(['AAAA-BBBB-CCCC'])
  })

  it('cancelEnroll discards material', () => {
    const enrolling = beginEnroll(initialMfaFlow(), 'SECRET32', 'url')
    expect(enrolling.step).toBe('enrolling')
    expect(cancelEnroll().step).toBe('idle')
  })

  it('copy text carries one-time warning header', () => {
    const text = formatBackupCodesForCopy(['AAAA-BBBB-CCCC', 'DDDD-EEEE-FFFF'])
    expect(text).toContain('仅可使用一次')
    expect(text.split('\n')).toHaveLength(3)
  })
})
