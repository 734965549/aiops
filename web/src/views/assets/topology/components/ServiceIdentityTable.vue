<template>
  <a-table
    :columns="columns"
    :data="identities"
    :loading="loading"
    row-key="identity_id"
    :pagination="false"
    size="small"
  >
    <template #identity="{ record }">
      <div class="identity-cell">
        <strong>{{ record.identity_name }}</strong>
        <span>{{ record.identity_id }}</span>
      </div>
    </template>
    <template #databases="{ record }">
      {{ targetNames(record) }}
    </template>
    <template #subnets="{ record }">
      <template v-if="record.client_subnets && record.client_subnets.length">
        <a-tag v-for="subnet in record.client_subnets.slice(0, 3)" :key="subnet" size="small">{{ subnet }}</a-tag>
        <a-tag v-if="record.client_subnets.length > 3" size="small">+{{ record.client_subnets.length - 3 }}</a-tag>
      </template>
      <span v-else>-</span>
    </template>
    <template #verification="{ record }">
      <a-tag v-if="record.last_verification && record.last_verification.matched" color="green" size="small">
        已验证·{{ verificationSourceText(record.last_verification.source) }}
      </a-tag>
      <a-tag v-else-if="record.last_verification" color="orange" size="small">未验证</a-tag>
      <span v-else>-</span>
    </template>
    <template #evidence="{ record }">
      <a-link
        v-if="latestEvidence(record)"
        @click="openEvidence(record)"
      >{{ evidenceSummary(record) }}</a-link>
      <span v-else>-</span>
    </template>
    <template #lastSeen="{ record }">
      {{ formatTopologyTime(record.last_seen_at) }}
    </template>
    <template #status="{ record }">
      <a-tag :color="statusColor(record.status)">{{ statusLabel(record.status) }}</a-tag>
    </template>
    <template #actions="{ record }">
      <a-space v-if="record.status !== 'registered'">
        <a-button
          type="text"
          size="mini"
          status="success"
          :loading="actionId === record.identity_id"
          @click.stop="emit('register', record)"
        >登记</a-button>
        <a-button
          type="text"
          size="mini"
          :loading="actionId === record.identity_id"
          @click.stop="emit('verify', record)"
        >验证</a-button>
        <a-button
          v-if="record.status === 'proposed'"
          type="text"
          size="mini"
          :loading="actionId === record.identity_id"
          @click.stop="emit('auto-evaluate', record)"
        >AI判定</a-button>
        <a-button
          v-if="record.status === 'proposed'"
          type="text"
          size="mini"
          status="danger"
          :loading="actionId === record.identity_id"
          @click.stop="emit('ignore', record)"
        >忽略</a-button>
      </a-space>
      <a-space v-else>
        <span class="processed-text">
          {{ record.registered_application_name || record.registered_application_id }} / {{ record.registered_resource_name || record.registered_resource_id }}
        </span>
        <a-button
          type="text"
          size="mini"
          :loading="actionId === record.identity_id"
          @click.stop="emit('verify', record)"
        >验证</a-button>
      </a-space>
    </template>
  </a-table>
  <EvidenceDrawer
    v-model:visible="evidenceDrawerVisible"
    v-model:evidence-id="evidenceDrawerId"
  />
</template>

<script setup lang="ts">
import { ref } from 'vue'
import EvidenceDrawer from '@/components/EvidenceDrawer.vue'
import type { AssetServiceIdentityCandidate, ServiceIdentityStatus } from '@/api/asset-topology'
import { formatTopologyTime } from '../composables/topologyPresentation'

defineProps<{
  identities: AssetServiceIdentityCandidate[]
  loading: boolean
  actionId: string
}>()

const emit = defineEmits<{
  register: [identity: AssetServiceIdentityCandidate]
  ignore: [identity: AssetServiceIdentityCandidate]
  'auto-evaluate': [identity: AssetServiceIdentityCandidate]
  verify: [identity: AssetServiceIdentityCandidate]
}>()

const evidenceDrawerVisible = ref(false)
const evidenceDrawerId = ref('')

const columns = [
  { title: '身份名称', slotName: 'identity', ellipsis: true },
  { title: '访问的数据库', slotName: 'databases', ellipsis: true },
  { title: '来源网段', slotName: 'subnets', width: 170 },
  { title: '验证', slotName: 'verification', width: 130 },
  { title: '观测次数', dataIndex: 'observation_count', width: 86 },
  { title: '最近证据', slotName: 'evidence', ellipsis: true },
  { title: '最近观测', slotName: 'lastSeen', width: 150 },
  { title: '状态', slotName: 'status', width: 90 },
  { title: '操作', slotName: 'actions', width: 230 }
]

function targetNames(record: AssetServiceIdentityCandidate) {
  const names = [...new Set(record.evidence_refs.map((ref) => ref.target_resource_name || ref.target_resource_id).filter(Boolean))]
  return names.length ? names.join('、') : '-'
}

function latestEvidence(record: AssetServiceIdentityCandidate) {
  return record.evidence_refs[record.evidence_refs.length - 1]
}

function evidenceSummary(record: AssetServiceIdentityCandidate) {
  const latest = latestEvidence(record)
  if (!latest) return '-'
  const databases = latest.database_names.length ? latest.database_names.join('/') : '-'
  return `${databases} · ${latest.session_count} 会话`
}

function openEvidence(record: AssetServiceIdentityCandidate) {
  const latest = latestEvidence(record)
  if (!latest?.evidence_id) return
  evidenceDrawerId.value = latest.evidence_id
  evidenceDrawerVisible.value = true
}

function statusLabel(value: ServiceIdentityStatus) {
  return { proposed: '待登记', registered: '已登记', ignored: '已忽略' }[value] || value
}

function statusColor(value: ServiceIdentityStatus) {
  return { proposed: 'orange', registered: 'green', ignored: 'gray' }[value] || 'gray'
}

function verificationSourceText(source: string) {
  return {
    signoz_service_name: 'SigNoz',
    cmdb_cloud_resource: '云资源',
    signoz_service_inventory: 'SigNoz清单',
    composite: '组合证据'
  }[source] || source
}
</script>

<style scoped>
.identity-cell {
  display: flex;
  flex-direction: column;
  line-height: 1.35;
}

.identity-cell span,
.processed-text {
  color: var(--color-text-3);
  font-size: 12px;
}
</style>
