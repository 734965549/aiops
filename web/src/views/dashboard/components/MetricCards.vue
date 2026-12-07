<template>
  <div class="metric-grid">
    <a-card
      v-for="card in cards"
      :key="card.key"
      class="metric-card"
      :bordered="false"
      :hoverable="Boolean(card.link)"
      @click="emit('navigate', card.link)"
    >
      <div class="metric-head">
        <span class="metric-title">{{ card.title }}</span>
        <span
          v-if="card.link"
          class="metric-link"
        >↗</span>
      </div>
      <div
        class="metric-value numeric"
        :class="card.valueClass"
      >
        {{ card.display }}
      </div>
      <div class="metric-tip">{{ card.tip }}</div>
    </a-card>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { DashboardSummary } from '@/api/dashboard'
import type { ReadinessInfo } from '@/api/system'
import { buildMetricCards } from '../composables/metricCardsLogic'

const props = defineProps<{
  summary: DashboardSummary | null
  readiness: ReadinessInfo | null
}>()

const emit = defineEmits<{
  navigate: [path: string]
}>()

const cards = computed(() => buildMetricCards(props.summary, props.readiness))
</script>

<style scoped>
.metric-grid {
  display: grid;
  grid-template-columns: repeat(6, minmax(0, 1fr));
  gap: 12px;
}

.metric-card {
  min-width: 0;
  min-height: 118px;
  border: 1px solid var(--aiops-border);
  cursor: default;
}

.metric-card:has(.metric-link) {
  cursor: pointer;
}

.metric-card :deep(.arco-card-body) {
  display: flex;
  flex-direction: column;
  height: 100%;
  padding: 14px 16px;
}

.metric-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  color: var(--aiops-text-2);
  font-size: 12px;
}

.metric-link {
  color: var(--aiops-text-3);
  font-size: 13px;
}

.metric-value {
  margin-top: 8px;
  color: var(--aiops-text-1);
  font-size: 27px;
  font-weight: 650;
  line-height: 1.25;
}

.metric-value.value-danger {
  color: rgb(var(--red-6));
}

.metric-value.value-warn {
  color: rgb(var(--orange-6));
}

.metric-value.value-ok {
  color: rgb(var(--green-6));
}

.metric-value.value-degraded {
  color: var(--aiops-text-3);
}

.metric-tip {
  margin-top: auto;
  padding-top: 6px;
  overflow: hidden;
  color: var(--aiops-text-3);
  font-size: 11px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 1399px) {
  .metric-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@media (max-width: 640px) {
  .metric-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
