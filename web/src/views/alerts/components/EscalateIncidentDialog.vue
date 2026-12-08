<template>
  <a-button
    type="outline"
    status="warning"
    :loading="loading"
    @click="visible = true"
  >
    升级为事件
  </a-button>
  <a-modal
    v-model:visible="visible"
    title="升级为事件"
    :on-before-ok="submit"
  >
    <p class="tip">
      将告警「{{ alert?.name }}」升级为运维事件，并自动关联该告警。
      事件进入「待处置」状态，级别继承告警 severity。
    </p>
  </a-modal>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { Message } from '@arco-design/web-vue'
import { escalateAlertToIncident } from '@/api/incident'
import type { Alert } from '@/api/alert'

const props = defineProps<{ alert: Alert | null }>()

const visible = ref(false)
const loading = ref(false)
const router = useRouter()

async function submit() {
  if (!props.alert?.id) {
    Message.warning('未选中告警')
    return false
  }
  loading.value = true
  try {
    const incident = await escalateAlertToIncident(
      props.alert.id,
      props.alert.name || '',
      props.alert.severity || 'p2'
    )
    Message.success('事件已创建：' + incident.incident_id)
    router.push({ path: '/incidents', query: { incident_id: incident.incident_id } })
    return true
  } catch {
    return false
  } finally {
    loading.value = false
  }
}
</script>

<style scoped>
.tip {
  color: var(--color-text-2);
  line-height: 1.6;
}
</style>
