<template>
  <div class="metrics-tab">
    <div class="metrics-toolbar">
      <a-radio-group
        v-model="window"
        type="button"
        size="small"
        @change="load"
      >
        <a-radio value="1h">1 小时</a-radio>
        <a-radio value="6h">6 小时</a-radio>
        <a-radio value="24h">24 小时</a-radio>
      </a-radio-group>
      <a-button
        size="small"
        :loading="loading"
        @click="load"
      >
        刷新
      </a-button>
    </div>

    <a-spin
      :loading="loading"
      style="width: 100%"
    >
      <a-alert
        v-if="result?.degraded"
        type="warning"
        class="degraded-alert"
      >
        {{ degradedText }}
      </a-alert>
      <template v-else-if="result && result.metrics.length">
        <div
          v-for="item in result.metrics"
          :key="item.metric"
          class="metric-card"
        >
          <div class="metric-head">
            <span class="metric-name">{{ item.display }}</span>
            <div class="metric-actions">
              <span class="metric-latest">{{ latestText(item) }}</span>
              <a-tooltip :content="analyzeDisabledReason(item) || '用 AI 分析这段趋势'">
                <a-button
                  size="mini"
                  class="analyze-trend-button"
                  :disabled="!!analyzeDisabledReason(item)"
                  @click="analyzeItem(item)"
                >
                  分析这段
                </a-button>
              </a-tooltip>
            </div>
          </div>
          <div
            v-if="analyzeDisabledReason(item)"
            class="analyze-disabled-reason"
          >
            {{ analyzeDisabledReason(item) }}
          </div>
          <a-alert
            v-if="item.degraded"
            type="warning"
            class="metric-degraded"
          >
            该指标查询失败
          </a-alert>
          <svg
            v-else-if="sparkline(item).points"
            class="sparkline"
            :viewBox="sparkline(item).viewBox"
            preserveAspectRatio="none"
          >
            <polyline
              :points="sparkline(item).points"
              fill="none"
              stroke="rgb(var(--arcoblue-6))"
              stroke-width="1.5"
            />
          </svg>
          <div
            v-else
            class="metric-empty"
          >
            窗口内无数据点
          </div>
          <div class="metric-foot">
            <span>{{ item.metric }}</span>
            <span v-if="!item.degraded">{{ rangeText(item) }}</span>
          </div>
        </div>
      </template>
      <a-empty
        v-else-if="!loading"
        description="暂无指标数据"
      />
    </a-spin>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  getResourceMetrics,
  type Resource,
  type ResourceMetricResult,
  type ResourceMetricsResult
} from '@/api/asset-resources'
import {
  metricWindowSeconds,
  namespaceFromResourceType,
  useAIContextStore
} from '@/stores/aiContext'
import { buildSparkline, metricLatestText, metricRangeText } from '../composables/assetUtils'

const props = defineProps<{ resourceId: string; resource?: Resource | null }>()

const result = ref<ResourceMetricsResult | null>(null)
const loading = ref(false)
const window = ref('1h')
const loadedAt = ref(0)

const resourceName = computed(
  () => props.resource?.name || props.resource?.cloud_resource_id || props.resourceId || ''
)
const resourceType = computed(
  () => props.resource?.cloud_resource_type || props.resource?.resource_type || ''
)
const resourceNamespace = computed(() => namespaceFromResourceType(resourceType.value))

const degradedText = computed(() => {
  const map: Record<string, string> = {
    no_integration_binding: '该资源未绑定云接入账号或无云资源坐标，无法查询指标',
    unmapped_resource_type: '该资源类型暂无指标映射目录，无法查询'
  }
  return map[result.value?.reason || ''] || '指标暂不可查询'
})

function points(item: ResourceMetricResult) {
  return item.series?.points || []
}

function latestText(item: ResourceMetricResult) {
  return metricLatestText(item)
}

function rangeText(item: ResourceMetricResult) {
  return metricRangeText(item)
}

// 批次 K6：坐标映射提取至 assetUtils 共享（应用级聚合 tab 同构复用）。
function sparkline(item: ResourceMetricResult) {
  if (item.degraded) {
    return { points: '', viewBox: '0 0 100 30' }
  }
  return buildSparkline(points(item))
}

function analyzeDisabledReason(item: ResourceMetricResult): string {
  if (!props.resourceId) return '缺少资源标识，无法关联资源进行趋势分析'
  if (item.degraded) return '该指标已降级，无法分析这段趋势'
  const points = item.series?.points || []
  if (points.length < 2) return '窗口内数据点不足，无法分析这段趋势'
  return ''
}

function analyzeItem(item: ResourceMetricResult) {
  if (analyzeDisabledReason(item)) return
  const to = loadedAt.value || Math.floor(Date.now() / 1000)
  const from = to - metricWindowSeconds(window.value)
  useAIContextStore().openMetricAnalysis({
    page: 'assets',
    pageTitle: `资源 · ${resourceName.value || props.resourceId}`,
    resourceId: props.resourceId,
    resourceType: resourceType.value || undefined,
    namespace: resourceNamespace.value,
    metric: item.metric,
    metricLabel: item.display || undefined,
    resourceName: resourceName.value || props.resourceId,
    from,
    to
  })
}

async function load() {
  loading.value = true
  try {
    result.value = await getResourceMetrics(props.resourceId, window.value)
    loadedAt.value = Math.floor(Date.now() / 1000)
  } catch {
    result.value = null
    loadedAt.value = 0
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.metrics-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 12px;
}

.degraded-alert {
  margin-bottom: 10px;
}

.metric-card {
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  padding: 10px 12px;
  margin-bottom: 10px;
}

.metric-head {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  margin-bottom: 6px;
}

.metric-name {
  font-size: 13px;
  font-weight: 600;
}

.metric-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.metric-latest {
  font-size: 18px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.analyze-disabled-reason {
  margin: 2px 0 4px;
  color: var(--color-text-3);
  font-size: 12px;
}

.sparkline {
  width: 100%;
  height: 42px;
  display: block;
}

.metric-empty {
  font-size: 12px;
  color: var(--color-text-4);
  padding: 10px 0;
}

.metric-degraded {
  margin: 4px 0;
}

.metric-foot {
  display: flex;
  justify-content: space-between;
  font-size: 12px;
  color: var(--color-text-4);
  margin-top: 4px;
}
</style>
