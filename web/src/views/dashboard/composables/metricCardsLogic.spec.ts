import { describe, expect, it } from 'vitest'
import { buildMetricCards } from './metricCardsLogic'
import type { DashboardSummary } from '@/api/dashboard'

function summary(partial: Partial<DashboardSummary> = {}): DashboardSummary {
  return {
    alerts: { active_total: 0, p0: 0, p1: 0 },
    executions: { pending_confirm: 0, recent: [] },
    assets: { applications: 0, resources: 0 },
    runbooks: { total: 0, enabled: 0 },
    processing_alerts: [],
    degraded: [],
    health_score: 100,
    score_degraded: false,
    recent_changes: [],
    recent_incidents: [],
    ...partial
  }
}

describe('buildMetricCards degraded 语义（W4a）', () => {
  it('renders real zero as 0 when block is not degraded', () => {
    const cards = buildMetricCards(summary(), null)
    expect(cards.find((c) => c.key === 'active')?.display).toBe('0')
  })

  it('renders dash for degraded alerts block even when count is zero', () => {
    // 降级块计数为 0 但语义是"数据不可用"——渲染 —，不与真实 0 混淆。
    const cards = buildMetricCards(summary({ degraded: ['alerts'] }), null)
    for (const key of ['active', 'p0', 'p1']) {
      const card = cards.find((c) => c.key === key)
      expect(card?.display).toBe('—')
      expect(card?.tip).toContain('降级')
      expect(card?.valueClass).toBe('value-degraded')
    }
  })

  it('does not degrade unrelated blocks', () => {
    const cards = buildMetricCards(summary({ degraded: ['alerts'] }), null)
    expect(cards.find((c) => c.key === 'pending')?.display).toBe('0')
  })

  it('degrades executions and assets blocks independently', () => {
    const cards = buildMetricCards(summary({ degraded: ['executions', 'assets'] }), null)
    expect(cards.find((c) => c.key === 'pending')?.display).toBe('—')
    expect(cards.find((c) => c.key === 'assets')?.display).toBe('—')
    expect(cards.find((c) => c.key === 'active')?.display).toBe('0')
  })

  it('never degrades the readiness card', () => {
    const cards = buildMetricCards(summary({ degraded: ['alerts', 'executions', 'assets'] }), null)
    expect(cards.find((c) => c.key === 'ready')?.tip).not.toContain('降级')
  })

  it('renders dash when summary is absent', () => {
    const cards = buildMetricCards(null, null)
    expect(cards.find((c) => c.key === 'active')?.display).toBe('—')
    expect(cards.find((c) => c.key === 'ready')?.display).toBe('—')
  })
})
