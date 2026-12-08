import { describe, expect, it } from 'vitest'
import { RESOURCE_TYPE_GROUPS, resourceTypeColor } from './resourceTypes'

// 与 ops/audit-contract.md §5 真实写入目录对齐；新增写入类型时契约与本字典必须同步。
const CONTRACT_RESOURCE_TYPES = [
  'auth_session',
  'alert',
  'alert_source',
  'application',
  'resource',
  'match_rule',
  'resource_relation',
  'asset_sync_batch',
  'dependency_candidate',
  'service_identity_candidate',
  'ticket',
  'incident',
  'change',
  'approval',
  'knowledge_document',
  'runbook',
  'execution',
  'execution_medium',
  'execution_agent',
  'identity_user',
  'identity_role',
  'ai',
  'integration_account',
  'observability_query',
  'inspection_policy',
  'inspection_run',
  'inspection_recommendation',
]

describe('audit resourceTypes dictionary', () => {
  it('covers exactly the contract write catalog', () => {
    const values = RESOURCE_TYPE_GROUPS.flatMap((group) => group.options.map((opt) => opt.value))
    expect(values.sort()).toEqual([...CONTRACT_RESOURCE_TYPES].sort())
  })

  it('never offers legacy module aliases that match nothing', () => {
    const values = RESOURCE_TYPE_GROUPS.flatMap((group) => group.options.map((opt) => opt.value))
    for (const legacy of ['asset', 'identity', 'inspection', 'observability', 'integration']) {
      expect(values).not.toContain(legacy)
    }
  })

  it('colors follow the module family with gray fallback for unknown types', () => {
    expect(resourceTypeColor('alert')).toBe('orangered')
    expect(resourceTypeColor('alert_source')).toBe('orangered')
    expect(resourceTypeColor('asset_sync_batch')).toBe('cyan')
    expect(resourceTypeColor('execution_agent')).toBe('green')
    expect(resourceTypeColor('identity_role')).toBe('gold')
    expect(resourceTypeColor('integration_account')).toBe('lime')
    expect(resourceTypeColor('inspection_run')).toBe('magenta')
    expect(resourceTypeColor('observability_query')).toBe('arcoblue')
    expect(resourceTypeColor('something-unknown')).toBe('gray')
  })
})
