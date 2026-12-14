import { http } from './request'
import type { PageResult } from './audit'

export interface MatchRule {
  id: string
  name: string
  enabled: boolean
  priority: number
  target_type: string
  source_type: string
  label_key: string
  label_value_pattern: string
  application_id: string
  resource_id?: string
  created_at: number
  updated_at: number
}

export interface CreateMatchRuleInput {
  id?: string
  name: string
  enabled?: boolean
  priority?: number
  target_type?: string
  source_type?: string
  label_key: string
  label_value_pattern: string
  application_id: string
  resource_id?: string
}

export interface UpdateMatchRuleInput {
  name: string
  enabled?: boolean
  priority?: number
  target_type?: string
  source_type?: string
  label_key: string
  label_value_pattern: string
  application_id: string
  resource_id?: string
}

export function listMatchRules(params?: { page?: number; page_size?: number }) {
  return http<PageResult<MatchRule>>({
    url: '/api/assets/match-rules',
    method: 'get',
    params
  })
}

export function createMatchRule(input: CreateMatchRuleInput) {
  return http<MatchRule>({
    url: '/api/assets/match-rules',
    method: 'post',
    data: input
  })
}

export function updateMatchRule(id: string, input: UpdateMatchRuleInput) {
  return http<MatchRule>({
    url: `/api/assets/match-rules/${encodeURIComponent(id)}`,
    method: 'put',
    data: input
  })
}

export function deleteMatchRule(id: string) {
  return http<{ deleted: boolean }>({
    url: `/api/assets/match-rules/${encodeURIComponent(id)}`,
    method: 'delete'
  })
}
