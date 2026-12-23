<template>
  <a-card
    title="时间线"
    :bordered="false"
    class="timeline-card"
  >
    <div
      v-if="eventsTruncated"
      class="timeline-truncated-note"
    >
      仅展示最近 {{ events.length }} 条事件，共 {{ eventsTotal ?? events.length }} 条
    </div>
    <a-timeline v-if="events.length">
      <a-timeline-item
        v-for="ev in events"
        :key="ev.id"
      >
        <div class="event-title">
          <a-tag size="small">
            {{ eventTypeLabel(ev.event_type) }}
          </a-tag>
          <span class="event-time">{{ formatTime(ev.created_at) }}</span>
        </div>
        <div
          v-if="ev.message"
          class="event-msg"
        >
          {{ ev.message }}
        </div>
        <div
          v-if="ev.actor_name || ev.actor_id"
          class="event-actor"
        >
          {{ ev.actor_name || ev.actor_id }}
        </div>
        <div
          v-if="executionIdFromEvent(ev)"
          class="event-link"
        >
          <a-link @click="goToExecution(executionIdFromEvent(ev)!)">
            查看任务 {{ executionIdFromEvent(ev)!.slice(0, 8) }}…
          </a-link>
        </div>
      </a-timeline-item>
    </a-timeline>
    <a-empty
      v-else
      description="暂无事件"
    />
  </a-card>
</template>

<script setup lang="ts">
import { useRouter } from 'vue-router'
import type { AlertEvent } from '@/api/alert'
import { formatTime } from '../composables/alertDisplay'
import { eventTypeLabel } from '../composables/alertPresentation'

defineProps<{
  events: AlertEvent[]
  eventsTotal?: number
  eventsTruncated?: boolean
}>()

const router = useRouter()

function executionIdFromEvent(ev: AlertEvent): string | null {
  const id = ev.payload?.execution_id
  return typeof id === 'string' && id ? id : null
}

function goToExecution(taskId: string) {
  router.push({ path: '/executions', query: { task_id: taskId } })
}
</script>

<style scoped lang="scss">
.timeline-card {
  margin-top: 8px;
  padding: 0;
}

.timeline-truncated-note {
  margin-bottom: 12px;
  color: var(--color-text-3);
  font-size: 12px;
}

.event-title {
  display: flex;
  align-items: center;
  gap: 8px;
}

.event-time {
  color: var(--color-text-3);
  font-size: 12px;
}

.event-msg {
  margin-top: 4px;
}

.event-actor {
  margin-top: 2px;
  color: var(--color-text-3);
  font-size: 12px;
}
</style>
