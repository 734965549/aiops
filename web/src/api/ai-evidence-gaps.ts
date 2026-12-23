import { http } from './request'

// ===== 证据缺口治理（证据完备性 P2-1，ops/ai-contract.md 缺口治理小节，鉴权 app:ai:evidence-gaps:read） =====

export interface EvidenceGapRemediation {
  gap_code: string
  action: string
  category: 'config' | 'datasource' | 'topology' | 'platform' | string
  priority: 'p1' | 'p2' | 'p3' | string
  owner: 'dba' | 'cloud_ops' | 'platform_ops' | 'app_team' | string
  requires_execution: boolean
}

export interface EvidenceGapProbeAggregate {
  targets_total: number
  targets_gap: number
  targets_error: number
  targets_unknown: number
  latest_probed_at?: string
  sample_targets?: string[]
  probe_type?: string
}

export interface EvidenceGapSampleAlert {
  alert_id: string
  occurred_at: string
}

export interface EvidenceGapSummaryItem {
  gap_code: string
  alert_count: number
  occurrence_count: number
  evidence_items: string[]
  sample_alerts?: EvidenceGapSampleAlert[]
  latest_occurrence?: string
  remediation: EvidenceGapRemediation
  probe?: EvidenceGapProbeAggregate
}

export interface EvidenceGapSummary {
  window_hours: number
  truncated: boolean
  scanned_rows: number
  items: EvidenceGapSummaryItem[]
  generated_at: string
}

export interface EvidenceGapOccurrence {
  output_id: string
  alert_id: string
  run_type: string
  evidence: string
  item_status: string
  reason?: string
  occurred_at: string
}

export interface EvidenceGapProbeTarget {
  target_key: string
  probe_type: string
  status: 'ok' | 'gap' | 'error' | 'unknown' | string
  detail?: Record<string, unknown>
  probed_at: string
  display_name?: string
  account_name?: string
  region?: string
  resource_id?: string
}

export interface EvidenceGapDetails {
  items: EvidenceGapOccurrence[]
  total: number
  gap_code: string
  window_hours: number
  probe_targets?: EvidenceGapProbeTarget[]
}

export function getEvidenceGapSummary(windowHours = 168) {
  return http<EvidenceGapSummary>({
    method: 'GET',
    url: '/api/ai/evidence-gaps/summary',
    params: { window_hours: windowHours },
  })
}

export function getEvidenceGapDetails(params: {
  gap_code: string
  window_hours?: number
  limit?: number
  offset?: number
}) {
  return http<EvidenceGapDetails>({
    method: 'GET',
    url: '/api/ai/evidence-gaps/details',
    params,
  })
}

// ===== 缺口整改一键转执行（批次 F5，ops/ai-contract.md §10.30，鉴权 app:executions:create） =====

export interface RemediationExecutionResult {
  task_id: string
  status: string
  risk_level: string
  duplicate: boolean
}

// 创建 simulated 模式 custom 待确认整改任务：平台无云管理面写能力，
// 任务跟踪人工变更的确认/审计闭环，真实验证由周期探测独立完成（契约 §10.30）。
export function createRemediationExecution(payload: { gap_code: string; target_keys?: string[] }) {
  return http<RemediationExecutionResult>({
    method: 'POST',
    url: '/api/ai/evidence-gaps/remediation-executions',
    data: payload,
  })
}

// ===== 缺口整改 AI 叙述（批次 G5，ops/ai-contract.md §10.30 叙述增强小节） =====

export interface EvidenceGapNarrativeItem {
  gap_code: string
  priority: 'high' | 'medium' | 'low' | string
  narrative: string
  fact_basis: string
}

export interface EvidenceGapNarrative {
  overview?: string
  items: EvidenceGapNarrativeItem[]
  window_hours: number
  generated_at: string
  degraded: boolean
  reason?: string
}

// 叙述是建议性增强、非事实证据；degraded=true 时 items 为空的语义是"不可用"而非"无缺口"。
export function getEvidenceGapNarrative(windowHours = 168) {
  return http<EvidenceGapNarrative>({
    method: 'GET',
    url: '/api/ai/evidence-gaps/narrative',
    params: { window_hours: windowHours },
  })
}
