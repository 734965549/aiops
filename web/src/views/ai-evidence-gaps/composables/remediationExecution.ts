import type { EvidenceGapSummaryItem } from '@/api/ai-evidence-gaps'

// 缺口整改一键转执行的纯逻辑（批次 F5）：
// 可转换性判定、目标键派生与确认弹窗文案——诚实边界写死在文案里，
// 不允许 UI 暗示平台会自动执行云侧变更。

export function canConvertToExecution(record: Pick<EvidenceGapSummaryItem, 'remediation'>): boolean {
  return record.remediation?.requires_execution === true
}

// targetKeysForConversion 取探测样例目标作为整改上下文（rds:{account}/{instance} 形态）。
// 无探测数据时返回空——任务仍可按缺口码聚合粒度创建，目标由执行人按整改动作自行定位。
export function targetKeysForConversion(record: EvidenceGapSummaryItem): string[] {
  const samples = record.probe?.sample_targets
  if (!Array.isArray(samples)) return []
  return samples.filter((k): k is string => typeof k === 'string' && k.trim().length > 0)
}

export interface RemediationConfirmCopy {
  title: string
  action: string
  targetsLine: string
  boundary: string
}

export function remediationConfirmCopy(record: EvidenceGapSummaryItem): RemediationConfirmCopy {
  const action = record.remediation?.action || '—'
  const keys = targetKeysForConversion(record)
  return {
    title: `一键转执行：${record.gap_code}`,
    action,
    targetsLine: keys.length > 0 ? `探测目标上下文：${keys.join('、')}` : '无探测目标上下文（按缺口码聚合粒度创建）',
    boundary:
      '平台当前无法自动执行此类云侧变更——任务为模拟模式，用于跟踪人工变更的确认与审计闭环；' +
      '创建后为待确认状态（不自动执行），整改真实生效以周期探测结果为准。',
  }
}
