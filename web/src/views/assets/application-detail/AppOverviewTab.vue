<template>
  <a-descriptions :column="2" bordered size="small" class="overview-desc">
    <a-descriptions-item label="应用 ID">{{ application.id }}</a-descriptions-item>
    <a-descriptions-item label="名称">{{ application.name }}</a-descriptions-item>
    <a-descriptions-item label="环境">{{ application.environment || '—' }}</a-descriptions-item>
    <a-descriptions-item label="命名空间">{{ application.namespace || '—' }}</a-descriptions-item>
    <a-descriptions-item label="来源">{{ application.origin || '—' }}</a-descriptions-item>
    <a-descriptions-item label="创建时间">{{ formatTime(application.created_at) }}</a-descriptions-item>
    <a-descriptions-item label="描述" :span="2">{{ application.description || '—' }}</a-descriptions-item>
  </a-descriptions>
  <div v-if="serviceNames.length" class="names-block">
    <div class="names-title">
      观测服务名（service.name）
    </div>
    <a-space wrap>
      <a-tag v-for="name in serviceNames" :key="name" size="small" color="green">{{ name }}</a-tag>
    </a-space>
  </div>
  <div v-if="unverifiedNames.length" class="names-block">
    <div class="names-title">
      未验证服务名
    </div>
    <a-space wrap>
      <a-tag v-for="name in unverifiedNames" :key="name" size="small" color="orange">{{ name }}</a-tag>
    </a-space>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { Application } from '@/api/asset-applications'

const props = defineProps<{ application: Application }>()

const serviceNames = computed(() => props.application.observability_service_names || [])
const unverifiedNames = computed(() => props.application.unverified_service_names || [])

function formatTime(ts?: number) {
  if (!ts) return '—'
  return new Date(ts * 1000).toLocaleString()
}
</script>

<style scoped>
.overview-desc {
  margin-top: 8px;
}

.names-block {
  margin-top: 14px;
}

.names-title {
  font-size: 13px;
  font-weight: 600;
  margin-bottom: 8px;
  color: var(--color-text-2);
}
</style>
