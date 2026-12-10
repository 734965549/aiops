<template>
  <div class="media-panel">
    <div class="toolbar">
      <a-space>
        <a-input-search
          v-model="query.keyword"
          placeholder="搜索名称/介体 ID"
          style="width: 240px"
          allow-clear
          @search="onSearch"
        />
        <a-select
          v-model="query.medium_type"
          placeholder="类型"
          style="width: 180px"
          allow-clear
          @change="onSearch"
        >
          <a-option value="jumpbox">jumpbox</a-option>
          <a-option value="target_host">target_host</a-option>
          <a-option value="kubernetes_pod">kubernetes_pod</a-option>
          <a-option value="cloud_run_command">cloud_run_command</a-option>
          <a-option value="database_readonly">database_readonly</a-option>
        </a-select>
        <a-input
          v-model="query.environment"
          placeholder="环境"
          style="width: 120px"
          allow-clear
          @press-enter="onSearch"
        />
      </a-space>
      <a-button
        type="primary"
        @click="openCreate"
      >
        新建介体
      </a-button>
    </div>

    <a-table
      :columns="columns"
      :data="items"
      :loading="loading"
      :pagination="false"
      row-key="medium_id"
      size="small"
    >
      <template #enabled="{ record }">
        <a-tag :color="record.enabled ? 'green' : 'gray'">
          {{ record.enabled ? '启用' : '禁用' }}
        </a-tag>
      </template>
      <template #health="{ record }">
        <a-tag :color="healthColor(record.health_status)">
          {{ record.health_status }}
        </a-tag>
      </template>
      <template #capabilities="{ record }">
        <a-space wrap>
          <a-tag
            v-for="cap in record.capabilities || []"
            :key="cap"
            size="small"
          >{{ cap }}</a-tag>
          <span v-if="!record.capabilities?.length">—</span>
        </a-space>
      </template>
      <template #actions="{ record }">
        <a-space>
          <a-button
            size="mini"
            @click="openEdit(record)"
          >编辑</a-button>
          <a-popconfirm
            :content="record.enabled ? '禁用后该介体不再参与 lease 匹配，确认禁用？' : '确认启用该介体？'"
            @ok="onToggle(record)"
          >
            <a-button
              size="mini"
              :status="record.enabled ? 'warning' : 'normal'"
              :loading="togglingId === record.medium_id"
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

    <a-modal
      v-model:visible="modalVisible"
      :title="editing ? '编辑介体' : '新建介体'"
      :width="640"
      unmount-on-close
      @ok="onSave"
    >
      <a-form
        :model="form"
        layout="vertical"
      >
        <a-form-item
          v-if="!editing"
          label="介体 ID（留空自动生成）"
        >
          <a-input
            v-model="form.medium_id"
            placeholder="med-..."
          />
        </a-form-item>
        <a-form-item
          label="名称"
          required
        >
          <a-input v-model="form.name" />
        </a-form-item>
        <a-form-item
          v-if="!editing"
          label="类型"
          required
        >
          <a-select v-model="form.medium_type">
            <a-option value="jumpbox">jumpbox</a-option>
            <a-option value="target_host">target_host</a-option>
            <a-option value="kubernetes_pod">kubernetes_pod</a-option>
            <a-option value="cloud_run_command">cloud_run_command</a-option>
            <a-option value="database_readonly">database_readonly</a-option>
          </a-select>
        </a-form-item>
        <a-form-item
          v-if="!editing"
          label="环境"
        >
          <a-input
            v-model="form.environment"
            placeholder="prod / staging"
          />
        </a-form-item>
        <a-form-item label="区域">
          <a-input v-model="form.region" />
        </a-form-item>
        <a-form-item
          v-if="form.medium_type === 'cloud_run_command' || form.medium_type === 'kubernetes_pod' || form.medium_type === 'database_readonly'"
          label="集成账号 ID"
          required
        >
          <a-input
            v-model="form.integration_account_id"
            :placeholder="accountPlaceholder()"
          />
        </a-form-item>
        <a-form-item label="网络域">
          <a-input v-model="form.network_zone" />
        </a-form-item>
        <a-form-item label="能力标签（逗号分隔）">
          <a-input
            v-model="capabilitiesText"
            placeholder="shell, systemd, kubectl"
          />
        </a-form-item>
        <a-form-item label="允许的命令规格 ID（逗号分隔，留空不限制）">
          <a-input v-model="allowedIdsText" />
        </a-form-item>
        <a-form-item label="最高风险等级">
          <a-select v-model="form.max_risk_level">
            <a-option value="low">low</a-option>
            <a-option value="medium">medium</a-option>
            <a-option value="high">high</a-option>
            <a-option value="critical">critical</a-option>
          </a-select>
        </a-form-item>
        <a-form-item label="描述">
          <a-textarea
            v-model="form.description"
            :auto-size="{ minRows: 2 }"
          />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import {
  listMedia,
  createMedium,
  updateMedium,
  setMediumEnabled,
  type ExecutionMedium
} from '@/api/execution-resources'

const items = ref<ExecutionMedium[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const togglingId = ref('')
const query = reactive({ keyword: '', medium_type: '', environment: '' })

const columns = [
  { title: '介体 ID', dataIndex: 'medium_id', width: 170 },
  { title: '名称', dataIndex: 'name' },
  { title: '类型', dataIndex: 'medium_type', width: 130 },
  { title: '环境', dataIndex: 'environment', width: 90 },
  { title: '状态', slotName: 'enabled', width: 70 },
  { title: '健康', slotName: 'health', width: 90 },
  { title: '能力', slotName: 'capabilities' },
  { title: '最高风险', dataIndex: 'max_risk_level', width: 90 },
  { title: '操作', slotName: 'actions', width: 150 }
]

async function load() {
  loading.value = true
  try {
    const res = await listMedia({
      page: page.value,
      page_size: pageSize.value,
      keyword: query.keyword || undefined,
      medium_type: query.medium_type || undefined,
      environment: query.environment || undefined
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

function healthColor(status: string) {
  if (status === 'online') return 'green'
  if (status === 'offline') return 'red'
  return 'gray'
}

// ---- 创建/编辑 ----
const modalVisible = ref(false)
const editing = ref<ExecutionMedium | null>(null)
const form = reactive({
  medium_id: '',
  name: '',
  medium_type: 'jumpbox',
  environment: '',
  region: '',
  network_zone: '',
  max_risk_level: 'medium',
  description: ''
,
  integration_account_id: ''
})
const capabilitiesText = ref('')
const allowedIdsText = ref('')

function splitCsv(text: string): string[] {
  return text.split(/[,，]/).map((s) => s.trim()).filter(Boolean)
}

function openCreate() {
  editing.value = null
  Object.assign(form, {
    medium_id: '', name: '', medium_type: 'jumpbox', environment: '',
    region: '', network_zone: '', max_risk_level: 'medium', description: ''
  })
  capabilitiesText.value = ''
  allowedIdsText.value = ''
  modalVisible.value = true
}

function openEdit(record: ExecutionMedium) {
  editing.value = record
  Object.assign(form, {
    medium_id: record.medium_id, name: record.name, medium_type: record.medium_type,
    environment: record.environment, region: record.region, network_zone: record.network_zone,
    max_risk_level: record.max_risk_level, description: record.description || ''
  })
  capabilitiesText.value = (record.capabilities || []).join(', ')
  allowedIdsText.value = (record.allowed_command_ids || []).join(', ')
  modalVisible.value = true
}

async function onSave() {
  if (!form.name.trim()) {
    Message.warning('名称必填')
    return
  }
  try {
    if (editing.value) {
      await updateMedium(editing.value.medium_id, {
        name: form.name.trim(),
        description: form.description.trim(),
        region: form.region.trim(),
        network_zone: form.network_zone.trim(),
        capabilities: splitCsv(capabilitiesText.value),
        allowed_command_ids: splitCsv(allowedIdsText.value),
        max_risk_level: form.max_risk_level
      })
      Message.success('已更新')
    } else {
      await createMedium({
        medium_id: form.medium_id.trim() || undefined,
        name: form.name.trim(),
        medium_type: form.medium_type,
        environment: form.environment.trim(),
        region: form.region.trim(),
        network_zone: form.network_zone.trim(),
        integration_account_id: form.integration_account_id.trim() || undefined,
        capabilities: splitCsv(capabilitiesText.value),
        allowed_command_ids: splitCsv(allowedIdsText.value),
        max_risk_level: form.max_risk_level,
        description: form.description.trim()
      })
      Message.success('已创建')
    }
    modalVisible.value = false
    load()
  } catch {
    // request.ts 已提示
  }
}

async function onToggle(record: ExecutionMedium) {
  togglingId.value = record.medium_id
  try {
    await setMediumEnabled(record.medium_id, !record.enabled)
    Message.success(record.enabled ? '已禁用' : '已启用')
    load()
  } finally {
    togglingId.value = ''
  }
}

onMounted(load)

// accountPlaceholder 按介质类型给出账号形态提示（批次 12 扩展 database_readonly）。
function accountPlaceholder() {
  if (form.medium_type === 'kubernetes_pod') {
    return 'kubernetes 账号 ID（kubeconfig 凭据，集成页复制）'
  }
  if (form.medium_type === 'database_readonly') {
    return 'postgresql/mysql 账号 ID（集成页复制；ak_sk=用户名/密码语义）'
  }
  return 'integration 云账号 ID（华为云 AK/SK，集成页复制）'
}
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
