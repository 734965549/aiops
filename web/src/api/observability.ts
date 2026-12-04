import { http } from './request'

export interface MetricPoint {
  ts: number
  value: number
}

export interface MetricSeries {
  metric: string
  unit: string
  labels?: Record<string, string>
  points: MetricPoint[]
}

export interface LogEntry {
  timestamp: number
  level: string
  service: string
  message: string
  trace_id?: string
  labels?: Record<string, string>
  ref?: string
}

export interface TraceSpan {
  trace_id: string
  span_id: string
  service: string
  operation: string
  start_time: number
  duration_ms: number
  status: string
  error: boolean
  error_summary?: string
}

export interface TopologyNode {
  node_id: string
  name: string
  type: string
  error_rate?: number
  p95_ms?: number
}

export interface TopologyEdge {
  from: string
  to: string
  call_count: number
  error_rate?: number
}

export interface TopologySnapshot {
  nodes: TopologyNode[]
  edges: TopologyEdge[]
}

export interface MetricQueryInput {
  account_id: string
  provider?: string
  region?: string
  project_id?: string
  namespace?: string
  metric: string
  dimensions?: Record<string, string>
  from: number
  to: number
  period?: number
  aggregator?: string
}

export interface LogSearchInput {
  account_id: string
  provider?: string
  service?: string
  resource_id?: string
  keyword?: string
  trace_id?: string
  from: number
  to: number
  limit?: number
}

export interface TraceQueryInput {
  account_id: string
  provider?: string
  service?: string
  operation?: string
  trace_id?: string
  error_only?: boolean
  min_latency_ms?: number
  from: number
  to: number
  limit?: number
}

export interface TopologyQuery {
  account_id: string
  provider?: string
  application_id?: string
  from: number
  to: number
}

export interface MetricQueryResult {
  series: MetricSeries[]
  evidence_id: string
}

export interface LogSearchResult {
  entries: LogEntry[]
  evidence_id: string
}

export interface TraceQueryResult {
  spans: TraceSpan[]
  evidence_id: string
}

export interface TopologyQueryResult {
  topology: TopologySnapshot
  evidence_id: string
}

export function queryMetrics(input: MetricQueryInput) {
  return http<MetricQueryResult>({
    url: '/api/observability/metrics/query',
    method: 'post',
    data: input
  })
}

export function searchLogs(input: LogSearchInput) {
  return http<LogSearchResult>({
    url: '/api/observability/logs/search',
    method: 'post',
    data: input
  })
}

export function queryTraces(input: TraceQueryInput) {
  return http<TraceQueryResult>({
    url: '/api/observability/traces/query',
    method: 'post',
    data: input
  })
}

export function queryTopology(query: TopologyQuery) {
  return http<TopologyQueryResult>({
    url: '/api/observability/topology',
    method: 'get',
    params: query
  })
}

// EvidenceDetail 证据详情（ops/cloud-observability-contract.md §5.5）。
// payload 为定稿快照 JSON；历史 summary-only 证据 payload 为 null。
export interface EvidenceDetail {
  evidence_id: string
  trace_id?: string
  account_id?: string
  evidence_type?: string
  provider?: string
  collector?: string
  query_type: string
  query_hash?: string
  query_params?: Record<string, unknown>
  resource_id?: string
  cloud_resource_id?: string
  window_start?: number
  window_end?: number
  collected_at?: number
  status: string
  reason?: string
  summary?: Record<string, unknown>
  payload?: unknown
  payload_hash?: string
  schema_version?: string
  truncated: boolean
  original_count?: number
  payload_purged_at?: number
  payload_purge_reason?: 'retention_expired' | 'storage_budget' | string
}

export function getEvidence(evidenceId: string) {
  return http<EvidenceDetail>({
    url: `/api/observability/evidence/${encodeURIComponent(evidenceId)}`,
    method: 'get'
  })
}
