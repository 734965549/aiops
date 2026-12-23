<template>
  <div class="evidence-gaps-page">
    <div class="page-header">
      <div>
        <h2>证据缺口治理</h2>
        <p class="page-desc">诊断证据覆盖度的跨告警聚合与周期探测（闭环 C）；整改动作只生成说明，变更类动作须走 Execution 人工确认</p>
      </div>
      <a-space>
        <a-select v-model="windowHours" style="width: 150px" @change="load">
          <a-option :value="24">近 24 小时</a-option>
          <a-option :value="72">近 3 天</a-option>
          <a-option :value="168">近 7 天</a-option>
          <a-option :value="720">近 30 天</a-option>
        </a-select>
        <a-button :loading="narrativeLoading" @click="generateNarrative">AI 整改叙述</a-button>
        <a-button :loading="loading" @click="load">刷新</a-button>
      </a-space>
    </div>

    <a-alert v-if="summary?.truncated" type="warning" style="margin-bottom: 12px">
      窗口内分析输出超过扫描上限，本视图基于最近 {{ summary.scanned_rows }} 行聚合（truncated=true）；需要完整口径请缩小时间窗。
    </a-alert>

    <a-card v-if="narrativeRequested" class="narrative-card" :bordered="false" style="margin-bottom: 12px">
      <template #title>
        <span>AI 整改叙述</span>
        <span class="narrative-disclaimer">建议性增强内容，非事实证据；事实层以确定性整改映射为准</span>
      </template>
      <a-spin v-if="narrativeLoading" :size="24" style="display: block; text-align: center; padding: 16px 0" />
      <a-alert v-else-if="narrative?.degraded" type="warning" :closable="false">
        AI 叙述暂不可用：{{ narrativeReasonLabel(narrative?.reason) }}。下方确定性整改清单不受影响。
      </a-alert>
      <template v-else-if="narrative">
        <a-empty v-if="narrativeItems.length === 0 && !narrative.overview" description="窗口内无证据缺口，无对象可叙述" />
        <template v-else>
          <p v-if="narrative.overview" class="narrative-overview">{{ narrative.overview }}</p>
          <div v-for="item in narrativeItems" :key="item.gap_code" class="narrative-item">
            <div class="narrative-item-head">
              <a-tag :color="narrativePriorityColor(item.priority)" size="small">{{ narrativePriorityLabel(item.priority) }}</a-tag>
              <span class="narrative-gap-code">{{ item.gap_code }}</span>
            </div>
            <div class="narrative-text">{{ item.narrative }}</div>
            <div class="narrative-facts">事实依据：{{ item.fact_basis }}</div>
          </div>
          <div class="narrative-meta">生成于 {{ formatTime(narrative.generated_at) }}（窗口 {{ narrative.window_hours }}h，每次点击实时生成、不缓存）</div>
        </template>
      </template>
      <a-alert v-else type="error" :closable="false">叙述请求失败，请重试；下方确定性整改清单不受影响。</a-alert>
    </a-card>

    <a-empty v-if="!loading && items.length === 0" description="窗口内无证据缺口记录——覆盖度全部满足或尚无诊断输出" />
    <a-table v-else :data="items" :loading="loading" :pagination="false" row-key="gap_code">
      <template #columns>
        <a-table-column title="缺口码" :width="260">
          <template #cell="{ record }">
            <div class="gap-title">{{ gapLabel(record.gap_code) }}</div>
            <div class="gap-code">{{ record.gap_code }}</div>
            <div class="gap-evidence">{{ (record.evidence_items || []).join(', ') || '—' }}</div>
            <div v-if="gapSourceLabel(record)" class="gap-source">来源：{{ gapSourceLabel(record) }}</div>
          </template>
        </a-table-column>
        <a-table-column title="优先级" :width="80">
          <template #cell="{ record }">
            <a-tag :color="priorityColor(record.remediation?.priority)">{{ record.remediation?.priority || '-' }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column title="影响告警" :width="90">
          <template #cell="{ record }">
            <span class="num">{{ record.alert_count }}</span>
          </template>
        </a-table-column>
        <a-table-column title="出现次数" :width="90">
          <template #cell="{ record }">
            <span class="num">{{ record.occurrence_count }}</span>
          </template>
        </a-table-column>
        <a-table-column title="周期探测" :width="170">
          <template #cell="{ record }">
            <template v-if="record.probe">
              <a-tag v-if="record.probe.targets_gap > 0" color="red" size="small">{{ record.probe.targets_gap }} 目标缺口</a-tag>
              <a-tag v-if="record.probe.targets_error > 0" color="orange" size="small">{{ record.probe.targets_error }} 探测失败</a-tag>
              <a-tag v-if="record.probe.targets_unknown > 0" color="gray" size="small">{{ record.probe.targets_unknown }} 未知</a-tag>
              <span v-if="!record.probe.targets_gap && !record.probe.targets_error && !record.probe.targets_unknown" class="probe-ok">
                {{ record.probe.targets_total }} 目标无缺口
              </span>
              <div class="probe-time">最近探测 {{ formatTime(record.probe.latest_probed_at) }}</div>
            </template>
            <span v-else class="uncategorized">未探测</span>
          </template>
        </a-table-column>
        <a-table-column title="整改动作" :width="360">
          <template #cell="{ record }">
            <div class="remediation">{{ record.remediation?.action || '—' }}</div>
            <div class="remediation-meta">
              责任方 {{ ownerLabel(record.remediation?.owner) }}
              <a-tag v-if="record.remediation?.requires_execution" size="small" color="purple" style="margin-left: 6px">须走 Execution 确认</a-tag>
            </div>
          </template>
        </a-table-column>
        <a-table-column title="最近出现" :width="160">
          <template #cell="{ record }">{{ record.latest_occurrence ? formatTime(record.latest_occurrence) : '—' }}</template>
        </a-table-column>
        <a-table-column title="操作" :width="170">
          <template #cell="{ record }">
            <a-space :size="6">
              <a-button size="mini" @click="openDetails(record)">明细</a-button>
              <a-button v-if="canConvertToExecution(record)" size="mini" type="outline" status="warning" @click="openConvertModal(record)">
                转执行
              </a-button>
            </a-space>
          </template>
        </a-table-column>
      </template>
    </a-table>

    <a-drawer v-model:visible="detailVisible" :width="860" :title="`缺口明细：${activeGapCode}`" unmount-on-close>
      <div v-if="detailProbeTargets.length > 0" class="detail-section">
        <div class="detail-section-title">周期探测目标（{{ detailProbeTargets.length }}）</div>
        <a-table :data="detailProbeTargets" :loading="detailLoading" :pagination="false" row-key="target_key" size="small">
          <template #columns>
            <a-table-column title="目标" :width="300">
              <template #cell="{ record }">
                <div class="probe-target-name">{{ record.display_name || record.target_key }}</div>
                <div v-if="probeTargetMeta(record)" class="probe-target-meta">{{ probeTargetMeta(record) }}</div>
              </template>
            </a-table-column>
            <a-table-column title="探测类型" data-index="probe_type" :width="140" />
            <a-table-column title="状态" :width="100">
              <template #cell="{ record }">
                <a-tag :color="probeStatusColor(record.status)" size="small">{{ probeStatusLabel(record.status) }}</a-tag>
              </template>
            </a-table-column>
            <a-table-column title="详情" :width="220">
              <template #cell="{ record }">
                <span class="reason">{{ formatProbeDetail(record.detail) }}</span>
              </template>
            </a-table-column>
            <a-table-column title="最近探测" :width="160">
              <template #cell="{ record }">{{ formatTime(record.probed_at) }}</template>
            </a-table-column>
          </template>
        </a-table>
      </div>
      <div v-if="detailItems.length > 0 || detailTotal > 0 || detailProbeTargets.length === 0" class="detail-section">
        <div v-if="detailProbeTargets.length > 0" class="detail-section-title">诊断覆盖度明细</div>
        <a-table
          :data="detailItems"
          :loading="detailLoading"
          :pagination="{ total: detailTotal, current: detailPage, pageSize: detailPageSize, showTotal: true }"
          @page-change="onDetailPageChange"
        >
          <template #columns>
            <a-table-column title="告警" :width="200">
              <template #cell="{ record }">
                <a-link @click="goAlert(record.alert_id)">{{ record.alert_id }}</a-link>
              </template>
            </a-table-column>
            <a-table-column title="运行类型" data-index="run_type" :width="110" />
            <a-table-column title="覆盖项" data-index="evidence" :width="180" />
            <a-table-column title="状态" data-index="item_status" :width="100" />
            <a-table-column title="原因" :width="260">
              <template #cell="{ record }">
                <span class="reason">{{ record.reason || '—' }}</span>
              </template>
            </a-table-column>
            <a-table-column title="时间" :width="170">
              <template #cell="{ record }">{{ formatTime(record.occurred_at) }}</template>
            </a-table-column>
          </template>
        </a-table>
      </div>
    </a-drawer>

    <a-modal v-model:visible="convertVisible" :title="convertCopy?.title || '一键转执行'" :width="560" :ok-loading="convertSubmitting" ok-text="创建整改任务" unmount-on-close @ok="submitConvert" @cancel="convertVisible = false">
      <template v-if="convertCopy">
        <a-alert type="warning" :closable="false" style="margin-bottom: 12px">{{ convertCopy.boundary }}</a-alert>
        <div class="convert-field"><span class="convert-label">整改动作</span>{{ convertCopy.action }}</div>
        <div class="convert-field"><span class="convert-label">目标</span>{{ convertCopy.targetsLine }}</div>
        <div class="convert-field"><span class="convert-label">执行方式</span>创建待确认 Execution 任务（模拟模式 · 风险 medium 起步，须人工确认）</div>
      </template>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Message } from '@arco-design/web-vue'
import {
  getEvidenceGapSummary,
  getEvidenceGapDetails,
  createRemediationExecution,
  type EvidenceGapSummary,
  type EvidenceGapSummaryItem,
  type EvidenceGapOccurrence,
  type EvidenceGapProbeTarget,
} from '@/api/ai-evidence-gaps'
import { canConvertToExecution, targetKeysForConversion, remediationConfirmCopy, type RemediationConfirmCopy } from './composables/remediationExecution'
import {
  useGapNarrative,
  sortedNarrativeItems,
  narrativeReasonLabel,
  narrativePriorityColor,
  narrativePriorityLabel,
} from './composables/useGapNarrative'

const router = useRouter()
const loading = ref(false)
const windowHours = ref(168)
const summary = ref<EvidenceGapSummary | null>(null)
const items = ref<EvidenceGapSummaryItem[]>([])

const detailVisible = ref(false)
const detailLoading = ref(false)
const activeGapCode = ref('')
const detailItems = ref<EvidenceGapOccurrence[]>([])
const detailProbeTargets = ref<EvidenceGapProbeTarget[]>([])
const detailTotal = ref(0)
const detailPage = ref(1)
const detailPageSize = 50

// 批次 G5：叙述卡片——仅在用户点击时生成，不落库不缓存。
const { narrative, loading: narrativeLoading, requested: narrativeRequested, generate } = useGapNarrative()
const narrativeItems = computed(() => sortedNarrativeItems(narrative.value?.items || []))

function generateNarrative() {
  generate(windowHours.value)
}

function priorityColor(priority?: string) {
  if (priority === 'p1') return 'red'
  if (priority === 'p2') return 'orange'
  return 'gray'
}

function ownerLabel(owner?: string) {
  const labels: Record<string, string> = {
    dba: 'DBA',
    cloud_ops: '云运维',
    platform_ops: '平台运维',
    app_team: '应用团队',
  }
  return (owner && labels[owner]) || owner || '—'
}

const gapLabels: Record<string, string> = {
  rds_log_disconnections_off: 'RDS 未开启会话断开日志',
  signoz_k8s_attributes_missing: 'SigNoz 缺少 K8s 工作负载属性',
  call_chain_trace_unavailable: '调用链 Trace 证据缺失',
  collector_failed: '证据采集失败',
  workload_resolution_unavailable: '工作负载解析不可用',
  evidence_not_collected: '证据未采集',
  lock_edge_missing: '数据库锁关系缺失',
  lts_not_configured: 'LTS 日志未配置',
  sync_mode_ces_no_private_ip: 'CES 模式缺少私网 IP',
  cce_rbac_denied: 'CCE 集群只读 RBAC 被拒绝',
  db_direct_credential_missing: '数据库直连凭据未登记',
  cicd_not_configured: 'CI/CD 变更源未配置',
  service_without_otel: '服务未接入 OTel',
  db_account_shared: '数据库账号共用',
  error_log_pid_unparsed: '错误日志缺少 PID',
  session_end_log_absent: '会话结束日志缺失',
  application_log_no_entries: '应用日志无条目',
  no_service_candidates: '无服务候选',
  metric_evidence_unavailable: '指标证据不可用',
  resource_metrics_partial: '伴随资源指标部分缺失',
  resource_metrics_unavailable: '伴随资源指标不可用',
  no_rds_instance: '未关联 RDS 实例',
  alert_context_unavailable: '告警上下文不可用',
  postgres_activity_unavailable: 'RDS 历史会话证据不可用',
  overlay_snat_node_only: 'Overlay SNAT 仅能定位到节点',
  proxy_in_path: '存在代理/中间件',
  pod_inventory_gap: 'Pod IP 清单缺口',
  cce_network_metadata_missing: 'CCE 网络元数据缺失',
  client_ip_unclassified: '客户端 IP 未分类',
  pod_ip_ambiguous: 'Pod IP 归属歧义',
  evidence_truncated: '证据被截断',
  collector_timeout: '采集超时',
}

function gapLabel(code?: string) {
  return (code && gapLabels[code]) || code || '—'
}

function gapSourceLabel(record: EvidenceGapSummaryItem) {
  const sources: string[] = []
  if (record.probe && record.probe.targets_total > 0) sources.push('周期探测')
  if ((record.alert_count || 0) > 0) sources.push('历史诊断分析')
  return sources.join(' + ')
}

function formatTime(value?: string | number) {
  if (!value) return '—'
  const date = typeof value === 'number' ? new Date(value * 1000) : new Date(value)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toLocaleString('zh-CN', { hour12: false })
}

async function load() {
  loading.value = true
  try {
    const res = await getEvidenceGapSummary(windowHours.value)
    summary.value = res
    items.value = res.items || []
  } catch (err) {
    // 403/网络错误由全局拦截器提示；此处保持页面结构不白屏。
    items.value = []
  } finally {
    loading.value = false
  }
}

async function loadDetails() {
  detailLoading.value = true
  try {
    const res = await getEvidenceGapDetails({
      gap_code: activeGapCode.value,
      window_hours: windowHours.value,
      limit: detailPageSize,
      offset: (detailPage.value - 1) * detailPageSize,
    })
    detailItems.value = res.items || []
    detailProbeTargets.value = res.probe_targets || []
    detailTotal.value = res.total || 0
  } catch (err) {
    detailItems.value = []
    detailProbeTargets.value = []
    detailTotal.value = 0
  } finally {
    detailLoading.value = false
  }
}

function probeStatusLabel(status?: string) {
  const labels: Record<string, string> = { ok: '正常', gap: '缺口', error: '探测失败', unknown: '未知' }
  return (status && labels[status]) || status || '—'
}

function probeStatusColor(status?: string) {
  if (status === 'gap') return 'red'
  if (status === 'error') return 'orange'
  if (status === 'unknown') return 'gray'
  return 'green'
}

function probeTargetMeta(record: EvidenceGapProbeTarget) {
  return [record.account_name, record.region, record.resource_id]
    .filter((value): value is string => Boolean(value && value.trim()))
    .join(' · ')
}

function formatProbeDetail(detail?: Record<string, unknown>) {
  if (!detail || typeof detail !== 'object') return '—'
  if (typeof detail.error === 'string' && detail.error) return detail.error
  if (detail.log_disconnections !== undefined) return `log_disconnections=${String(detail.log_disconnections)}`
  if (Array.isArray(detail.missing_names)) return `参数缺席：${detail.missing_names.join(', ')}`
  if (detail.observed !== undefined || detail.bindable !== undefined) {
    return `observed=${String(detail.observed ?? 0)}, bindable=${String(detail.bindable ?? 0)}`
  }
  const text = JSON.stringify(detail)
  return !text || text === '{}' ? '—' : text
}

function openDetails(record: EvidenceGapSummaryItem) {
  activeGapCode.value = record.gap_code
  detailPage.value = 1
  detailVisible.value = true
  loadDetails()
}

// 批次 F5：一键转执行（验收 9.31）——生成待确认整改任务，不自动执行。
const convertVisible = ref(false)
const convertCopy = ref<RemediationConfirmCopy | null>(null)
const convertTarget = ref<EvidenceGapSummaryItem | null>(null)
const convertSubmitting = ref(false)

function openConvertModal(record: EvidenceGapSummaryItem) {
  convertTarget.value = record
  convertCopy.value = remediationConfirmCopy(record)
  convertVisible.value = true
}

async function submitConvert() {
  const record = convertTarget.value
  if (!record || convertSubmitting.value) return
  convertSubmitting.value = true
  try {
    const res = await createRemediationExecution({
      gap_code: record.gap_code,
      target_keys: targetKeysForConversion(record),
    })
    convertVisible.value = false
    Message.success({
      content: `整改任务已创建（${res.status}），须人工确认后跟踪执行`,
      duration: 4000,
    })
    router.push(`/executions?task_id=${encodeURIComponent(res.task_id)}`)
  } catch (err) {
    // 409（已有未终态整改任务）/403 由全局拦截器提示；保持弹窗打开便于重试或取消。
  } finally {
    convertSubmitting.value = false
  }
}

function onDetailPageChange(page: number) {
  detailPage.value = page
  loadDetails()
}

function goAlert(alertId: string) {
  if (!alertId) {
    Message.info('该明细无关联告警')
    return
  }
  router.push(`/alerts?alert_id=${encodeURIComponent(alertId)}`)
}

onMounted(load)
</script>

<style scoped>
.detail-section {
  margin-bottom: 16px;
}
.detail-section-title {
  margin: 0 0 8px;
  font-size: 13px;
  font-weight: 600;
  color: var(--color-text-1);
}
.probe-target-name {
  font-size: 13px;
  font-weight: 500;
  color: var(--color-text-1);
  word-break: break-all;
}
.probe-target-meta {
  margin-top: 2px;
  font-size: 12px;
  color: var(--color-text-3);
  word-break: break-all;
}
.convert-field {
  margin-bottom: 8px;
  font-size: 13px;
  color: var(--color-text-1);
}
.convert-label {
  display: inline-block;
  width: 64px;
  color: var(--color-text-3);
  margin-right: 8px;
}
.evidence-gaps-page {
  padding: 16px 20px;
}
.narrative-disclaimer {
  margin-left: 10px;
  font-size: 12px;
  font-weight: normal;
  color: var(--color-text-3);
}
.narrative-overview {
  margin: 0 0 12px;
  line-height: 1.7;
}
.narrative-item {
  padding: 10px 0;
  border-top: 1px solid var(--color-border-2);
}
.narrative-item-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 4px;
}
.narrative-gap-code {
  font-family: monospace;
  font-size: 13px;
}
.narrative-text {
  line-height: 1.7;
}
.narrative-facts {
  margin-top: 4px;
  font-size: 12px;
  color: var(--color-text-3);
}
.narrative-meta {
  margin-top: 12px;
  font-size: 12px;
  color: var(--color-text-3);
  text-align: right;
}
.page-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  margin-bottom: 14px;
}
.page-header h2 {
  margin: 0 0 4px;
  font-size: 18px;
}
.page-desc {
  margin: 0;
  color: var(--color-text-3);
  font-size: 13px;
}
.gap-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--color-text-1);
  line-height: 1.4;
}
.gap-code {
  font-family: var(--font-family-code, monospace);
  font-size: 12px;
  color: var(--color-text-3);
  margin-top: 2px;
}
.gap-evidence {
  color: var(--color-text-3);
  font-size: 12px;
  margin-top: 2px;
}
.gap-source {
  color: var(--color-text-3);
  font-size: 12px;
  margin-top: 2px;
}
.num {
  font-weight: 600;
}
.probe-ok {
  color: rgb(var(--green-6));
  font-size: 12px;
}
.probe-time {
  color: var(--color-text-3);
  font-size: 12px;
  margin-top: 2px;
}
.remediation {
  font-size: 12px;
  line-height: 1.5;
}
.remediation-meta {
  color: var(--color-text-3);
  font-size: 12px;
  margin-top: 3px;
}
.reason {
  font-size: 12px;
  color: var(--color-text-2);
  word-break: break-all;
}
.uncategorized {
  color: var(--color-text-3);
}
</style>
