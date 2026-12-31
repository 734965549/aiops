// 变更与发布管理 API（契约 ops/change-contract.md，批次 W4f）。
import { http } from './request'
import type { PageResult } from './audit'

export interface ChangeItem {
  change_id: string
  title: string
  description: string
  change_type: string
  risk_level: string
  status: string
  application_id: string
  application_name: string
  resource_ids: string
  version: string
  owner_id: string
  owner_name: string
  approval_id: string
  scheduled_at?: string | null
  release_plan: string
  rollback_plan: string
  verify_checklist: string
  change_report: string
  ai_risk_analysis: string
  ai_risk_analyzed_at?: string | null
  finished_at?: string | null
  created_at: string
  updated_at: string
  timeline?: ChangeTimelineItem[]
  steps?: ReleaseStep[]
}

export interface ChangeTimelineItem {
  event_type: string
  actor_id: string
  actor_name: string
  message: string
  created_at: string
}

export interface ChangeListQuery {
  page?: number
  page_size?: number
  status?: string
  change_type?: string
  risk_level?: string
  application_id?: string
  keyword?: string
  mine?: boolean
  /** 全局维度快照精确匹配（adr-global-context-switcher）；哨兵值 unknown 同等参与。 */
  business_line?: string
  environment?: string
  cluster?: string
}

export interface ChangePayload {
  title: string
  description?: string
  change_type?: string
  risk_level?: string
  application_id?: string
  application_name?: string
  resource_ids?: string
  version?: string
  scheduled_at?: string
  release_plan?: string
  rollback_plan?: string
  verify_checklist?: string
}

export function listChanges(params: ChangeListQuery) {
  return http<PageResult<ChangeItem>>({ url: '/api/changes', method: 'get', params })
}

export function getChange(changeId: string) {
  return http<ChangeItem>({ url: `/api/changes/${changeId}`, method: 'get' })
}

export function createChange(payload: ChangePayload) {
  return http<ChangeItem>({ url: '/api/changes', method: 'post', data: payload })
}

export function updateChange(changeId: string, payload: ChangePayload) {
  return http<ChangeItem>({ url: `/api/changes/${changeId}`, method: 'put', data: payload })
}

export function submitChangeApproval(changeId: string, approverIds?: string[]) {
  return http<ChangeItem>({
    url: `/api/changes/${changeId}/submit-approval`,
    method: 'post',
    data: { approver_ids: approverIds || [] }
  })
}

export function transitionChange(changeId: string, status: string, message?: string) {
  return http<ChangeItem>({
    url: `/api/changes/${changeId}/transition`,
    method: 'post',
    data: { status, message: message || '' }
  })
}

export function recordChangeReport(changeId: string, content: string) {
  return http<ChangeItem>({ url: `/api/changes/${changeId}/report`, method: 'post', data: { content } })
}

export interface ReleaseStep {
  step_no: number
  name: string
  batch_label: string
  pause_before: boolean
  status: string
  runbook_template_id: string
  exec_task_id: string
  target_type: string
  target_id: string
  target_name: string
  completed_at?: string | null
}

export interface ReleaseStepInput {
  name: string
  batch_label?: string
  pause_before?: boolean
  runbook_template_id?: string
  target_type?: string
  target_id?: string
  target_name?: string
}

export function defineChangeSteps(changeId: string, steps: ReleaseStepInput[]) {
  return http<{ steps: ReleaseStep[] }>({
    url: `/api/changes/${changeId}/steps`,
    method: 'put',
    data: { steps }
  })
}

export function completeChangeStep(changeId: string, stepNo: number) {
  return http<{ steps: ReleaseStep[] }>({
    url: `/api/changes/${changeId}/steps/${stepNo}/complete`,
    method: 'post'
  })
}

export function resumeChangeStep(changeId: string, stepNo: number) {
  return http<{ steps: ReleaseStep[] }>({
    url: `/api/changes/${changeId}/steps/${stepNo}/resume`,
    method: 'post'
  })
}

export function analyzeChangeRisk(changeId: string) {
  return http<ChangeItem>({ url: `/api/changes/${changeId}/analyze-risk`, method: 'post' })
}

// ---- 发版事件（ops/change-contract.md §7，步骤 12.2） ----

export interface ReleaseEventItem {
  event_id: string
  source_id: string
  external_id: string
  application_id: string
  service_name: string
  environment: string
  cluster_id: string
  namespace: string
  workload_kind: string
  workload_name: string
  images_before: string[]
  images_after: string[]
  kind: 'release' | 'rollback' | 'restart' | 'config' | string
  started_at: string
  finished_at?: string | null
  status: 'running' | 'success' | 'failed' | 'canceled' | string
  operator_name: string
  commit_id: string
  change_url: string
  change_id: string
  origin: 'cce' | 'codearts' | 'webhook' | 'manual' | string
  created_at: string
  updated_at: string
}

export interface ReleaseEventListQuery {
  page?: number
  page_size?: number
  service_name?: string
  environment?: string
  cluster_id?: string
  namespace?: string
  workload_kind?: string
  workload_name?: string
  application_id?: string
  kind?: string
  status?: string
  origin?: string
  /** RFC3339 时间范围（按 started_at 过滤）。 */
  started_from?: string
  started_to?: string
}

export interface ReleaseEventListResult {
  items: ReleaseEventItem[]
  total: number
  page: number
  page_size: number
  /** 最近一次采集全部集群成功时间；为空表示从未成功。 */
  last_success_at?: string | null
  /** 超过 10 分钟未成功更新或从未成功。 */
  stale: boolean
}

export interface ReleaseEventPayload {
  external_id?: string
  application_id?: string
  service_name: string
  environment?: string
  cluster_id?: string
  namespace?: string
  workload_kind?: string
  workload_name?: string
  images_before?: string[]
  images_after?: string[]
  kind?: string
  /** RFC3339。 */
  started_at: string
  finished_at?: string
  status?: string
  operator_name?: string
  commit_id?: string
  change_url?: string
  change_id?: string
}

export function listReleaseEvents(params: ReleaseEventListQuery) {
  return http<ReleaseEventListResult>({ url: '/api/changes/release-events', method: 'get', params })
}

export function createReleaseEvent(payload: ReleaseEventPayload) {
  return http<ReleaseEventItem>({ url: '/api/changes/release-events', method: 'post', data: payload })
}
