<template>
  <section class="cluster-panel">
    <div class="cluster-head">
      <h3 class="cluster-title">
        关联告警聚合与爆炸半径
      </h3>
      <a-space size="small">
        <a-select
          v-model="windowMinutes"
          size="small"
          style="width: 110px"
        >
          <a-option :value="30">
            30 分钟
          </a-option>
          <a-option :value="60">
            60 分钟
          </a-option>
          <a-option :value="180">
            3 小时
          </a-option>
        </a-select>
        <a-button
          size="small"
          :loading="loading"
          @click="load"
        >
          {{ result ? '重新分析' : '分析' }}
        </a-button>
      </a-space>
    </div>

    <a-alert
      v-if="error"
      type="error"
      class="cluster-error"
    >
      {{ error }}
    </a-alert>

    <a-spin
      v-if="loading && !result"
      style="width: 100%"
    />

    <template v-else-if="result">
      <p class="cluster-summary">
        {{ result.summary }}
      </p>

      <div
        v-if="result.root_cause_candidates?.length"
        class="cluster-block"
      >
        <h4>根因候选（规则聚合，非模型结论）</h4>
        <ul class="cluster-list">
          <li
            v-for="candidate in result.root_cause_candidates"
            :key="candidate.code"
          >
            <a-tag
              size="small"
              :color="confidenceColor(candidate.confidence)"
            >
              {{ candidate.confidence }}
            </a-tag>
            <code>{{ candidate.code }}</code>
            <span>{{ candidate.statement }}</span>
          </li>
        </ul>
      </div>

      <div
        v-if="result.alerts?.length"
        class="cluster-block"
      >
        <h4>窗口内相关告警（{{ result.alerts.length }}）</h4>
        <div class="cluster-tags">
          <a-tag
            v-for="alert in result.alerts"
            :key="alert.alert_id"
            size="small"
            :color="severityColor(alert.severity)"
          >
            {{ alert.is_anchor ? '锚定 · ' : '' }}{{ alert.name || alert.alert_id }}
            <template v-if="alert.resource_name">
              · {{ alert.resource_name }}
            </template>
          </a-tag>
        </div>
      </div>

      <div
        v-if="result.groups?.length"
        class="cluster-block"
      >
        <h4>聚合分组</h4>
        <ul class="cluster-list">
          <li
            v-for="group in result.groups"
            :key="group.group_key"
          >
            <strong>{{ group.reason }}</strong>
            <span class="muted">（{{ group.alert_ids.length }} 条）</span>
          </li>
        </ul>
      </div>

      <div class="cluster-block">
        <h4>
          拓扑爆炸半径
          <a-tag
            size="small"
            :color="blastStatusColor(result.blast_radius.status)"
          >
            {{ result.blast_radius.status }}
          </a-tag>
        </h4>
        <p
          v-if="result.blast_radius.reason"
          class="muted"
        >
          原因：{{ result.blast_radius.reason }}（总节点 {{ result.blast_radius.total_nodes }}，总边 {{ result.blast_radius.total_edges }}）
        </p>
        <div
          v-if="result.blast_radius.nodes?.length"
          class="cluster-tags"
        >
          <a-tag
            v-for="node in result.blast_radius.nodes"
            :key="node.resource_id"
            size="small"
            :color="node.depth === 0 ? 'orange' : 'arcoblue'"
          >
            {{ node.relation }} · {{ node.name || node.resource_id }}
            <template v-if="node.resource_type">
              ({{ node.resource_type }})
            </template>
            <template v-if="node.alert_ids?.length">
              · 告警 {{ node.alert_ids.length }}
            </template>
          </a-tag>
        </div>
        <p
          v-if="result.blast_radius.edges?.length"
          class="muted"
        >
          拓扑边 {{ result.blast_radius.edges.length }} 条（T1+ 可信边，最多 2 跳）
        </p>
      </div>

      <div
        v-if="result.limitations?.length"
        class="cluster-block"
      >
        <h4>局限性</h4>
        <ul class="cluster-list muted">
          <li
            v-for="item in result.limitations"
            :key="item"
          >
            {{ item }}
          </li>
        </ul>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { analyzeAlertCluster, type AlertClusterResult } from '@/api/ai-alert-cluster'
import { getApiError } from '@/api/request'

const props = defineProps<{
  alertId: string
}>()

const windowMinutes = ref(60)
const loading = ref(false)
const error = ref('')
const result = ref<AlertClusterResult | null>(null)

watch(
  () => props.alertId,
  () => {
    result.value = null
    error.value = ''
  }
)

async function load() {
  if (!props.alertId || loading.value) return
  loading.value = true
  error.value = ''
  try {
    result.value = await analyzeAlertCluster({
      alert_id: props.alertId,
      window_minutes: windowMinutes.value
    })
  } catch (err) {
    error.value = getApiError(err)?.message || '关联告警聚合分析失败'
  } finally {
    loading.value = false
  }
}

function severityColor(severity?: string): string {
  if (severity === 'p0' || severity === 'critical') return 'red'
  if (severity === 'p1' || severity === 'high') return 'orangered'
  if (severity === 'p2' || severity === 'medium') return 'orange'
  return 'arcoblue'
}

function confidenceColor(level?: string): string {
  if (level === 'high') return 'red'
  if (level === 'medium') return 'orange'
  return 'gray'
}

function blastStatusColor(status?: string): string {
  if (status === 'ok') return 'green'
  if (status === 'error') return 'red'
  return 'gray'
}
</script>

<style scoped>
.cluster-panel {
  margin: 12px 0;
  padding: 10px 12px;
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
}

.cluster-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 6px;
}

.cluster-title {
  margin: 0;
  font-size: 13px;
  color: var(--color-text-2);
}

.cluster-error {
  margin-bottom: 8px;
}

.cluster-summary {
  margin: 0 0 8px;
  font-size: 13px;
  line-height: 1.6;
  color: var(--color-text-1);
}

.cluster-block {
  margin-bottom: 8px;
  font-size: 12px;
  color: var(--color-text-2);
}

.cluster-block h4 {
  margin: 0 0 4px;
  font-size: 12px;
  color: var(--color-text-2);
}

.cluster-list {
  margin: 0;
  padding-left: 18px;
  line-height: 1.7;
}

.cluster-list li {
  margin-bottom: 2px;
}

.cluster-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.muted {
  color: var(--color-text-3);
  font-size: 12px;
}
</style>
