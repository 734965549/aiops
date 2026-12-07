import { http } from './request'
import type { PageResult } from './audit'

export interface PolicyScope {
  environment?: string
  account_id: string
  provider?: string
  application_ids?: string[]
  resource_types?: string[]
  // 批次 W1g：告警触发筛选维度（空=不限；契约 ops/cloud-observability-contract.md §6.7）。
  severities?: string[]
  regions?: string[]
}

export interface InspectionPolicy {
  policy_id: string
  name: string
  enabled: boolean
  schedule?: string
  scope: PolicyScope
  checks: string[]
  agent_profile?: string
  notification_policy_id?: string
  notify_enabled?: boolean
  notify_channel_id?: string
  notify_template_id?: string
  created_at: number
  updated_at: number
}

export interface TimelineEvent {
  ts: number
  event: string
  detail?: string
}

export interface InspectionRun {
  run_id: string
  policy_id: string
  status: string
  trigger_type: string
  summary?: string
  timeline?: TimelineEvent[]
  analysis_mode?: string
  ai_fallback_reason?: string
  started_at?: number
  finished_at?: number
  created_at: number
  updated_at: number
}

export interface AffectedResource {
  type: string
  id: string
  name?: string
}

export interface Recommendation {
  recommendation_id: string
  finding_id: string
  run_id: string
  title: string
  reason?: string
  suggested_action?: string
  risk_level: string
  status: string
  can_create_execution: boolean
  confidence: number
  uncertainty?: string
  task_id?: string
  execution_status?: string
  execution_finished_at?: number
  created_at: number
}

export interface InspectionFinding {
  finding_id: string
  run_id: string
  policy_id: string
  risk_level: string
  category?: string
  summary: string
  detail?: string
  affected_resources?: AffectedResource[]
  evidence_refs: string[]
  recommendations?: Recommendation[]
  confidence: number
  uncertainty?: string
  created_at: number
}

export interface CreatePolicyInput {
  policy_id?: string
  name: string
  enabled?: boolean
  schedule?: string
  scope: PolicyScope
  checks: string[]
  agent_profile?: string
  notification_policy_id?: string
  notify_enabled?: boolean
  notify_channel_id?: string
  notify_template_id?: string
}

export function listPolicies(params?: { page?: number; page_size?: number; enabled?: boolean; keyword?: string }) {
  return http<PageResult<InspectionPolicy>>({
    url: '/api/inspections/policies',
    method: 'get',
    params
  })
}

export function getPolicy(policyId: string) {
  return http<InspectionPolicy>({
    url: `/api/inspections/policies/${policyId}`,
    method: 'get'
  })
}

export function createPolicy(input: CreatePolicyInput) {
  return http<InspectionPolicy>({
    url: '/api/inspections/policies',
    method: 'post',
    data: input
  })
}

export function updatePolicy(policyId: string, input: Partial<CreatePolicyInput>) {
  return http<InspectionPolicy>({
    url: `/api/inspections/policies/${policyId}`,
    method: 'put',
    data: input
  })
}

export function deletePolicy(policyId: string) {
  return http<{ policy_id: string }>({
    url: `/api/inspections/policies/${policyId}`,
    method: 'delete'
  })
}

export function triggerRun(policyId: string) {
  return http<InspectionRun>({
    url: `/api/inspections/policies/${policyId}/runs`,
    method: 'post'
  })
}

export function getRun(runId: string) {
  return http<InspectionRun>({
    url: `/api/inspections/runs/${runId}`,
    method: 'get'
  })
}

export function listRuns(params?: { page?: number; page_size?: number; policy_id?: string; status?: string }) {
  return http<PageResult<InspectionRun>>({
    url: '/api/inspections/runs',
    method: 'get',
    params
  })
}

// 取消在途运行：pending/running -> cancelled 是如实终态而非错误（契约 §6）；
// 终态运行取消返回 412。
export function cancelRun(runId: string) {
  return http<InspectionRun>({
    url: `/api/inspections/runs/${runId}/cancel`,
    method: 'post'
  })
}

// 建议接受/忽略：仅 open 可流转，同态重复幂等，execution_created 拒绝（412）。
export function acceptRecommendation(recommendationId: string) {
  return http<Recommendation>({
    url: `/api/inspections/recommendations/${recommendationId}/accept`,
    method: 'post'
  })
}

export function dismissRecommendation(recommendationId: string) {
  return http<Recommendation>({
    url: `/api/inspections/recommendations/${recommendationId}/dismiss`,
    method: 'post'
  })
}

export function listFindings(params?: {
  page?: number
  page_size?: number
  run_id?: string
  policy_id?: string
  risk_level?: string
}) {
  return http<PageResult<InspectionFinding>>({
    url: '/api/inspections/findings',
    method: 'get',
    params
  })
}

export interface CreateExecutionFromRecommendationInput {
  execution_mode?: string
  medium_id?: string
  command_spec_id?: string
  arguments?: Record<string, unknown>
  confirm_intent?: string
  target_type?: string
  target_id?: string
  target_name?: string
  environment?: string
}

export interface CreateExecutionFromRecommendationResult {
  task_id: string
  status: string
  risk_level: string
}

/** 建议转执行：创建 Agent 模式执行任务（仅创建不执行，中高风险待确认）。 */
export function createExecutionFromRecommendation(recommendationId: string, input: CreateExecutionFromRecommendationInput) {
  return http<CreateExecutionFromRecommendationResult>({
    url: `/api/inspections/recommendations/${recommendationId}/execution`,
    method: 'post',
    data: input
  })
}
