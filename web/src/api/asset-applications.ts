import { http } from './request'
import type { PageResult } from './audit'
import type { ResourceMetricResult, ResourceLogEntry } from './asset-resources'

export interface Application {
  id: string
  name: string
  environment?: string
  namespace?: string
  business_line?: string
  cluster?: string
  description?: string
  observability_service_names?: string[]
  unverified_service_names?: string[]
  origin?: string
  created_at: number
  updated_at: number
}

export interface CreateApplicationInput {
  id?: string
  name: string
  environment?: string
  namespace?: string
  business_line?: string
  cluster?: string
  description?: string
  observability_service_names?: string[]
}

export interface UpdateApplicationInput {
  name: string
  environment?: string
  namespace?: string
  business_line?: string
  cluster?: string
  description?: string
  observability_service_names?: string[]
}

/** 全局维度字典（ops/cloud-observability-contract §5.5.5a）：顶栏切换器候选值，应用锚点 distinct 派生。 */
export interface DimensionOptions {
  business_lines: string[]
  environments: string[]
  clusters: string[]
}

export function getDimensionOptions() {
  return http<DimensionOptions>({
    url: '/api/assets/dimension-options',
    method: 'get'
  })
}

export function listApplications(params?: {
  page?: number
  page_size?: number
  business_line?: string
  environment?: string
  cluster?: string
}) {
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

