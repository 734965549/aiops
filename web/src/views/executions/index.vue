<template>
  <div class="page-shell">
    <PageHeader
      title="自动化执行"
      description="跟踪任务状态、执行步骤与结果，中高风险动作必须经过人工确认。"
    >
      <template #actions>
        <a-button
          :loading="loadingList"
          @click="loadTasks"
        >
          刷新
        </a-button>
      </template>
    </PageHeader>
    <DimensionScopeNote :supports="['environment']" />

    <a-card
      :bordered="false"
      class="page-card"
    >
      <a-form
        :model="filters"
        layout="inline"
        class="filter-form"
      >
        <a-form-item label="关键词">
          <a-input
            v-model="filters.keyword"
            allow-clear
            placeholder="任务名 / 目标"
            style="width: 200px"
            @press-enter="onSearch"
          />
        </a-form-item>
        <a-form-item label="状态">
          <a-select
            v-model="filters.status"
            allow-clear
            placeholder="全部"
            style="width: 140px"
            :options="statusOptions"
          />
        </a-form-item>
        <a-form-item label="来源">
          <a-select
            v-model="filters.source_type"
            allow-clear
            placeholder="全部"
            style="width: 140px"
            :options="sourceTypeOptions"
          />
        </a-form-item>
        <a-form-item>
          <a-space>
            <a-button
              type="primary"
              @click="onSearch"
            >
              查询
            </a-button>
            <a-button @click="onResetFilters">
              重置
            </a-button>
          </a-space>
        </a-form-item>
      </a-form>

      <div class="data-panel-heading">
        <h3 class="data-panel-title">
          执行任务
          <span class="data-panel-count">共 {{ pagination.total }} 条</span>
        </h3>
        <span class="text-muted">中高风险需输入 CONFIRM</span>
      </div>

      <a-table
        class="page-table"
        :columns="columns"
        :data="tasks"
        :loading="loadingList"
        row-key="id"
        :pagination="pagination"
        @page-change="onPageChange"
        @page-size-change="onPageSizeChange"
        @row-click="onRowClick"
      >
        <template #status="{ record }">
          <a-tag :color="statusColor(record.status)">
            {{ statusLabel(record.status) }}
          </a-tag>
        </template>
        <template #risk_level="{ record }">
          <a-tag>{{ record.risk_level }}</a-tag>
        </template>
        <template #source="{ record }">
          {{ sourceLabel(record) }}
        </template>
        <template #created_at="{ record }">
          {{ formatTime(record.created_at) }}
        </template>
      </a-table>
    </a-card>

    <a-drawer
      v-model:visible="detailVisible"
      :width="720"
      :title="detail?.task.name || '任务详情'"
      unmount-on-close
      @cancel="closeDetail"
    >
      <template v-if="detail">
        <a-descriptions
          :column="2"
          bordered
          size="small"
          class="detail-desc"
        >
          <a-descriptions-item label="状态">
            <a-tag :color="statusColor(detail.task.status)">
              {{ statusLabel(detail.task.status) }}
            </a-tag>
          </a-descriptions-item>
          <a-descriptions-item label="风险">
            {{ detail.task.risk_level }}
          </a-descriptions-item>
          <a-descriptions-item label="操作类型">
            {{ detail.task.operation_type }}
          </a-descriptions-item>
          <a-descriptions-item label="来源">
            {{ sourceLabel(detail.task) }}
          </a-descriptions-item>
          <a-descriptions-item label="目标">
            {{ detail.task.target_name || detail.task.target_id || '—' }}
          </a-descriptions-item>
          <a-descriptions-item label="环境">
            {{ detail.task.environment || '—' }}
          </a-descriptions-item>
          <a-descriptions-item
            v-if="detail.task.runbook_name || detail.task.runbook_template_id"
            label="Runbook"
          >
            {{ detail.task.runbook_name || detail.task.runbook_template_id }}
            <a-tag
              v-if="detail.task.dry_run"
              size="small"
              color="arcoblue"
              style="margin-left: 8px"
            >
              dry-run
            </a-tag>
          </a-descriptions-item>
          <a-descriptions-item
            v-if="detail.task.result_summary"
            label="结果"
            :span="2"
          >
            {{ detail.task.result_summary }}
          </a-descriptions-item>
          <a-descriptions-item
            v-if="detail.task.error_message"
            label="错误"
            :span="2"
          >
            {{ detail.task.error_message }}
          </a-descriptions-item>
        </a-descriptions>

        <div class="action-bar">
          <a-space>
            <a-button
              v-if="canConfirm"
              type="primary"
              :loading="actionLoading"
              @click="openConfirmModal"
            >
              确认执行
            </a-button>
            <a-button
              v-if="canConfirm"
              status="danger"
              :loading="actionLoading"
              @click="openRejectModal"
            >
              拒绝
            </a-button>
            <a-button
              v-if="canExecute"
              type="primary"
              :loading="actionLoading"
              @click="onExecute"
            >
              开始执行
            </a-button>
            <rollback-actions
              :task="detail.task"
              @refreshed="refreshDetailAndList"
            />
          </a-space>
        </div>

        <a-card
          title="执行步骤"
          :bordered="false"
          class="steps-card"
        >
          <a-table
            :columns="stepColumns"
            :data="detail.steps"
            :pagination="false"
            row-key="id"
            size="small"
            :row-class="stepRowClass"
          >
            <template #status="{ record }">
              <a-tag :color="stepStatusColor(record.status)">
                {{ record.status }}
              </a-tag>
              <a-tag
                v-if="record.phase === 'rollback'"
                size="small"
                color="orangered"
                style="margin-left: 4px"
              >
                回滚
              </a-tag>
            </template>
            <template #depends="{ record }">
              <span v-if="record.depends_on && record.depends_on.length">{{ formatDependsForDisplay(record.depends_on) }}</span>
              <span v-else>—</span>
            </template>
            <template #medium="{ record }">
              <span v-if="record.medium_id">{{ record.medium_id }}</span>
              <span v-else>—</span>
            </template>
            <template #dry_run="{ record }">
              <a-tag
                v-if="record.dry_run"
                size="small"
                color="arcoblue"
              >
                是
              </a-tag>
              <span v-else>—</span>
            </template>
            <template #parameters="{ record }">
              {{ formatJsonBrief(record.parameters) }}
            </template>
            <template #output="{ record }">
              {{ formatJsonBrief(record.output) }}
            </template>
            <template #error="{ record }">
              <span
                v-if="record.error_message"
                class="step-error"
              >{{ record.error_message }}</span>
              <span v-else>—</span>
            </template>
            <template #logs="{ record }">
              <a-button
                size="mini"
                type="text"
                @click="openLogs(record)"
              >查看</a-button>
            </template>
          </a-table>
        </a-card>
      </template>
      <a-spin
        v-else
        :loading="loadingDetail"
        style="width: 100%; min-height: 200px"
      />
    </a-drawer>

    <a-modal
      v-model:visible="logModalVisible"
      :title="`步骤日志 - ${logStep?.name || ''}`"
      :width="760"
      :footer="false"
      unmount-on-close
    >
      <TaskLogViewer
        v-if="logModalVisible && logStep && detail"
        :task-id="detail.task.id"
        :step-id="logStep.id"
        :step-status="logStep.status"
      />
    </a-modal>

    <a-modal
      v-model:visible="confirmModalVisible"
      title="确认执行"
      :ok-loading="actionLoading"
      :ok-button-props="{ disabled: !isConfirmTextValid(confirmTextInput) }"
      @before-ok="beforeConfirm"
      @cancel="closeConfirmModal"
    >
      <p class="confirm-hint">
        {{ confirmHint }}
      </p>
      <!-- 批次 J4：agent 单步非 Runbook 任务确认时可改派介体（服务端重校验规格/风险/维度） -->
      <div
        v-if="showMediumPicker"
        class="confirm-medium-picker"
      >
        <div class="confirm-medium-label">
          执行介体
          <span class="text-muted">（默认创建时指派，可改选兼容介体）</span>
        </div>
        <a-select
          v-model="confirmMediumSelection"
          :loading="confirmMediaLoading"
          allow-clear
          placeholder="选择执行介体"
        >
          <a-option
            v-for="m in confirmMediaOptions"
            :key="m.medium_id"
            :value="m.medium_id"
          >
            {{ m.name }}（{{ m.medium_id }}）
            <span class="text-muted">{{ mediumDimensionText(m) }}</span>
          </a-option>
        </a-select>
      </div>
      <a-input
        v-model="confirmTextInput"
        placeholder="输入 CONFIRM"
        allow-clear
        style="margin-top: 12px"
        @press-enter="onConfirmEnter"
      />
    </a-modal>

    <a-modal
      v-model:visible="rejectModalVisible"
      title="拒绝执行任务"
      :ok-loading="actionLoading"
      ok-text="确认拒绝"
      :ok-button-props="{ status: 'danger' }"
      @before-ok="beforeReject"
      @cancel="closeRejectModal"
    >
      <p class="confirm-hint">
        拒绝后任务将流转为 cancelled 终态，不可再确认或执行。该操作会写入审计。
      </p>
      <p
        v-if="detail"
        class="reject-task-name"
      >
        任务：{{ detail.task.name }}（{{ detail.task.id }}）
      </p>
    </a-modal>

  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import Message from '@arco-design/web-vue/es/message'
import type { TableData } from '@arco-design/web-vue/es/table/interface'
import * as executionApi from '@/api/execution'
import type { ExecutionTask, ExecutionTaskDetail } from '@/api/execution'
import { useAIContextStore } from '@/stores/aiContext'
import { useDimensionContextStore } from '@/stores/dimensionContext'
import DimensionScopeNote from '@/components/DimensionScopeNote.vue'
import PageHeader from '@/components/PageHeader.vue'
import TaskLogViewer from './components/TaskLogViewer.vue'
import RollbackActions from './components/RollbackActions.vue'
import {
  buildExecutionAIContext,
  buildStepOrderById,
  canConfirmStatus,
  canExecuteStatus,
  canOverrideMediumAtConfirm,
  confirmHintText,
  formatDepends,
  formatJsonBrief,
  isConfirmTextValid,
  sourceLabel,
  statusColor,
  statusLabel,
  stepRowClass,
  stepStatusColor,
  taskCommandSpecId,
  taskCurrentMediumId
} from './composables/executionTaskLogic'

const route = useRoute()
const router = useRouter()
const aiContext = useAIContextStore()

const tasks = ref<ExecutionTask[]>([])
const detail = ref<ExecutionTaskDetail | null>(null)
const selectedTaskId = ref('')

const loadingList = ref(false)
const loadingDetail = ref(false)
const actionLoading = ref(false)
const detailVisible = ref(false)
const confirmModalVisible = ref(false)
const confirmTextInput = ref('')
// 批次 J4 确认时介体覆盖状态。
const confirmMediaOptions = ref<executionApi.ExecutionMedium[]>([])
const confirmMediaLoading = ref(false)
const confirmMediumSelection = ref<string | undefined>(undefined)
const rejectModalVisible = ref(false)

const filters = reactive({
  keyword: '',
  status: '',
  source_type: ''
})

const pagination = reactive({
  current: 1,
  pageSize: 20,
  total: 0,
  showTotal: true,
  showPageSize: true
})

const statusOptions = [
  { label: '待确认', value: 'pending_confirm' },
  { label: '待执行', value: 'pending_execute' },
  { label: '执行中', value: 'running' },
  { label: '成功', value: 'success' },
  { label: '失败', value: 'failed' },
  { label: '回滚待确认', value: 'rollback_pending' },
  { label: '回滚中', value: 'rollback_running' },
  { label: '已回滚', value: 'rolled_back' },
  { label: '回滚失败', value: 'rollback_failed' }
]

const sourceTypeOptions = [
  { label: '告警', value: 'alert' },
  { label: '手动', value: 'manual' }
]

const columns = [
  { title: '任务名称', dataIndex: 'name', ellipsis: true },
  { title: '状态', slotName: 'status', width: 100 },
  { title: '风险', slotName: 'risk_level', width: 90 },
  { title: '操作', dataIndex: 'operation_type', width: 100 },
  { title: '来源', slotName: 'source', width: 140 },
  { title: '目标', dataIndex: 'target_name', ellipsis: true },
  { title: '创建时间', slotName: 'created_at', width: 170 }
]

const logModalVisible = ref(false)
const logStep = ref<TableData | null>(null)

function openLogs(record: TableData) {
  logStep.value = record
  logModalVisible.value = true
}

const stepColumns = [
  { title: '#', dataIndex: 'step_order', width: 50 },
  { title: '步骤', dataIndex: 'name', ellipsis: true },
  { title: '依赖', slotName: 'depends', width: 90 },
  { title: '介体', slotName: 'medium', width: 110, ellipsis: true },
  { title: '风险', dataIndex: 'risk_level', width: 80 },
  { title: 'dry-run', slotName: 'dry_run', width: 80 },
  { title: '状态', slotName: 'status', width: 100 },
  { title: '参数', slotName: 'parameters', ellipsis: true },
  { title: '输出', slotName: 'output', ellipsis: true },
  { title: '错误', slotName: 'error', ellipsis: true },
  { title: '日志', slotName: 'logs', width: 70 }
]

const currentStatus = computed(() => detail.value?.task.status ?? '')
const canConfirm = computed(() => canConfirmStatus(currentStatus.value))
const canExecute = computed(() => canExecuteStatus(currentStatus.value))


const confirmHint = computed(() => confirmHintText(detail.value?.task.risk_level))

// 批次 13：物化依赖 step_id 翻译为可读 #step_order 引用——原始 UUID 无阅读价值。
const stepOrderById = computed(() => buildStepOrderById(detail.value?.steps))

function formatDependsForDisplay(deps: string[]) {
  return formatDepends(deps, stepOrderById.value)
}

function formatTime(ts?: number) {
  if (!ts) return '—'
  return new Date(ts * 1000).toLocaleString()
}

const dimensions = useDimensionContextStore()
watch(
  () => dimensions.filterParams,
  () => {
    pagination.current = 1
    void loadTasks()
  },
  { deep: true }
)

async function loadTasks() {
  loadingList.value = true
  try {
    const res = await executionApi.listExecutionTasks({
      page: pagination.current,
      page_size: pagination.pageSize,
      keyword: filters.keyword || undefined,
      status: filters.status || undefined,
      source_type: filters.source_type || undefined,
      // 维度透传（adr 决策 1.4）：executions 仅 environment（介体语义近似）；
      // business_line/cluster 无锚点不下发，由 DimensionScopeNote 显式标注。
      environment: dimensions.environment || undefined
    })
    tasks.value = res.items
    pagination.total = res.total
  } finally {
    loadingList.value = false
  }
}

function onRowClick(record: TableData) {
  openDetail((record as ExecutionTask).id)
}

async function openDetail(taskId: string) {
  selectedTaskId.value = taskId
  detailVisible.value = true
  loadingDetail.value = true
  try {
    detail.value = await executionApi.getExecutionTask(taskId)
    syncExecutionAIContext(detail.value?.task)
  } finally {
    loadingDetail.value = false
  }
}

function closeDetail() {
  detailVisible.value = false
  detail.value = null
  selectedTaskId.value = ''
  aiContext.clearResourceContext('executions', '执行中心')
}

/**
 * 执行页资源级上下文（ops/ai-contract.md §10.8）：
 * 任务本身用 execution_id 表达；来源为告警时带 alert_id，目标是资源时带 resource_id/type。
 * 不把 parameters/输出等自由文本写入上下文。
 */
function syncExecutionAIContext(task?: ExecutionTask) {
  const input = buildExecutionAIContext(task)
  if (!input) {
    aiContext.clearResourceContext('executions', '执行中心')
    return
  }
  aiContext.setPageContext(input)
}

function onSearch() {
  pagination.current = 1
  loadTasks()
}

function onResetFilters() {
  filters.keyword = ''
  filters.status = ''
  filters.source_type = ''
  onSearch()
}

function onPageChange(page: number) {
  pagination.current = page
  loadTasks()
}

function onPageSizeChange(size: number) {
  pagination.pageSize = size
  pagination.current = 1
  loadTasks()
}

// 批次 J4：确认时介体选择器可见性——仅 agent 模式、非 Runbook 展开、单 forward 步骤
// 且物化参数携带 command_spec_id 的任务（与后端 §5.3 覆盖适用边界一致）。
const confirmCommandSpecId = computed(() => taskCommandSpecId(detail.value?.task))
const currentTaskMediumId = computed(() => taskCurrentMediumId(detail.value?.task, detail.value?.steps))
const showMediumPicker = computed(() => canOverrideMediumAtConfirm(detail.value?.task, detail.value?.steps))

function mediumDimensionText(m: executionApi.ExecutionMedium): string {
  const parts = [m.environment, m.region, m.network_zone].filter((v) => v)
  const dims = parts.length ? parts.join('/') : '维度未标注'
  const risk = m.max_risk_level ? `，上限 ${m.max_risk_level}` : ''
  return `${dims}${risk}`
}

async function loadConfirmMediaOptions() {
  if (!showMediumPicker.value) {
    confirmMediaOptions.value = []
    return
  }
  confirmMediaLoading.value = true
  try {
    const res = await executionApi.listExecutionMedia({
      command_spec_id: confirmCommandSpecId.value,
      enabled: true,
      page_size: 100
    })
    confirmMediaOptions.value = res.items
  } catch {
    confirmMediaOptions.value = []
  } finally {
    confirmMediaLoading.value = false
  }
}

async function openConfirmModal() {
  confirmTextInput.value = ''
  confirmMediumSelection.value = currentTaskMediumId.value || undefined
  confirmModalVisible.value = true
  await loadConfirmMediaOptions()
}

function closeConfirmModal() {
  confirmModalVisible.value = false
  confirmTextInput.value = ''
  confirmMediumSelection.value = undefined
  confirmMediaOptions.value = []
}

// ---- 批次 8 回滚编排 ----

async function refreshDetailAndList() {
  if (selectedTaskId.value) {
    detail.value = await executionApi.getExecutionTask(selectedTaskId.value)
  }
  loadTasks()
}


async function beforeConfirm(): Promise<boolean> {
  if (!selectedTaskId.value) return false
  if (!isConfirmTextValid(confirmTextInput.value)) {
    Message.warning('请输入 CONFIRM 以确认')
    return false
  }
  actionLoading.value = true
  try {
    const override = confirmMediumSelection.value
    const mediumOverride = override && override !== currentTaskMediumId.value ? override : undefined
    await executionApi.confirmExecutionTask(selectedTaskId.value, confirmTextInput.value, mediumOverride)
    Message.success('已确认，可开始执行')
    confirmTextInput.value = ''
    detail.value = await executionApi.getExecutionTask(selectedTaskId.value)
    await loadTasks()
    return true
  } catch {
    return false
  } finally {
    actionLoading.value = false
  }
}

async function onConfirmEnter() {
  if (await beforeConfirm()) {
    confirmModalVisible.value = false
  }
}

function openRejectModal() {
  rejectModalVisible.value = true
}

function closeRejectModal() {
  rejectModalVisible.value = false
}

async function beforeReject(): Promise<boolean> {
  if (!selectedTaskId.value) return false
  actionLoading.value = true
  try {
    await executionApi.rejectExecutionTask(selectedTaskId.value)
    Message.success('已拒绝，任务流转为 cancelled')
    detail.value = await executionApi.getExecutionTask(selectedTaskId.value)
    await loadTasks()
    return true
  } catch {
    return false
  } finally {
    actionLoading.value = false
  }
}

async function onExecute() {
  if (!selectedTaskId.value) return
  actionLoading.value = true
  try {
    detail.value = await executionApi.executeTask(selectedTaskId.value)
    Message.success('执行完成')
    await loadTasks()
  } finally {
    actionLoading.value = false
  }
}

onMounted(async () => {
  await loadTasks()
  const taskId = route.query.task_id
  if (typeof taskId === 'string' && taskId) {
    await openDetail(taskId)
    router.replace({ path: route.path })
  }
})
</script>

<style scoped>
.detail-desc {
  margin-bottom: 16px;
}
.action-bar {
  margin-bottom: 16px;
}
.steps-card {
  margin-top: 8px;
}
.confirm-hint {
  margin-bottom: 12px;
  color: var(--color-text-2);
}
.reject-task-name {
  color: var(--color-text-3);
  font-size: 12px;
  word-break: break-all;
}
:deep(.step-row-failed) {
  background-color: rgba(var(--red-1), 0.35);
}
.step-error {
  color: rgb(var(--red-6));
}
</style>
