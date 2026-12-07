<template>
  <div>
    <div class="panel-toolbar">
      <a-space>
        <a-select
          v-model="filterType"
          placeholder="通道类型"
          allow-clear
          style="width: 180px"
          @change="load"
        >
          <a-option value="webhook">通用 Webhook</a-option>
          <a-option value="wecom_bot">企业微信机器人</a-option>
          <a-option value="dingtalk">钉钉</a-option>
          <a-option value="feishu">飞书</a-option>
          <a-option value="email">邮件</a-option>
          <a-option value="slack">Slack</a-option>
        </a-select>
        <a-button
          type="primary"
          @click="openCreate"
        >
          新建通道
        </a-button>
      </a-space>
    </div>
    <a-table
      :data="items"
      :loading="loading"
      :pagination="pagination"
      row-key="channel_id"
      @page-change="onPageChange"
    >
      <template #columns>
        <a-table-column title="名称" data-index="name" :width="160" />
        <a-table-column title="类型" :width="130">
          <template #cell="{ record }">
            <a-tag>{{ channelTypeLabel(record.channel_type) }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column title="端点（脱敏）" data-index="endpoint_masked" ellipsis tooltip />
        <a-table-column title="状态" :width="90">
          <template #cell="{ record }">
            <a-tag :color="record.enabled ? 'green' : 'gray'">{{ record.enabled ? '启用' : '禁用' }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column title="操作" :width="230">
          <template #cell="{ record }">
            <a-space>
              <a-button size="mini" @click="openEdit(record)">编辑</a-button>
              <a-button size="mini" :status="record.enabled ? 'warning' : 'normal'" @click="toggle(record)">
                {{ record.enabled ? '禁用' : '启用' }}
              </a-button>
              <a-popconfirm content="向该通道发送一条测试消息？" @ok="testSend(record)">
                <a-button size="mini" type="outline">测试</a-button>
              </a-popconfirm>
            </a-space>
          </template>
        </a-table-column>
      </template>
    </a-table>

    <a-modal
      v-model:visible="editorVisible"
      :title="editing ? '编辑通道' : '新建通道'"
      @ok="save"
    >
      <a-form :model="form" layout="vertical">
        <a-form-item label="名称" required>
          <a-input v-model="form.name" placeholder="如：运维值班群机器人" />
        </a-form-item>
        <a-form-item label="类型" required>
          <a-select v-model="form.channel_type" :disabled="!!editing">
            <a-option value="webhook">通用 Webhook</a-option>
            <a-option value="wecom_bot">企业微信机器人</a-option>
            <a-option value="dingtalk">钉钉机器人</a-option>
            <a-option value="feishu">飞书机器人</a-option>
            <a-option value="slack">Slack</a-option>
            <a-option value="email">邮件</a-option>
          </a-select>
        </a-form-item>
        <a-form-item :label="editing ? '端点 URL（留空保持不变）' : '端点 URL'" :required="!editing">
          <a-input v-model="form.endpoint" placeholder="Webhook 地址；机器人 key 属凭据，提交后不回显" />
        </a-form-item>
        <a-form-item
          v-if="form.channel_type === 'dingtalk' || form.channel_type === 'feishu'"
          label="加签密钥（机器人未开启加签可留空）"
        >
          <a-input
            v-model="form.secret_ref"
            placeholder="开启加签时填写密钥本体；凭据级敏感，提交后不回显"
          />
        </a-form-item>
        <a-form-item label="超时（秒）">
          <a-input-number v-model="form.timeout_seconds" :min="1" :max="120" />
        </a-form-item>
        <a-form-item label="描述">
          <a-input v-model="form.description" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import {
  listChannels, createChannel, updateChannel, setChannelEnabled, testChannel,
  type NotificationChannel,
} from '@/api/notifications'

const items = ref<NotificationChannel[]>([])
const loading = ref(false)
const filterType = ref<string>()
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const pagination = reactive({ total, pageSize, showTotal: true })

const editorVisible = ref(false)
const editing = ref<NotificationChannel | null>(null)
const form = reactive({ name: '', channel_type: 'webhook', endpoint: '', secret_ref: '', timeout_seconds: 10, description: '' })

function channelTypeLabel(t: string) {
  return { webhook: 'Webhook', wecom_bot: '企业微信', dingtalk: '钉钉', feishu: '飞书', email: '邮件', slack: 'Slack' }[t] ?? t
}

async function load() {
  loading.value = true
  try {
    const res = await listChannels({ page: page.value, page_size: pageSize.value, channel_type: filterType.value || undefined })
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

function openCreate() {
  editing.value = null
  Object.assign(form, { name: '', channel_type: 'webhook', endpoint: '', timeout_seconds: 10, description: '' })
  editorVisible.value = true
}

function openEdit(record: NotificationChannel) {
  editing.value = record
  Object.assign(form, {
    name: record.name, channel_type: record.channel_type, endpoint: '',
    timeout_seconds: record.timeout_seconds, description: record.description,
  })
  editorVisible.value = true
}

async function save() {
  if (!form.name.trim()) {
    Message.warning('请填写名称')
    return
  }
  if (!editing.value && !form.endpoint.trim()) {
    Message.warning('请填写端点 URL')
    return
  }
  try {
    if (editing.value) {
      await updateChannel(editing.value.channel_id, {
        name: form.name, endpoint: form.endpoint, secret_ref: form.secret_ref || undefined,
        timeout_seconds: form.timeout_seconds, description: form.description,
      })
    } else {
      await createChannel({
        name: form.name, channel_type: form.channel_type, endpoint: form.endpoint,
        secret_ref: form.secret_ref || undefined,
        timeout_seconds: form.timeout_seconds, description: form.description,
      })
    }
    Message.success('已保存')
    editorVisible.value = false
    load()
  } catch {
    // 错误经 request.ts 统一提示
  }
}

async function toggle(record: NotificationChannel) {
  await setChannelEnabled(record.channel_id, !record.enabled)
  Message.success(record.enabled ? '已禁用' : '已启用')
  load()
}

async function testSend(record: NotificationChannel) {
  const res = await testChannel(record.channel_id)
  if (res.status === 'success') {
    Message.success('测试消息发送成功')
  } else {
    Message.error(`发送失败：${res.last_error || '未知错误'}`)
  }
}

onMounted(load)
</script>

<style scoped>
.panel-toolbar {
  margin-bottom: 12px;
}
</style>
