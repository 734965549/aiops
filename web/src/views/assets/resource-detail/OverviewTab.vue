<template>
  <a-descriptions
    :column="2"
    bordered
    size="small"
    class="overview-desc"
  >
    <a-descriptions-item label="资源 ID">{{ resource.id }}</a-descriptions-item>
    <a-descriptions-item label="名称">{{ resource.name || '—' }}</a-descriptions-item>
    <a-descriptions-item label="资源类型">{{ resource.resource_type || '—' }}</a-descriptions-item>
    <a-descriptions-item label="所属应用">
      <a-link @click="goApplication">{{ resource.application_id }}</a-link>
    </a-descriptions-item>
    <a-descriptions-item label="云资源 ID">{{ resource.cloud_resource_id || '—' }}</a-descriptions-item>
    <a-descriptions-item label="云资源类型">{{ resource.cloud_resource_type || '—' }}</a-descriptions-item>
    <a-descriptions-item label="Region">{{ resource.region || '—' }}</a-descriptions-item>
    <a-descriptions-item label="命名空间">{{ resource.namespace || '—' }}</a-descriptions-item>
    <a-descriptions-item label="来源">{{ resource.source || '—' }}</a-descriptions-item>
    <a-descriptions-item label="同步状态">{{ resource.sync_status || '—' }}</a-descriptions-item>
    <a-descriptions-item label="最近同步">{{ syncedAt }}</a-descriptions-item>
    <a-descriptions-item label="关联数量">{{ resource.relation_count ?? '—' }}</a-descriptions-item>
  </a-descriptions>
  <div
    v-if="labelEntries.length"
    class="labels-block"
  >
    <div class="labels-title">
      标签
    </div>
    <a-space wrap>
      <a-tag
        v-for="[key, value] in labelEntries"
        :key="key"
        size="small"
      >{{ key }}={{ value }}</a-tag>
    </a-space>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import type { Resource } from '@/api/asset-resources'

const props = defineProps<{ resource: Resource }>()
const router = useRouter()

const labelEntries = computed(() => Object.entries(props.resource.labels || {}))

const syncedAt = computed(() => {
  const ts = props.resource.last_synced_at
  if (!ts) return '—'
  return new Date(ts * 1000).toLocaleString()
})

function goApplication() {
  router.push({ path: '/assets', query: { application_id: props.resource.application_id } })
}
</script>

<style scoped>
.overview-desc {
  margin-top: 8px;
}

.labels-block {
  margin-top: 14px;
}

.labels-title {
  font-size: 13px;
  font-weight: 600;
  margin-bottom: 8px;
  color: var(--color-text-2);
}
</style>
