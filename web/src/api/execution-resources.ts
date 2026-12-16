import { http } from './request'
import type { PageResult } from './execution'
import { consumeSSE, isAbortError } from './sse'

// 执行资源 API：Medium / Agent / Command Spec / 任务日志（ops/execution-agent-contract.md）。

export interface ExecutionMedium {
  medium_id: string
  name: string
  medium_type: string
  environment: string
  region: string
  network_zone: string
  integration_account_id?: string
  capabilities: string[]
  allowed_command_ids?: string[]
  max_risk_level: string
  enabled: boolean
  health_status: string
  description?: string
  created_at: number
  updated_at: number
}

export interface MediumListQuery {
  page?: number
  page_size?: number
  enabled?: boolean
  environment?: string
  medium_type?: string
  keyword?: string
}

export interface CreateMediumInput {
  medium_id?: string
  name: string
  medium_type: string
  environment?: string
  region?: string
  network_zone?: string
  integration_account_id?: string
  capabilities?: string[]
  allowed_command_ids?: string[]
  max_risk_level?: string
  enabled?: boolean
  description?: string
}

export interface UpdateMediumInput {
  name?: string
  description?: string
  region?: string
  network_zone?: string
  integration_account_id?: string
  capabilities?: string[]
  allowed_command_ids?: string[]
  max_risk_level?: string
}

export function listMedia(query: MediumListQuery = {}) {
  return http<PageResult<ExecutionMedium>>({ url: '/api/executions/media', method: 'get', params: query })
}

export function createMedium(input: CreateMediumInput) {
  return http<ExecutionMedium>({ url: '/api/executions/media', method: 'post', data: input })
}

export function updateMedium(mediumId: string, input: UpdateMediumInput) {
  return http<ExecutionMedium>({
    url: `/api/executions/media/${encodeURIComponent(mediumId)}`,
    method: 'patch',
    data: input
  })
}

export function setMediumEnabled(mediumId: string, enabled: boolean) {
  return http<ExecutionMedium>({
    url: `/api/executions/media/${encodeURIComponent(mediumId)}/${enabled ? 'enable' : 'disable'}`,
    method: 'post'
  })
}

export interface ExecutionAgent {
  agent_id: string
  medium_id: string
  status: string
  version?: string
  capabilities: string[]
  running_tasks: number
  free_slots: number
  last_heartbeat?: number
  disabled: boolean
  created_at?: number
  updated_at?: number
}

export interface AgentListQuery {
  page?: number
  page_size?: number
  medium_id?: string
  status?: string
  keyword?: string
}

export function listExecutionAgents(query: AgentListQuery = {}) {
  return http<PageResult<ExecutionAgent>>({ url: '/api/executions/agents', method: 'get', params: query })
}

export function setAgentDisabled(agentId: string, disabled: boolean) {
  return http<ExecutionAgent>({
    url: `/api/executions/agents/${encodeURIComponent(agentId)}/${disabled ? 'disable' : 'enable'}`,
    method: 'post'
  })
}

// Agent Token 生命周期管理面（ops/execution-agent-contract.md §4.4，批次 10）。
// 清单永不输出 hash/明文；吊销幂等，remaining_active 供运维判断锁定风险。
export interface AgentToken {
  token_ref_id: string
  agent_id: string
  status: string
  issued_at: number
  expires_at: number
  grace_expires_at?: number
  replaced_by?: string
  revoked_at?: number
  revoke_reason?: string
}

export interface RevokeAgentTokenResult {
  token_ref_id: string
  status: string
  remaining_active: number
}

export function listAgentTokens(agentId: string) {
  return http<AgentToken[]>({
    url: `/api/executions/agents/${encodeURIComponent(agentId)}/tokens`,
    method: 'get'
  })
}

export function revokeAgentToken(agentId: string, tokenRefId: string, reason?: string) {
  return http<RevokeAgentTokenResult>({
    url: `/api/executions/agents/${encodeURIComponent(agentId)}/tokens/${encodeURIComponent(tokenRefId)}/revoke`,
    method: 'post',
    data: { reason: reason || '' }
  })
}

export interface CommandSpec {
  command_spec_id: string
  name: string
  action_type: string
  medium_types: string[]
  risk_level: string
  command_template: string
  argument_schema: Record<string, unknown>
  timeout_seconds: number
  allowed_exit_codes?: number[]
  output_redaction?: Record<string, unknown>
  required_caps?: string[]
  enabled: boolean
  description?: string
}

export function listCommandSpecs(query: { page?: number; page_size?: number } = {}) {
  return http<PageResult<CommandSpec>>({ url: '/api/executions/command-specs', method: 'get', params: query })
}

// 批次 L5b 受控脚本库管理面（ops/execution-agent-contract.md §3.2）。
// 安全不变量：模板仍是静态模板 + {placeholder} 闭集——本 CRUD 只改变谁可定义模板，
// 不放开自由 shell；创建强制 enabled=false，启用是独立显式动作。

export interface CreateCommandSpecInput {
  command_spec_id?: string
  name: string
  action_type?: string
  medium_types: string[]
  risk_level: string
  command_template: string
  argument_schema?: Record<string, unknown>
  timeout_seconds: number
  allowed_exit_codes?: number[]
  output_redaction?: Record<string, unknown>
  required_caps?: string[]
  description?: string
}

export interface UpdateCommandSpecInput {
  name?: string
  action_type?: string
  medium_types?: string[]
  risk_level?: string
  command_template?: string
  argument_schema?: Record<string, unknown>
  timeout_seconds?: number
  allowed_exit_codes?: number[]
  output_redaction?: Record<string, unknown>
  required_caps?: string[]
  description?: string
}

export function createCommandSpec(input: CreateCommandSpecInput) {
  return http<CommandSpec>({ url: '/api/executions/command-specs', method: 'post', data: input })
}

export function updateCommandSpec(commandSpecId: string, input: UpdateCommandSpecInput) {
  return http<CommandSpec>({
    url: `/api/executions/command-specs/${encodeURIComponent(commandSpecId)}`,
    method: 'patch',
    data: input
  })
}

export function setCommandSpecEnabled(commandSpecId: string, enabled: boolean) {
  return http<CommandSpec>({
    url: `/api/executions/command-specs/${encodeURIComponent(commandSpecId)}/${enabled ? 'enable' : 'disable'}`,
    method: 'post'
  })
}

export interface ExecutionLogEntry {
  sequence: number
  /** 步骤执行轮次（批次 L5d 重试）；缺省视为 1。 */
  attempt?: number
  stream: string
  content: string
  truncated?: boolean
  redacted?: boolean
  created_at?: number
}

// 契约登记：非实时，轮询语义；step_id 必填。
export function listTaskLogs(taskId: string, stepId: string) {
  return http<ExecutionLogEntry[]>({
    url: `/api/executions/tasks/${encodeURIComponent(taskId)}/logs`,
    method: 'get',
    params: { step_id: stepId }
  })
}

export interface StreamTaskLogsHandlers {
  onEntry?: (entry: ExecutionLogEntry) => void
  onError?: (error: unknown) => void
  signal?: AbortSignal
}

/**
 * SSE 实时订阅任务步骤日志（W2a，ops/execution-contract.md §日志流）。
 * GET + fetch 读取 text/event-stream，认证经 httpOnly cookie 自动携带。
 * 服务端在任务到达终态且日志排空后主动关闭流；promise 随流闭合 resolve。
 * 调用方取消（AbortController）时不视为错误。
 */
export async function streamTaskLogs(
  taskId: string,
  stepId: string,
  handlers: StreamTaskLogsHandlers = {}
): Promise<void> {
  const url = `/api/executions/tasks/${encodeURIComponent(taskId)}/logs/stream?step_id=${encodeURIComponent(stepId)}`
  let response: Response
  try {
    response = await fetch(url, {
      method: 'GET',
      credentials: 'include',
      headers: { Accept: 'text/event-stream' },
      signal: handlers.signal
    })
  } catch (error) {
    if (isAbortError(error)) return
    throw error
  }
  if (!response.ok) {
    throw new Error(`log stream open failed: ${response.status}`)
  }
  try {
    await consumeSSE(
      response,
      (frame) => {
        if (frame.event === 'error') {
          handlers.onError?.(new Error('log stream terminated by server'))
          return
        }
        if (!frame.data) return
        try {
          handlers.onEntry?.(JSON.parse(frame.data) as ExecutionLogEntry)
        } catch {
          // 单帧解析失败不中断流——后续帧仍可消费。
        }
      },
      handlers.signal
    )
  } catch (error) {
    if (isAbortError(error)) return
    throw error
  }
}
