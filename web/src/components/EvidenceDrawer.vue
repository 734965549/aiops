<template>
  <a-drawer
    v-model:visible="visible"
    width="640px"
    :title="`证据详情 ${evidenceId || ''}`"
    :footer="false"
    unmount-on-close
  >
    <a-spin
      :loading="loading"
      style="width: 100%"
    >
      <a-alert
        v-if="error"
        type="error"
        class="evidence-alert"
      >
        {{ error }}
      </a-alert>
      <template v-else-if="detail">
        <a-alert
          v-if="detail.status !== 'ok'"
          type="warning"
          class="evidence-alert"
        >
          证据状态为 {{ detail.status }}：{{ detail.reason || '无说明' }}。非 ok 证据不能支撑事实或推断。
        </a-alert>
        <a-alert
          v-if="detail.payload_purged_at"
          type="warning"
          class="evidence-alert"
        >
          快照 payload 已按留存策略清理（{{ purgeReasonLabel(detail.payload_purge_reason) }}，{{ formatTs(detail.payload_purged_at) }}）；哈希、查询、窗口与状态元数据仍可用于审计回放。
        </a-alert>
        <a-alert
          v-if="detail.truncated"
          type="info"
          class="evidence-alert"
        >
          快照经过截断/降采样<template v-if="detail.original_count">，原始数据点 {{ detail.original_count }}</template>；样本不代表全集。
        </a-alert>

        <section class="evidence-section">
          <h4>来源与状态</h4>
          <a-descriptions
            :column="1"
            size="small"
            bordered
          >
            <a-descriptions-item label="证据 ID">
              <span class="mono">{{ detail.evidence_id }}</span>
            </a-descriptions-item>
            <a-descriptions-item label="类型">
              {{ evidenceTypeLabel(detail.evidence_type || detail.query_type) }}
              <span class="muted">（{{ detail.evidence_type || detail.query_type }}）</span>
            </a-descriptions-item>
            <a-descriptions-item label="来源 Provider">
              {{ detail.provider || '-' }}
            </a-descriptions-item>
            <a-descriptions-item label="采集器">
              {{ detail.collector || '-' }}
            </a-descriptions-item>
            <a-descriptions-item label="状态">
              <a-tag :color="detail.status === 'ok' ? 'green' : 'orange'">
                {{ detail.status }}
              </a-tag>
              <span
                v-if="detail.reason"
                class="muted"
              >{{ detail.reason }}</span>
            </a-descriptions-item>
            <a-descriptions-item
              v-if="detail.trace_id"
              label="Trace ID"
            >
              <span class="mono">{{ detail.trace_id }}</span>
            </a-descriptions-item>
          </a-descriptions>
        </section>

        <section class="evidence-section">
          <h4>资源与时间</h4>
          <a-descriptions
            :column="1"
            size="small"
            bordered
          >
            <a-descriptions-item label="集成账号">
              <span class="mono">{{ detail.account_id || '-' }}</span>
            </a-descriptions-item>
            <a-descriptions-item label="平台资源">
              <span class="mono">{{ detail.resource_id || '未关联' }}</span>
            </a-descriptions-item>
            <a-descriptions-item label="云资源">
              <span class="mono">{{ detail.cloud_resource_id || '未关联' }}</span>
            </a-descriptions-item>
            <a-descriptions-item label="采集时间">
              {{ formatTs(detail.collected_at) }}
            </a-descriptions-item>
            <a-descriptions-item label="业务窗口">
              {{ formatTs(detail.window_start) }} ~ {{ formatTs(detail.window_end) }}
            </a-descriptions-item>
          </a-descriptions>
        </section>

        <section
          v-if="hasQueryParams"
          class="evidence-section"
        >
          <h4>脱敏查询条件</h4>
          <pre class="json-block">{{ prettyJSON(detail.query_params) }}</pre>
        </section>

        <section
          v-if="charts.length"
          class="evidence-section"
        >
          <h4>趋势曲线（快照重放）</h4>
          <div
            v-for="(chart, index) in charts"
            :key="`${chart.name}-${index}`"
            class="chart-card"
          >
            <div class="chart-head">
              <strong>{{ chart.name }}</strong>
              <span
                v-if="chart.unit"
                class="muted"
              >单位 {{ chart.unit }}</span>
            </div>
            <EvidenceMetricChart :series="chart" />
          </div>
        </section>

        <section class="evidence-section">
          <h4>证据快照 payload</h4>
          <a-empty
            v-if="detail.payload == null"
            :description="detail.payload_purged_at ? '快照 payload 已按留存策略清理，审计元数据仍保留' : '该证据仅保存摘要，无快照 payload（P0-1 之前的历史证据或采集失败）'"
          />
          <pre
            v-else
            class="json-block payload"
          >{{ prettyJSON(detail.payload) }}</pre>
        </section>

        <section class="evidence-section">
          <h4>完整性校验</h4>
          <a-descriptions
            :column="1"
            size="small"
            bordered
          >
            <a-descriptions-item label="payload 哈希">
              <span class="mono hash">{{ detail.payload_hash || '-' }}</span>
              <a-button
                v-if="detail.payload_hash"
                size="mini"
                type="text"
                @click="copyHash"
              >
                复制
              </a-button>
            </a-descriptions-item>
            <a-descriptions-item label="结构版本">
              {{ detail.schema_version || '-' }}
            </a-descriptions-item>
            <a-descriptions-item label="截断状态">
              {{ detail.truncated ? '已截断' : '完整' }}
              <template v-if="detail.original_count != null">
                （原始 {{ detail.original_count }} 点）
              </template>
            </a-descriptions-item>
            <a-descriptions-item
              v-if="detail.payload_purged_at"
              label="留存清理"
            >
              {{ purgeReasonLabel(detail.payload_purge_reason) }} · {{ formatTs(detail.payload_purged_at) }}
            </a-descriptions-item>
          </a-descriptions>
        </section>
      </template>
      <a-empty
        v-else-if="!loading"
        description="未选择证据"
      />
    </a-spin>
  </a-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { getEvidence, type EvidenceDetail } from '@/api/observability'
import { getApiError } from '@/api/request'
import EvidenceMetricChart from '@/components/EvidenceMetricChart.vue'
import { extractEvidenceCharts } from '@/components/evidenceChart'

const visible = defineModel<boolean>('visible', { default: false })
const evidenceId = defineModel<string>('evidenceId', { default: '' })

const detail = ref<EvidenceDetail | null>(null)
const loading = ref(false)
const error = ref('')

const hasQueryParams = computed(
  () => detail.value?.query_params != null && Object.keys(detail.value.query_params).length > 0
)

// payload 快照中的指标曲线（metrics[].points / series[].points）；无曲线时整段省略。
const charts = computed(() => extractEvidenceCharts(detail.value?.payload))

watch(
  () => [visible.value, evidenceId.value] as const,
  ([isVisible, id]) => {
    if (!isVisible || !id) return
    void load(id)
  }
)

async function load(id: string) {
  loading.value = true
  error.value = ''
  detail.value = null
  try {
    detail.value = await getEvidence(id)
  } catch (err) {
    error.value = friendlyError(err)
  } finally {
    loading.value = false
  }
}

// 403 语义与 404 必须区分：无权限不暗示证据不存在，不存在不暗示无权限。
function friendlyError(err: unknown): string {
  const apiErr = getApiError(err)
  if (!apiErr) return '证据加载失败，请稍后重试'
  if (apiErr.status === 403) return '无权限查看该证据：需要 observability 读权限且数据范围覆盖证据所属账号'
  if (apiErr.status === 404) return '证据不存在或已被清理'
  return apiErr.message || '证据加载失败，请稍后重试'
}

function formatTs(ts?: number): string {
  if (!ts) return '-'
  return new Date(ts * 1000).toLocaleString()
}

function prettyJSON(value: unknown): string {
  if (value == null) return ''
  try {
    return JSON.stringify(value, null, 2)
  } catch {
    return String(value)
  }
}

function purgeReasonLabel(reason?: string): string {
  if (reason === 'retention_expired') return '超过保留期'
  if (reason === 'storage_budget') return '超出容量预算'
  return reason || '留存治理'
}

function evidenceTypeLabel(type: string): string {
  const labels: Record<string, string> = {
    metrics: '指标',
    logs: '日志',
    traces: '链路',
    topology: '拓扑',
    alert: '告警快照',
    rule: '告警规则',
    resource: '资源',
    postgres_activity: 'PostgreSQL 会话现场',
    postgres_lock: 'PostgreSQL 锁阻塞关系',
    postgres_top_sql: 'PostgreSQL Top SQL',
    postgres_wait_events: 'PostgreSQL 等待事件',
    postgres_db_log: 'PostgreSQL 慢日志/错误日志',
    workload_resolution: '连接来源工作负载解析',
    application_log: '应用日志',
    trace: '调用链',
    k8s_workload_events: 'K8s 工作负载事件与 rollout',
    postgres_held_locks: 'PostgreSQL 持锁与 xid 现场',
    alert_snapshot: '告警快照',
    cmdb_topology: 'CMDB 资源关系拓扑',
  }
  return labels[type] ?? type
}

async function copyHash() {
  if (!detail.value?.payload_hash) return
  try {
    await navigator.clipboard.writeText(detail.value.payload_hash)
  } catch {
    // 剪贴板不可用时静默失败，哈希本身可见可手动复制。
  }
}
</script>

<style scoped>
.evidence-alert {
  margin-bottom: 12px;
}

.evidence-section {
  margin-bottom: 18px;
}

.evidence-section h4 {
  margin: 0 0 8px;
  font-size: 13px;
  color: var(--color-text-2);
}

.mono {
  font-family: var(--font-family-mono, monospace);
  font-size: 12px;
  user-select: all;
}

.hash {
  word-break: break-all;
}

.muted {
  color: var(--color-text-3);
  font-size: 12px;
  margin-left: 6px;
}

.json-block {
  margin: 0;
  padding: 10px 12px;
  background: var(--color-fill-2);
  border-radius: 4px;
  font-size: 12px;
  line-height: 1.6;
  max-height: 240px;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-all;
}

.json-block.payload {
  max-height: 420px;
}

.chart-card {
  margin-bottom: 10px;
  padding: 8px 10px;
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
}

.chart-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 4px;
  font-size: 12px;
  color: var(--color-text-2);
}
</style>
