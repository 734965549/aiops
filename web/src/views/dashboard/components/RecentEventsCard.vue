<template>
  <a-card
    class="recent-events-card"
    :bordered="false"
    title="近期变更与事件"
  >
    <template #extra>
      <a-space>
        <a-link @click="$emit('navigate', '/changes')">
          变更中心
        </a-link>
        <a-link @click="$emit('navigate', '/incidents')">
          事件中心
        </a-link>
      </a-space>
    </template>

    <div class="events-columns">
      <div class="events-col">
        <div class="col-title">
          近期变更
        </div>
        <template v-if="changesDegraded">
          <a-alert type="warning">
            变更数据暂不可用
          </a-alert>
        </template>
        <a-empty
          v-else-if="changes.length === 0"
          description="暂无变更记录"
        />
        <div
          v-for="item in changes"
          v-else
          :key="item.change_id"
          class="event-row"
          @click="$emit('navigate', `/changes?change_id=${item.change_id}`)"
        >
          <a-tag
            size="small"
            :color="riskColor(item.risk_level)"
          >{{ item.risk_level }}</a-tag>
          <span class="event-title">{{ item.title }}</span>
          <span class="event-status">{{ item.status }}</span>
        </div>
      </div>

      <div class="events-col">
        <div class="col-title">
          近期事件
        </div>
        <template v-if="incidentsDegraded">
          <a-alert type="warning">
            事件数据暂不可用
          </a-alert>
        </template>
        <a-empty
          v-else-if="incidents.length === 0"
          description="暂无事件记录"
        />
        <div
          v-for="item in incidents"
          v-else
          :key="item.incident_id"
          class="event-row"
          @click="$emit('navigate', `/incidents?incident_id=${item.incident_id}`)"
        >
          <a-tag
            size="small"
            :color="severityColor(item.severity)"
          >{{ item.severity }}</a-tag>
          <span class="event-title">{{ item.title }}</span>
          <span class="event-status">{{ item.status }}</span>
        </div>
      </div>
    </div>
  </a-card>
</template>

<script setup lang="ts">
defineProps<{
  changes: Array<{ change_id: string; title: string; status: string; risk_level: string }>
  incidents: Array<{ incident_id: string; title: string; status: string; severity: string }>
  changesDegraded: boolean
  incidentsDegraded: boolean
}>()

defineEmits<{
  (e: 'navigate', path: string): void
}>()

function riskColor(risk: string) {
  if (risk === 'critical' || risk === 'high') return 'red'
  if (risk === 'medium') return 'orange'
  return 'green'
}

function severityColor(severity: string) {
  if (severity === 'p0') return 'red'
  if (severity === 'p1') return 'orangered'
  if (severity === 'p2') return 'orange'
  return 'blue'
}
</script>

<style scoped>
.events-columns {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
}

.col-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--color-text-2);
  margin-bottom: 8px;
}

.event-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 4px;
  border-radius: 4px;
  cursor: pointer;
}

.event-row:hover {
  background: var(--color-fill-1);
}

.event-title {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
}

.event-status {
  font-size: 12px;
  color: var(--color-text-3);
}

@media (max-width: 768px) {
  .events-columns {
    grid-template-columns: 1fr;
  }
}
</style>
