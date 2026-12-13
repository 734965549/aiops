import { http } from './request'

// ===== 根因人工确认（批次 W10c，ops/ai-contract.md §10.25.0） =====

export interface RootCauseConfirmation {
  confirmation_id: string
  alert_id: string
  root_cause_code: string
  root_cause_statement: string
  evidence_refs: string[]
  note: string
  status: 'active' | 'revoked' | string
  confirmed_by: string
  confirmed_by_name: string
  confirmed_at: string
  revoked_by?: string
  revoked_at?: string
  created_at: string
  updated_at: string
}

export interface ConfirmRootCausePayload {
  root_cause_code?: string
  root_cause_statement?: string
  evidence_refs?: string[]
  note?: string
}

export function confirmRootCause(alertId: string, payload: ConfirmRootCausePayload) {
  return http<RootCauseConfirmation>({
    method: 'POST',
    url: `/api/ai/alerts/${encodeURIComponent(alertId)}/root-cause-confirmations`,
    data: payload,
  })
}

export function listRootCauseConfirmations(alertId: string, includeRevoked = false) {
  return http<{ items: RootCauseConfirmation[] }>({
    method: 'GET',
    url: `/api/ai/alerts/${encodeURIComponent(alertId)}/root-cause-confirmations`,
    params: includeRevoked ? { include_revoked: 'true' } : undefined,
  })
}

export function revokeRootCauseConfirmation(confirmationId: string) {
  return http<{ revoked: boolean }>({
    method: 'POST',
    url: `/api/ai/root-cause-confirmations/${encodeURIComponent(confirmationId)}/revoke`,
  })
}
