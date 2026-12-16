import { http } from './request'

export type ExecutionStatus =
  | 'pending_approval'
  | 'pending_confirm'
  | 'pending_execute'
  | 'running'
  | 'success'
  | 'failed'
  | 'cancelled'
  | 'rollback_pending'
  | 'rollback_running'
  | 'rolled_back'
  | 'rollback_failed'

export type ExecutionSourceType = 'alert' | 'manual' | 'ai_conversation' | 'inspection' | 'change'
export type ExecutionOperationType = 'restart' | 'scale' | 'script' | 'runbook' | 'custom'

export interface ExecutionTask {
  id: string
  name: string
  source_type: ExecutionSourceType | string
  source_id?: string
  operation_type: ExecutionOperationType | string
  target_type?: string
  target_id?: string
  target_name?: string
  environment?: string
  risk_level: string
  status: ExecutionStatus | string
  execution_mode?: string
  parameters: Record<string, unknown>
  rollback_plan?: Record<string, unknown>
  runbook_template_id?: string
  runbook_name?: string
  dry_run?: boolean
  result_summary?: string
  error_message?: string
  approval_id?: string
  /** 批次 L5f：任务级并发度上限（同相位 running 步骤数不超过；缺省/0=不限）。 */
  max_parallel?: number
  created_by?: string
  confirmed_by?: string
  executed_by?: string
  created_at: number
  confirmed_at?: number
  started_at?: number
  finished_at?: number
}

export interface ExecutionStep {
  id: string
  task_id: string
  step_order: number
  name: string
  action_type: string
  status: string
  phase?: 'forward' | 'rollback' | string
  // 批次 13：步骤级介体绑定与物化依赖（同任务步骤 id 列表）——DAG 呈现数据源。
  medium_id?: string
  depends_on?: string[]
  /** 批次 L5d：失败容忍声明——该步骤失败不阻断下游、不使任务判失败（失败仍如实呈现）。 */
  continue_on_fail?: boolean
  /** 批次 L5d：执行轮次（从 1 起，手动重试 +1；历史轮次日志保留）。 */
  attempt?: number
  /** 批次 L5e：闭集声明式条件表达式（只读展示，永不进入命令构造）。 */
  condition?: Record<string, unknown>
  risk_level?: string
  dry_run?: boolean
  parameters?: Record<string, unknown>
  rollback_plan?: Record<string, unknown>
  output: Record<string, unknown>
  error_message?: string
  started_at?: number
  finished_at?: number
}

export interface ExecutionTaskDetail {
  task: ExecutionTask
  steps: ExecutionStep[]
}

export interface CreateExecutionTaskInput {
  name?: string
  source_type: ExecutionSourceType | string
  source_id?: string
  operation_type?: ExecutionOperationType | string
  target_type?: string
  target_id?: string
  target_name?: string
  environment?: string
  parameters?: Record<string, unknown>
  rollback_plan?: Record<string, unknown>
  risk_level?: string
  runbook_template_id?: string
  dry_run?: boolean
  execution_mode?: string
  // 批次 N2：agent 模式 medium_id 可选，缺省时平台自动选择介体（无匹配 412 显式失败）。
  medium_id?: string
  command_spec_id?: string
  arguments?: Record<string, unknown>
}

export interface CreateExecutionTaskResult {
  task_id: string
  status: string
  risk_level: string
  confirm_url?: string
  /** 批次 L5c：high/critical 自动提交的审批单 ID（pending_approval 时非空）。 */
  approval_id?: string
}

export interface PageResult<T> {
  items: T[]
  total: number
  page: number
  page_size: number
}

export interface ExecutionListQuery {
  page?: number
  page_size?: number
  status?: string
  source_type?: string
  source_id?: string
  keyword?: string
  /** 全局维度过滤（adr-global-context-switcher）：介体语义近似值，契约如实注明。 */
  environment?: string
}

export function listExecutionTasks(query: ExecutionListQuery = {}) {
  return http<PageResult<ExecutionTask>>({
    url: '/api/executions/tasks',
    method: 'get',
    params: query
  })
}

export function getExecutionTask(taskId: string) {
  return http<ExecutionTaskDetail>({
    url: `/api/executions/tasks/${encodeURIComponent(taskId)}`,
    method: 'get'
  })
}

export function createExecutionTask(input: CreateExecutionTaskInput) {
  return http<CreateExecutionTaskResult>({
    url: '/api/executions/tasks',
    method: 'post',
    data: input
  })
}

// 确认执行；mediumId 为批次 J4 可选确认时介体覆盖（仅 agent 单步非 Runbook 任务，
// 服务端重校验规格兼容/风险容量/维度相干，ops/execution-contract.md §5.3）。
export function confirmExecutionTask(taskId: string, confirmText: string, mediumId?: string) {
  const data: Record<string, unknown> = { confirm: true, confirm_text: confirmText }
  if (mediumId) {
    data.medium_id = mediumId
  }
  return http<ExecutionTask>({
    url: `/api/executions/tasks/${encodeURIComponent(taskId)}/confirm`,
    method: 'post',
    data
  })
}

// 拒绝执行任务：pending_confirm -> cancelled，不要求 CONFIRM 文本（ops/execution-contract.md §5.3）。
export function rejectExecutionTask(taskId: string) {
  return http<ExecutionTask>({
    url: `/api/executions/tasks/${encodeURIComponent(taskId)}/confirm`,
    method: 'post',
    data: { confirm: false }
  })
}

export function executeTask(taskId: string) {
  return http<ExecutionTaskDetail>({
    url: `/api/executions/tasks/${encodeURIComponent(taskId)}/execute`,
    method: 'post',
    data: {}
  })
}

// ---- 批次 L5d 失败步骤手动重试 ----

// 重试 failed 任务的未容忍失败步骤：步骤复位 pending（attempt+1）、任务 failed→running。
// 权限沿用 confirm；medium 及以上风险任务必须携带 CONFIRM（大小写敏感）。
export function retryExecutionStep(taskId: string, stepId: string, confirmText?: string) {
  return http<ExecutionTaskDetail>({
    url: `/api/executions/tasks/${encodeURIComponent(taskId)}/steps/${encodeURIComponent(stepId)}/retry`,
    method: 'post',
    data: confirmText ? { confirm_text: confirmText } : {}
  })
}

// ---- 批次 8 回滚编排 ----

export interface RollbackStepPreview {
  step_id: string
  name: string
  step_order: number
  executable: boolean
  description?: string
}

export interface RollbackInitiation {
  task: ExecutionTask
  executable_steps: RollbackStepPreview[]
  advisory_steps: RollbackStepPreview[]
}

// 发起回滚：failed agent 任务物化逆序回滚步骤并转 rollback_pending；
// 响应覆盖清单供确认 modal 知情展示（ops/execution-contract.md §4.1）。
export function initiateRollback(taskId: string) {
  return http<RollbackInitiation>({
    url: `/api/executions/tasks/${encodeURIComponent(taskId)}/rollback`,
    method: 'post'
  })
}

export function confirmRollback(taskId: string, confirmText: string) {
  return http<ExecutionTask>({
    url: `/api/executions/tasks/${encodeURIComponent(taskId)}/rollback/confirm`,
    method: 'post',
    data: { confirm_text: confirmText }
  })
}

export function cancelRollback(taskId: string) {
  return http<ExecutionTask>({
    url: `/api/executions/tasks/${encodeURIComponent(taskId)}/rollback/cancel`,
    method: 'post'
  })
}

export interface ExecutionMedium {
  medium_id: string
  name: string
  medium_type?: string
  environment?: string
  region?: string
  network_zone?: string
  capabilities?: string[]
  max_risk_level?: string
  enabled?: boolean
  health_status?: string
  created_at?: number
}

/** 执行介体列表（转执行对话框选择目标介体）。
 *  command_spec_id 为批次 J4 规格兼容过滤：仅返回类型/caps/allowed_command_ids 匹配该规格的介体，
 *  供确认页介体选择器等场景使用。 */
export function listExecutionMedia(params?: {
  page?: number
  page_size?: number
  status?: string
  enabled?: boolean
  command_spec_id?: string
}) {
  return http<import('./audit').PageResult<ExecutionMedium>>({
    url: '/api/executions/media',
    method: 'get',
    params
  })
}
