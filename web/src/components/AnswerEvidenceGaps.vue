<template>
  <section class="answer-section evidence-gap-section">
    <h4>缺失/失败证据</h4>
    <ul v-if="evidenceGaps.length">
      <li
        v-for="gap in evidenceGaps"
        :key="gap.key"
      >
        <a-tag
          size="small"
          :color="gap.status === 'failed' ? 'red' : 'orange'"
        >
          {{ coverageStatusLabel(gap.status) }}
        </a-tag>
        {{ gap.label }}
        <small v-if="gap.reason">（{{ gap.reason }}）</small>
        <small
          v-if="gap.gapCode"
          class="evidence-gap-code"
        >缺口码 {{ gap.gapCode }}</small>
        <small
          v-if="gap.purpose"
          class="evidence-gap-purpose"
        >{{ gap.purpose }}</small>
      </li>
    </ul>
    <p
      v-else
      class="evidence-gap-empty"
    >
      本轮必需证据未发现缺失或采集失败。
    </p>
    <div
      v-if="canRecollect"
      class="recollect-row"
    >
      <a-button
        size="mini"
        type="outline"
        :loading="recollecting"
        :disabled="busy"
        @click="runRecollect"
      >
        补充采集 PostgreSQL 现场
      </a-button>
      <span class="recollect-hint">补采代表当前查询窗口，不冒充告警发生时现场</span>
    </div>
    <div
      v-if="recollectResult"
      class="recollect-result"
    >
      补采{{ coverageStatusLabel(recollectResult.status) }}<template v-if="recollectResult.reason">：{{ recollectResult.reason }}</template>
      <template v-if="recollectResult.evidence_ids?.length">
        ，证据：<a-link
          v-for="id in recollectResult.evidence_ids"
          :key="id"
          class="evidence-id-link"
          @click="emit('open-evidence', id)"
        >{{ id }}</a-link>
      </template>
      <div class="recollect-hint">可继续提问，下一轮诊断会使用本次补采证据。</div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import {
  recollectChatEvidence,
  type ChatDiagnosis,
  type RecollectEvidenceResult,
} from '@/api/ai'

const props = defineProps<{
  diagnosis: ChatDiagnosis
  sessionId?: string
  messageId?: string
  busy?: boolean
}>()

const emit = defineEmits<{ (e: 'open-evidence', evidenceId: string): void }>()

interface EvidenceGapView {
  key: string
  label: string
  status: string
  reason?: string
  purpose?: string
  gapCode?: string
}

const evidenceGaps = computed<EvidenceGapView[]>(() => {
  const rows: EvidenceGapView[] = []
  const covered = new Set<string>()
  for (const item of props.diagnosis.evidence_coverage?.items ?? []) {
    if (!['missing', 'failed', 'partial'].includes(item.status)) continue
    covered.add(item.evidence)
    rows.push({
      key: item.evidence,
      label: coverageEvidenceLabel(item.evidence),
      status: item.status,
      reason: item.reason,
      purpose: item.purpose,
      gapCode: item.gap_code,
    })
  }
  for (const evidence of props.diagnosis.missing_evidence ?? []) {
    if (!evidence || covered.has(evidence)) continue
    rows.push({ key: evidence, label: coverageEvidenceLabel(evidence), status: 'missing' })
  }
  return rows
})

const canRecollect = computed(() => {
  if (!props.sessionId || !props.messageId) return false
  return (props.diagnosis.evidence_coverage?.items ?? []).some(
    (item) => item.evidence === 'postgres_activity' && ['missing', 'failed'].includes(item.status)
  )
})

const recollecting = ref(false)
const recollectResult = ref<RecollectEvidenceResult | null>(null)

async function runRecollect() {
  if (!props.sessionId || recollecting.value) return
  recollecting.value = true
  recollectResult.value = null
  try {
    const result = await recollectChatEvidence(props.sessionId, {
      collector: 'postgres_activity',
      message_id: props.messageId,
    })
    recollectResult.value = result
    if (result.status === 'ok') Message.success('补充采集完成')
    else Message.warning(`补充采集未完成：${result.reason || result.status}`)
  } catch {
    // request.ts 已统一提示权限/服务错误。
  } finally {
    recollecting.value = false
  }
}

function coverageEvidenceLabel(evidence: string): string {
  const labels: Record<string, string> = {
    alert_rule_snapshot: '告警/规则快照',
    ces_metric_points: 'CES 指标点',
    unique_resource_resolution: '唯一资源定位',
    postgres_activity: 'PostgreSQL 历史会话现场',
    postgres_lock: 'PostgreSQL 锁阻塞关系',
    postgres_top_sql: 'PostgreSQL Top SQL',
    postgres_wait_events: 'PostgreSQL 等待事件',
    postgres_db_logs: 'PostgreSQL 慢日志/错误日志',
    session_end: '事务结束方式（按 pid 关联的数据库日志）',
    client_workload_resolution: '客户端工作负载解析（身份链）',
    call_chain_trace: '事务开启时刻的调用链',
    application_logs: '应用日志',
    resource_saturation_metrics: '资源饱和度伴随指标',
    application_logs_changes: '应用日志/变更证据',
    recent_changes: '应用变更记录',
    rds_parameters: 'RDS 实例参数',
    application_metrics: '应用指标（连接池/JVM 线程）',
    metric_periodicity: '指标周期性画像',
    k8s_workload_events: 'K8s 工作负载事件与 rollout',
    postgres_held_locks: 'PostgreSQL 持锁与 xid 现场',
  }
  return labels[evidence] || evidence
}

function coverageStatusLabel(status: string): string {
  const labels: Record<string, string> = {
    ok: '可用', missing: '缺失', failed: '失败', partial: '部分可用', context_only: '仅上下文',
    optional_missing: '可选未采集', not_applicable: '不适用', skipped: '跳过', error: '失败',
  }
  return labels[status] || status
}
</script>

<style scoped>
.evidence-gap-section {
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  background: rgba(180, 72, 63, 0.06);
}

.evidence-gap-section h4 {
  margin: 0 0 4px;
  font-size: 12px;
  font-weight: 600;
  color: var(--color-text-2);
}

.evidence-gap-section ul {
  margin: 0;
  padding-left: 18px;
  font-size: 13px;
  line-height: 1.7;
}

.evidence-gap-code {
  margin-left: 6px;
  color: var(--color-text-3);
  font-size: 11px;
}

.evidence-gap-purpose,
.recollect-hint {
  display: block;
  color: var(--color-text-3);
  font-size: 11px;
}

.evidence-gap-empty {
  margin: 0;
  color: var(--color-text-3);
  font-size: 13px;
}

.recollect-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 6px;
}

.recollect-result {
  margin-top: 6px;
  font-size: 12px;
  line-height: 1.6;
}

.evidence-id-link {
  margin-right: 4px;
  font-size: 11px;
  font-family: var(--font-family-mono, monospace);
}
</style>
