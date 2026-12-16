<template>
  <div class="approvals-page">
    <div class="page-header">
      <h2>审批中心</h2>
      <a-radio-group
        v-model="viewMode"
        type="button"
        @change="reload"
      >
        <a-radio value="todo">待我审批</a-radio>
        <a-radio value="mine">我发起的</a-radio>
        <a-radio value="all">全部</a-radio>
      </a-radio-group>
    </div>
    <div
      v-if="summary"
      class="summary-strip"
    >
      <div
        class="summary-card"
        @click="goModule('/approvals')"
      >
        <span class="summary-num">{{ summary.pending_approvals }}</span>
        <span class="summary-label">待我审批</span>
      </div>
      <div
        class="summary-card"
        @click="goModule('/executions')"
      >
        <span class="summary-num">{{ summary.pending_executions }}</span>
        <span class="summary-label">待确认执行</span>
      </div>
      <div
        class="summary-card"
        @click="goModule('/alerts')"
      >
        <span class="summary-num">{{ summary.active_alerts }}</span>
        <span class="summary-label">待处理告警</span>
      </div>
      <div
        class="summary-card"
        @click="goModule('/tickets')"
      >
        <span class="summary-num">{{ summary.my_tickets }}</span>
        <span class="summary-label">我的工单</span>
      </div>
      <div class="summary-card mine">
        <span class="summary-num">{{ summary.my_approvals }}</span>
        <span class="summary-label">我发起的审批</span>
      </div>
    </div>
    <div class="filters">
      <a-input
        v-model="filters.keyword"
        placeholder="搜索标题"
        allow-clear
        style="width: 200px"
        @press-enter="reload"
      />
      <a-select
        v-model="filters.object_type"
        placeholder="对象类型"
        allow-clear
        style="width: 130px"
        @change="reload"
      >
        <a-option value="change">变更</a-option>
        <a-option value="execution">执行任务</a-option>
        <a-option value="ticket">工单</a-option>
      </a-select>
      <a-button @click="reload">查询</a-button>
    </div>
    <a-table
      :data="items"
      :loading="loading"
      :pagination="pagination"
      row-key="approval_id"
      @page-change="onPageChange"
    >
      <template #columns>
        <a-table-column
          title="标题"
          data-index="title"
          :width="240"
        >
          <template #cell="{ record }">
            <a-link @click="openDetail(record)">{{ record.title }}</a-link>
          </template>
        </a-table-column>
        <a-table-column
          title="对象"
          :width="130"
        >
          <template #cell="{ record }">
            <a-tag>{{ objectTypeLabel(record.object_type) }}</a-tag>
            <span class="object-id">{{ record.object_id }}</span>
          </template>
        </a-table-column>
        <a-table-column
          title="风险"
          :width="80"
        >
          <template #cell="{ record }">
            <a-tag :color="riskColor(record.risk_level)">{{ riskLabel(record.risk_level) }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column
          title="状态"
          :width="90"
        >
          <template #cell="{ record }">
            <a-tag :color="statusColor(record.status)">{{ statusLabel(record.status) }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column
          title="步骤"
          :width="80"
        >
          <template #cell="{ record }">
            {{ record.current_step }}/{{ (record.steps || []).length || 1 }}
          </template>
        </a-table-column>
        <a-table-column
          title="申请人"
          data-index="applicant_name"
          :width="100"
        />
        <a-table-column
          title="提交时间"
          :width="165"
        >
          <template #cell="{ record }">
            {{ formatTime(record.created_at) }}
          </template>
        </a-table-column>
        <a-table-column
          title="操作"
          :width="160"
        >
          <template #cell="{ record }">
            <template v-if="record.status === 'pending' && viewMode === 'todo'">
              <a-button
                size="mini"
                type="primary"
                @click="openDecide(record, true)"
              >
                通过
              </a-button>
              <a-button
                size="mini"
                status="danger"
                style="margin-left: 6px"
                @click="openDecide(record, false)"
              >
                拒绝
              </a-button>
            </template>
            <a-button
              v-else-if="record.status === 'pending' && viewMode === 'mine'"
              size="mini"
              @click="doCancel(record)"
            >
              撤回
            </a-button>
          </template>
        </a-table-column>
      </template>
    </a-table>

    <a-modal
      v-model:visible="decideVisible"
      :title="decideApprove ? '通过审批' : '拒绝审批'"
      @before-ok="submitDecide"
    >
      <p class="decide-title">{{ activeApproval?.title }}</p>
      <a-textarea
        v-model="decideComment"
        :rows="3"
        placeholder="审批意见（可选）"
      />
    </a-modal>

    <a-drawer
      v-model:visible="detailVisible"
      :width="560"
      title="审批详情"
    >
      <div v-if="activeApproval">
        <h3>{{ activeApproval.title }}</h3>
        <div class="tags">
          <a-tag :color="statusColor(activeApproval.status)">{{ statusLabel(activeApproval.status) }}</a-tag>
          <a-tag :color="riskColor(activeApproval.risk_level)">风险：{{ riskLabel(activeApproval.risk_level) }}</a-tag>
        </div>
        <p class="desc">{{ activeApproval.reason || '（无说明）' }}</p>
        <a-descriptions
          :column="2"
          size="small"
        >
          <a-descriptions-item label="对象">{{ objectTypeLabel(activeApproval.object_type) }} / {{ activeApproval.object_id }}</a-descriptions-item>
          <a-descriptions-item label="申请人">{{ activeApproval.applicant_name || activeApproval.applicant_id }}</a-descriptions-item>
        </a-descriptions>
        <a-divider orientation="left">审批链</a-divider>
        <a-timeline>
          <a-timeline-item
            v-for="step in activeApproval.steps || []"
            :key="step.step_no"
            :dot-color="step.status === 'approved' ? 'green' : step.status === 'rejected' ? 'red' : 'gray'"
          >
            <div>
              第 {{ step.step_no }} 级 — {{ stepLabel(step.status) }}
              <span
                v-if="step.approver_id"
                class="step-approver"
              >（审批人：{{ step.approver_id }}）</span>
              <span
                v-else
                class="step-approver"
              >（开放审批）</span>
            </div>
            <div
              v-if="step.comment"
              class="step-comment"
            >
              {{ step.comment }} — {{ step.decided_by }}，{{ formatTime(step.decided_at || '') }}
            </div>
          </a-timeline-item>
        </a-timeline>
      </div>
    </a-drawer>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import {
  listApprovals, decideApproval, cancelApproval, type ApprovalItem
} from '@/api/approval'
import { getTodoSummary, type TodoSummary } from '@/api/todo'
import { useRoute, useRouter } from 'vue-router'

const items = ref<ApprovalItem[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const viewMode = ref<'todo' | 'mine' | 'all'>('todo')
const decideVisible = ref(false)
const detailVisible = ref(false)
const decideApprove = ref(true)
const decideComment = ref('')
const activeApproval = ref<ApprovalItem | null>(null)

const summary = ref<TodoSummary | null>(null)
const router = useRouter()
const route = useRoute()

async function loadSummary() {
  try {
    summary.value = await getTodoSummary()
  } catch {
    /* 角标失败不阻塞页面。 */
  }
}

function goModule(path: string) {
  router.push(path)
}

// 批次 L5c：执行详情页审批单链接以 ?keyword= 直达——挂载时回填筛选词。
const filters = reactive({
  keyword: typeof route.query.keyword === 'string' ? route.query.keyword : '',
  object_type: ''
})
const pagination = reactive({ total: 0, current: 1, pageSize: pageSize.value, showTotal: true })

async function load() {
  loading.value = true
  try {
    const res = await listApprovals({
      page: page.value,
      page_size: pageSize.value,
      keyword: filters.keyword || undefined,
      object_type: filters.object_type || undefined,
      todo: viewMode.value === 'todo' || undefined,
      mine: viewMode.value === 'mine' || undefined
    })
    items.value = res.items
    pagination.total = res.total
    pagination.current = page.value
  } catch {
    /* 错误已由拦截器提示。 */
  } finally {
    loading.value = false
  }
}

function reload() {
  page.value = 1
  load()
}

function onPageChange(next: number) {
  page.value = next
  load()
}

function openDetail(record: ApprovalItem) {
  activeApproval.value = record
  detailVisible.value = true
}

function openDecide(record: ApprovalItem, approve: boolean) {
  activeApproval.value = record
  decideApprove.value = approve
  decideComment.value = ''
  decideVisible.value = true
}

async function submitDecide() {
  if (!activeApproval.value) return false
  try {
    await decideApproval(activeApproval.value.approval_id, decideApprove.value, decideComment.value.trim())
    Message.success(decideApprove.value ? '已通过' : '已拒绝')
    load()
    return true
  } catch {
    return false
  }
}

async function doCancel(record: ApprovalItem) {
  try {
    await cancelApproval(record.approval_id)
    Message.success('已撤回')
    load()
  } catch {
    /* 拦截器已提示。 */
  }
}

function objectTypeLabel(s: string) {
  return { change: '变更', execution: '执行任务', ticket: '工单' }[s] || s
}

function statusLabel(s: string) {
  return { pending: '待审批', approved: '已通过', rejected: '已拒绝', cancelled: '已撤回' }[s] || s
}

function statusColor(s: string) {
  return { pending: 'orange', approved: 'green', rejected: 'red', cancelled: 'gray' }[s] || 'gray'
}

function stepLabel(s: string) {
  return { pending: '待审批', approved: '已通过', rejected: '已拒绝' }[s] || s
}

function riskLabel(s: string) {
  return { low: '低', medium: '中', high: '高', critical: '紧急' }[s] || s
}

function riskColor(s: string) {
  return { low: 'green', medium: 'gold', high: 'orange', critical: 'red' }[s] || 'gray'
}

function formatTime(t: string) {
  return t ? new Date(t).toLocaleString() : '-'
}

onMounted(() => {
  load()
  loadSummary()
})
</script>

<style scoped>
.approvals-page {
  padding: 16px;
}
.page-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 12px;
}
.page-header h2 {
  margin: 0;
  font-size: 18px;
}
.filters {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-bottom: 12px;
  flex-wrap: wrap;
}
.object-id {
  font-size: 12px;
  color: var(--color-text-3);
  margin-left: 4px;
}
.decide-title {
  margin-bottom: 8px;
  font-weight: 500;
}
.tags {
  display: flex;
  gap: 6px;
  margin: 6px 0;
}
.desc {
  color: var(--color-text-2);
  white-space: pre-wrap;
}
.step-approver {
  font-size: 12px;
  color: var(--color-text-3);
}
.summary-strip {
  display: grid;
  grid-template-columns: repeat(5, 1fr);
  gap: 10px;
  margin-bottom: 14px;
}
.summary-card {
  background: var(--color-fill-1);
  border-radius: 6px;
  padding: 12px;
  display: flex;
  flex-direction: column;
  align-items: center;
  cursor: pointer;
  transition: background 0.15s;
}
.summary-card:hover {
  background: var(--color-fill-2);
}
.summary-card.mine {
  cursor: default;
}
.summary-num {
  font-size: 22px;
  font-weight: 600;
  line-height: 1.2;
}
.summary-label {
  font-size: 12px;
  color: var(--color-text-3);
  margin-top: 2px;
}
.step-comment {
  font-size: 12px;
  color: var(--color-text-2);
  margin-top: 2px;
}
</style>
