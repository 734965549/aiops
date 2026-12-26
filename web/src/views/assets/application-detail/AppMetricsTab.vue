<template>
  <div class="app-metrics-tab">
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
        class="tab-alert"
      >
        {{ degradedText }}
      </a-alert>
      <template v-else>
        <a-alert
          v-if="result?.truncated_resources"
          type="info"
          class="tab-alert"
        >
          应用资源超过 10 个，仅展示前 10 行（可查询资源优先，口径见契约）；其余请进入各自资源详情查看。
        </a-alert>

        <div
          v-for="row in result?.resources || []"
          :key="row.resource_id"
          class="resource-card"
        >
          <div class="resource-head">
            <a-link @click="goResource(row.resource_id)">
              {{ row.resource_name || row.resource_id }}
            </a-link>
            <a-tag
              v-if="row.cloud_resource_type"
              size="small"
              color="arcoblue"
            >{{ row.cloud_resource_type }}</a-tag>
            <a-tag
              v-else-if="row.resource_type"
              size="small"
            >{{ row.resource_type }}</a-tag>
          </div>

          <a-alert
            v-if="row.degraded"
            type="warning"
            class="row-alert"
          >
            {{ rowDegradedText(row.reason) }}
          </a-alert>
          <template v-else>
            <div
              v-for="item in row.metrics"
              :key="item.metric"
              class="metric-row"
            >
              <div class="metric-meta">
                <span class="metric-name">{{ item.display }}</span>
                <div class="metric-actions">
                  <span class="metric-latest">{{ metricLatestText(item) }}</span>
                  <a-tooltip :content="analyzeDisabledReason(row, item) || '用 AI 分析这段趋势'">
                    <a-button
                      size="mini"
                      class="analyze-trend-button"
                      :disabled="!!analyzeDisabledReason(row, item)"
                      @click="analyzeMetric(row, item)"
                    >
                      分析这段
                    </a-button>
                  </a-tooltip>
                </div>
              </div>
              <div
                v-if="analyzeDisabledReason(row, item)"
                class="analyze-disabled-reason"
              >
                {{ analyzeDisabledReason(row, item) }}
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
                <span v-if="!item.degraded">{{ metricRangeText(item) }}</span>
              </div>
            </div>
          </template>
        </div>
        <a-empty
          v-if="!loading && result && result.resources.length === 0"
          description="暂无资源指标数据"
        />
      </template>
    </a-spin>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  getApplicationMetrics,
  type ApplicationMetricsResult,
  type ApplicationResourceMetricsRow
} from '@/api/asset-applications'
import type { ResourceMetricResult } from '@/api/asset-resources'
import {
  metricWindowSeconds,
  namespaceFromResourceType,
  useAIContextStore
} from '@/stores/aiContext'
import { buildSparkline, metricLatestText, metricRangeText } from '../composables/assetUtils'

const props = defineProps<{ applicationId: string }>()
const router = useRouter()

const result = ref<ApplicationMetricsResult | null>(null)
const loading = ref(false)
const window = ref('1h')
const loadedAt = ref(0)

const degradedText = computed(() => {
  const map: Record<string, string> = {
    no_resources: '该应用暂无归属资源，无法聚合指标'
  }
  return map[result.value?.reason || ''] || '应用指标暂不可查询'
})

function rowDegradedText(reason?: string) {
  const map: Record<string, string> = {
    no_integration_binding: '该资源未绑定云接入账号或无云资源坐标，无法查询指标',
    unmapped_resource_type: '该资源类型暂无指标映射目录，无法查询'
  }
  return map[reason || ''] || '该资源指标暂不可查询'
}

function sparkline(item: ResourceMetricResult) {
  if (item.degraded) {
    return { points: '', viewBox: '0 0 100 30' }
  }
  return buildSparkline(item.series?.points || [])
}

function goResource(id: string) {
  router.push({ path: `/assets/resources/${id}` })
}

function analyzeDisabledReason(row: ApplicationResourceMetricsRow, item: ResourceMetricResult): string {
  if (!row.resource_id) return '缺少资源标识，无法关联资源进行趋势分析'
  if (row.degraded) return '该资源指标已降级，无法分析这段趋势'
  if (item.degraded) return '该指标已降级，无法分析这段趋势'
  const points = item.series?.points || []
  if (points.length < 2) return '窗口内数据点不足，无法分析这段趋势'
  return ''
}

function analyzeMetric(row: ApplicationResourceMetricsRow, item: ResourceMetricResult) {
  if (analyzeDisabledReason(row, item)) return
  const to = loadedAt.value || Math.floor(Date.now() / 1000)
  const from = to - metricWindowSeconds(window.value)
  const resourceType = row.cloud_resource_type || row.resource_type || ''
  const resourceName = row.resource_name || row.resource_id
  useAIContextStore().openMetricAnalysis({
    page: 'assets',
    pageTitle: `资源 · ${resourceName}`,
    resourceId: row.resource_id,
    resourceType: resourceType || undefined,
    namespace: namespaceFromResourceType(resourceType),
    metric: item.metric,
    metricLabel: item.display || undefined,
    resourceName,
    from,
    to
  })
}

async function load() {
  loading.value = true
  try {
    result.value = await getApplicationMetrics(props.applicationId, window.value)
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

.tab-alert {
  margin-bottom: 10px;
}

.resource-card {
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  padding: 10px 12px;
  margin-bottom: 10px;
}

.resource-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
  font-weight: 600;
}

.row-alert {
  margin: 4px 0;
}

.metric-row {
  padding: 6px 0;
  border-top: 1px solid var(--color-border-1);
}

.metric-row:first-of-type {
  border-top: none;
}

.metric-meta {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  margin-bottom: 4px;
}

.metric-name {
  font-size: 13px;
}

.metric-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.metric-latest {
  font-size: 16px;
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
  height: 36px;
  display: block;
}

.metric-empty {
  font-size: 12px;
  color: var(--color-text-4);
  padding: 6px 0;
}

.metric-degraded {
  margin: 4px 0;
}

.metric-foot {
  display: flex;
  justify-content: space-between;
  font-size: 12px;
  color: var(--color-text-4);
  margin-top: 2px;
}
</style>
