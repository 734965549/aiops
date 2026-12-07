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
  /** 查询失败的区块名（W4a）：降级块计数为 0 但语义是"数据不可用"，前端须渲染降级态。 */
  degraded: string[]
}

export function fetchDashboardSummary() {
  return http<DashboardSummary>({
    url: '/api/dashboard/summary',
    method: 'get'
  })
}
