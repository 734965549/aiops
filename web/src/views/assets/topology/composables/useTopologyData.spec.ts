// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  listApplications: vi.fn(),
  getResourceFilterOptions: vi.fn(),
  getAssetTopology: vi.fn(),
  listAssetResourceRelations: vi.fn(),
  createAssetResourceRelation: vi.fn(),
  deleteAssetResourceRelation: vi.fn(),
  listAssetDependencyCandidates: vi.fn(),
  confirmAssetDependencyCandidate: vi.fn(),
  rejectAssetDependencyCandidate: vi.fn(),
  listAssetServiceIdentityCandidates: vi.fn(),
  registerAssetServiceIdentity: vi.fn(),
  ignoreAssetServiceIdentity: vi.fn(),
  evaluateAssetServiceIdentityAutomation: vi.fn(),
  listAssetServiceIdentityAutomationBatches: vi.fn(),
  rollbackAssetServiceIdentityAutomation: vi.fn()
}))

vi.mock('@/api/asset-applications', () => ({
  listApplications: mocks.listApplications
}))

vi.mock('@/api/asset-resources', () => ({
  getResourceFilterOptions: mocks.getResourceFilterOptions
}))

vi.mock('@/api/asset-topology', () => ({
  getAssetTopology: mocks.getAssetTopology,
  listAssetResourceRelations: mocks.listAssetResourceRelations,
  createAssetResourceRelation: mocks.createAssetResourceRelation,
  deleteAssetResourceRelation: mocks.deleteAssetResourceRelation,
  listAssetDependencyCandidates: mocks.listAssetDependencyCandidates,
  confirmAssetDependencyCandidate: mocks.confirmAssetDependencyCandidate,
  rejectAssetDependencyCandidate: mocks.rejectAssetDependencyCandidate,
  listAssetServiceIdentityCandidates: mocks.listAssetServiceIdentityCandidates,
  registerAssetServiceIdentity: mocks.registerAssetServiceIdentity,
  ignoreAssetServiceIdentity: mocks.ignoreAssetServiceIdentity,
  evaluateAssetServiceIdentityAutomation: mocks.evaluateAssetServiceIdentityAutomation,
  listAssetServiceIdentityAutomationBatches: mocks.listAssetServiceIdentityAutomationBatches,
  rollbackAssetServiceIdentityAutomation: mocks.rollbackAssetServiceIdentityAutomation
}))

import { useTopologyData } from './useTopologyData'

const applicationNode = {
  node_id: 'application:app-1', entity_type: 'application' as const, entity_id: 'app-1', name: 'payment'
}
const resourceNode = {
  node_id: 'resource:res-1', entity_type: 'resource' as const, entity_id: 'res-1', name: 'gateway'
}

describe('useTopologyData', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocks.listApplications.mockResolvedValue({
      items: [{ id: 'app-1', name: 'payment', environment: 'prod' }], total: 1, page: 1, page_size: 100
    })
    mocks.getResourceFilterOptions.mockResolvedValue({ cloud_resource_types: ['ecs'], regions: ['cn-north-4'] })
    mocks.getAssetTopology.mockResolvedValue({
      nodes: [applicationNode, resourceNode], edges: [],
      meta: { generated_at: 1, truncated: false, node_count: 2, edge_count: 0 }
    })
    mocks.listAssetResourceRelations.mockResolvedValue({ items: [], total: 0 })
    mocks.listAssetDependencyCandidates.mockResolvedValue({ items: [], total: 0 })
    mocks.confirmAssetDependencyCandidate.mockResolvedValue({})
    mocks.rejectAssetDependencyCandidate.mockResolvedValue({})
    mocks.listAssetServiceIdentityCandidates.mockResolvedValue({ items: [], total: 0 })
    mocks.registerAssetServiceIdentity.mockResolvedValue({ candidates_created: 1 })
    mocks.ignoreAssetServiceIdentity.mockResolvedValue({})
    mocks.evaluateAssetServiceIdentityAutomation.mockResolvedValue({ auto_registered: true, registration: { candidates_created: 1 } })
    mocks.listAssetServiceIdentityAutomationBatches.mockResolvedValue({ items: [], total: 0 })
    mocks.rollbackAssetServiceIdentityAutomation.mockResolvedValue({})
  })

  it('loads the first application and its real topology', async () => {
    const data = useTopologyData()
    await data.loadApplications()

    expect(data.selectedApplicationId.value).toBe('app-1')
    expect(data.resourceNodes.value).toEqual([resourceNode])
    expect(mocks.getAssetTopology).toHaveBeenCalledWith({
      application_id: 'app-1', keyword: undefined, region: undefined,
      cloud_resource_type: undefined, relation_type: undefined, include_stale: false
    })
    expect(mocks.getAssetTopology).toHaveBeenLastCalledWith({
      root_resource_id: 'res-1', depth: 2, direction: 'both', keyword: undefined,
      region: undefined, cloud_resource_type: undefined, relation_type: undefined, include_stale: false
    })
  })

  it('contains application list failures without an unhandled mounted error', async () => {
    mocks.listApplications.mockRejectedValueOnce(new Error('api unavailable'))
    const data = useTopologyData()

    await expect(data.loadApplications()).resolves.toBeUndefined()
    expect(data.applications.value).toEqual([])
    expect(data.selectedApplicationId.value).toBe('')
    expect(data.error.value).toContain('应用列表加载失败')
  })
  it('loads service identities globally and registers or ignores them', async () => {
    const identity = {
      identity_id: 'ident-1', identity_name: 'jgcloud-usage', status: 'proposed', evidence_refs: [],
      first_seen_at: 1, last_seen_at: 2, observation_count: 2, created_at: 1, updated_at: 2
    }
    mocks.listAssetServiceIdentityCandidates.mockResolvedValue({ items: [identity], total: 1 })
    const data = useTopologyData()
    await data.loadApplications()

    expect(data.serviceIdentities.value).toEqual([identity])
    expect(mocks.listAssetServiceIdentityCandidates).toHaveBeenCalledWith({ status: 'proposed', page: 1, page_size: 50 })

    await data.registerServiceIdentity('ident-1', { application_name: 'usage' })
    expect(mocks.registerAssetServiceIdentity).toHaveBeenCalledWith('ident-1', { application_name: 'usage' })

    await data.ignoreServiceIdentity('ident-1', 'generic')
    expect(mocks.ignoreAssetServiceIdentity).toHaveBeenCalledWith('ident-1', { reason: 'generic' })

    await data.evaluateServiceIdentity('ident-1')
    expect(mocks.evaluateAssetServiceIdentityAutomation).toHaveBeenCalledWith('ident-1')
  })

  it('loads automation batches and rolls one back', async () => {
    const batch = {
      batch_id: 'batch-1', identity_id: 'ident-1', identity_name: 'jgcloud-usage', status: 'auto_registered',
      decision_payload: {}, application_id: 'app-auto', resource_id: 'res-auto', created_by: 'system', created_at: 1, updated_at: 1
    }
    mocks.listAssetServiceIdentityAutomationBatches.mockResolvedValue({ items: [batch], total: 1 })
    const data = useTopologyData()
    await data.loadApplications()

    expect(data.automationBatches.value).toEqual([batch])
    expect(mocks.listAssetServiceIdentityAutomationBatches).toHaveBeenCalledWith({ page: 1, page_size: 20 })

    await data.rollbackAutomationBatch('batch-1')
    expect(mocks.rollbackAssetServiceIdentityAutomation).toHaveBeenCalledWith('batch-1')
  })

  it('loads dependency candidates and confirms one through the API', async () => {
    const candidate = {
      candidate_id: 'cand-1', source_resource_id: 'res-1', source_resource_name: 'gateway',
      target_resource_id: 'res-db', target_resource_name: 'postgres', relation_type: 'depends_on',
      status: 'proposed', confidence: 'high', evidence_refs: [], first_seen_at: 1, last_seen_at: 2,
      observation_count: 3, source_types: ['postgres_session_resource_name'], created_at: 1, updated_at: 2
    }
    mocks.listAssetDependencyCandidates.mockResolvedValue({ items: [candidate], total: 1 })
    const data = useTopologyData()
    await data.loadApplications()

    expect(data.dependencyCandidates.value).toEqual([candidate])
    expect(mocks.listAssetDependencyCandidates).toHaveBeenCalledWith({
      application_id: 'app-1', status: 'proposed', page: 1, page_size: 50
    })

    await data.confirmCandidate('cand-1')
    expect(mocks.confirmAssetDependencyCandidate).toHaveBeenCalledWith('cand-1')

    await data.rejectCandidate('cand-1', 'not owner')
    expect(mocks.rejectAssetDependencyCandidate).toHaveBeenCalledWith('cand-1', { reason: 'not owner' })
  })

})
