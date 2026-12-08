// 事件管理 API（契约 ops/incident-contract.md，批次 W3d）。
import { http } from './request'
import type { PageResult } from './audit'

export interface Incident {
  incident_id: string
  title: string
  summary: string
  severity: string
  impact_scope: string
  status: string
  commander_id: string
  commander_name: string
  root_cause: string
  resolution_summary: string
  postmortem_conclusion: string
  postmortem_action_items: string
  postmortem_at?: string | null
  resolved_at?: string | null
  creator_id: string
  creator_name: string
  created_at: string
  updated_at: string
  links?: IncidentLink[]
  timeline?: IncidentTimelineItem[]
}

export interface IncidentLink {
  incident_id: string
  object_type: string
  object_id: string
  created_by: string
  created_at: string
}

export interface IncidentTimelineItem {
  source: string
  source_id: string
  event_type: string
  actor_name: string
  message: string
  created_at: string
}

export interface IncidentListQuery {
  page?: number
  page_size?: number
  status?: string
  severity?: string
  keyword?: string
}

export interface IncidentPayload {
  title: string
  summary?: string
  severity?: string
  impact_scope?: string
  commander_id?: string
}

export function listIncidents(params: IncidentListQuery) {
  return http<PageResult<Incident>>({ url: '/api/incidents', method: 'get', params })
}

export function getIncident(incidentId: string) {
  return http<Incident>({ url: `/api/incidents/${incidentId}`, method: 'get' })
}

export function createIncident(payload: IncidentPayload) {
  return http<Incident>({ url: '/api/incidents', method: 'post', data: payload })
}

export function escalateAlertToIncident(alertId: string, alertName: string, alertSeverity: string) {
  return http<Incident>({
    url: '/api/incidents/escalate',
    method: 'post',
    data: { alert_id: alertId, alert_name: alertName, alert_severity: alertSeverity }
  })
}

export function updateIncident(incidentId: string, payload: IncidentPayload) {
  return http<Incident>({ url: `/api/incidents/${incidentId}`, method: 'put', data: payload })
}

export function transitionIncident(incidentId: string, status: string) {
  return http<Incident>({ url: `/api/incidents/${incidentId}/transition`, method: 'post', data: { status } })
}

export function recordIncidentRootCause(incidentId: string, content: string) {
  return http<Incident>({ url: `/api/incidents/${incidentId}/root-cause`, method: 'post', data: { content } })
}

export function recordIncidentResolution(incidentId: string, content: string) {
  return http<Incident>({ url: `/api/incidents/${incidentId}/resolution`, method: 'post', data: { content } })
}

export function publishIncidentPostmortem(incidentId: string, conclusion: string, actionItems?: string) {
  return http<Incident>({
    url: `/api/incidents/${incidentId}/postmortem`,
    method: 'post',
    data: { conclusion, action_items: actionItems || '' }
  })
}

export function createIncidentKnowledgeDraft(incidentId: string) {
  return http<{ document_id: string }>({ url: `/api/incidents/${incidentId}/knowledge-draft`, method: 'post' })
}

export function addIncidentLink(incidentId: string, objectType: string, objectId: string) {
  return http({ url: `/api/incidents/${incidentId}/links`, method: 'post', data: { object_type: objectType, object_id: objectId } })
}

export function removeIncidentLink(incidentId: string, objectType: string, objectId: string) {
  return http({ url: `/api/incidents/${incidentId}/links/${objectType}/${objectId}`, method: 'delete' })
}
