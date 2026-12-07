import { describe, expect, it } from 'vitest'
import {
  buildPolicyPayload,
  filterTemplatesByChannel,
  reconcileTemplateOnChannelChange,
  validatePolicyForm,
  type PolicyFormState
, parseRegionInput, formatRegionInput } from './policyFormLogic'
import type { NotificationChannel, NotificationTemplate } from '@/api/notifications'

function channel(partial: Partial<NotificationChannel>): NotificationChannel {
  return {
    channel_id: 'ch-1',
    name: 'ch',
    channel_type: 'webhook',
    endpoint_masked: '***',
    has_endpoint: true, has_secret: false,
    enabled: true,
    timeout_seconds: 10,
    description: '',
    created_at: '',
    updated_at: '',
    ...partial
  }
}

function template(partial: Partial<NotificationTemplate>): NotificationTemplate {
  return {
    template_id: 'tpl-1',
    name: 'tpl',
    channel_type: 'webhook',
    title_template: 't',
    body_template: 'b',
    enabled: true,
    description: '',
    created_at: '',
    updated_at: '',
    ...partial
  }
}

function formState(partial: Partial<PolicyFormState> = {}): PolicyFormState {
  return {
    name: 'p1',
    schedule: '*/15 * * * *',
    checks: ['metrics.cpu'],
    enabled: true,
    scope: { account_id: 'acc-1', provider: 'huawei_cloud', environment: 'prod' },
    notify_enabled: false,
    notify_channel_id: '',
    notify_template_id: '',
    ...partial
  }
}

describe('filterTemplatesByChannel', () => {
  const channels = [
    channel({ channel_id: 'ch-wh', channel_type: 'webhook' }),
    channel({ channel_id: 'ch-wx', channel_type: 'wecom' })
  ]
  const templates = [
    template({ template_id: 'tpl-wh', channel_type: 'webhook' }),
    template({ template_id: 'tpl-wx', channel_type: 'wecom' }),
    template({ template_id: 'tpl-disabled', channel_type: 'webhook', enabled: false })
  ]

  it('filters templates to the selected channel type', () => {
    const matched = filterTemplatesByChannel(templates, channels, 'ch-wh')
    expect(matched.map((t) => t.template_id)).toEqual(['tpl-wh'])
  })

  it('returns all enabled templates when no channel selected', () => {
    const matched = filterTemplatesByChannel(templates, channels, '')
    expect(matched.map((t) => t.template_id)).toEqual(['tpl-wh', 'tpl-wx'])
  })

  it('excludes disabled templates even when type matches', () => {
    const matched = filterTemplatesByChannel(templates, channels, 'ch-wh')
    expect(matched.some((t) => t.template_id === 'tpl-disabled')).toBe(false)
  })
})

describe('reconcileTemplateOnChannelChange', () => {
  const channels = [channel({ channel_id: 'ch-wh', channel_type: 'webhook' })]
  const templates = [
    template({ template_id: 'tpl-wh', channel_type: 'webhook' }),
    template({ template_id: 'tpl-wx', channel_type: 'wecom' })
  ]

  it('keeps template when it still matches the new channel type', () => {
    expect(reconcileTemplateOnChannelChange(templates, channels, 'ch-wh', 'tpl-wh')).toBe('tpl-wh')
  })

  it('clears template when type no longer matches', () => {
    expect(reconcileTemplateOnChannelChange(templates, channels, 'ch-wh', 'tpl-wx')).toBe('')
  })

  it('returns empty for empty input', () => {
    expect(reconcileTemplateOnChannelChange(templates, channels, 'ch-wh', '')).toBe('')
  })
})

describe('buildPolicyPayload', () => {
  it('clears notify bindings when notify is disabled', () => {
    const payload = buildPolicyPayload(
      formState({ notify_enabled: false, notify_channel_id: 'ch-1', notify_template_id: 'tpl-1' })
    )
    expect(payload.notify_channel_id).toBe('')
    expect(payload.notify_template_id).toBe('')
  })

  it('keeps notify bindings when enabled', () => {
    const payload = buildPolicyPayload(
      formState({ notify_enabled: true, notify_channel_id: 'ch-1', notify_template_id: 'tpl-1' })
    )
    expect(payload.notify_channel_id).toBe('ch-1')
    expect(payload.notify_template_id).toBe('tpl-1')
  })

  it('trims name and schedule', () => {
    const payload = buildPolicyPayload(formState({ name: '  p1  ', schedule: ' */15 * * * * ' }))
    expect(payload.name).toBe('p1')
    expect(payload.schedule).toBe('*/15 * * * *')
  })
})

describe('validatePolicyForm', () => {
  it('requires name, account and checks', () => {
    expect(validatePolicyForm(formState({ name: '' }))).toBeTruthy()
    expect(validatePolicyForm(formState({ scope: { account_id: '', provider: '', environment: '' } }))).toBeTruthy()
    expect(validatePolicyForm(formState({ checks: [] }))).toBeTruthy()
    expect(validatePolicyForm(formState())).toBeNull()
  })

  it('requires channel binding when notify is enabled', () => {
    expect(validatePolicyForm(formState({ notify_enabled: true }))).toBeTruthy()
    expect(validatePolicyForm(formState({ notify_enabled: true, notify_channel_id: 'ch-1' }))).toBeNull()
  })
})

describe('parseRegionInput / formatRegionInput（批次 W1g）', () => {
  it('parses comma and whitespace separated input with dedup', () => {
    expect(parseRegionInput('cn-north-4, cn-south-1  cn-north-4；cn-east-3')).toEqual([
      'cn-north-4',
      'cn-south-1',
      'cn-east-3'
    ])
  })

  it('normalizes empty input to empty array (no limit)', () => {
    expect(parseRegionInput('')).toEqual([])
    expect(parseRegionInput('  , ')).toEqual([])
  })

  it('formatRegionInput round-trips arrays to comma text', () => {
    expect(formatRegionInput(['cn-north-4', 'cn-south-1'])).toBe('cn-north-4, cn-south-1')
    expect(formatRegionInput(undefined)).toBe('')
    expect(formatRegionInput([])).toBe('')
  })

  it('buildPolicyPayload splits region input and copies severities', () => {
    const payload = buildPolicyPayload({
      name: 'p',
      schedule: '',
      checks: ['metrics.cpu'],
      enabled: true,
      scope: {
        account_id: 'acc-1',
        provider: 'huawei_cloud',
        environment: 'prod',
        severities: ['p0', 'p1'],
        regions: 'cn-north-4, cn-north-4'
      },
      notify_enabled: false,
      notify_channel_id: '',
      notify_template_id: ''
    })
    expect(payload.scope.severities).toEqual(['p0', 'p1'])
    expect(payload.scope.regions).toEqual(['cn-north-4'])
  })
})
