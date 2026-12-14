<template>
  <ServiceLogsPanel :loader="loader" />
</template>

<script setup lang="ts">
// 批次 K6：应用日志 tab——与资源级共享 ServiceLogsPanel，仅取数通道换成应用级端点。
import { getApplicationLogs } from '@/api/asset-applications'
import ServiceLogsPanel from '../components/ServiceLogsPanel.vue'

const props = defineProps<{ applicationId: string }>()

function loader(params: { window: string; keyword?: string; limit?: number }) {
  return getApplicationLogs(props.applicationId, params)
}
</script>
