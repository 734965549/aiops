<template>
  <a-card
    class="trends-card"
    :bordered="false"
    title="资源使用趋势"
  >
    <template #extra>
      <span class="trends-hint">活跃告警 Top 资源 · CPU/内存/磁盘 6h</span>
    </template>

    <a-spin
      :loading="loading"
      style="width: 100%"
    >
      <a-empty
        v-if="!loading && resources.length === 0"
        description="当前无活跃告警压力资源"
      />
      <div
        v-for="item in resources"
        v-else
        :key="item.resource_id"
        class="trend-row"
      >
        <div class="trend-head">
          <a-link
            class="trend-name"
            @click="$emit('navigate', `/assets/resources/${item.resource_id}`)"
          >{{ item.resource_name }}</a-link>
          <a-tag
            size="small"
            color="orangered"
          >{{ item.active_alerts }} 活跃告警</a-tag>
        </div>
        <a-alert
          v-if="item.degraded"
          type="warning"
          class="trend-degraded"
        >
          {{ degradedText(item.reason) }}
        </a-alert>
        <div
          v-else
          class="series-grid"
        >
          <div
            v-for="entry in item.series"
            :key="entry.metric"
            class="series-cell"
          >
            <div class="series-head">
              <span class="series-label">{{ entry.display || entry.metric }}</span>
              <span
                v-if="!entry.degraded && entry.points.length > 0"
                class="trend-latest"
                :class="{ 'trend-latest--hot': entry.latest_value >= 80 }"
              >{{ entry.latest_value.toFixed(1) }}%</span>
            </div>
            <div
              v-if="entry.degraded"
              class="trend-empty"
            >
              {{ degradedText(entry.reason) }}
            </div>
            <svg
              v-else-if="sparkline(entry).points"
              class="sparkline"
              :viewBox="sparkline(entry).viewBox"
              preserveAspectRatio="none"
            >
              <polyline
                :points="sparkline(entry).points"
                fill="none"
                stroke="rgb(var(--arcoblue-6))"
                stroke-width="1.5"
              />
            </svg>
            <div
              v-else
              class="trend-empty"
            >
              窗口内无数据点
            </div>
          </div>
        </div>
      </div>
    </a-spin>
  </a-card>
</template>

<script setup lang="ts">
import type { ResourceTrend, TrendSeries } from '@/api/dashboard'

const props = defineProps<{
  resources: ResourceTrend[]
  loading: boolean
}>()

defineEmits<{
  (e: 'navigate', path: string): void
}>()

function degradedText(reason?: string) {
  const map: Record<string, string> = {
    no_integration_binding: '未绑定云账号',
    unmapped_resource_type: '资源类型无指标映射',
    query_failed: '指标查询失败'
  }
  return map[reason || ''] || '指标不可用'
}

// sparkline 纯映射：0-100 百分比域固定缩放（利用率语义固定域比自适应域更可读）。
function sparkline(entry: TrendSeries) {
  const pts = entry.points || []
  if (entry.degraded || pts.length < 2) {
    return { points: '', viewBox: '0 0 100 30' }
  }
  const stepX = 100 / (pts.length - 1)
  const coords = pts
    .map((p, i) => {
      const clamped = Math.max(0, Math.min(100, p.value))
      return `${(i * stepX).toFixed(2)},${(28 - (clamped / 100) * 26).toFixed(2)}`
    })
    .join(' ')
  return { points: coords, viewBox: '0 0 100 30' }
}
</script>

<style scoped>
.trends-hint {
  font-size: 12px;
  color: var(--color-text-4);
}

.trend-row {
  padding: 8px 0;
  border-bottom: 1px solid var(--color-border-1);
}

.trend-row:last-child {
  border-bottom: none;
}

.trend-head {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 4px;
}

.trend-name {
  flex: 1;
  font-size: 13px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.trend-latest {
  font-size: 16px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.trend-latest--hot {
  color: rgb(var(--red-6));
}

.sparkline {
  width: 100%;
  height: 36px;
  display: block;
}

.series-grid {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 8px;
  margin-top: 4px;
}

.series-cell {
  min-width: 0;
}

.series-head {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  gap: 4px;
}

.series-label {
  font-size: 12px;
  color: var(--color-text-3);
  white-space: nowrap;
}

.trend-degraded {
  margin: 4px 0;
}

.trend-empty {
  font-size: 12px;
  color: var(--color-text-4);
  padding: 6px 0;
}
</style>
