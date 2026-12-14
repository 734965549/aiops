import { describe, expect, it } from 'vitest'
import {
  aggregateByResource,
  aggregateByTrace,
  aggregateByUser,
  AUDIT_NO_TRACE,
  AUDIT_SYSTEM_USER
} from './auditAggregation'
import { extractTraceID } from './auditFormat'
import type { OperationAudit } from '@/api/audit'

function audit(partial: Partial<OperationAudit>): OperationAudit {
  return {
    id: 1, resource_type: 'alert', resource_id: 'r1', action: 'create',
    user_id: 'u1', created_at: 100, ...partial
  } as OperationAudit
}

describe('aggregateByResource 按资源聚合（当前页语义）', () => {
  it('groups by resource_type:resource_id with action counts and max last_time', () => {
    const out = aggregateByResource([
      audit({ resource_id: 'r1', action: 'create', created_at: 100 }),
      audit({ resource_id: 'r1', action: 'update', created_at: 300 }),
      audit({ resource_id: 'r1', action: 'create', created_at: 200 }),
      audit({ resource_id: 'r2', action: 'delete', created_at: 150 })
    ])
    expect(out.length).toBe(2)
    const r1 = out.find((g) => g.resource_id === 'r1')!
    expect(r1.count).toBe(3)
    expect(r1.actions).toEqual({ create: 2, update: 1 })
    expect(r1.last_time).toBe(300)
  })

  it('sorts groups by count descending', () => {
    const out = aggregateByResource([
      audit({ resource_id: 'r1' }),
      audit({ resource_id: 'r2' }),
      audit({ resource_id: 'r2' })
    ])
    expect(out.map((g) => g.resource_id)).toEqual(['r2', 'r1'])
  })

  it('same resource_id in different types stays separate', () => {
    const out = aggregateByResource([
      audit({ resource_type: 'alert', resource_id: 'x' }),
      audit({ resource_type: 'ticket', resource_id: 'x' })
    ])
    expect(out.length).toBe(2)
  })
})

describe('aggregateByUser 按用户聚合', () => {
  it('falls back to SYSTEM for empty user_id (platform internal writes)', () => {
    const out = aggregateByUser([
      audit({ user_id: '' }),
      audit({ user_id: 'u1' })
    ])
    expect(out.find((g) => g.user_id === AUDIT_SYSTEM_USER)).toBeTruthy()
    expect(out.length).toBe(2)
  })

  it('counts resource_types per user with max last_time', () => {
    const out = aggregateByUser([
      audit({ user_id: 'u1', resource_type: 'alert', created_at: 100 }),
      audit({ user_id: 'u1', resource_type: 'ticket', created_at: 200 }),
      audit({ user_id: 'u1', resource_type: 'alert', created_at: 150 })
    ])
    expect(out.length).toBe(1)
    expect(out[0].count).toBe(3)
    expect(out[0].resource_types).toEqual({ alert: 2, ticket: 1 })
    expect(out[0].last_time).toBe(200)
  })
})

describe('aggregateByTrace 按 Trace 聚合', () => {
  it('groups records without trace_id into NO_TRACE bucket', () => {
    const out = aggregateByTrace([
      audit({ payload: {} }),
      audit({ payload: { trace_id: 't-1' } }),
      audit({ payload: undefined })
    ], extractTraceID)
    const noTrace = out.find((g) => g.trace_id === AUDIT_NO_TRACE)
    expect(noTrace).toBeTruthy()
    expect(noTrace!.count).toBe(2)
  })

  it('preserves action sequence and earliest start_time', () => {
    const out = aggregateByTrace([
      audit({ payload: { trace_id: 't-1' }, action: 'create', created_at: 300 }),
      audit({ payload: { trace_id: 't-1' }, action: 'update', created_at: 100 })
    ], extractTraceID)
    expect(out.length).toBe(1)
    expect(out[0].actions).toEqual(['create', 'update'])
    expect(out[0].start_time).toBe(100)
  })

  it('sorts buckets by count descending', () => {
    const out = aggregateByTrace([
      audit({ payload: { trace_id: 't-1' } }),
      audit({ payload: { trace_id: 't-2' } }),
      audit({ payload: { trace_id: 't-2' } })
    ], extractTraceID)
    expect(out.map((g) => g.trace_id)).toEqual(['t-2', 't-1'])
  })
})
