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
                <span class="metric-latest">{{ metricLatestText(item) }}</span>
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
import { getApplicationMetrics, type ApplicationMetricsResult } from '@/api/asset-applications'
import type { ResourceMetricResult } from '@/api/asset-resources'
import { buildSparkline, metricLatestText, metricRangeText } from '../composables/assetUtils'

const props = defineProps<{ applicationId: string }>()
const router = useRouter()

const result = ref<ApplicationMetricsResult | null>(null)
const loading = ref(false)
const window = ref('1h')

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

async function load() {
  loading.value = true
  try {
    result.value = await getApplicationMetrics(props.applicationId, window.value)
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

.metric-latest {
  font-size: 16px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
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
