// Runbook 模板表单纯逻辑（契约 ops/runbook-contract.md §4 + 步骤字段语义 0076）：
// 创建/更新均为全量步骤替换事务写入；medium_selector 结构校验与 command_spec_id 联动在此落地。
import type { RunbookStep, RunbookTemplate } from '@/api/runbook'

export const OPERATION_TYPES = ['restart', 'scale', 'script', 'runbook', 'custom'] as const
export const ACTION_TYPES = ['restart', 'scale', 'script', 'command', 'http', 'manual', 'custom'] as const
export const RISK_LEVELS = ['low', 'medium', 'high', 'critical'] as const
export const MEDIUM_TYPES = ['jumpbox', 'target_host', 'kubernetes_pod', 'cloud_run_command', 'database_readonly'] as const

export interface StepFormState {
  name: string
  action_type: string
  risk_level: string
  dry_run_supported: boolean
  default_dry_run: boolean
  timeout_seconds: number
  command_spec_id: string
  medium_type: string
  medium_environment: string
  medium_region: string
  medium_network_zone: string
  medium_capabilities: string
  depends_on_text: string
  parameter_schema_text: string
  default_parameters_text: string
  rollback_plan_text: string
}

export interface TemplateFormState {
  name: string
  description: string
  enabled: boolean
  operation_type: string
  risk_level: string
  match_alert_name: string
  match_resource_type: string
  match_environment: string
  parameter_schema_text: string
  rollback_plan_text: string
}

export function emptyStep(): StepFormState {
  return {
    name: '',
    action_type: 'command',
    risk_level: 'low',
    dry_run_supported: false,
    default_dry_run: false,
    timeout_seconds: 300,
    command_spec_id: '',
    medium_type: '',
    medium_environment: '',
    medium_region: '',
    medium_network_zone: '',
    medium_capabilities: '',
    depends_on_text: '',
    parameter_schema_text: '',
    default_parameters_text: '',
    rollback_plan_text: ''
  }
}

export function emptyTemplateForm(): TemplateFormState {
  return {
    name: '',
    description: '',
    enabled: true,
    operation_type: 'script',
    risk_level: 'medium',
    match_alert_name: '',
    match_resource_type: '',
    match_environment: '',
    parameter_schema_text: '',
    rollback_plan_text: ''
  }
}

function jsonText(value: Record<string, unknown> | undefined): string {
  if (!value || Object.keys(value).length === 0) return ''
  return JSON.stringify(value, null, 2)
}

export function stepFromApi(step: RunbookStep): StepFormState {
  const sel = step.medium_selector
  return {
    name: step.name,
    action_type: step.action_type,
    risk_level: step.risk_level,
    dry_run_supported: step.dry_run_supported,
    default_dry_run: step.default_dry_run,
    timeout_seconds: step.timeout_seconds || 300,
    command_spec_id: step.command_spec_id || '',
    medium_type: sel?.medium_type || '',
    medium_environment: sel?.environment || '',
    medium_region: sel?.region || '',
    medium_network_zone: sel?.network_zone || '',
    medium_capabilities: (sel?.capabilities || []).join(', '),
    depends_on_text: (step.depends_on || []).join(', '),
    parameter_schema_text: jsonText(step.parameter_schema),
    default_parameters_text: jsonText(step.default_parameters),
    rollback_plan_text: jsonText(step.rollback_plan)
  }
}

export function templateFormFromApi(tpl: RunbookTemplate): TemplateFormState {
  return {
    name: tpl.name,
    description: tpl.description || '',
    enabled: tpl.enabled,
    operation_type: tpl.operation_type,
    risk_level: tpl.risk_level,
    match_alert_name: tpl.match_alert_name || '',
    match_resource_type: tpl.match_resource_type || '',
    match_environment: tpl.match_environment || '',
    parameter_schema_text: jsonText(tpl.parameter_schema),
    rollback_plan_text: jsonText(tpl.rollback_plan)
  }
}

// 解析 JSON 文本字段：空 = undefined（省略），否则必须是 JSON 对象。
export function parseJsonObject(text: string, label: string): { ok: boolean; value?: Record<string, unknown>; error?: string } {
  const trimmed = text.trim()
  if (!trimmed) return { ok: true, value: undefined }
  try {
    const parsed = JSON.parse(trimmed)
    if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return { ok: false, error: `${label} 必须是 JSON 对象` }
    }
    return { ok: true, value: parsed as Record<string, unknown> }
  } catch {
    return { ok: false, error: `${label} 不是合法 JSON` }
  }
}

// 组装 medium_selector（契约 0076）：全空 = {}；medium_type 必须是枚举；
// capabilities 依赖 medium_type 非空；任一字段非空时同步骤必须携带 command_spec_id。
export function buildMediumSelector(step: StepFormState): { ok: boolean; value?: Record<string, unknown>; error?: string } {
  const mediumType = step.medium_type.trim()
  const environment = step.medium_environment.trim()
  const region = step.medium_region.trim()
  const networkZone = step.medium_network_zone.trim()
  const capabilities = step.medium_capabilities
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
  if (!mediumType && !environment && !region && !networkZone && capabilities.length === 0) {
    return { ok: true, value: {} }
  }
  if (capabilities.length > 0 && !mediumType) {
    return { ok: false, error: 'capabilities 依赖 medium_type 非空' }
  }
  if (mediumType && !(MEDIUM_TYPES as readonly string[]).includes(mediumType)) {
    return { ok: false, error: `medium_type 必须是 ${MEDIUM_TYPES.join('/')}` }
  }
  if (!step.command_spec_id.trim()) {
    return { ok: false, error: 'medium_selector 非空时同步骤必须填写 command_spec_id' }
  }
  const value: Record<string, unknown> = {}
  if (mediumType) value.medium_type = mediumType
  if (environment) value.environment = environment
  if (region) value.region = region
  if (networkZone) value.network_zone = networkZone
  if (capabilities.length) value.capabilities = capabilities
  return { ok: true, value }
}

export function buildStepPayload(step: StepFormState, index: number): { ok: boolean; payload?: Record<string, unknown>; error?: string } {
  const label = `步骤 ${index + 1}`
  if (!step.name.trim() || !step.action_type || !step.risk_level) {
    return { ok: false, error: `${label}：名称、动作类型、风险等级必填` }
  }
  const schema = parseJsonObject(step.parameter_schema_text, `${label} 参数 schema`)
  if (!schema.ok) return { ok: false, error: schema.error }
  const defaults = parseJsonObject(step.default_parameters_text, `${label} 默认参数`)
  if (!defaults.ok) return { ok: false, error: defaults.error }
  const rollback = parseJsonObject(step.rollback_plan_text, `${label} 回滚计划`)
  if (!rollback.ok) return { ok: false, error: rollback.error }
  const selector = buildMediumSelector(step)
  if (!selector.ok) return { ok: false, error: `${label}：${selector.error}` }
  // 批次 13 依赖声明解析：逗号分隔 step_order 正整数；自引用/非正整数前端早拒，
  // 未知序/环由服务端校验兜底（模板全量替换写时校验）。
  const depsRaw = step.depends_on_text.trim()
  let dependsOn: number[] | undefined
  if (depsRaw) {
    const parts = depsRaw.split(',').map((s) => s.trim()).filter(Boolean)
    const nums: number[] = []
    for (const part of parts) {
      const n = Number(part)
      if (!Number.isInteger(n) || n <= 0) {
        return { ok: false, error: `${label}：依赖步骤序号必须是正整数` }
      }
      if (n === index + 1) {
        return { ok: false, error: `${label}：步骤不能依赖自身` }
      }
      nums.push(n)
    }
    dependsOn = nums
  }
  return {
    ok: true,
    payload: {
      step_order: index + 1,
      name: step.name.trim(),
      action_type: step.action_type,
      risk_level: step.risk_level,
      dry_run_supported: step.dry_run_supported,
      default_dry_run: step.default_dry_run,
      parameter_schema: schema.value,
      default_parameters: defaults.value,
      rollback_plan: rollback.value,
      timeout_seconds: step.timeout_seconds > 0 ? step.timeout_seconds : 300,
      command_spec_id: step.command_spec_id.trim(),
      medium_selector: selector.value,
      depends_on: dependsOn
    }
  }
}

// 组装模板全量提交载荷；返回首个校验错误（契约：name/operation_type/risk_level
// 必填且至少一个步骤，更新为全量步骤替换）。
export function buildTemplatePayload(
  form: TemplateFormState,
  steps: StepFormState[]
): { ok: boolean; payload?: Record<string, unknown>; error?: string } {
  if (!form.name.trim() || !form.operation_type || !form.risk_level) {
    return { ok: false, error: '请填写名称、操作类型和风险等级' }
  }
  if (!steps.length) {
    return { ok: false, error: '至少需要一个步骤' }
  }
  const schema = parseJsonObject(form.parameter_schema_text, '模板参数 schema')
  if (!schema.ok) return { ok: false, error: schema.error }
  const rollback = parseJsonObject(form.rollback_plan_text, '模板回滚计划')
  if (!rollback.ok) return { ok: false, error: rollback.error }
  const stepPayloads: Record<string, unknown>[] = []
  for (let i = 0; i < steps.length; i++) {
    const res = buildStepPayload(steps[i], i)
    if (!res.ok) return { ok: false, error: res.error }
    stepPayloads.push(res.payload as Record<string, unknown>)
  }
  return {
    ok: true,
    payload: {
      name: form.name.trim(),
      description: form.description.trim(),
      enabled: form.enabled,
      operation_type: form.operation_type,
      risk_level: form.risk_level,
      match_alert_name: form.match_alert_name.trim(),
      match_resource_type: form.match_resource_type.trim(),
      match_environment: form.match_environment.trim(),
      parameter_schema: schema.value,
      rollback_plan: rollback.value,
      steps: stepPayloads
    }
  }
}
