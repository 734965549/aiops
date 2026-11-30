<template>
  <a-alert
    type="success"
    class="ai-result"
  >
    <div><strong>风险等级：</strong>{{ result.risk_level }}</div>
    <div><strong>摘要：</strong>{{ result.summary }}</div>
    <div v-if="result.recommendations?.length">
      <strong>建议：</strong>
      <ul>
        <li
          v-for="(r, i) in result.recommendations"
          :key="i"
        >
          {{ r }}
          <RecommendationSourceTag :item="result.recommendation_items?.[i]" />
        </li>
      </ul>
    </div>
    <div v-if="result.diagnosis">
      <strong>分析推断与置信度：</strong>
      <ul v-if="result.diagnosis.inferences?.length">
        <li v-for="(item, i) in result.diagnosis.inferences" :key="i">
          {{ item.statement }}（{{ item.confidence }}）
          <small v-for="anchor in item.evidence" :key="anchor.evidence_id + anchor.pointer"> {{ anchor.evidence_id }}{{ anchor.pointer || '' }}</small>
        </li>
      </ul>
      <div v-else class="inference-empty">本轮没有可核验推断</div>
    </div>
    <div v-if="evidenceGaps.length">
      <strong>缺失/失败证据：</strong>
      <ul>
        <li
          v-for="gap in evidenceGaps"
          :key="gap.evidence"
        >
          {{ gap.label }}（{{ coverageStatusLabel(gap.status) }}<template v-if="gap.reason">：{{ gap.reason }}</template>）
        </li>
      </ul>
    </div>
    <div v-if="result.analysis" class="analysis-meta">
      <strong>生成与追踪：</strong>
      模型 {{ result.analysis.provider_id || '未记录' }}；Prompt {{ result.analysis.prompt_version || '未记录' }}；trace_id {{ result.analysis.trace_id || '未记录' }}
    </div>
    <div v-if="result.references?.length">
      <strong>证据来源：</strong>
      <ul>
        <li
          v-for="(r, i) in result.references"
          :key="i"
        >
          {{ r }}
        </li>
      </ul>
    </div>
  </a-alert>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { AnalyzeAlertResult } from '@/api/ai'
import RecommendationSourceTag from '@/components/RecommendationSourceTag.vue'

const props = defineProps<{ result: AnalyzeAlertResult }>()

function coverageStatusLabel(status: string): string {
  const labels: Record<string, string> = {
    failed: '失败', missing: '缺失', partial: '部分可用',
  }
  return labels[status] || status
}

const evidenceGaps = computed(() => {
  const labels: Record<string, string> = {
    alert_rule_snapshot: '告警/规则快照',
    ces_metric_points: 'CES 指标点',
    unique_resource_resolution: '唯一资源定位',
    postgres_activity: 'PostgreSQL 历史会话现场',
    postgres_lock: 'PostgreSQL 锁阻塞关系',
    resource_saturation_metrics: '资源饱和度伴随指标',
  }
  return (props.result.diagnosis?.evidence_coverage?.items ?? [])
    .filter((item) => ['missing', 'failed', 'partial'].includes(item.status))
    .map((item) => ({ ...item, label: labels[item.evidence] || item.evidence }))
})
</script>

<style scoped lang="scss">
.ai-result {
  margin-top: 12px;
}

.analysis-meta {
  margin-top: 6px;
  color: var(--color-text-3);
  font-size: 12px;
  word-break: break-all;
}
</style>
