import { http } from './request'

export interface RunbookRecommendation {
  template_id: string
  name: string
  description: string
  risk_level: string
  operation_type: string
  matched_reason: string
  steps_count: number
  dry_run_supported: boolean
  parameter_schema: Record<string, unknown>
}

export interface RunbookTemplate {
  template_id: string
  name: string
  description: string
  enabled: boolean
  operation_type: string
  risk_level: string
  match_alert_name?: string
  match_resource_type?: string
  match_environment?: string
  parameter_schema: Record<string, unknown>
  rollback_plan?: Record<string, unknown>
  /** 批次 L5f：任务级并发度上限（0=不限，合法 0..32）。 */
  max_parallel?: number
  created_by?: string
  created_at: number
  updated_at: number
}

export interface RunbookStep {
  step_id: string
  template_id: string
  step_order: number
  name: string
  action_type: string
  risk_level: string
  dry_run_supported: boolean
  default_dry_run: boolean
  parameter_schema: Record<string, unknown>
  default_parameters: Record<string, unknown>
  rollback_plan?: Record<string, unknown>
  timeout_seconds: number
  command_spec_id?: string
  medium_selector?: {
    medium_type?: string
    environment?: string
    region?: string
    network_zone?: string
    capabilities?: string[]
  }
  // 批次 13：模板级依赖声明（同模板步骤 step_order 序引用）——空=根或 legacy 线性合成。
  depends_on?: number[]
  /** 批次 L5d：失败容忍声明——该步骤失败不阻断下游、不使任务失败。 */
  continue_on_fail?: boolean
  /** 批次 L5e：闭集声明式条件表达式（只可引用本步骤的传递依赖祖先；语法见 execution-contract §3.6）。 */
  condition?: Record<string, unknown>
}

export interface RunbookTemplateDetail {
  template: RunbookTemplate
  steps: RunbookStep[]
}

export interface PageResult<T> {
  items: T[]
  total: number
  page: number
  page_size: number
}

export function listRunbookRecommendations(alertId: string) {
  return http<{ items: RunbookRecommendation[] }>({
    url: '/api/runbooks/recommendations',
    method: 'get',
    params: { alert_id: alertId }
  })
}

export function listRunbookTemplates(query: { page?: number; page_size?: number; keyword?: string } = {}) {
  return http<PageResult<RunbookTemplate>>({
    url: '/api/runbooks/templates',
    method: 'get',
    params: query
  })
}

export function getRunbookTemplate(templateId: string) {
  return http<RunbookTemplateDetail>({
    url: `/api/runbooks/templates/${encodeURIComponent(templateId)}`,
    method: 'get'
  })
}

export function createRunbookTemplate(data: Record<string, unknown>) {
  return http<RunbookTemplateDetail>({
    url: '/api/runbooks/templates',
    method: 'post',
    data
  })
}

export function updateRunbookTemplate(templateId: string, data: Record<string, unknown>) {
  return http<RunbookTemplateDetail>({
    url: `/api/runbooks/templates/${encodeURIComponent(templateId)}`,
    method: 'put',
    data
  })
}

export function deleteRunbookTemplate(templateId: string) {
  return http<null>({
    url: `/api/runbooks/templates/${encodeURIComponent(templateId)}`,
    method: 'delete'
  })
}
