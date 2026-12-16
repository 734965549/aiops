// 执行任务页纯逻辑（验收 4.4.2 专项）：状态映射、来源标签、依赖翻译、
// CONFIRM 确认门槛与 AI 上下文组装。抽取自 index.vue，行为保持一致。
import type { ExecutionStep, ExecutionTask } from '@/api/execution'

const STATUS_LABELS: Record<string, string> = {
  // 批次 L5c 审批门禁：high/critical 创建后先等待审批，全封闭状态
  pending_approval: '审批中',
  pending_confirm: '待确认',
  pending_execute: '待执行',
  running: '执行中',
  success: '成功',
  failed: '失败',
  cancelled: '已取消',
  rollback_pending: '回滚待确认',
  rollback_running: '回滚中',
  rolled_back: '已回滚',
  rollback_failed: '回滚失败'
}

const STATUS_COLORS: Record<string, string> = {
  pending_approval: 'purple',
  pending_confirm: 'orangered',
  pending_execute: 'orange',
  running: 'arcoblue',
  success: 'green',
  failed: 'red',
  cancelled: 'gray',
  rollback_pending: 'orangered',
  rollback_running: 'arcoblue',
  rolled_back: 'green',
  rollback_failed: 'red'
}

const STEP_STATUS_COLORS: Record<string, string> = {
  pending: 'gray',
  running: 'arcoblue',
  success: 'green',
  failed: 'red',
  // 批次 L5e：条件为 false/求值出错（或级联）而未执行——与 pending 的灰色区分开
  skipped: 'cyan'
}

export function statusLabel(s: string): string {
  return STATUS_LABELS[s] || s
}

export function statusColor(s: string): string {
  return STATUS_COLORS[s] || 'gray'
}

export function stepStatusColor(s: string): string {
  return STEP_STATUS_COLORS[s] || 'gray'
}

// 告警来源截断前 8 位业务 ID 展示；无 source_id 时退化为来源类型名。
export function sourceLabel(task: Pick<ExecutionTask, 'source_type' | 'source_id'>): string {
  if (task.source_type === 'alert') {
    return task.source_id ? `告警 ${task.source_id.slice(0, 8)}…` : '告警'
  }
  return task.source_type || '—'
}

export function formatJsonBrief(obj?: Record<string, unknown>): string {
  if (!obj || !Object.keys(obj).length) return '—'
  const text = JSON.stringify(obj)
  return text.length > 80 ? `${text.slice(0, 80)}…` : text
}

// 批次 13：物化依赖 step_id 翻译为可读 #step_order 引用——原始 UUID 无阅读价值；
// 未命中映射（跨任务或脏数据）渲染 #? 而不是泄露 UUID。
export function buildStepOrderById(steps: ExecutionStep[] | undefined): Record<string, number> {
  const map: Record<string, number> = {}
  for (const st of steps ?? []) {
    map[st.id] = st.step_order
  }
  return map
}

export function formatDepends(deps: string[], orderById: Record<string, number>): string {
  return deps
    .map((id) => {
      const order = orderById[id]
      return order !== undefined ? `#${order}` : '#?'
    })
    .join(', ')
}

// 状态门禁：只有 pending_confirm 可确认/拒绝，只有 pending_execute 可开始执行。
export function canConfirmStatus(status: string | undefined): boolean {
  return status === 'pending_confirm'
}

export function canExecuteStatus(status: string | undefined): boolean {
  return status === 'pending_execute'
}

// CONFIRM 确认文本必须精确匹配（大小写敏感，ops/execution-contract.md §5.3）。
export function isConfirmTextValid(input: string): boolean {
  return input === 'CONFIRM'
}

const RISK_HINT_LABELS: Record<string, string> = {
  critical: '严重风险',
  high: '高风险',
  medium: '中风险'
}

export function confirmHintText(riskLevel: string | undefined): string {
  const label = (riskLevel && RISK_HINT_LABELS[riskLevel]) || '待确认'
  return `该操作为${label}任务，请在下方输入 CONFIRM 以确认执行。`
}

// 失败行高亮仅针对未容忍的失败；被 continue_on_fail 容忍的失败不使任务失败，不应与硬失败同色。
export function stepRowClass(record: Record<string, unknown>): string {
  return record.status === 'failed' && !record.continue_on_fail ? 'step-row-failed' : ''
}

// ---- 批次 L5d/L5e：失败容忍、手动重试与条件跳过的纯逻辑 ----

/** 被 continue_on_fail 容忍的失败步骤。 */
export function isToleratedFailure(step: Pick<ExecutionStep, 'status' | 'continue_on_fail'>): boolean {
  return step.status === 'failed' && step.continue_on_fail === true
}

/** 任务内被容忍的失败步骤数（forward 相位）——任务判成功时仍须如实提示。 */
export function toleratedFailureCount(steps: ExecutionStep[] | undefined): number {
  return forwardSteps(steps).filter(isToleratedFailure).length
}

/** 执行轮次标签：首轮不展示，重试后展示「第 N 次」。 */
export function attemptLabel(step: Pick<ExecutionStep, 'attempt'>): string {
  const attempt = step.attempt ?? 1
  return attempt > 1 ? `第 ${attempt} 次` : ''
}

const SKIP_REASON_LABELS: Record<string, string> = {
  condition_false: '条件不满足',
  eval_error: '条件求值出错',
  invalid_condition: '条件无效'
}

/** 已跳过步骤的跳过原因（服务端写入 output.skip_reason，error_message 带细节）。 */
export function skipReasonLabel(step: Pick<ExecutionStep, 'status' | 'output'>): string {
  if (step.status !== 'skipped') return ''
  const code = step.output?.skip_reason
  return (typeof code === 'string' && SKIP_REASON_LABELS[code]) || '已跳过'
}

/**
 * 步骤重试入口可见边界（与后端 execution-contract §3.5 一致）：
 * 任务 failed（相位已 drain 到终态）、正向相位、未容忍的 failed 步骤、非模拟模式。
 */
export function canRetryStep(
  task: Pick<ExecutionTask, 'status' | 'execution_mode'> | undefined,
  step: Pick<ExecutionStep, 'status' | 'phase' | 'continue_on_fail'>
): boolean {
  if (!task || task.status !== 'failed') return false
  if (task.execution_mode === 'simulated') return false
  if ((step.phase ?? 'forward') !== 'forward') return false
  return step.status === 'failed' && !step.continue_on_fail
}

/** medium 及以上风险任务重试必须输入 CONFIRM（低风险任务创建时即免确认，重试同口径）。 */
export function retryNeedsConfirm(riskLevel: string | undefined): boolean {
  return riskLevel === 'medium' || riskLevel === 'high' || riskLevel === 'critical'
}

export interface ExecutionAIContextInput {
  page: string
  page_title: string
  execution_id: string
  alert_id?: string
  resource_id?: string
  resource_type?: string
}

// 执行页资源级上下文（ops/ai-contract.md §10.8）：
// 任务本身用 execution_id 表达；来源为告警时带 alert_id，目标是资源时带 resource_id/type。
// 不把 parameters/输出等自由文本写入上下文。返回 null 表示应清空上下文。
export function buildExecutionAIContext(task: ExecutionTask | undefined | null): ExecutionAIContextInput | null {
  if (!task?.id) return null
  const fromAlert = task.source_type === 'alert' ? (task.source_id || '').trim() : ''
  const isResourceTarget = task.target_type === 'resource'
  return {
    page: 'executions',
    page_title: `执行任务 · ${task.name || task.id}`,
    execution_id: task.id,
    alert_id: fromAlert || undefined,
    resource_id: isResourceTarget ? task.target_id : undefined,
    resource_type: isResourceTarget ? task.target_type : undefined
  }
}

// ---- 批次 J4：确认时介体选择器可见性纯逻辑 ----

/** forward 相位步骤（无 phase 字段的 legacy 行视为 forward）。 */
export function forwardSteps(steps: ExecutionStep[] | undefined): ExecutionStep[] {
  return (steps ?? []).filter((s) => (s.phase ?? 'forward') === 'forward')
}

/** 任务物化参数中的 command_spec_id（agent 直接创建路径物化，ops/execution-contract §5.1）。 */
export function taskCommandSpecId(task: ExecutionTask | undefined): string {
  const v = task?.parameters?.command_spec_id
  return typeof v === 'string' && v ? v : ''
}

/** 任务当前介体：parameters.medium_id 优先，回退首个 forward 步骤介体。 */
export function taskCurrentMediumId(task: ExecutionTask | undefined, steps: ExecutionStep[] | undefined): string {
  const v = task?.parameters?.medium_id
  if (typeof v === 'string' && v) return v
  return forwardSteps(steps)[0]?.medium_id ?? ''
}

/**
 * 确认时介体选择器可见边界（与后端 execution-contract §5.3 一致）：
 * 仅 agent 模式、非 Runbook 展开、单 forward 步骤且物化 command_spec_id 的任务。
 */
export function canOverrideMediumAtConfirm(task: ExecutionTask | undefined, steps: ExecutionStep[] | undefined): boolean {
  if (!task || task.execution_mode !== 'agent') return false
  if (task.runbook_template_id) return false
  if (!taskCommandSpecId(task)) return false
  return forwardSteps(steps).length === 1
}
