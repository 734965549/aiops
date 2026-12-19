<template>
  <a-tabs class="topology-list-tabs">
    <a-tab-pane key="resources" title="资源节点">
      <a-table
        :columns="resourceColumns"
        :data="resources"
        row-key="node_id"
        :pagination="false"
        size="small"
        @row-click="(record: TableData) => emit('select', record as AssetTopologyNode)"
      >
        <template #type="{ record }">
          <a-tag>{{ resourceTypeLabel(record as AssetTopologyNode) }}</a-tag>
        </template>
        <template #sync="{ record }">
          <a-tag :color="record.sync_status === 'stale' ? 'orange' : 'green'">
            {{ record.sync_status || 'active' }}
          </a-tag>
        </template>
      </a-table>
    </a-tab-pane>
    <a-tab-pane
      key="relations"
      :title="`手工关系 (${relations.length})`"
    >
      <a-table
        :columns="relationColumns"
        :data="relations"
        :loading="relationsLoading"
        row-key="relation_id"
        :pagination="false"
        size="small"
      >
        <template #type="{ record }">
          <a-tag color="arcoblue">{{ relationTypeLabel(record.relation_type) }}</a-tag>
        </template>
        <template #trust="{ record }">
          <a-tag
            v-if="record.trust_level"
            :color="trustTagColor(record.trust_level)"
            size="small"
          >
            {{ trustTierText(record.trust_level) }}
          </a-tag>
          <span v-else>—</span>
        </template>
        <template #actions="{ record }">
          <a-popconfirm
            content="确定删除这条手工关系？"
            @ok="emit('delete', record.relation_id)"
          >
            <a-button
              type="text"
              size="mini"
              status="danger"
              @click.stop
            >
              删除
            </a-button>
          </a-popconfirm>
        </template>
      </a-table>
    </a-tab-pane>
    <a-tab-pane
      key="dependency-candidates"
      :title="`依赖候选 (${dependencyCandidates.length})`"
    >
      <DependencyCandidateTable
        :candidates="dependencyCandidates"
        :loading="candidatesLoading"
        :action-id="candidateActionId"
        @confirm="emit('confirm-candidate', $event)"
        @reject="emit('reject-candidate', $event)"
      />
    </a-tab-pane>
    <a-tab-pane
      key="service-identities"
      :title="`服务身份 (${serviceIdentities.length})`"
    >
      <div class="service-identity-actions">
        <a-button
          size="small"
          :loading="serviceIdentityActionId === '__scan__'"
          @click="emit('scan-service-inventory')"
        >
          扫描观测服务清单
        </a-button>
        <span class="service-identity-actions-tip">从 SigNoz 拉取真实有数据的 service.name，未登记的自动生成候选，已登记未验证的自动提升</span>
      </div>
      <ServiceIdentityTable
        :identities="serviceIdentities"
        :loading="serviceIdentitiesLoading"
        :action-id="serviceIdentityActionId"
        @register="emit('register-service-identity', $event)"
        @ignore="emit('ignore-service-identity', $event)"
        @auto-evaluate="emit('auto-evaluate-service-identity', $event)"
        @verify="emit('verify-service-identity', $event)"
      />
      <ServiceIdentityAutomationBatchTable
        :batches="automationBatches"
        :action-id="serviceIdentityActionId"
        @rollback="emit('rollback-automation-batch', $event)"
        @bulk-rollback="emit('bulk-rollback-automation-batch', $event)"
      />
    </a-tab-pane>
  </a-tabs>
</template>

<script setup lang="ts">
import type { TableData } from '@arco-design/web-vue/es/table/interface'
import type { AssetDependencyCandidate, AssetResourceRelation, AssetServiceIdentityAutomationBatch, AssetServiceIdentityCandidate, AssetTopologyNode } from '@/api/asset-topology'
import DependencyCandidateTable from './DependencyCandidateTable.vue'
import ServiceIdentityTable from './ServiceIdentityTable.vue'
import ServiceIdentityAutomationBatchTable from './ServiceIdentityAutomationBatchTable.vue'
import { relationTypeLabel, resourceTypeLabel } from '../composables/topologyPresentation'
import { trustTierOfTrustLevel } from '../composables/topologyTrust'

// 信任级标签（adr-huawei-native-first-sync W4）：档位文本与色彩一眼可辨。
function trustTierText(level: string) {
  const tier = trustTierOfTrustLevel(level)
  if (tier === 'verified') return `已验证 ${level}`
  if (tier === 'inferred') return `推断 ${level}`
  if (tier === 'hypothesis') return '纯推断 T0'
  return level
}

function trustTagColor(level: string) {
  const tier = trustTierOfTrustLevel(level)
  if (tier === 'verified') return 'green'
  if (tier === 'inferred') return 'orange'
  return 'gray'
}

defineProps<{
  resources: AssetTopologyNode[]
  relations: AssetResourceRelation[]
  relationsLoading: boolean
  dependencyCandidates: AssetDependencyCandidate[]
  candidatesLoading: boolean
  candidateActionId: string
  serviceIdentities: AssetServiceIdentityCandidate[]
  serviceIdentitiesLoading: boolean
  serviceIdentityActionId: string
  automationBatches: AssetServiceIdentityAutomationBatch[]
}>()

const emit = defineEmits<{
  select: [node: AssetTopologyNode]
  delete: [relationId: string]
  'confirm-candidate': [candidateId: string]
  'reject-candidate': [candidateId: string]
  'register-service-identity': [identity: AssetServiceIdentityCandidate]
  'ignore-service-identity': [identity: AssetServiceIdentityCandidate]
  'auto-evaluate-service-identity': [identity: AssetServiceIdentityCandidate]
  'verify-service-identity': [identity: AssetServiceIdentityCandidate]
  'scan-service-inventory': []
  'rollback-automation-batch': [batch: AssetServiceIdentityAutomationBatch]
  'bulk-rollback-automation-batch': [batchIds: string[]]
}>()

const resourceColumns = [
  { title: '名称', dataIndex: 'name', ellipsis: true },
  { title: '类型', slotName: 'type', width: 110 },
  { title: 'Region', dataIndex: 'region', width: 130 },
  { title: '同步状态', slotName: 'sync', width: 100 },
  { title: '资源 ID', dataIndex: 'entity_id', ellipsis: true }
]

const relationColumns = [
  { title: '源资源', dataIndex: 'source_name', ellipsis: true },
  { title: '关系', slotName: 'type', width: 110 },
  { title: '目标资源', dataIndex: 'target_name', ellipsis: true },
  { title: '来源', dataIndex: 'origin', width: 90 },
  { title: '信任级', slotName: 'trust', width: 110 },
  { title: '操作', slotName: 'actions', width: 80 }
]
</script>

<style scoped>
.topology-list-tabs {
  min-height: 0;
}

:deep(.arco-table-tr) {
  cursor: pointer;
}
.service-identity-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

.service-identity-actions-tip {
  color: var(--color-text-3);
  font-size: 12px;
}
</style>
