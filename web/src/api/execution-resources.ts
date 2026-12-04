import { http } from './request'
import type { PageResult } from './execution'

// 执行资源 API：Medium / Agent / Command Spec / 任务日志（ops/execution-agent-contract.md）。

export interface ExecutionMedium {
  medium_id: string
  name: string
  medium_type: string
  environment: string
  region: string
  network_zone: string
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
  required_caps?: string[]
  enabled: boolean
  description?: string
}

export function listCommandSpecs(query: { page?: number; page_size?: number } = {}) {
  return http<PageResult<CommandSpec>>({ url: '/api/executions/command-specs', method: 'get', params: query })
}

export interface ExecutionLogEntry {
  sequence: number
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
