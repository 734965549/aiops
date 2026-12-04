<template>
  <div>
    <div class="panel-toolbar">
      <a-button type="primary" @click="openCreate">新建模板</a-button>
    </div>
    <a-table
      :data="items"
      :loading="loading"
      :pagination="pagination"
      row-key="template_id"
      @page-change="onPageChange"
    >
      <template #columns>
        <a-table-column title="名称" data-index="name" :width="160" />
        <a-table-column title="类型" :width="110">
          <template #cell="{ record }">
            <a-tag>{{ record.channel_type }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column title="标题模板" data-index="title_template" ellipsis tooltip />
        <a-table-column title="状态" :width="90">
          <template #cell="{ record }">
            <a-tag :color="record.enabled ? 'green' : 'gray'">{{ record.enabled ? '启用' : '禁用' }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column title="操作" :width="150">
          <template #cell="{ record }">
            <a-space>
              <a-button size="mini" @click="openEdit(record)">编辑</a-button>
              <a-button size="mini" @click="toggle(record)">{{ record.enabled ? '禁用' : '启用' }}</a-button>
            </a-space>
          </template>
        </a-table-column>
      </template>
    </a-table>

    <a-modal
      v-model:visible="editorVisible"
      :title="editing ? '编辑模板' : '新建模板'"
      @ok="save"
    >
      <a-form :model="form" layout="vertical">
        <a-form-item label="名称" required>
          <a-input v-model="form.name" />
        </a-form-item>
        <a-form-item label="通道类型" required>
          <a-select v-model="form.channel_type" :disabled="!!editing">
            <a-option value="webhook">通用 Webhook</a-option>
            <a-option value="wecom_bot">企业微信机器人</a-option>
          </a-select>
        </a-form-item>
        <a-form-item label="标题模板" required>
          <a-input v-model="form.title_template" placeholder="支持 {key} 占位符，如 [{severity}] {title}" />
        </a-form-item>
        <a-form-item label="正文模板" required>
          <a-textarea v-model="form.body_template" :auto-size="{ minRows: 4 }" placeholder="支持 {key} 占位符" />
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
  listTemplates, createTemplate, updateTemplate, setTemplateEnabled,
  type NotificationTemplate,
} from '@/api/notifications'

const items = ref<NotificationTemplate[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const pagination = reactive({ total, pageSize, showTotal: true })

const editorVisible = ref(false)
const editing = ref<NotificationTemplate | null>(null)
const form = reactive({ name: '', channel_type: 'webhook', title_template: '', body_template: '', description: '' })

async function load() {
  loading.value = true
  try {
    const res = await listTemplates({ page: page.value, page_size: pageSize.value })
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
  Object.assign(form, { name: '', channel_type: 'webhook', title_template: '', body_template: '', description: '' })
  editorVisible.value = true
}

function openEdit(record: NotificationTemplate) {
  editing.value = record
  Object.assign(form, {
    name: record.name, channel_type: record.channel_type,
    title_template: record.title_template, body_template: record.body_template, description: record.description,
  })
  editorVisible.value = true
}

async function save() {
  if (!form.name.trim() || !form.title_template.trim() || !form.body_template.trim()) {
    Message.warning('请填写名称与模板内容')
    return
  }
  try {
    if (editing.value) {
      await updateTemplate(editing.value.template_id, {
        name: form.name, title_template: form.title_template, body_template: form.body_template, description: form.description,
      })
    } else {
      await createTemplate({ ...form })
    }
    Message.success('已保存')
    editorVisible.value = false
    load()
  } catch {
    // 错误经 request.ts 统一提示
  }
}

async function toggle(record: NotificationTemplate) {
  await setTemplateEnabled(record.template_id, !record.enabled)
  Message.success(record.enabled ? '已禁用' : '已启用')
  load()
}

onMounted(load)
</script>

<style scoped>
.panel-toolbar {
  margin-bottom: 12px;
}
</style>
