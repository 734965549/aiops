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
            <span class="metric-latest">{{ latestText(item) }}</span>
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
import { getResourceMetrics, type ResourceMetricResult, type ResourceMetricsResult } from '@/api/asset'

const props = defineProps<{ resourceId: string }>()

const result = ref<ResourceMetricsResult | null>(null)
const loading = ref(false)
const window = ref('1h')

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
  if (item.degraded) return '—'
  const pts = points(item)
  if (!pts.length) return '—'
  const latest = pts[pts.length - 1].value
  return `${latest.toFixed(1)}${item.unit === 'Percent' ? '%' : ''}`
}

function rangeText(item: ResourceMetricResult) {
  const pts = points(item)
  if (!pts.length) return ''
  const values = pts.map((p) => p.value)
  const min = Math.min(...values)
  const max = Math.max(...values)
  const suffix = item.unit === 'Percent' ? '%' : ''
  return `${min.toFixed(1)} ~ ${max.toFixed(1)}${suffix}`
}

// sparkline 纯映射：时序点 -> SVG polyline 坐标（宽 100 高 30 视窗，y 轴按数据域缩放）。
function sparkline(item: ResourceMetricResult) {
  const pts = points(item)
  if (item.degraded || pts.length < 2) {
    return { points: '', viewBox: '0 0 100 30' }
  }
  const values = pts.map((p) => p.value)
  const min = Math.min(...values)
  const max = Math.max(...values)
  const span = max - min || 1
  const stepX = 100 / (pts.length - 1)
  const coords = pts
    .map((p, i) => `${(i * stepX).toFixed(2)},${(28 - ((p.value - min) / span) * 26).toFixed(2)}`)
    .join(' ')
  return { points: coords, viewBox: '0 0 100 30' }
}

async function load() {
  loading.value = true
  try {
    result.value = await getResourceMetrics(props.resourceId, window.value)
  } catch {
    result.value = null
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

.metric-latest {
  font-size: 18px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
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
