<template>
  <div class="agents-panel">
    <div class="toolbar">
      <a-space>
        <a-input-search
          v-model="query.keyword"
          placeholder="搜索 agent ID"
          style="width: 220px"
          allow-clear
          @search="onSearch"
        />
        <a-input
          v-model="query.medium_id"
          placeholder="介体 ID"
          style="width: 180px"
          allow-clear
          @press-enter="onSearch"
        />
        <a-select
          v-model="query.status"
          placeholder="状态"
          style="width: 140px"
          allow-clear
          @change="onSearch"
        >
          <a-option value="registered">registered</a-option>
          <a-option value="online">online</a-option>
          <a-option value="draining">draining</a-option>
          <a-option value="offline">offline</a-option>
          <a-option value="unhealthy">unhealthy</a-option>
        </a-select>
      </a-space>
      <a-button
        :loading="loading"
        @click="load"
      >刷新</a-button>
    </div>

    <a-table
      :columns="columns"
      :data="items"
      :loading="loading"
      :pagination="false"
      row-key="agent_id"
      size="small"
    >
      <template #status="{ record }">
        <a-tag :color="statusColor(record.status)">
          {{ record.status }}
        </a-tag>
        <a-tag
          v-if="record.disabled"
          size="small"
          color="red"
          style="margin-left: 4px"
        >已禁用</a-tag>
      </template>
      <template #slots="{ record }">
        {{ record.running_tasks }} / {{ record.running_tasks + record.free_slots }}
      </template>
      <template #heartbeat="{ record }">
        {{ formatHeartbeat(record.last_heartbeat) }}
      </template>
      <template #actions="{ record }">
        <a-popconfirm
          :content="record.disabled ? '确认重新启用该代理？' : '禁用后该代理不再接收新租约（进行中租约由 TTL 兜底），确认禁用？'"
          @ok="onToggle(record)"
        >
          <a-button
            size="mini"
            :status="record.disabled ? 'normal' : 'warning'"
            :loading="togglingId === record.agent_id"
          >{{ record.disabled ? '启用' : '禁用' }}</a-button>
        </a-popconfirm>
      </template>
    </a-table>

    <div class="pager-row">
      <a-pagination
        :current="page"
        :page-size="pageSize"
        :total="total"
        size="small"
        show-total
        @change="onPage"
      />
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import { listExecutionAgents, setAgentDisabled, type ExecutionAgent } from '@/api/execution-resources'

const items = ref<ExecutionAgent[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const togglingId = ref('')
const query = reactive({ keyword: '', medium_id: '', status: '' })

const columns = [
  { title: 'Agent ID', dataIndex: 'agent_id', width: 190 },
  { title: '介体', dataIndex: 'medium_id', width: 160 },
  { title: '状态', slotName: 'status', width: 130 },
  { title: '版本', dataIndex: 'version', width: 90 },
  { title: '负载(运行/容量)', slotName: 'slots', width: 120 },
  { title: '最近心跳', slotName: 'heartbeat', width: 160 },
  { title: '操作', slotName: 'actions', width: 100 }
]

async function load() {
  loading.value = true
  try {
    const res = await listExecutionAgents({
      page: page.value,
      page_size: pageSize.value,
      keyword: query.keyword || undefined,
      medium_id: query.medium_id || undefined,
      status: query.status || undefined
    })
    items.value = res.items
    total.value = res.total
  } finally {
    loading.value = false
  }
}

function onSearch() {
  page.value = 1
  load()
}

function onPage(p: number) {
  page.value = p
  load()
}

function statusColor(status: string) {
  if (status === 'online') return 'green'
  if (status === 'offline' || status === 'unhealthy') return 'red'
  if (status === 'draining') return 'orange'
  return 'gray'
}

function formatHeartbeat(ts?: number) {
  if (!ts) return '—'
  const diff = Math.floor(Date.now() / 1000) - ts
  if (diff < 90) return `${diff} 秒前`
  return new Date(ts * 1000).toLocaleString()
}

async function onToggle(record: ExecutionAgent) {
  togglingId.value = record.agent_id
  try {
    await setAgentDisabled(record.agent_id, !record.disabled)
    Message.success(record.disabled ? '已启用' : '已禁用')
    load()
  } finally {
    togglingId.value = ''
  }
}

onMounted(load)
</script>

<style scoped>
.toolbar {
  display: flex;
  justify-content: space-between;
  margin-bottom: 12px;
}
.pager-row {
  display: flex;
  justify-content: flex-end;
  margin-top: 12px;
}
</style>
