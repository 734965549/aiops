import { computed, reactive, ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import { listApplications, type Application } from '@/api/asset-applications'
import { getResourceFilterOptions, type ResourceFilterOptions } from '@/api/asset-resources'
import {
  confirmAssetDependencyCandidate,
  createAssetResourceRelation,
  deleteAssetResourceRelation,
  listAssetDependencyCandidates,
  rejectAssetDependencyCandidate,
  listAssetServiceIdentityCandidates,
  registerAssetServiceIdentity,
  ignoreAssetServiceIdentity,
  evaluateAssetServiceIdentityAutomation,
  verifyAssetServiceIdentity,
  discoverServiceInventory,
  listAssetServiceIdentityAutomationBatches,
  rollbackAssetServiceIdentityAutomation,
  bulkRollbackAssetServiceIdentityAutomation,
  getAssetTopology,
  listAssetResourceRelations,
  type AssetDependencyCandidate,
  type AssetResourceRelation,
  type AssetTopologyQuery,
  type AssetTopologySnapshot,
  type AssetServiceIdentityCandidate,
  type AssetServiceIdentityAutomationBatch,
  type CreateAssetResourceRelationInput,
  type RegisterServiceIdentityInput,
  type ResourceRelationType
} from '@/api/asset-topology'
import { topologyResourceNodes } from './topologyPresentation'

export function useTopologyData() {
  const applications = ref<Application[]>([])
  const applicationsLoading = ref(false)
  const selectedApplicationId = ref('')
  const rootResourceId = ref('')
  const depth = ref(2)
  const relationDirection = ref<'both' | 'upstream' | 'downstream'>('both')
  const topology = ref<AssetTopologySnapshot | null>(null)
  const relations = ref<AssetResourceRelation[]>([])
  const dependencyCandidates = ref<AssetDependencyCandidate[]>([])
  const serviceIdentities = ref<AssetServiceIdentityCandidate[]>([])
  const automationBatches = ref<AssetServiceIdentityAutomationBatch[]>([])
  const loading = ref(false)
  const relationsLoading = ref(false)
  const candidatesLoading = ref(false)
  const serviceIdentitiesLoading = ref(false)
  const candidateActionId = ref('')
  const serviceIdentityActionId = ref('')
  const saving = ref(false)
  const error = ref('')
  const filterOptions = ref<ResourceFilterOptions>({ cloud_resource_types: [], regions: [] })
  const filters = reactive<{
    keyword: string
    region: string
    cloudResourceType: string
    relationType: '' | ResourceRelationType
    includeStale: boolean
  }>({
    keyword: '',
    region: '',
    cloudResourceType: '',
    relationType: '',
    includeStale: false
  })

  const resourceNodes = computed(() => topologyResourceNodes(topology.value?.nodes ?? []))

  async function loadApplications(preferredApplicationId = '') {
    applicationsLoading.value = true
    try {
      const result = await listApplications({ page: 1, page_size: 100 })
      applications.value = result.items
      const preferred = preferredApplicationId || selectedApplicationId.value
      selectedApplicationId.value = applications.value.some((app) => app.id === preferred)
        ? preferred
        : applications.value[0]?.id || ''
      if (selectedApplicationId.value) await selectApplication(selectedApplicationId.value)
      else await loadServiceIdentities()
    } catch {
      applications.value = []
      selectedApplicationId.value = ''
      topology.value = null
      error.value = '应用列表加载失败，请检查权限或稍后重试。'
      await loadServiceIdentities()
    } finally {
      applicationsLoading.value = false
    }
  }

  function topologyQuery(): AssetTopologyQuery {
    if (rootResourceId.value) {
      return {
        root_resource_id: rootResourceId.value,
        depth: depth.value,
        direction: relationDirection.value,
        keyword: filters.keyword || undefined,
        region: filters.region || undefined,
        cloud_resource_type: filters.cloudResourceType || undefined,
        relation_type: filters.relationType || undefined,
        include_stale: filters.includeStale
      }
    }
    return {
      application_id: selectedApplicationId.value,
      keyword: filters.keyword || undefined,
      region: filters.region || undefined,
      cloud_resource_type: filters.cloudResourceType || undefined,
      relation_type: filters.relationType || undefined,
      include_stale: filters.includeStale
    }
  }

  async function loadTopology() {
    if (!selectedApplicationId.value) {
      topology.value = null
      return
    }
    loading.value = true
    error.value = ''
    try {
      topology.value = await getAssetTopology(topologyQuery())
    } catch {
      topology.value = null
      error.value = '拓扑加载失败，请检查权限或稍后重试。'
    } finally {
      loading.value = false
    }
  }

  async function loadRelations() {
    if (!selectedApplicationId.value) {
      relations.value = []
      return
    }
    relationsLoading.value = true
    try {
      const result = await listAssetResourceRelations({
        application_id: selectedApplicationId.value,
        relation_type: filters.relationType || undefined
      })
      relations.value = result.items
    } catch {
      relations.value = []
    } finally {
      relationsLoading.value = false
    }
  }

  async function loadDependencyCandidates() {
    if (!selectedApplicationId.value) {
      dependencyCandidates.value = []
      return
    }
    candidatesLoading.value = true
    try {
      const result = await listAssetDependencyCandidates({
        application_id: selectedApplicationId.value,
        status: 'proposed',
        page: 1,
        page_size: 50
      })
      dependencyCandidates.value = result.items
    } catch {
      dependencyCandidates.value = []
    } finally {
      candidatesLoading.value = false
    }
  }

  async function loadServiceIdentities() {
    serviceIdentitiesLoading.value = true
    try {
      const result = await listAssetServiceIdentityCandidates({ status: 'proposed', page: 1, page_size: 50 })
      serviceIdentities.value = result.items
    } catch {
      serviceIdentities.value = []
    automationBatches.value = []
    } finally {
      serviceIdentitiesLoading.value = false
    }
  }

  async function loadAutomationBatches() {
    try {
      const result = await listAssetServiceIdentityAutomationBatches({ page: 1, page_size: 20 })
      automationBatches.value = result.items
    } catch {
      automationBatches.value = []
    }
  }

  async function loadFilterOptions() {
    if (!selectedApplicationId.value) return
    try {
      filterOptions.value = await getResourceFilterOptions(selectedApplicationId.value)
    } catch {
      filterOptions.value = { cloud_resource_types: [], regions: [] }
    }
  }

  async function refreshAll() {
    await Promise.all([loadTopology(), loadRelations(), loadDependencyCandidates(), loadServiceIdentities(), loadAutomationBatches(), loadFilterOptions()])
  }

  async function selectApplication(applicationId: string) {
    selectedApplicationId.value = applicationId
    rootResourceId.value = ''
    topology.value = null
    relations.value = []
    dependencyCandidates.value = []
    serviceIdentities.value = []
    await refreshAll()
    if (resourceNodes.value.length) {
      rootResourceId.value = resourceNodes.value[0].entity_id
      await loadTopology()
    }
  }

  async function focusResource(resourceId: string) {
    rootResourceId.value = resourceId
    await loadTopology()
  }

  async function clearRoot() {
    rootResourceId.value = ''
    await loadTopology()
  }

  function resetFilters() {
    filters.keyword = ''
    filters.region = ''
    filters.cloudResourceType = ''
    filters.relationType = ''
    filters.includeStale = false
    return refreshAll()
  }

  async function createRelation(input: CreateAssetResourceRelationInput) {
    saving.value = true
    try {
      await createAssetResourceRelation(input)
      Message.success('资源关系已创建')
      await refreshAll()
      return true
    } catch {
      return false
    } finally {
      saving.value = false
    }
  }

  async function confirmCandidate(candidateId: string) {
    candidateActionId.value = candidateId
    try {
      await confirmAssetDependencyCandidate(candidateId)
      Message.success('依赖候选已确认，手工关系已创建')
      await refreshAll()
    } catch {
      // 请求层已展示错误。
    } finally {
      candidateActionId.value = ''
    }
  }

  async function rejectCandidate(candidateId: string, reason = '') {
    candidateActionId.value = candidateId
    try {
      await rejectAssetDependencyCandidate(candidateId, { reason: reason || undefined })
      Message.success('依赖候选已拒绝')
      await refreshAll()
    } catch {
      // 请求层已展示错误。
    } finally {
      candidateActionId.value = ''
    }
  }

  async function registerServiceIdentity(identityId: string, input: RegisterServiceIdentityInput) {
    serviceIdentityActionId.value = identityId
    try {
      const result = await registerAssetServiceIdentity(identityId, input)
      Message.success(`服务身份已登记，生成 ${result.candidates_created} 条依赖候选；请切换到依赖候选确认`)
      await refreshAll()
      return true
    } catch {
      return false
    } finally {
      serviceIdentityActionId.value = ''
    }
  }

  async function evaluateServiceIdentity(identityId: string) {
    serviceIdentityActionId.value = identityId
    try {
      const result = await evaluateAssetServiceIdentityAutomation(identityId)
      if (result.auto_registered) {
        Message.success(`AI 已自动登记服务身份，生成 ${result.registration?.candidates_created ?? 0} 条依赖候选`)
      } else {
        Message.info('AI 判定证据不足或结论不一致，已保留在人工队列')
      }
      await refreshAll()
      return true
    } catch {
      return false
    } finally {
      serviceIdentityActionId.value = ''
    }
  }

  async function verifyServiceIdentity(identityId: string) {
    serviceIdentityActionId.value = identityId
    try {
      const result = await verifyAssetServiceIdentity(identityId)
      if (result.promoted) {
        Message.success('验证通过，别名已提升为已验证并参与日志证据采集')
      } else if (result.verification?.matched) {
        Message.info('验证命中独立证据，资产已是已验证状态')
      } else {
        Message.warning(`验证未命中独立证据（${result.verification?.warning || 'not_matched'}），别名仍停留在未验证层`)
      }
      await refreshAll()
      return true
    } catch {
      return false
    } finally {
      serviceIdentityActionId.value = ''
    }
  }

  async function scanServiceInventory() {
    serviceIdentityActionId.value = '__scan__'
    try {
      const result = await discoverServiceInventory()
      Message.success(
        `扫描完成：${result.scanned} 个服务名，新建候选 ${result.candidates_created}，` +
        `更新 ${result.candidates_updated}，已解析 ${result.already_resolved}，提升 ${result.promoted}`
      )
      await refreshAll()
      return true
    } catch {
      return false
    } finally {
      serviceIdentityActionId.value = ''
    }
  }

  async function rollbackAutomationBatch(batchId: string) {
    serviceIdentityActionId.value = batchId
    try {
      await rollbackAssetServiceIdentityAutomation(batchId)
      Message.success('自动登记已回滚，服务身份已回到待处理队列')
      await refreshAll()
      return true
    } catch {
      return false
    } finally {
      serviceIdentityActionId.value = ''
    }
  }

  async function bulkRollbackAutomationBatches(batchIds: string[]) {
    if (!batchIds.length) return false
    serviceIdentityActionId.value = 'bulk'
    try {
      const summary = await bulkRollbackAssetServiceIdentityAutomation(batchIds)
      if (summary.failed_count > 0) {
        Message.warning(`批量回滚完成：${summary.success_count} 批成功，${summary.failed_count} 批失败（产物已被人工改动需人工清理）`)
      } else {
        Message.success(`已回滚 ${summary.success_count} 批自动登记`)
      }
      await refreshAll()
      return true
    } catch {
      return false
    } finally {
      serviceIdentityActionId.value = ''
    }
  }

  async function ignoreServiceIdentity(identityId: string, reason = '') {
    serviceIdentityActionId.value = identityId
    try {
      await ignoreAssetServiceIdentity(identityId, { reason: reason || undefined })
      Message.success('服务身份已忽略')
      await refreshAll()
      return true
    } catch {
      return false
    } finally {
      serviceIdentityActionId.value = ''
    }
  }

  async function removeRelation(relationId: string) {
    try {
      await deleteAssetResourceRelation(relationId)
      Message.success('资源关系已删除')
      await refreshAll()
    } catch {
      // 请求层已展示错误。
    }
  }

  return {
    applications,
    applicationsLoading,
    selectedApplicationId,
    rootResourceId,
    depth,
    relationDirection,
    topology,
    relations,
    dependencyCandidates,
    serviceIdentities,
    automationBatches,
    resourceNodes,
    loading,
    relationsLoading,
    candidatesLoading,
    serviceIdentitiesLoading,
    candidateActionId,
    serviceIdentityActionId,
    saving,
    error,
    filters,
    filterOptions,
    loadApplications,
    loadTopology,
    refreshAll,
    selectApplication,
    focusResource,
    clearRoot,
    resetFilters,
    createRelation,
    removeRelation,
    confirmCandidate,
    rejectCandidate,
    registerServiceIdentity,
    ignoreServiceIdentity,
    evaluateServiceIdentity,
    verifyServiceIdentity,
    scanServiceInventory,
    rollbackAutomationBatch,
    bulkRollbackAutomationBatches
  }
}
