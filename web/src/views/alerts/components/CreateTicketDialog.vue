<template>
  <a-button
    type="outline"
    @click="visible = true"
  >
    创建工单
  </a-button>
  <a-modal
    v-model:visible="visible"
    title="创建工单"
    @before-ok="submit"
  >
    <a-form
      :model="form"
      layout="vertical"
    >
      <a-form-item
        label="标题"
        required
      >
        <a-input v-model="form.title" />
      </a-form-item>
      <a-form-item label="描述">
        <a-textarea
          v-model="form.description"
          :rows="4"
        />
      </a-form-item>
      <a-form-item label="优先级">
        <a-select v-model="form.priority">
          <a-option value="critical">紧急</a-option>
          <a-option value="high">高</a-option>
          <a-option value="medium">中</a-option>
          <a-option value="low">低</a-option>
        </a-select>
      </a-form-item>
    </a-form>
  </a-modal>
</template>

<script setup lang="ts">
// 批次 W2d：告警详情「创建工单」对话框（独立组件——alerts/index.vue 已登记
// 架构基线，新增职责按模块规则落独立文件）。标题/描述/优先级按告警事实
// 预填；创建成功自动建立 alert 关联并跳转工单列表。
import { reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import Message from '@arco-design/web-vue/es/message'
import type { Alert } from '@/api/alert'
import { createTicket, addTicketLink } from '@/api/ticket'
import { alertHeadline } from '../composables/alertSemantics'
import { severityLabel } from '../composables/alertDisplay'

const props = defineProps<{
  alert: Alert | null
}>()

const router = useRouter()
const visible = ref(false)
const submitting = ref(false)
const form = reactive({ title: '', description: '', priority: 'medium' })

watch(
  visible,
  (v) => {
    if (!v) return
    const alert = props.alert
    if (!alert) return
    form.title = `[告警] ${alertHeadline(alert)}`
    const lines = [
      `告警 ID：${alert.id}`,
      `级别：${severityLabel(alert.severity)}`,
      alert.resource_type ? `资源类型：${alert.resource_type}` : '',
      alert.resource_name ? `资源：${alert.resource_name}` : '',
      alert.description ? `告警描述：${alert.description}` : ''
    ].filter(Boolean)
    form.description = lines.join('\n')
    form.priority = alert.severity === 'p0' ? 'critical' : alert.severity === 'p1' ? 'high' : 'medium'
  }
)

async function submit() {
  const alert = props.alert
  if (!alert || !form.title.trim()) {
    Message.warning('请填写工单标题')
    return false
  }
  if (submitting.value) return false
  submitting.value = true
  try {
    const created = await createTicket({
      title: form.title.trim(),
      description: form.description,
      category: 'alert',
      priority: form.priority
    })
    await addTicketLink(created.ticket_id, 'alert', alert.id)
    Message.success('工单已创建并关联告警')
    router.push({ path: '/tickets', query: { ticket_id: created.ticket_id } })
    return true
  } catch {
    return false
  } finally {
    submitting.value = false
  }
}
</script>
