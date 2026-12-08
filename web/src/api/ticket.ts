// 工单与协同 API（契约 ops/ticket-contract.md，批次 W2c）。
import { http } from './request'
import type { PageResult } from './audit'

export interface Ticket {
  ticket_id: string
  title: string
  description: string
  category: string
  priority: string
  status: string
  creator_id: string
  creator_name: string
  assignee_id: string
  assignee_name: string
  resolved_at?: string | null
  closed_at?: string | null
  created_at: string
  updated_at: string
  participants?: TicketParticipant[]
  comments?: TicketComment[]
  links?: TicketLink[]
}

export interface TicketParticipant {
  ticket_id: string
  user_id: string
  display_name: string
  role: string
}

export interface TicketComment {
  comment_id: string
  ticket_id: string
  author_id: string
  author_name: string
  content: string
  created_at: string
}

export interface TicketLink {
  ticket_id: string
  object_type: string
  object_id: string
  created_by: string
  created_at: string
}

export interface TicketListQuery {
  page?: number
  page_size?: number
  status?: string
  category?: string
  priority?: string
  assignee_id?: string
  creator_id?: string
  keyword?: string
  mine?: string
}

export interface TicketPayload {
  title: string
  description?: string
  category?: string
  priority?: string
  assignee_id?: string
}

export function listTickets(params: TicketListQuery) {
  return http<PageResult<Ticket>>({ url: '/api/tickets', method: 'get', params })
}

export function getTicket(ticketId: string) {
  return http<Ticket>({ url: `/api/tickets/${ticketId}`, method: 'get' })
}

export function createTicket(payload: TicketPayload) {
  return http<Ticket>({ url: '/api/tickets', method: 'post', data: payload })
}

export function updateTicket(ticketId: string, payload: TicketPayload) {
  return http<Ticket>({ url: `/api/tickets/${ticketId}`, method: 'put', data: payload })
}

export function transitionTicket(ticketId: string, status: string) {
  return http<Ticket>({ url: `/api/tickets/${ticketId}/transition`, method: 'post', data: { status } })
}

export function assignTicket(ticketId: string, assigneeId: string, assigneeName?: string) {
  return http<Ticket>({
    url: `/api/tickets/${ticketId}/assign`,
    method: 'post',
    data: { assignee_id: assigneeId, assignee_name: assigneeName || '' }
  })
}

export function addTicketComment(ticketId: string, content: string) {
  return http({ url: `/api/tickets/${ticketId}/comments`, method: 'post', data: { content } })
}

export function addTicketParticipant(ticketId: string, userId: string, role: string, displayName?: string) {
  return http({
    url: `/api/tickets/${ticketId}/participants`,
    method: 'post',
    data: { user_id: userId, role, display_name: displayName || '' }
  })
}

export function removeTicketParticipant(ticketId: string, userId: string, role: string) {
  return http({ url: `/api/tickets/${ticketId}/participants/${userId}`, method: 'delete', params: { role } })
}

export function addTicketLink(ticketId: string, objectType: string, objectId: string) {
  return http({ url: `/api/tickets/${ticketId}/links`, method: 'post', data: { object_type: objectType, object_id: objectId } })
}

export function removeTicketLink(ticketId: string, objectType: string, objectId: string) {
  return http({ url: `/api/tickets/${ticketId}/links/${objectType}/${objectId}`, method: 'delete' })
}

export function generateTicketPostmortem(ticketId: string) {
  return http<{ postmortem: string }>({ url: `/api/tickets/${ticketId}/ai-postmortem`, method: 'post' })
}

export function generateTicketSummary(ticketId: string) {
  return http<{ summary: string }>({ url: `/api/tickets/${ticketId}/ai-summary`, method: 'post' })
}
