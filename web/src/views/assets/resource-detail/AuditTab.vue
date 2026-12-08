<template>
  <div class="audit-tab">
    <a-table
      :data="items"
      :loading="loading"
      :pagination="pagination"
      size="small"
      @page-change="onPageChange"
    >
      <template #columns>
        <a-table-column title="时间" :width="170">
          <template #cell="{ record }">
            {{ formatTime(record.created_at) }}
          </template>
        </a-table-column>
        <a-table-column title="动作" data-index="action" :width="160" />
        <a-table-column title="资源类型" data-index="resource_type" :width="150" />
        <a-table-column title="操作者" :width="130">
          <template #cell="{ record }">
            {{ record.user_id || '系统' }}
          </template>
        </a-table-column>
      </template>
    </a-table>
    <div
      v-if="!loading && items.length === 0"
      class="empty-hint"
    >
      <a-empty description="暂无该资源的操作记录" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { fetchAudits, type OperationAudit } from '@/api/audit'

const props = defineProps<{ resourceId: string }>()

const items = ref<OperationAudit[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = 20
const total = ref(0)

const pagination = computed(() => ({
  total: total.value,
  current: page.value,
  pageSize,
  showTotal: true
}))

function formatTime(ts?: number) {
  if (!ts) return '—'
  return new Date(ts * 1000).toLocaleString()
}

async function load() {
  loading.value = true
  try {
    const res = await fetchAudits({
      resource_id: props.resourceId,
      page: page.value,
      page_size: pageSize
    })
    items.value = res.items || []
    total.value = res.total || 0
  } catch {
    items.value = []
    total.value = 0
  } finally {
    loading.value = false
  }
}

function onPageChange(next: number) {
  page.value = next
  load()
}

onMounted(load)
</script>

<style scoped>
.empty-hint {
  padding: 20px 0;
}
</style>
