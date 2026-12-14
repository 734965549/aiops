<template>
  <ServiceLogsPanel :loader="loader" />
</template>

<script setup lang="ts">
// 批次 K6：模板/交互提取至 ServiceLogsPanel 共享（应用级日志 tab 同构复用），本组件仅注入资源级取数通道。
import { getResourceLogs } from '@/api/asset-resources'
import ServiceLogsPanel from '../components/ServiceLogsPanel.vue'

const props = defineProps<{ resourceId: string }>()

function loader(params: { window: string; keyword?: string; limit?: number }) {
  return getResourceLogs(props.resourceId, params)
}
</script>
