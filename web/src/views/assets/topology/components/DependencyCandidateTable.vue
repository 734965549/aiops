<template>
    <a-table
      :columns="columns"
      :data="candidates"
      :loading="loading"
      row-key="candidate_id"
      :pagination="false"
      size="small"
    >
      <template #source="{ record }">
        <div class="endpoint-cell">
          <strong>{{ record.source_resource_name }}</strong>
          <span>{{ record.source_application_name || record.source_application_id || '-' }}</span>
        </div>
      </template>
      <template #target="{ record }">
        <div class="endpoint-cell">
          <strong>{{ record.target_resource_name }}</strong>
          <span>{{ record.target_application_name || record.target_application_id || '-' }}</span>
        </div>
      </template>
      <template #confidence="{ record }">
        <a-tag :color="confidenceColor(record.confidence)">{{ confidenceLabel(record.confidence) }}</a-tag>
      </template>
      <template #status="{ record }">
        <a-tag :color="statusColor(record.status)">{{ statusLabel(record.status) }}</a-tag>
      </template>
      <template #lastSeen="{ record }">
        {{ formatTopologyTime(record.last_seen_at) }}
      </template>
      <template #evidence="{ record }">
        <a-tooltip :content="evidenceTooltip(record)">
          <a-link
            class="evidence-summary"
            @click="openEvidence(record)"
          >{{ evidenceSummary(record) }}</a-link>
        </a-tooltip>
      </template>
      <template #actions="{ record }">
        <a-space v-if="record.status === 'proposed'">
          <a-popconfirm
            content="确认后创建手工 depends_on 关系，是否继续？"
            @ok="emit('confirm', record.candidate_id)"
          >
            <a-button
              type="text"
              size="mini"
              status="success"
              :loading="actionId === record.candidate_id"
              @click.stop
            >确认</a-button>
          </a-popconfirm>
          <a-popconfirm
            content="拒绝后仍保留审计和后续观测，但不会生成拓扑关系。是否拒绝？"
            @ok="emit('reject', record.candidate_id)"
          >
            <a-button
              type="text"
              size="mini"
              status="danger"
              :loading="actionId === record.candidate_id"
              @click.stop
            >拒绝</a-button>
          </a-popconfirm>
        </a-space>
        <span v-else class="processed-text">{{ processedText(record) }}</span>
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
import type { AssetDependencyCandidate, DependencyCandidateConfidence, DependencyCandidateStatus } from '@/api/asset-topology'
import { formatTopologyTime } from '../composables/topologyPresentation'

defineProps<{
  candidates: AssetDependencyCandidate[]
  loading: boolean
  actionId: string
}>()

const evidenceDrawerVisible = ref(false)
const evidenceDrawerId = ref('')

function openEvidence(record: AssetDependencyCandidate) {
  const latest = latestEvidence(record)
  if (!latest?.evidence_id) return
  evidenceDrawerId.value = latest.evidence_id
  evidenceDrawerVisible.value = true
}

const emit = defineEmits<{
  confirm: [candidateId: string]
  reject: [candidateId: string]
}>()

const columns = [
  { title: '业务服务资源', slotName: 'source', ellipsis: true },
  { title: '目标数据库', slotName: 'target', ellipsis: true },
  { title: '置信度', slotName: 'confidence', width: 92 },
  { title: '观测', dataIndex: 'observation_count', width: 72 },
  { title: '最近证据', slotName: 'evidence', ellipsis: true },
  { title: '最近观测', slotName: 'lastSeen', width: 150 },
  { title: '状态', slotName: 'status', width: 92 },
  { title: '操作', slotName: 'actions', width: 120 }
]

function latestEvidence(record: AssetDependencyCandidate) {
  return record.evidence_refs[record.evidence_refs.length - 1]
}

function evidenceSummary(record: AssetDependencyCandidate) {
  const latest = latestEvidence(record)
  if (!latest) return '无证据摘要'
  const databases = latest.database_names.length ? latest.database_names.join('/') : '-'
  return `${latest.application_name} · ${databases} · ${latest.session_count} 会话`
}

function evidenceTooltip(record: AssetDependencyCandidate) {
  const latest = latestEvidence(record)
  if (!latest) return '无证据摘要'
  return `证据 ${latest.evidence_id}，观测时间 ${formatTopologyTime(latest.observed_at)}；完整证据请在证据详情中按 evidence_id 查询`
}

function confidenceLabel(value: DependencyCandidateConfidence) {
  return { high: '高', medium: '中', low: '低' }[value] || value
}

function confidenceColor(value: DependencyCandidateConfidence) {
  return { high: 'green', medium: 'orange', low: 'gray' }[value] || 'gray'
}

function statusLabel(value: DependencyCandidateStatus) {
  return { proposed: '待确认', confirmed: '已确认', rejected: '已拒绝', expired: '已过期' }[value] || value
}

function statusColor(value: DependencyCandidateStatus) {
  return { proposed: 'orange', confirmed: 'green', rejected: 'red', expired: 'gray' }[value] || 'gray'
}

function processedText(record: AssetDependencyCandidate) {
  if (record.status === 'confirmed') return record.confirmed_by ? `由 ${record.confirmed_by} 确认` : '已确认'
  if (record.status === 'rejected') return record.reject_reason || '已拒绝'
  return '-'
}
</script>

<style scoped>
.endpoint-cell {
  display: flex;
  flex-direction: column;
  line-height: 1.35;
}

.endpoint-cell span,
.processed-text {
  color: var(--color-text-3);
  font-size: 12px;
}

.evidence-summary {
  color: var(--color-text-2);
  cursor: help;
}
</style>
