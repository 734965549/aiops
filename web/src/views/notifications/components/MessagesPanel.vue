<template>
  <div>
    <div class="panel-toolbar">
      <a-space>
        <a-select
          v-model="filterStatus"
          placeholder="状态"
          allow-clear
          style="width: 140px"
          @change="load"
        >
          <a-option value="success">成功</a-option>
          <a-option value="failed">失败</a-option>
          <a-option value="pending">待发送</a-option>
          <a-option value="sending">发送中</a-option>
        </a-select>
        <a-input
          v-model="filterSourceType"
          placeholder="来源类型"
          allow-clear
          style="width: 200px"
          @change="load"
        />
        <a-button @click="load">刷新</a-button>
      </a-space>
    </div>
    <a-table
      :data="items"
      :loading="loading"
      :pagination="pagination"
      row-key="message_id"
      @page-change="onPageChange"
    >
      <template #columns>
        <a-table-column title="标题" data-index="title" ellipsis tooltip :width="200" />
        <a-table-column title="状态" :width="90">
          <template #cell="{ record }">
            <a-tag :color="statusColor(record.status)">{{ statusLabel(record.status) }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column title="来源" :width="170">
          <template #cell="{ record }">
            {{ record.source_type }}<span v-if="record.source_id" class="source-id">/{{ record.source_id.slice(0, 8) }}</span>
          </template>
        </a-table-column>
        <a-table-column title="尝试" data-index="attempts" :width="70" />
        <a-table-column title="时间" :width="170">
          <template #cell="{ record }">
            {{ formatTime(record.created_at) }}
          </template>
        </a-table-column>
        <a-table-column title="操作" :width="150">
          <template #cell="{ record }">
            <a-space>
              <a-button size="mini" @click="preview(record)">详情</a-button>
              <a-button
                v-if="record.status === 'failed'"
                size="mini"
                status="warning"
                @click="resend(record)"
              >
                重发
              </a-button>
            </a-space>
          </template>
        </a-table-column>
      </template>
    </a-table>

    <a-modal v-model:visible="previewVisible" title="发送记录详情" :footer="false" width="640px">
      <a-descriptions v-if="current" :column="1" bordered>
        <a-descriptions-item label="标题">{{ current.title || '（空）' }}</a-descriptions-item>
        <a-descriptions-item label="状态">
          <a-tag :color="statusColor(current.status)">{{ statusLabel(current.status) }}</a-tag>
          <span v-if="current.last_error" class="error-text">　{{ current.last_error }}</span>
        </a-descriptions-item>
        <a-descriptions-item label="内容">
          <pre class="content-preview">{{ current.content }}</pre>
        </a-descriptions-item>
        <a-descriptions-item label="来源">{{ current.source_type }} / {{ current.source_id || '-' }}</a-descriptions-item>
        <a-descriptions-item label="尝试次数">{{ current.attempts }}</a-descriptions-item>
      </a-descriptions>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import { listMessages, resendMessage, type NotificationMessage } from '@/api/notifications'

const items = ref<NotificationMessage[]>([])
const loading = ref(false)
const filterStatus = ref<string>()
const filterSourceType = ref('')
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const pagination = reactive({ total, pageSize, showTotal: true })

const previewVisible = ref(false)
const current = ref<NotificationMessage | null>(null)

function statusColor(s: string) {
  return { success: 'green', failed: 'red', pending: 'gray', sending: 'blue' }[s] ?? 'gray'
}

function statusLabel(s: string) {
  return { success: '成功', failed: '失败', pending: '待发送', sending: '发送中' }[s] ?? s
}

function formatTime(raw: string) {
  if (!raw) return '-'
  return new Date(raw).toLocaleString()
}

async function load() {
  loading.value = true
  try {
    const res = await listMessages({
      page: page.value, page_size: pageSize.value,
      status: filterStatus.value || undefined,
      source_type: filterSourceType.value || undefined,
    })
    items.value = res.items ?? []
    total.value = res.total ?? 0
  } finally {
    loading.value = false
  }
}

function onPageChange(next: number) {
  page.value = next
  load()
}

function preview(record: NotificationMessage) {
  current.value = record
  previewVisible.value = true
}

async function resend(record: NotificationMessage) {
  const res = await resendMessage(record.message_id)
  if (res.status === 'success') {
    Message.success('重发成功')
  } else {
    Message.error(`重发仍失败：${res.last_error || '未知错误'}`)
  }
  load()
}

onMounted(load)
</script>

<style scoped>
.panel-toolbar {
  margin-bottom: 12px;
}

.content-preview {
  max-height: 240px;
  overflow: auto;
  white-space: pre-wrap;
  margin: 0;
}

.error-text {
  color: rgb(var(--red-6));
}

.source-id {
  color: var(--color-text-3);
}
</style>
