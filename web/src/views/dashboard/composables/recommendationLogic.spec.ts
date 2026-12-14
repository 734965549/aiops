import { describe, expect, it } from 'vitest'
import {
  assembleRecommendationGroups,
  RECOMMENDATION_ALERT_LIMIT,
  RECOMMENDATION_ITEMS_PER_ALERT,
  selectRecommendationTargets,
  type RecommendationTarget
} from './recommendationLogic'
import type { DashboardSummary } from '@/api/dashboard'
import type { RunbookRecommendation } from '@/api/runbook'

function summaryWithAlerts(alerts: { id: string; name: string; severity: string }[]): DashboardSummary {
  return {
    alerts: { active_total: 0, p0: 0, p1: 0 },
    executions: { pending_confirm: 0, recent: [] },
    assets: { applications: 0, resources: 0 },
    runbooks: { total: 0, enabled: 0 },
    processing_alerts: alerts.map((a) => ({ ...a, status: 'processing' })),
    degraded: [],
    health_score: 100,
    score_degraded: false,
    recent_changes: [],
    recent_incidents: []
  } as unknown as DashboardSummary
}

function rec(id: string): RunbookRecommendation {
  return { template_id: id } as unknown as RunbookRecommendation
}

describe('selectRecommendationTargets', () => {
  it('takes at most the first 3 processing alerts in server order', () => {
    const targets = selectRecommendationTargets(summaryWithAlerts([
      { id: 'a1', name: '一号', severity: 'p0' },
      { id: 'a2', name: '二号', severity: 'p1' },
      { id: 'a3', name: '三号', severity: 'p2' },
      { id: 'a4', name: '四号', severity: 'p0' }
    ]))
    expect(targets.map((t) => t.id)).toEqual(['a1', 'a2', 'a3'])
    expect(RECOMMENDATION_ALERT_LIMIT).toBe(3)
  })

  it('handles missing summary or empty processing_alerts', () => {
    expect(selectRecommendationTargets(null)).toEqual([])
    expect(selectRecommendationTargets(summaryWithAlerts([]))).toEqual([])
  })
})

describe('assembleRecommendationGroups', () => {
  const targets: RecommendationTarget[] = [
    { id: 'a1', name: '一号', severity: 'p0' },
    { id: 'a2', name: '二号', severity: 'p1' },
    { id: 'a3', name: '三号', severity: 'p2' }
  ]

  it('slices items to 3 per alert', () => {
    const groups = assembleRecommendationGroups(targets, [
      [rec('t1'), rec('t2'), rec('t3'), rec('t4')],
      null,
      null
    ])
    expect(groups.length).toBe(1)
    expect(groups[0].items.length).toBe(3)
    expect(RECOMMENDATION_ITEMS_PER_ALERT).toBe(3)
  })

  it('skips alerts with empty recommendations (no empty cards)', () => {
    const groups = assembleRecommendationGroups(targets, [[], [rec('t1')], []])
    expect(groups.map((g) => g.alertId)).toEqual(['a2'])
  })

  it('skips failed fetches (null) without affecting other alerts', () => {
    // 单条推荐失败忽略——其余告警分组照常渲染（5.3 前端容错语义）。
    const groups = assembleRecommendationGroups(targets, [null, [rec('t1')], null])
    expect(groups.map((g) => g.alertId)).toEqual(['a2'])
  })

  it('preserves target order so groups render deterministically', () => {
    const groups = assembleRecommendationGroups(targets, [[rec('t1')], [rec('t2')], [rec('t3')]])
    expect(groups.map((g) => g.alertId)).toEqual(['a1', 'a2', 'a3'])
    expect(groups[0].alertName).toBe('一号')
    expect(groups[0].severity).toBe('p0')
  })
})
