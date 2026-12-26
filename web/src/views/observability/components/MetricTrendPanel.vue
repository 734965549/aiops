<template>
  <div class="metric-trend">
    <div class="metric-trend-head">
      <div class="metric-trend-title">
        <strong>{{ query.metric }}</strong>
        <span class="metric-trend-window">{{ windowLabel }}</span>
      </div>
      <a-tooltip :content="disabledReason || '用 AI 分析这段趋势'">
        <a-button
          size="small"
          type="primary"
          class="analyze-trend-button"
          :disabled="!canAnalyze"
          @click="analyzeTrend"
        >
          分析这段
        </a-button>
      </a-tooltip>
    </div>
    <div
      v-if="disabledReason"
      class="analyze-disabled-reason"
    >
      {{ disabledReason }}
    </div>
    <EvidenceMetricChart
      v-if="chartSeries"
      :series="chartSeries"
    />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import EvidenceMetricChart from '@/components/EvidenceMetricChart.vue'
import { formatMetricAnalysisWindow, useAIContextStore } from '@/stores/aiContext'
import {
  trendAnalyzeDisabledReason,
  trendChartSeriesOf,
  type MetricTrendSnapshot
} from '../composables/metricTrend'

const props = defineProps<{ query: MetricTrendSnapshot }>()

const disabledReason = computed(() => trendAnalyzeDisabledReason(props.query))
const canAnalyze = computed(() => !disabledReason.value)
const windowLabel = computed(() => formatMetricAnalysisWindow(props.query.from, props.query.to))
const chartSeries = computed(() => trendChartSeriesOf(props.query))

function analyzeTrend() {
  if (!canAnalyze.value) return
  useAIContextStore().openMetricAnalysis({
    page: 'observability',
    pageTitle: '观测查询',
    resourceId: props.query.resourceId,
    resourceType: props.query.resourceType,
    namespace: props.query.namespace,
    metric: props.query.metric,
    resourceName: props.query.resourceId,
    from: props.query.from,
    to: props.query.to
  })
}
</script>

<style scoped>
.metric-trend {
  flex-shrink: 0;
  margin-bottom: 12px;
  padding: 10px 12px;
  border: 1px solid var(--color-border-2);
  border-radius: var(--radius-sm);
  background: var(--color-fill-1);
}

.metric-trend-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 6px;
}

.metric-trend-title {
  display: flex;
  align-items: baseline;
  gap: 8px;
  min-width: 0;
}

.metric-trend-window {
  color: var(--color-text-3);
  font-size: 12px;
}

.analyze-disabled-reason {
  margin-bottom: 6px;
  color: var(--color-text-3);
  font-size: 12px;
  line-height: 1.5;
}
</style>
