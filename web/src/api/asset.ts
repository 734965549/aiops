import { http, isApiHttpError } from './request'
import type { PageResult } from './audit'

export interface Application {
  id: string
  name: string
  environment?: string
  namespace?: string
  description?: string
  observability_service_names?: string[]
  unverified_service_names?: string[]
  origin?: string
  created_at: number
  updated_at: number
}

export interface Resource {
  id: string
  application_id: string
  name?: string
  resource_type?: string
  namespace?: string
  pod?: string
  node?: string
  instance?: string
  source?: string
  verified?: boolean
  verification_source?: string
  relation_count?: number
  integration_account_id?: string
  cloud_resource_id?: string
  cloud_resource_type?: string
  region?: string
  sync_status?: string
  last_synced_at?: number
  sync_batch_id?: string
  labels?: Record<string, string>
  created_at: number
  updated_at: number
}

export interface CreateApplicationInput {
  id?: string
  name: string
  environment?: string
  namespace?: string
  description?: string
  observability_service_names?: string[]
}

export interface CreateResourceInput {
  id?: string
  application_id: string
  name?: string
  resource_type?: string
  namespace?: string
  pod?: string
  node?: string
  instance?: string
}

export interface UpdateResourceInput {
  name?: string
  resource_type?: string
  namespace?: string
  pod?: string
  node?: string
  instance?: string
}

export interface MatchRule {
  id: string
  name: string
  enabled: boolean
  priority: number
  target_type: string
  source_type: string
  label_key: string
  label_value_pattern: string
  application_id: string
  resource_id?: string
  created_at: number
  updated_at: number
}

export interface CreateMatchRuleInput {
  id?: string
  name: string
  enabled?: boolean
  priority?: number
  target_type?: string
  source_type?: string
  label_key: string
  label_value_pattern: string
  application_id: string
  resource_id?: string
}

export interface UpdateMatchRuleInput {
  name: string
  enabled?: boolean
  priority?: number
  target_type?: string
  source_type?: string
  label_key: string
  label_value_pattern: string
  application_id: string
  resource_id?: string
}

export interface UpdateApplicationInput {
  name: string
  environment?: string
  namespace?: string
  description?: string
  observability_service_names?: string[]
}

export function listApplications(params?: { page?: number; page_size?: number }) {
  return http<PageResult<Application>>({
    url: '/api/assets/applications',
    method: 'get',
    params
  })
}

export function getApplication(id: string) {
  return http<Application>({
    url: `/api/assets/applications/${encodeURIComponent(id)}`,
    method: 'get'
  })
}

export function createApplication(input: CreateApplicationInput) {
  return http<Application>({
    url: '/api/assets/applications',
    method: 'post',
    data: input
  })
}

export interface ListResourcesParams {
  page?: number
  page_size?: number
  cloud_resource_type?: string
  region?: string
  sync_status?: string
  source?: string
  keyword?: string
  sort_by?: string
  sort_order?: 'asc' | 'desc'
}

export function listResources(applicationId: string, params?: ListResourcesParams) {
  return http<PageResult<Resource>>({
    url: `/api/assets/applications/${encodeURIComponent(applicationId)}/resources`,
    method: 'get',
    params
  })
}

export interface ResourceFilterOptions {
  cloud_resource_types: string[]
  regions: string[]
}

export function getResourceFilterOptions(applicationId: string) {
  return http<ResourceFilterOptions>({
    url: `/api/assets/applications/${encodeURIComponent(applicationId)}/resource-facets`,
    method: 'get'
  })
}

export function getResource(id: string) {
  return http<Resource>({
    url: `/api/assets/resources/${encodeURIComponent(id)}`,
    method: 'get'
  })
}

export function createResource(input: CreateResourceInput) {
  return http<Resource>({
    url: '/api/assets/resources',
    method: 'post',
    data: input
  })
}

export function updateApplication(id: string, input: UpdateApplicationInput) {
  return http<Application>({
    url: `/api/assets/applications/${encodeURIComponent(id)}`,
    method: 'put',
    data: input
  })
}

export function deleteApplication(id: string) {
  return http<{ deleted: boolean }>({
    url: `/api/assets/applications/${encodeURIComponent(id)}`,
    method: 'delete'
  })
}

export function updateResource(id: string, input: UpdateResourceInput) {
  return http<Resource>({
    url: `/api/assets/resources/${encodeURIComponent(id)}`,
    method: 'put',
    data: input
  })
}

export function deleteResource(id: string) {
  return http<{ deleted: boolean }>({
    url: `/api/assets/resources/${encodeURIComponent(id)}`,
    method: 'delete'
  })
}

export function listMatchRules(params?: { page?: number; page_size?: number }) {
  return http<PageResult<MatchRule>>({
    url: '/api/assets/match-rules',
    method: 'get',
    params
  })
}

export function createMatchRule(input: CreateMatchRuleInput) {
  return http<MatchRule>({
    url: '/api/assets/match-rules',
    method: 'post',
    data: input
  })
}

export function updateMatchRule(id: string, input: UpdateMatchRuleInput) {
  return http<MatchRule>({
    url: `/api/assets/match-rules/${encodeURIComponent(id)}`,
    method: 'put',
    data: input
  })
}

export function deleteMatchRule(id: string) {
  return http<{ deleted: boolean }>({
    url: `/api/assets/match-rules/${encodeURIComponent(id)}`,
    method: 'delete'
  })
}

export interface SyncBatchScopeSummary {
  region: string
  project_id?: string
  sync_mode?: string
  resource_group_id?: string
  resource_group_name?: string
  resource_group_selection?: string
  ces_total?: number
  raw_fetched_count?: number
  mapped_count?: number
  unique_discovered_count?: number
  persisted_count?: number
  completed_count?: number
  duplicate_count?: number
  persist_failed_count?: number
  discovered_count?: number
  failed_scopes?: string[]
  successful_types?: string[]
  query_failed_types?: string[]
  conversion_failed_types?: string[]
  unknown_namespace_count?: number
  invalid_resource_count?: number
  enriched_count?: number
  enrichment_failed_count?: number
  enrichment_failed_types?: string[]
  enrichment_warnings?: string[]
  enrichment_stage_error?: string
  writeback_failed_count?: number
  max_resources_reached?: boolean
  product_names_empty?: boolean
  resource_group_count?: number
  dimension_group_count?: number
  group_coverage_mismatches?: string[]
  scope_incomplete?: boolean
  partial_reason?: string
}

/**
 * 批次 summary 的完整机器可读契约。
 * 前端列表页应优先使用 `getSyncBatchSummaryDisplay()` 读取少量展示字段，
 * 详情页再按需读取完整 summary，避免主列表被诊断字段淹没。
 */
export interface SyncBatchSummary {
  sync_mode?: string
  resource_group_name?: string
  resource_group_id?: string
  projects?: string[]
  regions?: string[]
  ces_total?: number
  raw_fetched_count?: number
  mapped_count?: number
  unique_discovered_count?: number
  persisted_count?: number
  completed_count?: number
  duplicate_count?: number
  persist_failed_count?: number
  discovered_count?: number
  failed_scopes?: string[]
  enriched_count?: number
  enrichment_failed_count?: number
  enrichment_failed_types?: string[]
  enrichment_warnings?: string[]
  enrichment_stage_error?: string
  writeback_failed_count?: number
  unknown_namespace_count?: number
  invalid_resource_count?: number
  max_resources_reached?: boolean
  product_names_empty?: boolean
  resource_group_count?: number
  dimension_group_count?: number
  group_coverage_mismatches?: string[]
  scope_incomplete?: boolean
  partial_reason?: string
  query_failed_types?: string[]
  conversion_failed_types?: string[]
  scopes?: SyncBatchScopeSummary[]
}

export interface SyncBatchSummaryDisplay {
  sync_mode?: string
  resource_group_name?: string
  resource_group_id?: string
  projects?: string[]
  regions?: string[]
  ces_total?: number
  discovered_count?: number
  enriched_count?: number
  partial_reason?: string
  max_resources_reached?: boolean
  product_names_empty?: boolean
}

export function getSyncBatchSummaryDisplay(summary?: SyncBatchSummary): SyncBatchSummaryDisplay | undefined {
  if (!summary) return undefined
  return {
    sync_mode: summary.sync_mode,
    resource_group_name: summary.resource_group_name,
    resource_group_id: summary.resource_group_id,
    projects: summary.projects,
    regions: summary.regions,
    ces_total: summary.ces_total,
    discovered_count: summary.discovered_count,
    enriched_count: summary.enriched_count,
    partial_reason: summary.partial_reason,
    max_resources_reached: summary.max_resources_reached,
    product_names_empty: summary.product_names_empty
  }
}

export interface SyncBatch {
  batch_id: string
  integration_account_id: string
  provider: string
  status: string
  created_count: number
  updated_count: number
  completed_count: number
  stale_count: number
  failed_count: number
  triggered_by?: string
  message?: string
  summary?: SyncBatchSummary
  application_id?: string
  started_at: number
  finished_at?: number
  created_at: number
  updated_at: number
}

export interface SyncBatchNotice {
  type: 'success' | 'warning' | 'error'
  content: string
}

export function getSyncBatchNotice(batch: SyncBatch): SyncBatchNotice {
  const summary = `新建 ${batch.created_count}，更新 ${batch.updated_count}，完成 ${batch.completed_count}，stale ${batch.stale_count}，失败 ${batch.failed_count}`
  const detail = batch.message ? `：${batch.message}` : ''
  switch (batch.status) {
    case 'success':
      return { type: 'success', content: `同步完成：${summary}${detail}` }
    case 'partial':
      return { type: 'warning', content: `同步部分完成：${summary}${detail}` }
    case 'failed':
      return { type: 'error', content: `同步失败：${summary}${detail}` }
    default:
      return { type: 'warning', content: `同步状态 ${batch.status}：${summary}${detail}` }
  }
}

export function triggerAssetSync(accountId: string) {
  return http<SyncBatch>({
    url: '/api/assets/sync',
    method: 'post',
    data: { account_id: accountId }
  })
}

export function isAssetSyncInProgressError(error: unknown) {
  return (
    isApiHttpError(error) &&
    error.status === 409 &&
    error.code === 'ALREADY_EXISTS' &&
    error.message === 'sync already in progress for this account'
  )
}

export function listSyncBatches(params?: { page?: number; page_size?: number; account_id?: string }) {
  return http<PageResult<SyncBatch>>({
    url: '/api/assets/sync/batches',
    method: 'get',
    params
  })
}

export function getSyncBatch(batchId: string) {
  return http<SyncBatch>({
    url: `/api/assets/sync/batches/${encodeURIComponent(batchId)}`,
    method: 'get'
  })
}

/**
 * 同步仍在进行（轮询超过 timeoutMs）时抛出，调用方可提示用户去同步批次页查看。
 */
export class SyncStillRunningError extends Error {
  batchId: string
  constructor(batchId: string) {
    super('同步仍在进行，可在同步批次页查看')
    this.name = 'SyncStillRunningError'
    this.batchId = batchId
  }
}

/**
 * 轮询同步批次直到终态（success/partial/failed）或超时。
 * 触发同步后端立即返回 running 批次，前端用此 helper 轮询 GetSyncBatch 拿终态结果。
 *
 * @param batchId 触发同步返回的 batch_id
 * @param opts.intervalMs 轮询间隔，默认 2000ms
 * @param opts.timeoutMs 轮询上限，默认 600000ms（10min）；超时抛 SyncStillRunningError
 * @param opts.shouldStop 可选取消谓词，返回 true 立即停止轮询并抛错（用于组件卸载取消）
 */
export async function pollSyncBatch(
  batchId: string,
  opts: { intervalMs?: number; timeoutMs?: number; shouldStop?: () => boolean } = {}
): Promise<SyncBatch> {
  const interval = opts.intervalMs ?? 2000
  const deadline = Date.now() + (opts.timeoutMs ?? 600_000)
  while (Date.now() <= deadline) {
    if (opts.shouldStop?.()) {
      throw new Error('polling cancelled')
    }
    const batch = await getSyncBatch(batchId)
    if (batch.status !== 'running') {
      return batch
    }
    await new Promise((resolve) => setTimeout(resolve, interval))
  }
  throw new SyncStillRunningError(batchId)
}

export interface ResourceDeletionRelation {
  relation_id: string
  relation_type: string
  origin: string
  direction: 'outgoing' | 'incoming'
  peer_resource_id: string
  peer_resource_name: string
  created_at: number
}

export interface ResourceDeletionPrecheck {
  resource_id: string
  resource_name: string
  deletable: boolean
  relations: ResourceDeletionRelation[]
  match_rule_count: number
}

export interface ApplicationDeletionPrecheck {
  application_id: string
  application_name: string
  deletable: boolean
  resource_count: number
  resource_names: string[]
  relation_count: number
  match_rule_count: number
  open_alert_count: number
  inspection_policy_count: number
  cascade_required: boolean
}

export interface CascadeDeleteStats {
  relations_deleted: number
  match_rules_deleted: number
  resources_deleted: number
  alerts_detached: number
  policies_updated: number
}

export function getResourceDeletionPrecheck(id: string) {
  return http<ResourceDeletionPrecheck>({
    url: `/api/assets/resources/${encodeURIComponent(id)}/deletion-precheck`,
    method: 'get'
  })
}

export function getApplicationDeletionPrecheck(id: string) {
  return http<ApplicationDeletionPrecheck>({
    url: `/api/assets/applications/${encodeURIComponent(id)}/deletion-precheck`,
    method: 'get'
  })
}

export function cascadeDeleteApplication(id: string, confirmText: string) {
  return http<CascadeDeleteStats>({
    url: `/api/assets/applications/${encodeURIComponent(id)}/cascade-delete`,
    method: 'post',
    data: { confirm_text: confirmText }
  })
}

/** 批次 W7b：资源指标单指标结果。 */
export interface ResourceMetricResult {
  display: string
  metric: string
  unit: string
  degraded: boolean
  reason?: string
  series?: {
    metric: string
    unit: string
    points: Array<{ timestamp: number; value: number }>
  }
}

/** 批次 W7b：资源指标响应；整体 degraded 时 metrics 为空且语义是"不可查询"。 */
export interface ResourceMetricsResult {
  resource_id: string
  window: string
  degraded: boolean
  reason?: string
  metrics: ResourceMetricResult[]
}

export function getResourceMetrics(id: string, window = '1h') {
  return http<ResourceMetricsResult>({
    url: `/api/assets/resources/${encodeURIComponent(id)}/metrics`,
    method: 'get',
    params: { window }
  })
}

/** 批次 K6：服务日志面板共享数据结构（资源级/应用级响应的公共部分）。 */
export interface ServiceLogsData {
  degraded: boolean
  reason?: string
  truncated_services: boolean
  entries: ResourceLogEntry[]
  service_errors?: Array<{ service: string; reason: string }>
}

/** 批次 W7d：资源日志条目（service 标注来源，不做归属猜测）。 */
export interface ResourceLogEntry {
  timestamp: number
  level: string
  service: string
  message: string
  trace_id?: string
}

/** 批次 W7d：资源日志响应。 */
export interface ResourceLogsResult {
  resource_id: string
  window: string
  degraded: boolean
  reason?: string
  truncated_services: boolean
  entries: ResourceLogEntry[]
  service_errors?: Array<{ service: string; reason: string }>
}

export function getResourceLogs(id: string, params?: { window?: string; keyword?: string; limit?: number }) {
  return http<ResourceLogsResult>({
    url: `/api/assets/resources/${encodeURIComponent(id)}/logs`,
    method: 'get',
    params
  })
}

// ---- 批次 K6：应用级指标聚合/日志查询 ----
// 契约见 ops/cloud-observability-contract.md「应用指标聚合查询」「应用日志查询」。
// 指标 v1 为资源指标聚合（非 APM RED）；日志与资源级共享后端编排，响应以 application_id 标识主体。

/** 批次 K6：应用聚合单资源行。 */
export interface ApplicationResourceMetricsRow {
  resource_id: string
  resource_name: string
  resource_type: string
  cloud_resource_type?: string
  degraded: boolean
  reason?: string
  metrics: ResourceMetricResult[]
}

/** 批次 K6：应用指标聚合响应。 */
export interface ApplicationMetricsResult {
  application_id: string
  window: string
  degraded: boolean
  reason?: string
  truncated_resources: boolean
  resources: ApplicationResourceMetricsRow[]
}

export function getApplicationMetrics(id: string, window = '1h') {
  return http<ApplicationMetricsResult>({
    url: `/api/assets/applications/${encodeURIComponent(id)}/metrics`,
    method: 'get',
    params: { window }
  })
}

/** 批次 K6：应用日志响应（字段与资源级同构）。 */
export interface ApplicationLogsResult {
  application_id: string
  window: string
  degraded: boolean
  reason?: string
  truncated_services: boolean
  entries: ResourceLogEntry[]
  service_errors?: Array<{ service: string; reason: string }>
}

export function getApplicationLogs(id: string, params?: { window?: string; keyword?: string; limit?: number }) {
  return http<ApplicationLogsResult>({
    url: `/api/assets/applications/${encodeURIComponent(id)}/logs`,
    method: 'get',
    params
  })
}

// ---- 数据库只读直连凭据（证据完备性 P2-2，批次 G4 前端） ----
// 口令只写不回显：响应只有 has_credential 元数据，更新时空 password 保留原口令。

export interface DBDirectCredential {
  credential_id: string
  integration_account_id: string
  region?: string
  instance_id: string
  resource_id?: string
  host: string
  port: number
  dbname: string
  username: string
  enabled: boolean
  last_verified_at?: number
  last_verify_status?: string
  last_collected_at?: number
  note?: string
  has_credential: boolean
}

export interface DBDirectCredentialInput {
  integration_account_id: string
  region?: string
  instance_id: string
  resource_id?: string
  host: string
  port: number
  dbname: string
  username: string
  password?: string
  enabled?: boolean
  note?: string
}

export interface DBDirectCredentialTestResult {
  credential_id: string
  status: string
  detail?: string
}

export function listDBDirectCredentials(query: { page?: number; page_size?: number; instance_id?: string; keyword?: string } = {}) {
  return http<PageResult<DBDirectCredential>>({ url: '/api/assets/db-direct-credentials', method: 'get', params: query })
}

export function upsertDBDirectCredential(input: DBDirectCredentialInput) {
  return http<DBDirectCredential>({ url: '/api/assets/db-direct-credentials', method: 'post', data: input })
}

export function deleteDBDirectCredential(credentialId: string) {
  return http<{ credential_id: string; deleted: boolean }>({ url: `/api/assets/db-direct-credentials/${credentialId}`, method: 'delete' })
}

export function testDBDirectCredential(credentialId: string) {
  return http<DBDirectCredentialTestResult>({ url: `/api/assets/db-direct-credentials/${credentialId}/test`, method: 'post' })
}
