<template>
  <div class="incidents-page">
    <DimensionScopeNote
      :supports="[]"
      partial-note="事件无维度锚点（仅 LinkAlert 关联对象），顶栏维度筛选不影响本页数据"
    />
    <div class="page-header">
      <h2>事件管理</h2>
      <a-button
        type="primary"
        @click="createVisible = true"
      >
        新建事件
      </a-button>
    </div>
    <div class="filters">
      <a-input
        v-model="filters.keyword"
        placeholder="搜索标题/摘要"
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
        <a-option value="open">待处置</a-option>
        <a-option value="mitigating">处置中</a-option>
        <a-option value="resolved">已解决</a-option>
        <a-option value="postmortem">已复盘</a-option>
      </a-select>
      <a-select
        v-model="filters.severity"
        placeholder="级别"
        allow-clear
        style="width: 110px"
        @change="reload"
      >
        <a-option value="p0">P0</a-option>
        <a-option value="p1">P1</a-option>
        <a-option value="p2">P2</a-option>
        <a-option value="p3">P3</a-option>
        <a-option value="info">Info</a-option>
      </a-select>
      <a-button @click="reload">查询</a-button>
    </div>
    <a-table
      :data="items"
      :loading="loading"
      :pagination="pagination"
      row-key="incident_id"
      @page-change="onPageChange"
    >
      <template #columns>
        <a-table-column
          title="标题"
          data-index="title"
          :width="240"
        >
          <template #cell="{ record }">
            <a-link @click="openDetail(record.incident_id)">{{ record.title }}</a-link>
          </template>
        </a-table-column>
        <a-table-column
          title="级别"
          :width="80"
        >
          <template #cell="{ record }">
            <a-tag :color="severityColor(record.severity)">{{ record.severity.toUpperCase() }}</a-tag>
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
          title="影响范围"
          :width="200"
        >
          <template #cell="{ record }">
            {{ record.impact_scope || '-' }}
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
      title="新建事件"
      @before-ok="submitCreate"
    >
      <a-form
        :model="createForm"
        layout="vertical"
      >
        <a-form-item
          label="标题"
          required
        >
          <a-input v-model="createForm.title" placeholder="事件标题" />
        </a-form-item>
        <a-form-item label="摘要">
          <a-textarea
            v-model="createForm.summary"
            :rows="3"
            placeholder="事件概述、发现途径"
          />
        </a-form-item>
        <a-form-item label="级别">
          <a-select v-model="createForm.severity">
            <a-option value="p0">P0</a-option>
            <a-option value="p1">P1</a-option>
            <a-option value="p2">P2</a-option>
            <a-option value="p3">P3</a-option>
            <a-option value="info">Info</a-option>
          </a-select>
        </a-form-item>
        <a-form-item label="影响范围">
          <a-input
            v-model="createForm.impact_scope"
            placeholder="受影响应用/资源/用户范围"
          />
        </a-form-item>
      </a-form>
    </a-modal>

    <IncidentDetailDrawer
      v-model:visible="detailVisible"
      :incident-id="activeIncidentId"
      @changed="reload"
    />
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRoute } from 'vue-router'
import { Message } from '@arco-design/web-vue'
import { listIncidents, createIncident, type Incident } from '@/api/incident'
import IncidentDetailDrawer from './components/IncidentDetailDrawer.vue'
import DimensionScopeNote from '@/components/DimensionScopeNote.vue'

const items = ref<Incident[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const createVisible = ref(false)
const detailVisible = ref(false)
const activeIncidentId = ref('')

const filters = reactive({ keyword: '', status: '', severity: '' })
const createForm = reactive({ title: '', summary: '', severity: 'p2', impact_scope: '' })

const pagination = reactive({ total: 0, current: 1, pageSize: pageSize.value, showTotal: true })

async function load() {
  loading.value = true
  try {
    const res = await listIncidents({
      page: page.value,
      page_size: pageSize.value,
      keyword: filters.keyword || undefined,
      status: filters.status || undefined,
      severity: filters.severity || undefined
    })
    items.value = res.items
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
    Message.warning('请填写事件标题')
    return false
  }
  try {
    await createIncident({
      title: createForm.title.trim(),
      summary: createForm.summary,
      severity: createForm.severity,
      impact_scope: createForm.impact_scope
    })
    Message.success('事件已创建')
    createForm.title = ''
    createForm.summary = ''
    reload()
    return true
  } catch {
    return false
  }
}

function openDetail(incidentId: string) {
  activeIncidentId.value = incidentId
  detailVisible.value = true
}

function statusLabel(s: string) {
  return { open: '待处置', mitigating: '处置中', resolved: '已解决', postmortem: '已复盘' }[s] || s
}

function statusColor(s: string) {
  return { open: 'red', mitigating: 'blue', resolved: 'green', postmortem: 'purple' }[s] || 'gray'
}

function severityColor(s: string) {
  return { p0: 'red', p1: 'orange', p2: 'gold', p3: 'blue', info: 'gray' }[s] || 'gray'
}

function formatTime(t: string) {
  return t ? new Date(t).toLocaleString() : '-'
}

const route = useRoute()

onMounted(() => {
  load()
  const focusId = route.query.incident_id
  if (typeof focusId === 'string' && focusId) {
    openDetail(focusId)
  }
})
</script>

<style scoped>
.incidents-page {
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
