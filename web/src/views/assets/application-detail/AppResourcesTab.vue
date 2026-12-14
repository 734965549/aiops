<template>
  <div class="resources-tab">
    <a-table
      :data="items"
      :loading="loading"
      :pagination="false"
      size="small"
    >
      <template #columns>
        <a-table-column title="资源">
          <template #cell="{ record }">
            <a-link @click="goResource(record.id)">{{ record.name || record.cloud_resource_id || record.id }}</a-link>
          </template>
        </a-table-column>
        <a-table-column title="类型" data-index="resource_type" :width="110" />
        <a-table-column title="云资源类型" data-index="cloud_resource_type" :width="120" />
        <a-table-column title="Region" data-index="region" :width="120" />
        <a-table-column title="同步状态" :width="100">
          <template #cell="{ record }">
            {{ record.sync_status || '—' }}
          </template>
        </a-table-column>
      </template>
    </a-table>
    <div v-if="!loading && items.length === 0" class="empty-hint">
      <a-empty description="该应用暂无资源" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { listResources, type Resource } from '@/api/asset-resources'

const props = defineProps<{ applicationId: string }>()
const router = useRouter()

const items = ref<Resource[]>([])
const loading = ref(false)

function goResource(id: string) {
  router.push({ path: `/assets/resources/${id}` })
}

async function load() {
  loading.value = true
  try {
    const res = await listResources(props.applicationId, { page_size: 100 })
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
