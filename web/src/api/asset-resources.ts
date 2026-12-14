import { http } from './request'
import type { PageResult } from './audit'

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

export function getResourceDeletionPrecheck(id: string) {
  return http<ResourceDeletionPrecheck>({
    url: `/api/assets/resources/${encodeURIComponent(id)}/deletion-precheck`,
    method: 'get'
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

