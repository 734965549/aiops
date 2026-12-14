import { http } from './request'
import type { ExecutionTask } from './execution'

export interface DashboardSummary {
  alerts: {
    active_total: number
    p0: number
    p1: number
  }
  executions: {
    pending_confirm: number
    recent: ExecutionTask[]
  }
  assets: {
    applications: number
    resources: number
  }
  runbooks: {
    total: number
    enabled: number
  }
  processing_alerts: Array<{
    id: string
    name: string
    severity: string
    status: string
  }>
  /** 查询失败的区块名（W4a/W6）：降级块计数为 0 但语义是"数据不可用"，前端须渲染降级态。 */
  degraded: string[]
  /** 批次 W6：健康评分 0-100；-1 表示评分输入降级"不可评"（配合 score_degraded）。 */
  health_score: number
  score_degraded: boolean
  recent_changes: Array<{
    change_id: string
    title: string
    status: string
    risk_level: string
  }>
  recent_incidents: Array<{
    incident_id: string
    title: string
    status: string
    severity: string
  }>
}

/** 全局维度查询参数（adr-global-context-switcher）；空对象语义与不带参数一致。 */
export interface DimensionQueryParams {
  business_line?: string
  environment?: string
  cluster?: string
}

export function fetchDashboardSummary(params?: DimensionQueryParams) {
  return http<DashboardSummary>({
    url: '/api/dashboard/summary',
    method: 'get',
    params
  })
}

/** 批次 W6：AI 今日重点风险条目。 */
export interface AIFocusItem {
  title: string
  severity: 'high' | 'medium' | 'low'
  rationale: string
  suggested_action: string
  link: string
}

/** 批次 W6：AI 重点风险响应；degraded=true 时 items 为空且语义是"不可用"而非"无风险"。 */
export interface AIFocusResult {
  items: AIFocusItem[]
  generated_at: string
  degraded: boolean
  reason?: string
  cached: boolean
}

export function fetchDashboardAIFocus(params?: DimensionQueryParams) {
  return http<AIFocusResult>({
    url: '/api/dashboard/ai-focus',
    method: 'get',
    params
  })
}

/** 批次 W6 收尾：资源趋势单资源结果。 */
export interface TrendSeries {
  metric: string
  display: string
  unit: string
  degraded: boolean
  reason?: string
  points: Array<{ timestamp: number; value: number }>
  latest_value: number
}

// 批次 L4b：series 数组替代 W6 扁平 points/latest_value/unit——
// cpu/mem/disk 按目录固定序；目录缺指标的型别条目缺席而非降级。
export interface ResourceTrend {
  resource_id: string
  resource_name: string
  active_alerts: number
  degraded: boolean
  reason?: string
  series: TrendSeries[]
}

export interface ResourceTrendsResult {
  window: string
  resources: ResourceTrend[]
}

export function fetchResourceTrends(params?: DimensionQueryParams) {
  return http<ResourceTrendsResult>({
    url: '/api/dashboard/resource-trends',
    method: 'get',
    params
  })
}
