<template>
  <a-drawer
    :visible="visible"
    title="依赖解析缺口"
    :width="720"
    @cancel="emit('update:visible', false)"
  >
    <div class="gaps-body">
      <a-alert type="info" class="gaps-intro">
        证据驱动的依赖解析失败原因统计——每一类原因都指向具体的 CMDB 登记缺口，补齐后候选会自动产生。
      </a-alert>

      <a-spin :loading="statsLoading" class="gaps-stats-spin">
        <div v-if="stats" class="stats-summary">
          <div class="stat-card">
            <div class="stat-value">{{ stats.total_samples }}</div>
            <div class="stat-label">涉及对象</div>
          </div>
          <div class="stat-card">
            <div class="stat-value">{{ stats.total_occurrences }}</div>
            <div class="stat-label">观测失败次数</div>
          </div>
        </div>
        <a-table
          v-if="stats && stats.by_reason.length"
          :data="stats.by_reason"
          :pagination="false"
          size="small"
          class="reason-table"
        >
          <template #columns>
            <a-table-column title="原因" :width="220">
              <template #cell="{ record }">
                <div class="reason-name">{{ reasonLabel(record.reason_code) }}</div>
                <div class="reason-code">{{ record.reason_code }}</div>
              </template>
            </a-table-column>
            <a-table-column title="涉及对象" :width="90" align="right">
              <template #cell="{ record }">
                <a-link @click="filterByReason(record.reason_code)">{{ record.samples }}</a-link>
              </template>
            </a-table-column>
            <a-table-column title="失败次数" data-index="occurrences" :width="90" align="right" />
            <a-table-column title="运维动作">
              <template #cell="{ record }">
                <span class="action-hint">{{ reasonAction(record.reason_code) }}</span>
              </template>
            </a-table-column>
          </template>
        </a-table>
        <a-empty v-else-if="stats" description="暂无解析缺口——所有证据都成功解析" />
      </a-spin>

      <div class="samples-section">
        <div class="samples-header">
          <span class="samples-title">负样本明细</span>
          <a-select
            v-model="reasonFilter"
            allow-clear
            placeholder="按原因过滤"
            size="small"
            style="width: 240px"
            :options="reasonOptions"
            @change="onFilterChange"
          />
        </div>
        <a-table
          :data="samples"
          :loading="samplesLoading"
          :pagination="pagination"
          size="small"
          @page-change="onPageChange"
        >
          <template #columns>
            <a-table-column title="观测对象" :width="200">
              <template #cell="{ record }">
                <div class="observed-key">{{ record.observed_key }}</div>
                <div class="reason-code">{{ record.cloud_resource_id }}</div>
              </template>
            </a-table-column>
            <a-table-column title="原因" :width="180">
              <template #cell="{ record }">
                {{ reasonLabel(record.reason_code) }}
              </template>
            </a-table-column>
            <a-table-column title="次数" data-index="occurrence_count" :width="70" align="right" />
            <a-table-column title="最近观测" :width="150">
              <template #cell="{ record }">
                {{ formatTime(record.last_seen_at) }}
              </template>
            </a-table-column>
          </template>
        </a-table>
      </div>
    </div>
  </a-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  getResolutionNegativeStats,
  listResolutionNegativeSamples,
  type ResolutionNegativeSample,
  type ResolutionNegativeStats
} from '@/api/asset-topology'

const props = defineProps<{ visible: boolean }>()
const emit = defineEmits<{ 'update:visible': [value: boolean] }>()

const stats = ref<ResolutionNegativeStats | null>(null)
const statsLoading = ref(false)
const samples = ref<ResolutionNegativeSample[]>([])
const samplesLoading = ref(false)
const reasonFilter = ref<string>('')
const page = ref(1)
const total = ref(0)
const pageSize = 20

const pagination = computed(() => ({
  total: total.value,
  current: page.value,
  pageSize,
  showTotal: true
}))

// 原因码目录与契约 §5.5.9 对齐——标签/动作提示改契约时须同步。
const REASON_META: Record<string, { label: string; action: string }> = {
  target_resource_not_found: { label: '目标 RDS 无唯一活跃行', action: '同步或登记该 RDS' },
  evidence_context_incomplete: { label: '证据上下文不全', action: '采集侧问题排查' },
  source_name_unresolved: { label: '源名称未命中', action: '登记别名或应用' },
  source_resource_ambiguous: { label: '多个同名活跃资源', action: '名称消歧' },
  source_app_no_eligible_resource: { label: '应用内无可用源资源', action: '在该应用下登记资源' },
  self_dependency: { label: '自依赖（登记错误）', action: '检查登记错误' }
}

const reasonOptions = Object.entries(REASON_META).map(([value, meta]) => ({ value, label: meta.label }))

function reasonLabel(code: string) {
  return REASON_META[code]?.label ?? code
}

function reasonAction(code: string) {
  return REASON_META[code]?.action ?? '—'
}

function formatTime(value: string) {
  if (!value) return '—'
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString('zh-CN', { hour12: false })
}

async function loadStats() {
  statsLoading.value = true
  try {
    stats.value = await getResolutionNegativeStats()
  } catch {
    stats.value = null
  } finally {
    statsLoading.value = false
  }
}

async function loadSamples() {
  samplesLoading.value = true
  try {
    const result = await listResolutionNegativeSamples({
      reason_code: reasonFilter.value || undefined,
      page: page.value,
      page_size: pageSize
    })
    samples.value = result.items ?? []
    total.value = result.total ?? 0
  } catch {
    samples.value = []
    total.value = 0
  } finally {
    samplesLoading.value = false
  }
}

function filterByReason(code: string) {
  reasonFilter.value = code
  page.value = 1
  loadSamples()
}

function onFilterChange() {
  page.value = 1
  loadSamples()
}

function onPageChange(next: number) {
  page.value = next
  loadSamples()
}

watch(
  () => props.visible,
  (open) => {
    if (open) {
      page.value = 1
      loadStats()
      loadSamples()
    }
  }
)
</script>

<style scoped>
.gaps-body {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.gaps-intro {
  margin-bottom: 4px;
}

.stats-summary {
  display: flex;
  gap: 12px;
  margin-bottom: 12px;
}

.stat-card {
  flex: 0 0 auto;
  padding: 8px 20px;
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  text-align: center;
}

.stat-value {
  font-size: 20px;
  font-weight: 600;
}

.stat-label {
  font-size: 12px;
  color: var(--color-text-3);
}

.reason-table {
  margin-bottom: 8px;
}

.reason-name {
  font-weight: 500;
}

.reason-code {
  font-size: 12px;
  color: var(--color-text-3);
  font-family: monospace;
}

.action-hint {
  font-size: 12px;
  color: var(--color-text-2);
}

.samples-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 8px;
}

.samples-title {
  font-weight: 600;
}

.observed-key {
  font-family: monospace;
  font-size: 12px;
  word-break: break-all;
}
</style>
