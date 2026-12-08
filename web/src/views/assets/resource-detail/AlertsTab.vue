<template>
  <div class="alerts-tab">
    <a-table
      :data="items"
      :loading="loading"
      :pagination="false"
      size="small"
    >
      <template #columns>
        <a-table-column title="告警" data-index="name" />
        <a-table-column title="级别" :width="90">
          <template #cell="{ record }">
            <a-tag size="small" :color="severityColor(record.severity)">{{ record.severity }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column title="状态" data-index="status" :width="110" />
        <a-table-column title="首次发生" :width="170">
          <template #cell="{ record }">
            {{ formatTime(record.first_seen_at) }}
          </template>
        </a-table-column>
        <a-table-column title="操作" :width="80">
          <template #cell="{ record }">
            <a-link @click="goAlert(record.id)">详情</a-link>
          </template>
        </a-table-column>
      </template>
    </a-table>
    <div
      v-if="!loading && items.length === 0"
      class="empty-hint"
    >
      <a-empty description="该资源暂无关联告警" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { listAlerts, type Alert } from '@/api/alert'

const props = defineProps<{ resourceId: string }>()
const router = useRouter()

const items = ref<Alert[]>([])
const loading = ref(false)

function severityColor(severity: string) {
  if (severity === 'p0') return 'red'
  if (severity === 'p1') return 'orangered'
  if (severity === 'p2') return 'orange'
  return 'blue'
}

function formatTime(ts?: number) {
  if (!ts) return '—'
  return new Date(ts * 1000).toLocaleString()
}

function goAlert(id: string) {
  router.push({ path: '/alerts', query: { alert_id: id } })
}

async function load() {
  loading.value = true
  try {
    const res = await listAlerts({ resource_id: props.resourceId, page_size: 50 })
    items.value = res.items || []
  } catch {
    items.value = []
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.empty-hint {
  padding: 20px 0;
}
</style>
