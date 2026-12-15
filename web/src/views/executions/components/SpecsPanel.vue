<template>
  <div class="specs-panel">
    <a-alert
      type="info"
      style="margin-bottom: 12px"
    >
      命令规格是受控命令模板：模板中的 <code>{参数}</code> 在执行时按 schema 校验渲染，静态文本与参数值均禁止 shell 元字符。
      新建规格默认禁用，须显式启用；规格更新/禁用不回溯已物化任务（步骤已快照模板）。
    </a-alert>
    <div class="toolbar">
      <a-select
        v-model="enabledFilter"
        placeholder="状态"
        style="width: 120px"
        allow-clear
        @change="onSearch"
      >
        <a-option value="true">启用</a-option>
        <a-option value="false">禁用</a-option>
      </a-select>
      <a-button
        type="primary"
        @click="modal?.openCreate()"
      >
        新建规格
      </a-button>
    </div>
    <a-table
      :columns="columns"
      :data="items"
      :loading="loading"
      :pagination="false"
      row-key="command_spec_id"
      size="small"
    >
      <template #medium_types="{ record }">
        <a-space wrap>
          <a-tag
            v-for="t in record.medium_types || []"
            :key="t"
            size="small"
          >{{ t }}</a-tag>
        </a-space>
      </template>
      <template #risk="{ record }">
        <a-tag :color="riskColor(record.risk_level)">{{ record.risk_level }}</a-tag>
      </template>
      <template #enabled="{ record }">
        <a-tag :color="record.enabled ? 'green' : 'gray'">
          {{ record.enabled ? '启用' : '禁用' }}
        </a-tag>
      </template>
      <template #template="{ record }">
        <code class="tpl">{{ record.command_template }}</code>
      </template>
      <template #actions="{ record }">
        <a-space>
          <a-button
            size="mini"
            @click="modal?.openEdit(record)"
          >编辑</a-button>
          <a-popconfirm
            :content="record.enabled ? '禁用后新任务与 Runbook 展开将拒绝引用该规格（在途任务不受影响），确认禁用？' : '确认启用该规格？'"
            @ok="onToggle(record)"
          >
            <a-button
              size="mini"
              :status="record.enabled ? 'warning' : 'normal'"
              :loading="togglingId === record.command_spec_id"
            >{{ record.enabled ? '禁用' : '启用' }}</a-button>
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
    <SpecFormModal
      ref="modal"
      @saved="load"
    />
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import {
  listCommandSpecs,
  setCommandSpecEnabled,
  type CommandSpec
} from '@/api/execution-resources'
import SpecFormModal from './SpecFormModal.vue'

const items = ref<CommandSpec[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const togglingId = ref('')
const enabledFilter = ref('')
const modal = ref<InstanceType<typeof SpecFormModal> | null>(null)

const columns = [
  { title: '规格 ID', dataIndex: 'command_spec_id', width: 190 },
  { title: '名称', dataIndex: 'name', width: 140 },
  { title: '介体类型', slotName: 'medium_types', width: 140 },
  { title: '风险', slotName: 'risk', width: 90 },
  { title: '命令模板', slotName: 'template' },
  { title: '超时(s)', dataIndex: 'timeout_seconds', width: 80 },
  { title: '状态', slotName: 'enabled', width: 70 },
  { title: '操作', slotName: 'actions', width: 150 }
]

async function load() {
  loading.value = true
  try {
    const params: { page: number; page_size: number; enabled?: boolean } = {
      page: page.value,
      page_size: pageSize.value
    }
    if (enabledFilter.value !== '') {
      params.enabled = enabledFilter.value === 'true'
    }
    const res = await listCommandSpecs(params)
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

function riskColor(risk: string) {
  if (risk === 'critical' || risk === 'high') return 'red'
  if (risk === 'medium') return 'orange'
  return 'green'
}

async function onToggle(record: CommandSpec) {
  togglingId.value = record.command_spec_id
  try {
    await setCommandSpecEnabled(record.command_spec_id, !record.enabled)
    Message.success(record.enabled ? '已禁用' : '已启用')
    load()
  } finally {
    togglingId.value = ''
  }
}

onMounted(load)
</script>

<style scoped>
.tpl {
  font-size: 12px;
  word-break: break-all;
}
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
