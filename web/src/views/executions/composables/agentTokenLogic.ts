// Agent Token 清单与吊销风险纯逻辑（验收 9.5.13 / ops/execution-agent-contract.md §4.4）。
// 从 AgentsPanel 抽出便于 vitest 覆盖；吊销风险语义与契约一致：
// 服务端不掌握 agent 当前实际使用哪张凭证，任何 active 吊销都可能命中在用凭证。
import type { AgentToken } from '@/api/execution-resources'

const TOKEN_STATUS_LABELS: Record<string, string> = {
  active: '有效',
  superseded: '已被轮换',
  revoked: '已吊销'
}

const TOKEN_STATUS_COLORS: Record<string, string> = {
  active: 'green',
  superseded: 'orange',
  revoked: 'red'
}

export function tokenStatusLabel(status: string): string {
  return TOKEN_STATUS_LABELS[status] || status
}

export function tokenStatusColor(status: string): string {
  return TOKEN_STATUS_COLORS[status] || 'gray'
}

export function activeTokenCount(tokens: AgentToken[]): number {
  return tokens.filter((t) => t.status === 'active').length
}

export type RevokeRiskLevel = 'high' | 'medium' | 'low'

export interface RevokeRisk {
  level: RevokeRiskLevel
  detail: string
}

// assessRevokeRisk 评估吊销单张 token 的锁定风险：
// - 已吊销：幂等重试，无新增风险；
// - 唯一 active：命中在用凭证即锁定，且无其他有效凭证兜底——高危；
// - 非唯一 active：仍有其他有效凭证，但服务端不掌握 agent 实际使用哪张——中危；
// - superseded：宽限期内旧凭证仍是切换失败时的回退，吊销会掐断回退——中危。
export function assessRevokeRisk(token: AgentToken, tokens: AgentToken[]): RevokeRisk {
  if (token.status === 'revoked') {
    return { level: 'low', detail: '该凭证已吊销，重复操作为幂等确认，无新增影响。' }
  }
  if (token.status === 'active') {
    const others = tokens.filter((t) => t.status === 'active' && t.token_ref_id !== token.token_ref_id).length
    if (others === 0) {
      return {
        level: 'high',
        detail: '这是唯一有效凭证：若 agent 正在使用它，吊销后立即无法鉴权并锁定，需删除 token 文件重新注册才能恢复。'
      }
    }
    return {
      level: 'medium',
      detail: `仍存在其他 ${others} 张有效凭证，但服务端不掌握 agent 实际使用哪张；若命中在用凭证，agent 将锁定并需重新注册。`
    }
  }
  return {
    level: 'medium',
    detail: '该凭证处于轮换宽限期：若 agent 尚未完成切换，它仍是回退凭证，吊销会掐断回退路径。'
  }
}

export function buildRevokeConfirmContent(token: AgentToken, tokens: AgentToken[]): string {
  const risk = assessRevokeRisk(token, tokens)
  return `确认吊销凭证 ${token.token_ref_id}？吊销立即生效且不可恢复。${risk.detail}`
}

export function formatTokenTime(ts?: number): string {
  if (!ts) return '—'
  return new Date(ts * 1000).toLocaleString()
}

// revokeFeedback 吊销成功后的运维反馈文案：remaining_active 为 0 时必须显式警示锁定风险。
export function revokeFeedback(remainingActive: number): { type: 'success' | 'warning'; text: string } {
  if (remainingActive <= 0) {
    return {
      type: 'warning',
      text: '已吊销；该 agent 当前没有其他有效凭证，若 agent 仍在使用被吊销凭证将锁定，需删除 token 文件重新注册。'
    }
  }
  return { type: 'success', text: `已吊销；该 agent 仍有 ${remainingActive} 张有效凭证。` }
}
