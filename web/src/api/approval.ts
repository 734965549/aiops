// 审批中心 API（契约 ops/approval-contract.md，批次 W4a/W5）。
import { http } from './request'
import type { PageResult } from './audit'

export interface ApprovalStep {
  step_no: number
  approver_id: string
  status: string
  comment: string
  decided_by: string
  decided_at?: string | null
}

export interface ApprovalItem {
  approval_id: string
  object_type: string
  object_id: string
  title: string
  reason: string
  risk_level: string
  status: string
  current_step: number
  applicant_id: string
  applicant_name: string
  decided_by: string
  decided_at?: string | null
  decision_comment: string
  created_at: string
  updated_at: string
  steps: ApprovalStep[]
}

export interface ApprovalListQuery {
  page?: number
  page_size?: number
  status?: string
  object_type?: string
  keyword?: string
  mine?: boolean
  todo?: boolean
}

export function listApprovals(params: ApprovalListQuery) {
  return http<PageResult<ApprovalItem>>({ url: '/api/approvals', method: 'get', params })
}

export function getApproval(approvalId: string) {
  return http<ApprovalItem>({ url: `/api/approvals/${approvalId}`, method: 'get' })
}

export function decideApproval(approvalId: string, approve: boolean, comment?: string) {
  return http<ApprovalItem>({
    url: `/api/approvals/${approvalId}/decide`,
    method: 'post',
    data: { approve, comment: comment || '' }
  })
}

export function cancelApproval(approvalId: string) {
  return http<ApprovalItem>({ url: `/api/approvals/${approvalId}/cancel`, method: 'post' })
}
