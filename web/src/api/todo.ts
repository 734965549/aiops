// 待办聚合 API（批次 W5）。
import { http } from './request'

export interface TodoSummary {
  pending_approvals: number
  pending_executions: number
  active_alerts: number
  my_tickets: number
  my_approvals: number
  total: number
}

export interface TodoItem {
  category: string
  object_id: string
  title: string
  status: string
  risk_level: string
  source_name: string
  path: string
  created_at: string
}

export function getTodoSummary() {
  return http<TodoSummary>({ url: '/api/todos/summary', method: 'get' })
}

export function listTodos(category: string, limit?: number) {
  return http<{ items: TodoItem[]; category: string }>({
    url: '/api/todos',
    method: 'get',
    params: { category, limit: limit || 20 }
  })
}
