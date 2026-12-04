<template>
  <div class="specs-panel">
    <a-alert
      type="info"
      style="margin-bottom: 12px"
    >
      命令规格为服务端受控命令模板（migration 种子，当前只读，无管理写接口）。命令模板中的 <code>{参数}</code> 在执行时按 schema 校验渲染，禁止 shell 元字符。
    </a-alert>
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
import { onMounted, ref } from 'vue'
import { listCommandSpecs, type CommandSpec } from '@/api/execution-resources'

const items = ref<CommandSpec[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)

const columns = [
  { title: '规格 ID', dataIndex: 'command_spec_id', width: 190 },
  { title: '名称', dataIndex: 'name', width: 150 },
  { title: '介体类型', slotName: 'medium_types', width: 150 },
  { title: '风险', slotName: 'risk', width: 90 },
  { title: '命令模板', slotName: 'template' },
  { title: '超时(s)', dataIndex: 'timeout_seconds', width: 80 },
  { title: '状态', slotName: 'enabled', width: 70 }
]

async function load() {
  loading.value = true
  try {
    const res = await listCommandSpecs({ page: page.value, page_size: pageSize.value })
    items.value = res.items
    total.value = res.total
  } finally {
    loading.value = false
  }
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

onMounted(load)
</script>

<style scoped>
.tpl {
  font-size: 12px;
  word-break: break-all;
}
.pager-row {
  display: flex;
  justify-content: flex-end;
  margin-top: 12px;
}
</style>
