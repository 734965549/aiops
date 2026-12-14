// Dashboard Runbook 推荐组装纯逻辑：processing_alerts 取前 3 条告警，
// 逐告警拉取推荐后取前 3 条模板；无推荐或拉取失败的告警不进组。
import type { DashboardSummary } from '@/api/dashboard'
import type { RunbookRecommendation } from '@/api/runbook'

export interface RecommendationTarget {
  id: string
  name: string
  severity: string
}

export interface RecommendationGroup {
  alertId: string
  alertName: string
  severity: string
  items: RunbookRecommendation[]
}

export const RECOMMENDATION_ALERT_LIMIT = 3
export const RECOMMENDATION_ITEMS_PER_ALERT = 3

// processing_alerts 顺序由服务端 ListAlerts 默认排序决定（前端不重排），只取前 3 条控制并发与版面。
export function selectRecommendationTargets(summary: DashboardSummary | null | undefined): RecommendationTarget[] {
  return (summary?.processing_alerts ?? []).slice(0, RECOMMENDATION_ALERT_LIMIT).map((alert) => ({
    id: alert.id,
    name: alert.name,
    severity: alert.severity
  }))
}

// 组装推荐分组：items 截断到每告警 3 条；空推荐组不渲染（无条目即无卡片），
// 拉取失败（null）的告警跳过但不影响其他告警——与「单条推荐失败忽略」语义一致。
export function assembleRecommendationGroups(
  targets: RecommendationTarget[],
  results: (RunbookRecommendation[] | null)[]
): RecommendationGroup[] {
  const groups: RecommendationGroup[] = []
  targets.forEach((target, index) => {
    const items = results[index]
    if (!items || !items.length) return
    groups.push({
      alertId: target.id,
      alertName: target.name,
      severity: target.severity,
      items: items.slice(0, RECOMMENDATION_ITEMS_PER_ALERT)
    })
  })
  return groups
}
