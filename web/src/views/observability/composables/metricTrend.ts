import type { MetricPoint } from '@/api/observability'
import type { EvidenceChartSeries } from '@/components/evidenceChart'

/** 观测页最近一次指标查询快照：供“分析这段”写入上下文并按同一时段取证。 */
export interface MetricTrendSnapshot {
  resourceId: string
  resourceType?: string
  namespace: string
  metric: string
  from: number
  to: number
  unit: string
  points: MetricPoint[]
}

/** 查询维度里可代表资源的键（顺序即优先级）；包含 RDS/DCS/DMS/ELB 等云维度名。 */
export const METRIC_TREND_RESOURCE_DIMENSION_KEYS = [
  'cloud_resource_id',
  'instance_id',
  'rds_cluster_id',
  'rds_instance_id',
  'dcs_instance_id',
  'dms_instance_id',
  'lbaas_instance_id',
  'disk_name',
  'bucket_name',
  'loadbalancer_id',
  'cluster_id',
  'vpc_id',
  'subnet_id',
  'peering_id',
  'bandwidth_id',
  'publicip_id',
  'share_id',
  'resource_id',
  'pod',
  'node'
]

export function extractMetricResourceId(dimensions: Record<string, string>): string {
  for (const key of METRIC_TREND_RESOURCE_DIMENSION_KEYS) {
    const value = (dimensions[key] || '').trim()
    if (value) return value
  }
  return ''
}

export function trendChartSeriesOf(query: MetricTrendSnapshot | null): EvidenceChartSeries | null {
  if (!query || query.points.length < 2) return null
  return {
    name: query.metric,
    unit: query.unit || undefined,
    points: query.points.map((point) => ({ ts: point.ts, value: point.value }))
  }
}

export function trendAnalyzeDisabledReason(query: MetricTrendSnapshot | null): string {
  if (!query) return ''
  if (!query.resourceId) {
    return '缺少资源标识：当前查询维度需包含 instance_id、rds_cluster_id、cloud_resource_id 等资源字段，无法关联资源。'
  }
  if (!query.metric) return '缺少指标名，无法分析这段趋势。'
  if (!(query.from > 0 && query.to > query.from)) return '缺少有效时间范围，无法分析这段趋势。'
  return ''
}
