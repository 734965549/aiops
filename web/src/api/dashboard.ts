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

export function fetchDashboardSummary() {
  return http<DashboardSummary>({
    url: '/api/dashboard/summary',
    method: 'get'
  })
}
