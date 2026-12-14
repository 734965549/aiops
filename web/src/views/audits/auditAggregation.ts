// 审计页当前页聚合纯逻辑（验收 5A 专项）：资源/用户/Trace 三视图。
// 注意语义边界：聚合只覆盖当前页数据（page_size 条），不是全量统计——
// 页面必须如实标注，不能解读为全局排名。
import type { OperationAudit } from '@/api/audit'

export interface ResourceAggItem {
  key: string
  resource_type: string
  resource_id: string
  count: number
  actions: Record<string, number>
  last_time: number
}

export interface UserAggItem {
  user_id: string
  count: number
  resource_types: Record<string, number>
  last_time: number
}

export interface TraceAggItem {
  trace_id: string
  count: number
  actions: string[]
  start_time: number
}

// 空 user_id 归为 SYSTEM（平台内部回调/worker 写入无操作者）。
export const AUDIT_SYSTEM_USER = 'SYSTEM'
// 无 trace_id 的记录归入 NO_TRACE 桶——跨链路聚合语义不要求每条都有 trace。
export const AUDIT_NO_TRACE = 'NO_TRACE'

export function aggregateByResource(items: OperationAudit[]): ResourceAggItem[] {
  const map = new Map<string, ResourceAggItem>()
  for (const item of items) {
    const key = `${item.resource_type}:${item.resource_id}`
    if (!map.has(key)) {
      map.set(key, {
        key,
        resource_type: item.resource_type,
        resource_id: item.resource_id,
        count: 0,
        actions: {},
        last_time: item.created_at
      })
    }
    const target = map.get(key)!
    target.count++
    target.actions[item.action] = (target.actions[item.action] || 0) + 1
    if (item.created_at > target.last_time) {
      target.last_time = item.created_at
    }
  }
  return Array.from(map.values()).sort((a, b) => b.count - a.count)
}

export function aggregateByUser(items: OperationAudit[]): UserAggItem[] {
  const map = new Map<string, UserAggItem>()
  for (const item of items) {
    const uid = item.user_id || AUDIT_SYSTEM_USER
    if (!map.has(uid)) {
      map.set(uid, {
        user_id: uid,
        count: 0,
        resource_types: {},
        last_time: item.created_at
      })
    }
    const target = map.get(uid)!
    target.count++
    target.resource_types[item.resource_type] = (target.resource_types[item.resource_type] || 0) + 1
    if (item.created_at > target.last_time) {
      target.last_time = item.created_at
    }
  }
  return Array.from(map.values()).sort((a, b) => b.count - a.count)
}

export function aggregateByTrace(items: OperationAudit[], extractTraceID: (item: OperationAudit) => string): TraceAggItem[] {
  const map = new Map<string, TraceAggItem>()
  for (const item of items) {
    const tid = extractTraceID(item) || AUDIT_NO_TRACE
    if (!map.has(tid)) {
      map.set(tid, {
        trace_id: tid,
        count: 0,
        actions: [],
        start_time: item.created_at
      })
    }
    const target = map.get(tid)!
    target.count++
    target.actions.push(item.action)
    if (item.created_at < target.start_time) {
      target.start_time = item.created_at
    }
  }
  return Array.from(map.values()).sort((a, b) => b.count - a.count)
}
