import { describe, it, expect } from 'vitest'
import type { EvidenceGapSummaryItem } from '@/api/ai-evidence-gaps'
import { canConvertToExecution, targetKeysForConversion, remediationConfirmCopy } from './remediationExecution'

function makeItem(overrides: Partial<EvidenceGapSummaryItem>): EvidenceGapSummaryItem {
  return {
    gap_code: 'rds_log_disconnections_off',
    alert_count: 2,
    occurrence_count: 3,
    evidence_items: ['postgres_session_end_log'],
    remediation: {
      gap_code: 'rds_log_disconnections_off',
      action: '调整 RDS 参数 log_disconnections=on',
      category: 'datasource',
      priority: 'p1',
      owner: 'dba',
      requires_execution: true,
    },
    ...overrides,
  }
}

describe('canConvertToExecution', () => {
  it('requires_execution=true 的缺口可转执行', () => {
    expect(canConvertToExecution(makeItem({}))).toBe(true)
  })

  it('requires_execution=false（config 类说明型整改）不可转执行', () => {
    expect(
      canConvertToExecution(
        makeItem({ remediation: { gap_code: 'lts_not_configured', action: 'x', category: 'config', priority: 'p1', owner: 'cloud_ops', requires_execution: false } }),
      ),
    ).toBe(false)
  })

  it('remediation 缺失不可转执行', () => {
    expect(canConvertToExecution({ gap_code: 'x' } as never)).toBe(false)
  })
})

describe('targetKeysForConversion', () => {
  it('取探测样例目标作为上下文', () => {
    const item = makeItem({
      probe: { targets_total: 2, targets_gap: 1, targets_error: 0, targets_unknown: 0, sample_targets: ['rds:acct/inst-1', 'rds:acct/inst-2'] },
    })
    expect(targetKeysForConversion(item)).toEqual(['rds:acct/inst-1', 'rds:acct/inst-2'])
  })

  it('无探测数据返回空数组（聚合粒度创建）', () => {
    expect(targetKeysForConversion(makeItem({}))).toEqual([])
  })

  it('过滤空白与非法样例', () => {
    const item = makeItem({
      probe: { targets_total: 1, targets_gap: 0, targets_error: 0, targets_unknown: 0, sample_targets: ['rds:ok/1', '', '  ', null as never] },
    })
    expect(targetKeysForConversion(item)).toEqual(['rds:ok/1'])
  })
})

describe('remediationConfirmCopy', () => {
  it('文案钉住诚实边界：不自动执行、人工跟踪、探测验证', () => {
    const copy = remediationConfirmCopy(
      makeItem({
        probe: { targets_total: 1, targets_gap: 1, targets_error: 0, targets_unknown: 0, sample_targets: ['rds:a/b'] },
      }),
    )
    expect(copy.title).toContain('rds_log_disconnections_off')
    expect(copy.action).toBe('调整 RDS 参数 log_disconnections=on')
    expect(copy.targetsLine).toContain('rds:a/b')
    expect(copy.boundary).toContain('无法自动执行')
    expect(copy.boundary).toContain('待确认')
    expect(copy.boundary).toContain('探测')
  })

  it('无目标上下文时明示聚合粒度', () => {
    const copy = remediationConfirmCopy(makeItem({}))
    expect(copy.targetsLine).toContain('聚合粒度')
  })
})
