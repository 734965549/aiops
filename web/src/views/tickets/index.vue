<template>
  <div class="tickets-page">
    <div class="page-header">
      <h2>工单与协同</h2>
      <a-button
        type="primary"
        @click="createVisible = true"
      >
        新建工单
      </a-button>
    </div>
    <div class="filters">
      <a-input
        v-model="filters.keyword"
        placeholder="搜索标题/描述"
        allow-clear
        style="width: 200px"
        @press-enter="reload"
      />
      <a-select
        v-model="filters.status"
        placeholder="状态"
        allow-clear
        style="width: 130px"
        @change="reload"
      >
        <a-option value="open">未开始</a-option>
        <a-option value="in_progress">处理中</a-option>
        <a-option value="resolved">已解决</a-option>
        <a-option value="closed">已关闭</a-option>
      </a-select>
      <a-select
        v-model="filters.category"
        placeholder="分类"
        allow-clear
        style="width: 120px"
        @change="reload"
      >
        <a-option value="general">通用</a-option>
        <a-option value="alert">告警</a-option>
        <a-option value="change">变更</a-option>
        <a-option value="incident">事件</a-option>
        <a-option value="problem">问题</a-option>
      </a-select>
      <a-select
        v-model="filters.priority"
        placeholder="优先级"
        allow-clear
        style="width: 110px"
        @change="reload"
      >
        <a-option value="critical">紧急</a-option>
        <a-option value="high">高</a-option>
        <a-option value="medium">中</a-option>
        <a-option value="low">低</a-option>
      </a-select>
      <a-checkbox
        v-model="mineOnly"
        @change="reload"
      >
        我的工单
      </a-checkbox>
      <a-button @click="reload">查询</a-button>
    </div>
    <a-table
      :data="items"
      :loading="loading"
      :pagination="pagination"
      row-key="ticket_id"
      @page-change="onPageChange"
    >
      <template #columns>
        <a-table-column
          title="标题"
          data-index="title"
          :width="240"
        >
          <template #cell="{ record }">
            <a-link @click="openDetail(record.ticket_id)">{{ record.title }}</a-link>
          </template>
        </a-table-column>
        <a-table-column
          title="分类"
          :width="90"
        >
          <template #cell="{ record }">
            <a-tag>{{ categoryLabel(record.category) }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column
          title="优先级"
          :width="90"
        >
          <template #cell="{ record }">
            <a-tag :color="priorityColor(record.priority)">{{ priorityLabel(record.priority) }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column
          title="状态"
          :width="100"
        >
          <template #cell="{ record }">
            <a-tag :color="statusColor(record.status)">{{ statusLabel(record.status) }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column
          title="负责人"
          data-index="assignee_name"
          :width="110"
        >
          <template #cell="{ record }">
            {{ record.assignee_name || record.assignee_id || '-' }}
          </template>
        </a-table-column>
        <a-table-column
          title="创建人"
          data-index="creator_name"
          :width="110"
        />
        <a-table-column
          title="创建时间"
          :width="170"
        >
          <template #cell="{ record }">
            {{ formatTime(record.created_at) }}
          </template>
        </a-table-column>
      </template>
    </a-table>

    <a-modal
      v-model:visible="createVisible"
      title="新建工单"
      @before-ok="submitCreate"
    >
      <a-form :model="createForm" layout="vertical">
        <a-form-item label="标题" required>
          <a-input v-model="createForm.title" placeholder="工单标题" />
        </a-form-item>
        <a-form-item label="描述">
          <a-textarea v-model="createForm.description" :rows="4" placeholder="问题描述、背景、影响范围" />
        </a-form-item>
        <a-form-item label="分类">
          <a-select v-model="createForm.category">
            <a-option value="general">通用</a-option>
            <a-option value="alert">告警</a-option>
            <a-option value="change">变更</a-option>
            <a-option value="incident">事件</a-option>
            <a-option value="problem">问题</a-option>
          </a-select>
        </a-form-item>
        <a-form-item label="优先级">
          <a-select v-model="createForm.priority">
            <a-option value="critical">紧急</a-option>
            <a-option value="high">高</a-option>
            <a-option value="medium">中</a-option>
            <a-option value="low">低</a-option>
          </a-select>
        </a-form-item>
      </a-form>
    </a-modal>

    <TicketDetailDrawer
      v-model:visible="detailVisible"
      :ticket-id="activeTicketId"
      @changed="reload"
    />
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import { listTickets, createTicket, type Ticket } from '@/api/ticket'
import TicketDetailDrawer from './components/TicketDetailDrawer.vue'

const items = ref<Ticket[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const mineOnly = ref(false)
const createVisible = ref(false)
const detailVisible = ref(false)
const activeTicketId = ref('')

const filters = reactive({ keyword: '', status: '', category: '', priority: '' })
const createForm = reactive({ title: '', description: '', category: 'general', priority: 'medium' })

const pagination = reactive({
  total: total.value,
  current: page.value,
  pageSize: pageSize.value,
  showTotal: true
})

async function load() {
  loading.value = true
  try {
    const res = await listTickets({
      page: page.value,
      page_size: pageSize.value,
      keyword: filters.keyword || undefined,
      status: filters.status || undefined,
      category: filters.category || undefined,
      priority: filters.priority || undefined,
      mine: mineOnly.value ? 'true' : undefined
    })
    items.value = res.items
    total.value = res.total
    pagination.total = res.total
    pagination.current = page.value
  } catch {
    /* 错误已由拦截器提示。 */
  } finally {
    loading.value = false
  }
}

function reload() {
  page.value = 1
  load()
}

function onPageChange(next: number) {
  page.value = next
  load()
}

async function submitCreate() {
  if (!createForm.title.trim()) {
    Message.warning('请填写工单标题')
    return false
  }
  try {
    await createTicket({
      title: createForm.title.trim(),
      description: createForm.description,
      category: createForm.category,
      priority: createForm.priority
    })
    Message.success('工单已创建')
    createForm.title = ''
    createForm.description = ''
    reload()
    return true
  } catch {
    return false
  }
}

function openDetail(ticketId: string) {
  activeTicketId.value = ticketId
  detailVisible.value = true
}

function statusLabel(s: string) {
  return { open: '未开始', in_progress: '处理中', resolved: '已解决', closed: '已关闭' }[s] || s
}

function statusColor(s: string) {
  return { open: 'gray', in_progress: 'blue', resolved: 'green', closed: 'purple' }[s] || 'gray'
}

function categoryLabel(c: string) {
  return { general: '通用', alert: '告警', change: '变更', incident: '事件', problem: '问题' }[c] || c
}

function priorityLabel(p: string) {
  return { critical: '紧急', high: '高', medium: '中', low: '低' }[p] || p
}

function priorityColor(p: string) {
  return { critical: 'red', high: 'orange', medium: 'blue', low: 'gray' }[p] || 'gray'
}

function formatTime(t: string) {
  return t ? new Date(t).toLocaleString() : '-'
}

onMounted(load)
</script>

<style scoped>
.tickets-page {
  padding: 16px;
}
.page-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 12px;
}
.page-header h2 {
  margin: 0;
  font-size: 18px;
}
.filters {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-bottom: 12px;
  flex-wrap: wrap;
}
</style>
