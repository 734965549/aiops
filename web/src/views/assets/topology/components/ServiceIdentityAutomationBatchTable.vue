<template>
  <div class="automation-batches">
    <a-alert type="info" class="automation-tip">
      AI 自动判定批次只记录结构化证据、双模型结论和回滚元数据；已有人工关系或额外资源的自动产物会拒绝一键回滚。
    </a-alert>
    <a-table
      :columns="columns"
      :data="batches"
      row-key="batch_id"
      :pagination="false"
      size="small"
    >
      <template #identity="{ record }">
        <div class="batch-identity">
          <strong>{{ record.identity_name }}</strong>
          <span>{{ record.batch_id }}</span>
        </div>
      </template>
      <template #status="{ record }">
        <a-tag :color="statusColor(record.status)">{{ statusLabel(record.status) }}</a-tag>
      </template>
      <template #decision="{ record }">
        {{ decisionSummary(record) }}
      </template>
      <template #artifact="{ record }">
        <span v-if="record.application_id">{{ record.application_id }} / {{ record.resource_id }}</span>
        <span v-else>-</span>
      </template>
      <template #createdAt="{ record }">
        {{ formatTopologyTime(record.created_at) }}
      </template>
      <template #actions="{ record }">
        <a-popconfirm
          v-if="record.status === 'auto_registered'"
          content="确定回滚这次 AI 自动登记？会删除自动创建的应用、资源和未确认依赖候选。"
          type="warning"
          @ok="emit('rollback', record)"
        >
          <a-button
            type="text"
            size="mini"
            status="danger"
            :loading="actionId === record.batch_id"
          >回滚</a-button>
        </a-popconfirm>
        <span v-else class="muted">-</span>
      </template>
    </a-table>
  </div>
</template>

<script setup lang="ts">
import type { AssetServiceIdentityAutomationBatch, ServiceIdentityAutomationStatus } from '@/api/asset-topology'
import { formatTopologyTime } from '../composables/topologyPresentation'

defineProps<{
  batches: AssetServiceIdentityAutomationBatch[]
  actionId: string
}>()

const emit = defineEmits<{
  rollback: [batch: AssetServiceIdentityAutomationBatch]
}>()

const columns = [
  { title: '身份/批次', slotName: 'identity', ellipsis: true },
  { title: '状态', slotName: 'status', width: 110 },
  { title: 'AI 判定', slotName: 'decision', ellipsis: true },
  { title: '自动产物', slotName: 'artifact', ellipsis: true },
  { title: '创建时间', slotName: 'createdAt', width: 150 },
  { title: '操作', slotName: 'actions', width: 90 }
]

function statusLabel(value: ServiceIdentityAutomationStatus) {
  return {
    manual_required: '人工处理', rejected: '已拒绝', register_failed: '登记失败',
    auto_registered: '自动登记', rolled_back: '已回滚', rollback_failed: '回滚失败'
  }[value] || value
}

function statusColor(value: ServiceIdentityAutomationStatus) {
  return {
    manual_required: 'orange', rejected: 'red', register_failed: 'red',
    auto_registered: 'green', rolled_back: 'gray', rollback_failed: 'red'
  }[value] || 'gray'
}

function decisionSummary(batch: AssetServiceIdentityAutomationBatch) {
  const payload = batch.decision_payload as { judgments?: Array<{ decision?: string; confidence?: number }>; validation_failures?: string[] }
  const judgments = Array.isArray(payload.judgments) ? payload.judgments : []
  if (!judgments.length) return '模型不可用或证据不足'
  const summary = judgments.map((item) => `${item.decision || 'uncertain'} ${Math.round((item.confidence || 0) * 100)}%`).join(' / ')
  const failures = Array.isArray(payload.validation_failures) && payload.validation_failures.length ? `；${payload.validation_failures.length} 个校验失败` : ''
  return summary + failures
}
</script>

<style scoped>
.automation-batches {
  margin-top: 18px;
}

.automation-tip {
  margin-bottom: 10px;
}

.batch-identity {
  display: flex;
  flex-direction: column;
  line-height: 1.35;
}

.batch-identity span,
.muted {
  color: var(--color-text-3);
  font-size: 12px;
}
</style>
