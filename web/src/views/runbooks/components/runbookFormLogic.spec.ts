import { describe, expect, it } from 'vitest'
import {
  buildMediumSelector,
  buildStepPayload,
  buildTemplatePayload,
  emptyStep,
  emptyTemplateForm,
  parseJsonObject,
  stepFromApi
} from './runbookFormLogic'
import type { RunbookStep } from '@/api/runbook'

describe('parseJsonObject', () => {
  it('treats blank text as omitted', () => {
    expect(parseJsonObject('', 'x')).toEqual({ ok: true, value: undefined })
    expect(parseJsonObject('  ', 'x')).toEqual({ ok: true, value: undefined })
  })

  it('parses flat objects', () => {
    const res = parseJsonObject('{"a":1}', 'x')
    expect(res.ok).toBe(true)
    expect(res.value).toEqual({ a: 1 })
  })

  it('rejects non-object JSON and invalid JSON', () => {
    expect(parseJsonObject('[1,2]', 'x').ok).toBe(false)
    expect(parseJsonObject('"str"', 'x').ok).toBe(false)
    expect(parseJsonObject('{bad', 'x').ok).toBe(false)
  })
})

describe('buildMediumSelector', () => {
  it('returns empty object when all fields blank', () => {
    const res = buildMediumSelector(emptyStep())
    expect(res).toEqual({ ok: true, value: {} })
  })

  it('rejects capabilities without medium_type', () => {
    const step = { ...emptyStep(), medium_capabilities: 'ssh', command_spec_id: 'cs-1' }
    expect(buildMediumSelector(step).ok).toBe(false)
  })

  it('rejects non-empty selector without command_spec_id', () => {
    const step = { ...emptyStep(), medium_type: 'jumpbox' }
    const res = buildMediumSelector(step)
    expect(res.ok).toBe(false)
    expect(res.error).toContain('command_spec_id')
  })

  it('rejects unknown medium_type', () => {
    const step = { ...emptyStep(), medium_type: 'bogus', command_spec_id: 'cs-1' }
    expect(buildMediumSelector(step).ok).toBe(false)
  })

  it('builds full selector with trimmed capabilities', () => {
    const step = {
      ...emptyStep(),
      medium_type: 'jumpbox',
      medium_environment: 'prod',
      medium_capabilities: ' ssh , shell ',
      command_spec_id: 'cs-1'
    }
    const res = buildMediumSelector(step)
    expect(res.ok).toBe(true)
    expect(res.value).toEqual({ medium_type: 'jumpbox', environment: 'prod', capabilities: ['ssh', 'shell'] })
  })

  it('批次 J4：region/network_zone 维度进入 selector 且参与全空判定', () => {
    const step = {
      ...emptyStep(),
      medium_region: ' cn-north-4 ',
      medium_network_zone: 'dmz',
      command_spec_id: 'cs-1'
    }
    const res = buildMediumSelector(step)
    expect(res.ok).toBe(true)
    expect(res.value).toEqual({ region: 'cn-north-4', network_zone: 'dmz' })
    // 仅维度非空同样要求 command_spec_id。
    const noSpec = { ...emptyStep(), medium_region: 'cn-north-4' }
    expect(buildMediumSelector(noSpec).ok).toBe(false)
  })
})

describe('buildStepPayload', () => {
  it('requires name/action_type/risk_level', () => {
    expect(buildStepPayload(emptyStep(), 0).ok).toBe(false)
  })

  it('assigns step_order by position and defaults timeout', () => {
    const step = { ...emptyStep(), name: 's', timeout_seconds: 0 }
    const res = buildStepPayload(step, 2)
    expect(res.ok).toBe(true)
    expect(res.payload?.step_order).toBe(3)
    expect(res.payload?.timeout_seconds).toBe(300)
  })
})

describe('buildTemplatePayload', () => {
  const validForm = () => ({ ...emptyTemplateForm(), name: 'tpl' })

  it('rejects empty steps', () => {
    const res = buildTemplatePayload(validForm(), [])
    expect(res.ok).toBe(false)
    expect(res.error).toContain('至少需要一个步骤')
  })

  it('builds full payload with ordered steps', () => {
    const step = { ...emptyStep(), name: 'restart' }
    const res = buildTemplatePayload(validForm(), [step, { ...step, name: 'verify' }])
    expect(res.ok).toBe(true)
    const steps = res.payload?.steps as Record<string, unknown>[]
    expect(steps).toHaveLength(2)
    expect(steps[0].step_order).toBe(1)
    expect(steps[1].step_order).toBe(2)
  })
})

describe('stepFromApi', () => {
  it('round-trips medium selector and json fields', () => {
    const api: RunbookStep = {
      step_id: 'st-1',
      template_id: 'tpl-1',
      step_order: 1,
      name: 's',
      action_type: 'command',
      risk_level: 'low',
      dry_run_supported: true,
      default_dry_run: false,
      parameter_schema: { type: 'object' },
      default_parameters: { a: 1 },
      rollback_plan: undefined,
      timeout_seconds: 600,
      command_spec_id: 'cs-1',
      medium_selector: { medium_type: 'jumpbox', environment: 'prod', capabilities: ['ssh'] }
    }
    const form = stepFromApi(api)
    expect(form.medium_type).toBe('jumpbox')
    expect(form.medium_capabilities).toBe('ssh')
    expect(JSON.parse(form.parameter_schema_text)).toEqual({ type: 'object' })
    expect(form.rollback_plan_text).toBe('')
    const back = buildStepPayload(form, 0)
    expect(back.ok).toBe(true)
    expect(back.payload?.medium_selector).toEqual({ medium_type: 'jumpbox', environment: 'prod', capabilities: ['ssh'] })
  })
})
