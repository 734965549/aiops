<template>
  <div class="page-shell page-shell--flow resource-detail">
    <PageHeader
      eyebrow="RESOURCE DETAIL"
      :title="resourceTitle"
      :description="resourceDescription"
    >
      <template #actions>
        <a-tag v-if="resource?.verified" color="green">已核实</a-tag>
        <a-tag v-else-if="resource" color="orange">未核实</a-tag>
        <a-button @click="loadAll">
          <template #icon>
            <IconRefresh />
          </template>
          刷新
        </a-button>
      </template>
    </PageHeader>

    <a-spin
      :loading="loading"
      style="width: 100%"
    >
      <a-alert
        v-if="loadError"
        type="error"
        class="load-error"
      >
        {{ loadError }}
      </a-alert>
      <template v-else-if="resource">
        <a-tabs
          v-model:active-key="activeTab"
          class="detail-tabs"
        >
          <a-tab-pane key="overview" title="概览">
            <OverviewTab :resource="resource" />
          </a-tab-pane>
          <a-tab-pane key="metrics" title="指标">
            <MetricsTab
              :resource-id="resource.id"
              :resource="resource"
            />
          </a-tab-pane>
          <a-tab-pane key="logs" title="日志">
            <LogsTab :resource-id="resource.id" />
          </a-tab-pane>
          <a-tab-pane key="alerts" title="告警">
            <AlertsTab :resource-id="resource.id" />
          </a-tab-pane>
          <a-tab-pane key="relations" title="关联资源">
            <RelationsTab :resource="resource" />
          </a-tab-pane>
          <a-tab-pane key="changes" title="关联变更">
            <ChangesTab :resource="resource" />
          </a-tab-pane>
          <a-tab-pane key="audit" title="操作历史">
            <AuditTab :resource-id="resource.id" />
          </a-tab-pane>
        </a-tabs>
      </template>
    </a-spin>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { IconRefresh } from '@arco-design/web-vue/es/icon'
import { getResource, type Resource } from '@/api/asset-resources'
import PageHeader from '@/components/PageHeader.vue'
import OverviewTab from './OverviewTab.vue'
import MetricsTab from './MetricsTab.vue'
import LogsTab from './LogsTab.vue'
import AlertsTab from './AlertsTab.vue'
import RelationsTab from './RelationsTab.vue'
import ChangesTab from './ChangesTab.vue'
import AuditTab from './AuditTab.vue'

const route = useRoute()
const router = useRouter()

const resource = ref<Resource | null>(null)
const loading = ref(false)
const loadError = ref('')
const activeTab = ref('overview')

const resourceID = computed(() => String(route.params.id || ''))

const resourceTitle = computed(() => {
  if (!resource.value) return '资源详情'
  return resource.value.name || resource.value.cloud_resource_id || resource.value.id
})

const resourceDescription = computed(() => {
  if (!resource.value) return ''
  const parts = [
    resource.value.resource_type,
    resource.value.region,
    resource.value.namespace
  ].filter(Boolean)
  return parts.join(' · ')
})

async function loadAll() {
  if (!resourceID.value) {
    loadError.value = '缺少资源 ID'
    return
  }
  loading.value = true
  loadError.value = ''
  try {
    resource.value = await getResource(resourceID.value)
  } catch (err) {
    loadError.value = '资源加载失败或不存在'
    resource.value = null
    void err
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  if (!resourceID.value) {
    router.replace({ path: '/assets' })
    return
  }
  loadAll()
})
</script>

<style scoped>
.detail-tabs {
  margin-top: 8px;
}

.load-error {
  margin-bottom: 12px;
}
</style>
