<template>
  <div class="changes-tab">
    <a-alert class="scope-hint">
      变更为应用粒度管理——以下为所属应用的变更单。
    </a-alert>
    <a-table
      :data="items"
      :loading="loading"
      :pagination="false"
      size="small"
    >
      <template #columns>
        <a-table-column title="变更" data-index="title" />
        <a-table-column title="风险" :width="90">
          <template #cell="{ record }">
            <a-tag size="small" :color="riskColor(record.risk_level)">{{ record.risk_level }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column title="状态" data-index="status" :width="130" />
        <a-table-column title="操作" :width="80">
          <template #cell="{ record }">
            <a-link @click="goChange(record.change_id)">详情</a-link>
          </template>
        </a-table-column>
      </template>
    </a-table>
    <div
      v-if="!loading && items.length === 0"
      class="empty-hint"
    >
      <a-empty description="所属应用暂无变更记录" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { listChanges, type ChangeItem } from '@/api/change'
import type { Resource } from '@/api/asset-resources'

const props = defineProps<{ resource: Resource }>()
const router = useRouter()

const items = ref<ChangeItem[]>([])
const loading = ref(false)

function riskColor(risk: string) {
  if (risk === 'critical' || risk === 'high') return 'red'
  if (risk === 'medium') return 'orange'
  return 'green'
}

function goChange(id: string) {
  router.push({ path: '/changes', query: { change_id: id } })
}

async function load() {
  loading.value = true
  try {
    const res = await listChanges({ application_id: props.resource.application_id, page_size: 20 })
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
.scope-hint {
  margin-bottom: 10px;
}

.empty-hint {
  padding: 20px 0;
}
</style>
