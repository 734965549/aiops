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
        <a-space :size="4">
          <a-button
            size="mini"
            @click="openTokens(record)"
          >Token</a-button>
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
        </a-space>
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

    <a-modal
      v-model:visible="tokenModalVisible"
      :title="`Agent Token — ${tokenAgent?.agent_id ?? ''}`"
      :footer="false"
      width="860px"
      unmount-on-close
    >
      <a-alert
        type="info"
        style="margin-bottom: 8px"
      >凭证清单永不输出明文/哈希；吊销立即生效且不可恢复。锁定恢复路径：删除 agent token 文件重新注册。</a-alert>
      <a-table
        :columns="tokenColumns"
        :data="tokenItems"
        :loading="tokenLoading"
        :pagination="false"
        row-key="token_ref_id"
        size="small"
      >
        <template #token_ref_id="{ record }">
          <span class="mono">{{ record.token_ref_id }}</span>
        </template>
        <template #tstatus="{ record }">
          <a-tag :color="tokenStatusColor(record.status)">
            {{ tokenStatusLabel(record.status) }}
          </a-tag>
        </template>
        <template #issued="{ record }">
          {{ formatTokenTime(record.issued_at) }}
        </template>
        <template #expires="{ record }">
          {{ formatTokenTime(record.expires_at) }}
        </template>
        <template #rotation="{ record }">
          <template v-if="record.status === 'superseded'">
            宽限至 {{ formatTokenTime(record.grace_expires_at) }}<template v-if="record.replaced_by"><br>接替: {{ record.replaced_by }}</template>
          </template>
          <template v-else-if="record.status === 'revoked'">
            {{ formatTokenTime(record.revoked_at) }}<template v-if="record.revoke_reason"><br>{{ record.revoke_reason }}</template>
          </template>
          <template v-else>—</template>
        </template>
        <template #tactions="{ record }">
          <a-popconfirm
            v-if="record.status !== 'revoked'"
            type="warning"
            :content="buildRevokeConfirmContent(record, tokenItems)"
            @ok="onRevoke(record)"
          >
            <a-button
              size="mini"
              status="danger"
              :loading="revokingRef === record.token_ref_id"
            >吊销</a-button>
          </a-popconfirm>
          <span v-else>—</span>
        </template>
      </a-table>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import {
  listExecutionAgents,
  setAgentDisabled,
  listAgentTokens,
  revokeAgentToken,
  type ExecutionAgent,
  type AgentToken
} from '@/api/execution-resources'
import {
  tokenStatusLabel,
  tokenStatusColor,
  buildRevokeConfirmContent,
  formatTokenTime,
  revokeFeedback
} from '../composables/agentTokenLogic'

const items = ref<ExecutionAgent[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const togglingId = ref('')
const query = reactive({ keyword: '', medium_id: '', status: '' })

const tokenModalVisible = ref(false)
const tokenAgent = ref<ExecutionAgent | null>(null)
const tokenItems = ref<AgentToken[]>([])
const tokenLoading = ref(false)
const revokingRef = ref('')

const columns = [
  { title: 'Agent ID', dataIndex: 'agent_id', width: 190 },
  { title: '介体', dataIndex: 'medium_id', width: 160 },
  { title: '状态', slotName: 'status', width: 130 },
  { title: '版本', dataIndex: 'version', width: 90 },
  { title: '负载(运行/容量)', slotName: 'slots', width: 120 },
  { title: '最近心跳', slotName: 'heartbeat', width: 160 },
  { title: '操作', slotName: 'actions', width: 150 }
]

const tokenColumns = [
  { title: '凭证 ID', slotName: 'token_ref_id', width: 200 },
  { title: '状态', slotName: 'tstatus', width: 90 },
  { title: '签发时间', slotName: 'issued', width: 150 },
  { title: '过期时间', slotName: 'expires', width: 150 },
  { title: '宽限/吊销信息', slotName: 'rotation' },
  { title: '操作', slotName: 'tactions', width: 80 }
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

async function openTokens(record: ExecutionAgent) {
  tokenAgent.value = record
  tokenModalVisible.value = true
  await loadTokens()
}

async function loadTokens() {
  if (!tokenAgent.value) return
  tokenLoading.value = true
  try {
    tokenItems.value = await listAgentTokens(tokenAgent.value.agent_id)
  } finally {
    tokenLoading.value = false
  }
}

async function onRevoke(record: AgentToken) {
  if (!tokenAgent.value) return
  revokingRef.value = record.token_ref_id
  try {
    const res = await revokeAgentToken(tokenAgent.value.agent_id, record.token_ref_id)
    const fb = revokeFeedback(res.remaining_active)
    if (fb.type === 'warning') {
      Message.warning(fb.text)
    } else {
      Message.success(fb.text)
    }
    await loadTokens()
  } finally {
    revokingRef.value = ''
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
.mono {
  font-family: monospace;
  font-size: 12px;
}
</style>
