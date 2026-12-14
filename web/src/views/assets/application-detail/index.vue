<template>
  <div class="page-shell page-shell--flow application-detail">
    <PageHeader
      eyebrow="APPLICATION DETAIL"
      :title="application?.name || '应用详情'"
      :description="appDescription"
    >
      <template #actions>
        <a-tag v-if="application?.environment" color="arcoblue">{{ application.environment }}</a-tag>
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
      <template v-else-if="application">
        <a-tabs v-model:active-key="activeTab" class="detail-tabs">
          <a-tab-pane key="overview" title="概览">
            <AppOverviewTab :application="application" />
          </a-tab-pane>
          <a-tab-pane key="resources" title="资源">
            <AppResourcesTab :application-id="application.id" />
          </a-tab-pane>
          <a-tab-pane key="metrics" title="指标">
            <AppMetricsTab :application-id="application.id" />
          </a-tab-pane>
          <a-tab-pane key="logs" title="日志">
            <AppLogsTab :application-id="application.id" />
          </a-tab-pane>
          <a-tab-pane key="topology" title="拓扑">
            <AppTopologyTab :application-id="application.id" />
          </a-tab-pane>
          <a-tab-pane key="alerts" title="告警">
            <AppAlertsTab :application-id="application.id" />
          </a-tab-pane>
          <a-tab-pane key="changes" title="变更">
            <AppChangesTab :application-id="application.id" />
          </a-tab-pane>
          <a-tab-pane key="audit" title="操作历史">
            <AppAuditTab :application-id="application.id" />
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
import { getApplication, type Application } from '@/api/asset-applications'
import PageHeader from '@/components/PageHeader.vue'
import AppOverviewTab from './AppOverviewTab.vue'
import AppResourcesTab from './AppResourcesTab.vue'
import AppMetricsTab from './AppMetricsTab.vue'
import AppLogsTab from './AppLogsTab.vue'
import AppTopologyTab from './AppTopologyTab.vue'
import AppAlertsTab from './AppAlertsTab.vue'
import AppChangesTab from './AppChangesTab.vue'
import AppAuditTab from './AppAuditTab.vue'

const route = useRoute()
const router = useRouter()

const application = ref<Application | null>(null)
const loading = ref(false)
const loadError = ref('')
const activeTab = ref('overview')

const applicationID = computed(() => String(route.params.id || ''))

const appDescription = computed(() => {
  if (!application.value) return ''
  return [application.value.namespace, application.value.description].filter(Boolean).join(' · ')
})

async function loadAll() {
  if (!applicationID.value) {
    loadError.value = '缺少应用 ID'
    return
  }
  loading.value = true
  loadError.value = ''
  try {
    application.value = await getApplication(applicationID.value)
  } catch {
    loadError.value = '应用加载失败或不存在'
    application.value = null
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  if (!applicationID.value) {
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
