import { describe, expect, it } from 'vitest'
import {
  buildMediumSelector,
  buildStepPayload,
  buildTemplatePayload,
  emptyStep,
  emptyTemplateForm,
  orderMapForMove,
  orderMapForRemove,
  parseJsonObject,
  remapStepReferences,
  stepFromApi,
  templateFormFromApi
} from './runbookFormLogic'
import type { RunbookStep, RunbookTemplate } from '@/api/runbook'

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

describe('批次 L5d/L5e/L5f 编排控制声明', () => {
  it('serializes continue_on_fail, condition and max_parallel into the payload', () => {
    const step = {
      ...emptyStep(),
      name: 'optional',
      continue_on_fail: true,
      condition_text: '{"path":"steps.1.status","op":"eq","value":"failed"}'
    }
    const form = { ...emptyTemplateForm(), name: 'tpl', max_parallel: 3 }
    const res = buildTemplatePayload(form, [{ ...emptyStep(), name: 'first' }, { ...step, depends_on_text: '1' }])
    expect(res.ok).toBe(true)
    expect(res.payload?.max_parallel).toBe(3)
    const steps = res.payload?.steps as Record<string, unknown>[]
    expect(steps[0].continue_on_fail).toBe(false)
    expect(steps[0].condition).toBeUndefined()
    expect(steps[1].continue_on_fail).toBe(true)
    expect(steps[1].condition).toEqual({ path: 'steps.1.status', op: 'eq', value: 'failed' })
  })

  it('rejects malformed condition JSON and non-object conditions before submit', () => {
    for (const text of ['{bad', '[1]', '"x"']) {
      const res = buildStepPayload({ ...emptyStep(), name: 's', condition_text: text }, 0)
      expect(res.ok).toBe(false)
      expect(res.error).toContain('执行条件')
    }
  })

  it('validates max_parallel range and integrality', () => {
    const steps = [{ ...emptyStep(), name: 's' }]
    for (const bad of [-1, 33, 1.5, Number.NaN]) {
      const res = buildTemplatePayload({ ...emptyTemplateForm(), name: 't', max_parallel: bad }, steps)
      expect(res.ok).toBe(false)
      expect(res.error).toContain('并发度上限')
    }
    for (const good of [0, 1, 32]) {
      expect(buildTemplatePayload({ ...emptyTemplateForm(), name: 't', max_parallel: good }, steps).ok).toBe(true)
    }
  })

  it('round-trips declarations from the API detail (depends_on included)', () => {
    const api = {
      step_id: 's', template_id: 't', step_order: 3, name: 'verify', action_type: 'command', risk_level: 'low',
      dry_run_supported: false, default_dry_run: false, parameter_schema: {}, default_parameters: {},
      timeout_seconds: 60, depends_on: [1, 2], continue_on_fail: true,
      condition: { path: 'steps.2.status', op: 'eq', value: 'success' }
    } as RunbookStep
    const form = stepFromApi(api)
    expect(form.depends_on_text).toBe('1, 2')
    expect(form.continue_on_fail).toBe(true)
    expect(JSON.parse(form.condition_text)).toEqual(api.condition)
    const back = buildStepPayload(form, 2)
    expect(back.payload?.depends_on).toEqual([1, 2])
    expect(back.payload?.condition).toEqual(api.condition)
    const tpl = templateFormFromApi({ template_id: 't', name: 'n', description: '', enabled: true, operation_type: 'script', risk_level: 'low', parameter_schema: {}, max_parallel: 4, created_at: 0, updated_at: 0 } as RunbookTemplate)
    expect(tpl.max_parallel).toBe(4)
    expect(templateFormFromApi({ ...({} as RunbookTemplate), name: 'n', enabled: true, operation_type: 'script', risk_level: 'low' }).max_parallel).toBe(0)
  })
})

describe('步骤重排/删除的序号引用重映射', () => {
  const stepWith = (name: string, deps: string, cond = ''): ReturnType<typeof emptyStep> => ({
    ...emptyStep(), name, depends_on_text: deps, condition_text: cond
  })

  it('builds order maps for move and remove', () => {
    expect(orderMapForMove(3, 0, 1)).toEqual({ 1: 2, 2: 1, 3: 3 })
    expect(orderMapForMove(3, 2, 0)).toEqual({ 1: 2, 2: 3, 3: 1 })
    expect(orderMapForRemove(4, 1)).toEqual({ 1: 1, 3: 2, 4: 3 })
  })

  it('rewrites depends_on and condition paths after a move so references keep pointing at the same step', () => {
    // 原顺序 A(1) B(2) C(3)：C 依赖 A、B，条件引用 B。把 A 下移到 B 之后 → B(1) A(2) C(3)。
    const cond = JSON.stringify({ path: 'steps.2.status', op: 'eq', value: 'success' })
    const after = [stepWith('B', ''), stepWith('A', ''), stepWith('C', '1, 2', cond)]
    const remapped = remapStepReferences(after, orderMapForMove(3, 0, 1))
    expect(remapped[2].depends_on_text).toBe('2, 1')
    expect(JSON.parse(remapped[2].condition_text).path).toBe('steps.1.status')
  })

  it('drops dependencies on a removed step but leaves condition references untouched (server rejects loudly)', () => {
    const cond = JSON.stringify({ path: 'steps.2.status', op: 'eq', value: 'success' })
    // 原 A(1) B(2) C(3)，删除 B：C 依赖 1,2 → 摘除对 B 的依赖；条件仍引用已删除的 B 原文保留。
    const afterRemove = [stepWith('A', ''), stepWith('C', '1, 2', cond)]
    const remapped = remapStepReferences(afterRemove, orderMapForRemove(3, 1))
    expect(remapped[1].depends_on_text).toBe('1')
    expect(JSON.parse(remapped[1].condition_text).path).toBe('steps.2.status')
  })

  it('rewrites nested all/any/not condition leaves and ignores non-step paths', () => {
    const cond = JSON.stringify({
      all: [
        { path: 'steps.1.output.exit_code', op: 'eq', value: 0 },
        { not: { path: 'steps.3.status', op: 'eq', value: 'failed' } }
      ]
    })
    const remapped = remapStepReferences([stepWith('x', '', cond)], { 1: 3, 3: 1 })
    const parsed = JSON.parse(remapped[0].condition_text)
    expect(parsed.all[0].path).toBe('steps.3.output.exit_code')
    expect(parsed.all[1].not.path).toBe('steps.1.status')
  })

  it('keeps invalid inputs verbatim so submit validation can report them', () => {
    const remapped = remapStepReferences([stepWith('x', '1, abc', '{bad')], { 1: 2 })
    expect(remapped[0].depends_on_text).toBe('1, abc')
    expect(remapped[0].condition_text).toBe('{bad')
  })

  it('does not mutate the input steps', () => {
    const input = [stepWith('x', '1')]
    remapStepReferences(input, { 1: 2 })
    expect(input[0].depends_on_text).toBe('1')
  })
})
