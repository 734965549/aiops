import { http } from './request'
import type { Application } from './asset-applications'
import type { Resource } from './asset-resources'

export type ResourceRelationType = 'depends_on' | 'attached_to' | 'located_in' | 'routes_to'

export interface AssetTopologyNode {
  node_id: string
  entity_type: 'application' | 'resource'
  entity_id: string
  name: string
  application_id?: string
  environment?: string
  resource_type?: string
  cloud_resource_type?: string
  cloud_resource_id?: string
  region?: string
  sync_status?: string
  source?: string
  last_synced_at?: number
}

export interface AssetTopologyEdge {
  edge_id: string
  source_node_id: string
  target_node_id: string
  relation_type: 'contains' | ResourceRelationType
  origin: 'registry' | 'manual' | 'cloud_sync' | 'ai_auto' | 'inferred' | 'ai_weave'
  /** 关系边可信度 T0-T4（adr-cmdb-trust-provenance）；contains 注册表边无此字段。
      编织信任级映射复用该字段（adr-huawei-native-first-sync §3.2）：verified→T3 / inferred→T1 / hypothesis→T0 */
  trust_level?: 'T0' | 'T1' | 'T2' | 'T3' | 'T4'
}

export interface AssetTopologySnapshot {
  nodes: AssetTopologyNode[]
  edges: AssetTopologyEdge[]
  meta: {
    generated_at: number
    truncated: boolean
    node_count: number
    edge_count: number
    unresolved_relation_count: number
    root_resource_id?: string
    depth?: number
    direction?: 'both' | 'upstream' | 'downstream'
  }
}

export interface AssetTopologyQuery {
  application_id?: string
  root_resource_id?: string
  depth?: number
  direction?: 'both' | 'upstream' | 'downstream'
  region?: string
  cloud_resource_type?: string
  relation_type?: ResourceRelationType
  keyword?: string
  include_stale?: boolean
}

export interface AssetResourceRelation {
  relation_id: string
  source_resource_id: string
  source_name: string
  source_application_id?: string
  target_resource_id: string
  target_name: string
  target_application_id?: string
  relation_type: ResourceRelationType
  origin: 'manual' | 'cloud_sync' | 'ai_auto' | 'inferred' | 'ai_weave'
  trust_level?: 'T0' | 'T1' | 'T2' | 'T3' | 'T4'
  /** 编织边 AI 自报置信度 0-1；非编织边无此字段 */
  confidence?: number
  /** 编织边 AI 推理摘要（≤200 字符） */
  reasoning_summary?: string
  /** 产出该边的编织批次业务 ID */
  ai_run_id?: string
  created_at: number
  updated_at: number
}

export interface CreateAssetResourceRelationInput {
  source_resource_id: string
  target_resource_id: string
  relation_type: ResourceRelationType
}

export function getAssetTopology(params: AssetTopologyQuery) {
  return http<AssetTopologySnapshot>({
    url: '/api/assets/topology',
    method: 'get',
    params
  })
}

export function listAssetResourceRelations(params: { application_id: string; relation_type?: ResourceRelationType }) {
  return http<{ items: AssetResourceRelation[]; total: number }>({
    url: '/api/assets/resource-relations',
    method: 'get',
    params
  })
}

export function createAssetResourceRelation(data: CreateAssetResourceRelationInput) {
  return http<AssetResourceRelation>({
    url: '/api/assets/resource-relations',
    method: 'post',
    data
  })
}

export function deleteAssetResourceRelation(relationId: string) {
  return http<{ deleted: boolean }>({
    url: `/api/assets/resource-relations/${encodeURIComponent(relationId)}`,
    method: 'delete'
  })
}

export interface ResolvedAssetResource {
  resource_id: string
  application_id: string
  application_name?: string
  name: string
  resource_type?: string
  cloud_resource_type?: string
  cloud_resource_id: string
  region?: string
  sync_status?: string
}

export interface AssetResourceResolution {
  status: 'matched' | 'unregistered' | 'ambiguous'
  candidates: ResolvedAssetResource[]
  total: number
}

export function getAssetResourceResolution(params: {
  cloud_resource_id: string
  account_id: string
  region?: string
  cloud_resource_type?: string
}) {
  return http<AssetResourceResolution>({
    url: '/api/assets/resources/resolve',
    method: 'get',
    params
  })
}

export type DependencyCandidateStatus = 'proposed' | 'confirmed' | 'rejected' | 'expired'
export type DependencyCandidateConfidence = 'high' | 'medium' | 'low'

export interface DependencyEvidenceRef {
  evidence_id: string
  evidence_type: string
  observed_at: number
  application_name: string
  database_names: string[]
  session_count: number
}

export interface AssetDependencyCandidate {
  candidate_id: string
  source_resource_id: string
  source_resource_name: string
  source_application_id?: string
  source_application_name?: string
  target_resource_id: string
  target_resource_name: string
  target_application_id?: string
  target_application_name?: string
  relation_type: ResourceRelationType
  status: DependencyCandidateStatus
  confidence: DependencyCandidateConfidence
  evidence_refs: DependencyEvidenceRef[]
  first_seen_at: number
  last_seen_at: number
  observation_count: number
  source_types: string[]
  conflict_reason?: string
  confirmed_relation_id?: string
  confirmed_by?: string
  confirmed_at?: number
  rejected_by?: string
  rejected_at?: number
  reject_reason?: string
  created_at: number
  updated_at: number
}

export interface ConfirmDependencyCandidateResult {
  candidate: AssetDependencyCandidate
  relation: AssetResourceRelation
}

export function listAssetDependencyCandidates(params: {
  application_id: string
  status?: DependencyCandidateStatus
  target_resource_id?: string
  page?: number
  page_size?: number
}) {
  return http<{ items: AssetDependencyCandidate[]; total: number }>({
    url: '/api/assets/dependency-candidates',
    method: 'get',
    params
  })
}

export function confirmAssetDependencyCandidate(candidateId: string) {
  return http<ConfirmDependencyCandidateResult>({
    url: `/api/assets/dependency-candidates/${encodeURIComponent(candidateId)}/confirm`,
    method: 'post'
  })
}

export function rejectAssetDependencyCandidate(candidateId: string, data: { reason?: string }) {
  return http<AssetDependencyCandidate>({
    url: `/api/assets/dependency-candidates/${encodeURIComponent(candidateId)}/reject`,
    method: 'post',
    data
  })
}

export type ServiceIdentityStatus = 'proposed' | 'registered' | 'ignored'

export interface ServiceIdentityEvidenceRef {
  evidence_id: string
  evidence_type: string
  observed_at: number
  target_resource_id: string
  target_resource_name: string
  database_names: string[]
  session_count: number
  client_subnets?: string[]
}

export interface ServiceIdentityVerificationSnapshot {
  matched: boolean
  source: string
  service_name: string
  all_sources?: string[]
  entry_count?: number
  warning?: string
  verified_at: number
}

export interface AssetServiceIdentityCandidate {
  identity_id: string
  identity_name: string
  status: ServiceIdentityStatus
  evidence_refs: ServiceIdentityEvidenceRef[]
  last_verification?: ServiceIdentityVerificationSnapshot
  client_subnets?: string[]
  first_seen_at: number
  last_seen_at: number
  observation_count: number
  registered_application_id?: string
  registered_application_name?: string
  registered_resource_id?: string
  registered_resource_name?: string
  registered_by?: string
  registered_at?: number
  ignored_by?: string
  ignored_at?: number
  ignore_reason?: string
  created_at: number
  updated_at: number
}

export interface RegisterServiceIdentityInput {
  application_id?: string
  application_name?: string
  resource_name?: string
  resource_type?: string
}

export interface RegisterServiceIdentityResult {
  identity: AssetServiceIdentityCandidate
  application: Application
  resource: Resource
  candidates_created: number
  candidates_skipped: number
  verified?: boolean
  verification_source?: string
  trust_warning?: string
}

export interface ServiceIdentityIndependentEvidence {
  source: string
  matched: boolean
  service_name: string
  account_id?: string
  evidence_id?: string
  entry_count?: number
  warning?: string
  all_sources?: string[]
  reference_ids?: string[]
}

export interface VerifyServiceIdentityResult {
  identity: AssetServiceIdentityCandidate
  verification: ServiceIdentityIndependentEvidence
  promoted: boolean
}

export interface ServiceInventoryDiscoveryResult {
  scanned: number
  candidates_created: number
  candidates_updated: number
  already_resolved: number
  promoted: number
  promoted_identity_ids?: string[]
  skipped: number
}

export function verifyAssetServiceIdentity(identityId: string) {
  return http<VerifyServiceIdentityResult>({
    url: `/api/assets/service-identity-candidates/${encodeURIComponent(identityId)}/verify`,
    method: 'post',
    data: {}
  })
}

export function discoverServiceInventory() {
  return http<ServiceInventoryDiscoveryResult>({
    url: '/api/assets/service-identity-candidates/discover-inventory',
    method: 'post',
    data: {}
  })
}

export function listAssetServiceIdentityCandidates(params: {
  status?: ServiceIdentityStatus
  keyword?: string
  page?: number
  page_size?: number
}) {
  return http<{ items: AssetServiceIdentityCandidate[]; total: number }>({
    url: '/api/assets/service-identity-candidates',
    method: 'get',
    params
  })
}

export function registerAssetServiceIdentity(identityId: string, data: RegisterServiceIdentityInput) {
  return http<RegisterServiceIdentityResult>({
    url: `/api/assets/service-identity-candidates/${encodeURIComponent(identityId)}/register`,
    method: 'post',
    data
  })
}

export function ignoreAssetServiceIdentity(identityId: string, data: { reason?: string }) {
  return http<AssetServiceIdentityCandidate>({
    url: `/api/assets/service-identity-candidates/${encodeURIComponent(identityId)}/ignore`,
    method: 'post',
    data
  })
}

export type ServiceIdentityAutomationStatus = 'manual_required' | 'rejected' | 'register_failed' | 'auto_registered' | 'rolled_back' | 'rollback_failed'

export interface AssetServiceIdentityAutomationBatch {
  batch_id: string
  identity_id: string
  identity_name: string
  status: ServiceIdentityAutomationStatus
  decision_payload: Record<string, unknown>
  application_id?: string
  resource_id?: string
  error_message?: string
  created_by: string
  rolled_back_by?: string
  rolled_back_at?: number
  created_at: number
  updated_at: number
}

export interface EvaluateServiceIdentityAutomationResult {
  batch: AssetServiceIdentityAutomationBatch
  registration?: RegisterServiceIdentityResult
  auto_registered: boolean
  manual_required: boolean
}

export function evaluateAssetServiceIdentityAutomation(identityId: string) {
  return http<EvaluateServiceIdentityAutomationResult>({
    url: `/api/assets/service-identity-candidates/${encodeURIComponent(identityId)}/auto-evaluate`,
    method: 'post',
    data: {}
  })
}

export function listAssetServiceIdentityAutomationBatches(params: { page?: number; page_size?: number }) {
  return http<{ items: AssetServiceIdentityAutomationBatch[]; total: number }>({
    url: '/api/assets/service-identity-automation-batches',
    method: 'get',
    params
  })
}

export function rollbackAssetServiceIdentityAutomation(batchId: string) {
  return http<AssetServiceIdentityAutomationBatch>({
    url: `/api/assets/service-identity-automation-batches/${encodeURIComponent(batchId)}/rollback`,
    method: 'post',
    data: {}
  })
}

export interface BulkRollbackItem {
  batch_id: string
  ok: boolean
  status?: string
  message?: string
}

export interface BulkRollbackResult {
  items: BulkRollbackItem[]
  success_count: number
  failed_count: number
}

/** 批量回滚 AI 自动登记批次：逐批独立成败（adr-cmdb-trust-provenance 拓扑页批量回滚） */
export function bulkRollbackAssetServiceIdentityAutomation(batchIds: string[]) {
  return http<BulkRollbackResult>({
    url: '/api/assets/service-identity-automation-batches/rollback-bulk',
    method: 'post',
    data: { batch_ids: batchIds }
  })
}

// ---- 解析负样本统计（批次 W9a，契约 §5.5.9）----

export interface ResolutionNegativeSample {
  sample_id: string
  kind: string
  reason_code: string
  observed_key: string
  integration_account_id: string
  region: string
  cloud_resource_id: string
  detail: string
  last_evidence_id: string
  occurrence_count: number
  first_seen_at: string
  last_seen_at: string
}

export interface ResolutionNegativeReasonCount {
  reason_code: string
  samples: number
  occurrences: number
}

export interface ResolutionNegativeStats {
  total_occurrences: number
  total_samples: number
  by_reason: ResolutionNegativeReasonCount[]
}

export function listResolutionNegativeSamples(params: {
  kind?: string
  reason_code?: string
  page?: number
  page_size?: number
}) {
  return http<{ items: ResolutionNegativeSample[]; total: number }>({
    url: '/api/assets/resolution-negative-samples',
    method: 'get',
    params
  })
}

export function getResolutionNegativeStats() {
  return http<ResolutionNegativeStats>({
    url: '/api/assets/resolution-negative-samples/stats',
    method: 'get'
  })
}

// ---- 运行时织网开关（2026-12-22）----

export interface TopologyWeaveSettings {
  weave_enabled: boolean
  lifecycle_enabled: boolean
  config_weave_enabled: boolean
  config_lifecycle_enabled: boolean
  weave_interval_seconds: number
  lifecycle_interval_seconds: number
  updated_by: string
  updated_at?: string
}

export interface UpdateTopologyWeaveSettingsInput {
  weave_enabled?: boolean
  lifecycle_enabled?: boolean
}

export function getTopologyWeaveSettings() {
  return http<TopologyWeaveSettings>({
    url: '/api/assets/topology/weave-settings',
    method: 'get'
  })
}

export function updateTopologyWeaveSettings(data: UpdateTopologyWeaveSettingsInput) {
  return http<TopologyWeaveSettings>({
    url: '/api/assets/topology/weave-settings',
    method: 'put',
    data
  })
}
