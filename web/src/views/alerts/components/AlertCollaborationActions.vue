<template>
  <CreateTicketDialog :alert="alert" />
  <EscalateIncidentDialog :alert="alert" />
</template>

<script setup lang="ts">
// 告警协同动作入口：创建工单 + 升级事件（批次 W2d/W3d）。
import CreateTicketDialog from './CreateTicketDialog.vue'
import EscalateIncidentDialog from './EscalateIncidentDialog.vue'
import type { Alert } from '@/api/alert'

defineProps<{ alert: Alert | null }>()
</script>
