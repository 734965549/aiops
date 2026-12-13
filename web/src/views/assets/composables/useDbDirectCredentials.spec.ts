import { describe, expect, it } from 'vitest'
import {
  buildUpsertPayload,
  emptyCredentialForm,
  probeStatusMeta,
  validateCredentialForm
} from './useDbDirectCredentials'

// 批次 G4：直连凭据表单纯逻辑钉值——口令保留语义、必填校验、连通测试分类码展示。

describe('buildUpsertPayload', () => {
  it('keeps password out of the payload when editing with empty input', () => {
    const form = { ...emptyCredentialForm(), integration_account_id: 'acc-1', instance_id: 'inst-1', host: '10.0.0.1', dbname: 'postgres', username: 'ro' }
    const payload = buildUpsertPayload(form, true)
    expect('password' in payload).toBe(false)
  })

  it('includes password when editing with a new value', () => {
    const form = { ...emptyCredentialForm(), integration_account_id: 'acc-1', instance_id: 'inst-1', host: 'h', dbname: 'd', username: 'u', password: 'new-secret' }
    const payload = buildUpsertPayload(form, true)
    expect(payload.password).toBe('new-secret')
  })

  it('includes password for initial registration even when empty (backend rejects)', () => {
    const form = { ...emptyCredentialForm(), integration_account_id: 'acc-1', instance_id: 'inst-1', host: 'h', dbname: 'd', username: 'u' }
    const payload = buildUpsertPayload(form, false)
    expect('password' in payload).toBe(true)
  })

  it('trims string fields and drops empty optional fields', () => {
    const form = {
      ...emptyCredentialForm(),
      integration_account_id: '  acc-1 ', instance_id: ' inst-1 ', host: ' h ', dbname: ' d ', username: ' u ',
      region: '  ', resource_id: '', note: '  '
    }
    const payload = buildUpsertPayload(form, true)
    expect(payload.integration_account_id).toBe('acc-1')
    expect(payload.instance_id).toBe('inst-1')
    expect(payload.region).toBeUndefined()
    expect(payload.resource_id).toBeUndefined()
    expect(payload.note).toBeUndefined()
  })
})

describe('validateCredentialForm', () => {
  function validForm() {
    return {
      ...emptyCredentialForm(),
      integration_account_id: 'acc-1', instance_id: 'inst-1',
      host: '10.0.0.1', dbname: 'postgres', username: 'ro', password: 'pw'
    }
  }

  it('passes for a complete registration form', () => {
    expect(validateCredentialForm(validForm(), false)).toBe('')
  })

  it('requires password only for initial registration', () => {
    const form = { ...validForm(), password: '' }
    expect(validateCredentialForm(form, false)).toContain('口令')
    expect(validateCredentialForm(form, true)).toBe('')
  })

  it('rejects missing account and invalid port', () => {
    expect(validateCredentialForm({ ...validForm(), integration_account_id: ' ' }, false)).toContain('账号')
    expect(validateCredentialForm({ ...validForm(), port: 0 }, false)).toContain('端口')
    expect(validateCredentialForm({ ...validForm(), port: 70000 }, false)).toContain('端口')
  })
})

describe('probeStatusMeta', () => {
  it('maps the five backend categories', () => {
    expect(probeStatusMeta('ok').color).toBe('green')
    expect(probeStatusMeta('ok_with_warnings').color).toBe('orange')
    expect(probeStatusMeta('connect_failed').color).toBe('red')
    expect(probeStatusMeta('auth_failed').color).toBe('red')
    expect(probeStatusMeta('readonly_degraded').label).toBe('只读权限不足')
  })

  it('falls back to raw status for unknown values', () => {
    expect(probeStatusMeta('something_new').label).toBe('something_new')
    expect(probeStatusMeta('').label).toBe('未知')
  })
})
