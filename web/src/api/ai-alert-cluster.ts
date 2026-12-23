import { http } from './request'

export interface AlertClusterRequest {
  alert_id: string
  window_minutes?: number
  max_alerts?: number
}

export interface AlertClusterAlert {
  alert_id: string
  name: string
  severity: string
  status: string
  application_id?: string
  application_name?: string
  resource_id?: string
  resource_name?: string
  resource_type?: string
  occurrence_count: number
  first_seen_at: number
  last_seen_at: number
  recovered_at?: number
  is_anchor?: boolean
}

export interface AlertClusterGroup {
  group_key: string
  reason: string
  alert_ids: string[]
  resource_ids?: string[]
  application_ids?: string[]
}

export interface AlertClusterRootCauseCandidate {
  code: string
  statement: string
  confidence: string
  basis: string[]
  alert_ids?: string[]
  resource_ids?: string[]
}

export interface AlertClusterBlastNode {
  resource_id: string
  name?: string
  resource_type?: string
  cloud_resource_id?: string
  application_id?: string
  application_name?: string
  trust_level?: string
  depth: number
  relation: string
  alert_ids?: string[]
}

export interface AlertClusterBlastEdge {
  source_resource_id: string
  source_name?: string
  target_resource_id: string
  target_name?: string
  relation_type: string
  origin?: string
  trust_level?: string
}

export interface AlertClusterBlastRadius {
  anchor_resource_id?: string
  status: string
  reason?: string
  nodes: AlertClusterBlastNode[]
  edges: AlertClusterBlastEdge[]
  total_nodes: number
  total_edges: number
  truncated: boolean
  limitations?: string[]
}

export interface AlertClusterTimelineEvent {
  ts: number
  event: string
  alert_id: string
  name?: string
  severity?: string
}

export interface AlertClusterResult {
  anchor_alert_id: string
  window_minutes: number
  window_start: number
  window_end: number
  summary: string
  alerts: AlertClusterAlert[]
  groups: AlertClusterGroup[]
  root_cause_candidates: AlertClusterRootCauseCandidate[]
  blast_radius: AlertClusterBlastRadius
  timeline: AlertClusterTimelineEvent[]
  limitations?: string[]
}

/** 多告警聚合根因候选 + CMDB 拓扑爆炸半径（只读，模型不参与）。 */
export function analyzeAlertCluster(input: AlertClusterRequest) {
  return http<AlertClusterResult>({
    url: '/api/ai/alert-cluster-analysis',
    method: 'post',
    data: input
  })
}
