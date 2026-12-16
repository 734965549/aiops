<template>
  <div class="page-shell">
    <PageHeader
      title="Runbook 预案"
      description="维护结构化处置步骤、风险等级与告警匹配规则。"
    >
      <template #actions>
        <a-space>
          <a-button
            type="primary"
            @click="openCreate"
          >
            新建模板
          </a-button>
          <a-button
            :loading="loading"
            @click="loadTemplates"
          >
            刷新
          </a-button>
        </a-space>
      </template>
    </PageHeader>
    <a-card
      :bordered="false"
      class="page-card"
    >
      <div class="data-panel-heading">
        <h3 class="data-panel-title">
          预案模板
          <span class="data-panel-count">共 {{ pagination.total }} 条</span>
        </h3>
      </div>

      <a-table
        class="page-table"
        :columns="columns"
        :data="templates"
        :loading="loading"
        row-key="template_id"
        :pagination="pagination"
        @page-change="onPageChange"
      >
        <template #enabled="{ record }">
          <a-switch
            :model-value="record.enabled"
            :loading="togglingId === record.template_id"
            @change="(v: string | number | boolean) => onToggleEnabled(record, Boolean(v))"
          />
        </template>
        <template #risk_level="{ record }">
          <a-tag>{{ record.risk_level }}</a-tag>
        </template>
        <template #actions="{ record }">
          <a-space :size="4">
            <a-link @click="openDetail(record.template_id)">
              详情
            </a-link>
            <a-link @click="openEdit(record)">
              编辑
            </a-link>
            <a-popconfirm
              content="删除为软停用：不再参与推荐与新建执行，历史任务保留。确定删除？"
              @ok="onDelete(record)"
            >
              <a-link status="danger">
                删除
              </a-link>
            </a-popconfirm>
          </a-space>
        </template>
      </a-table>
    </a-card>

    <a-drawer
      v-model:visible="detailVisible"
      :width="640"
      :title="detail?.template.name || '预案详情'"
      unmount-on-close
    >
      <template v-if="detail">
        <a-descriptions
          :column="1"
          bordered
          size="small"
        >
          <a-descriptions-item label="描述">
            {{ detail.template.description || '—' }}
          </a-descriptions-item>
          <a-descriptions-item label="匹配">
            告警 {{ detail.template.match_alert_name || '*' }} /
            资源 {{ detail.template.match_resource_type || '*' }} /
            环境 {{ detail.template.match_environment || '*' }}
          </a-descriptions-item>
          <a-descriptions-item label="并发度上限">
            {{ detail.template.max_parallel ? detail.template.max_parallel : '不限' }}
          </a-descriptions-item>
        </a-descriptions>
        <a-table
          :columns="stepColumns"
          :data="detail.steps"
          :pagination="false"
          row-key="step_id"
          size="small"
          style="margin-top: 16px"
        >
          <template #depends_on="{ record }">
            <span v-if="record.depends_on && record.depends_on.length">{{ record.depends_on.map((o: number) => '#' + o).join(', ') }}</span>
            <span v-else>-</span>
          </template>
          <template #flow_control="{ record }">
            <a-tag
              v-if="record.continue_on_fail"
              size="small"
              color="gold"
            >
              失败容忍
            </a-tag>
            <a-tooltip
              v-if="record.condition"
              :content="JSON.stringify(record.condition)"
            >
              <a-tag
                size="small"
                color="cyan"
              >
                有条件
              </a-tag>
            </a-tooltip>
            <span v-if="!record.continue_on_fail && !record.condition">-</span>
          </template>
          <template #medium_selector="{ record }">
            <span v-if="record.medium_selector && record.medium_selector.medium_type">
              {{ record.medium_selector.medium_type }}<template v-if="record.medium_selector.environment">@{{ record.medium_selector.environment }}</template>
            </span>
            <span v-else>-</span>
          </template>
        </a-table>
      </template>
    </a-drawer>

    <TemplateFormDrawer
      v-model:visible="formVisible"
      :editing="editingTemplate"
      @saved="loadTemplates"
    />
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import * as runbookApi from '@/api/runbook'
import type { RunbookTemplate, RunbookTemplateDetail } from '@/api/runbook'
import PageHeader from '@/components/PageHeader.vue'
import TemplateFormDrawer from './components/TemplateFormDrawer.vue'

const templates = ref<RunbookTemplate[]>([])
const detail = ref<RunbookTemplateDetail | null>(null)
const loading = ref(false)
const detailVisible = ref(false)
const togglingId = ref('')

const pagination = reactive({
  current: 1,
  pageSize: 20,
  total: 0,
  showTotal: true
})

const columns = [
  { title: '名称', dataIndex: 'name', ellipsis: true },
  { title: '风险', slotName: 'risk_level', width: 90 },
  { title: '操作类型', dataIndex: 'operation_type', width: 100 },
  { title: '启用', slotName: 'enabled', width: 90 },
  { title: '匹配告警', dataIndex: 'match_alert_name', width: 120 },
  { title: '环境', dataIndex: 'match_environment', width: 80 },
  { title: '操作', slotName: 'actions', width: 150 }
]

const stepColumns = [
  { title: '#', dataIndex: 'step_order', width: 50 },
  { title: '步骤', dataIndex: 'name' },
  { title: '动作', dataIndex: 'action_type', width: 100 },
  { title: '风险', dataIndex: 'risk_level', width: 80 },
  { title: '命令规格', dataIndex: 'command_spec_id', width: 130 },
  { title: '介体选择', slotName: 'medium_selector', width: 170 },
  { title: '依赖', slotName: 'depends_on', width: 90 },
  { title: '编排', slotName: 'flow_control', width: 140 }
]

async function loadTemplates() {
  loading.value = true
  try {
    const res = await runbookApi.listRunbookTemplates({
      page: pagination.current,
      page_size: pagination.pageSize
    })
    templates.value = res.items
    pagination.total = res.total
  } finally {
    loading.value = false
  }
}

function onPageChange(page: number) {
  pagination.current = page
  loadTemplates()
}

async function openDetail(templateId: string) {
  detailVisible.value = true
  detail.value = await runbookApi.getRunbookTemplate(templateId)
}

async function onToggleEnabled(record: RunbookTemplate, enabled: boolean) {
  togglingId.value = record.template_id
  try {
    const full = await runbookApi.getRunbookTemplate(record.template_id)
    await runbookApi.updateRunbookTemplate(record.template_id, {
      ...full.template,
      enabled,
      steps: full.steps.map((s) => ({
        step_order: s.step_order,
        name: s.name,
        action_type: s.action_type,
        risk_level: s.risk_level,
        dry_run_supported: s.dry_run_supported,
        default_dry_run: s.default_dry_run,
        parameter_schema: s.parameter_schema,
        default_parameters: s.default_parameters,
        rollback_plan: s.rollback_plan,
        timeout_seconds: s.timeout_seconds,
        command_spec_id: s.command_spec_id,
        medium_selector: s.medium_selector
      }))
    })
    Message.success(enabled ? '已启用' : '已停用')
    await loadTemplates()
  } finally {
    togglingId.value = ''
  }
}

const formVisible = ref(false)
const editingTemplate = ref<RunbookTemplate | null>(null)

function openCreate() {
  editingTemplate.value = null
  formVisible.value = true
}

function openEdit(record: RunbookTemplate) {
  editingTemplate.value = record
  formVisible.value = true
}

async function onDelete(record: RunbookTemplate) {
  try {
    await runbookApi.deleteRunbookTemplate(record.template_id)
    Message.success('模板已停用')
    await loadTemplates()
  } catch {
    /* 错误提示由拦截器统一处理。 */
  }
}

onMounted(loadTemplates)
</script>

