<template>
  <div class="changes-page">
    <div class="page-header">
      <h2>变更与发布</h2>
    </div>
    <a-tabs v-model:active-key="activeTab">
      <a-tab-pane
        key="changes"
        title="变更单"
      >
        <div class="tab-actions">
          <a-button
            type="primary"
            @click="createVisible = true"
          >
            新建变更
          </a-button>
        </div>
        <div class="filters">
      <a-input
        v-model="filters.keyword"
        placeholder="搜索标题/描述"
        allow-clear
        style="width: 200px"
        @press-enter="reload"
      />
      <a-select
        v-model="filters.status"
        placeholder="状态"
        allow-clear
        style="width: 150px"
        @change="reload"
      >
        <a-option value="draft">草稿</a-option>
        <a-option value="pending_approval">审批中</a-option>
        <a-option value="approved">已批准</a-option>
        <a-option value="scheduled">已排期</a-option>
        <a-option value="releasing">发布中</a-option>
        <a-option value="verifying">验证中</a-option>
        <a-option value="done">已完成</a-option>
        <a-option value="rolled_back">已回滚</a-option>
        <a-option value="cancelled">已取消</a-option>
      </a-select>
      <a-select
        v-model="filters.risk_level"
        placeholder="风险"
        allow-clear
        style="width: 110px"
        @change="reload"
      >
        <a-option value="low">低</a-option>
        <a-option value="medium">中</a-option>
        <a-option value="high">高</a-option>
        <a-option value="critical">紧急</a-option>
      </a-select>
      <a-checkbox
        v-model="filters.mine"
        @change="reload"
      >
        只看我的
      </a-checkbox>
      <a-button @click="reload">查询</a-button>
    </div>
    <a-table
      :data="items"
      :loading="loading"
      :pagination="pagination"
      row-key="change_id"
      @page-change="onPageChange"
    >
      <template #columns>
        <a-table-column
          title="标题"
          data-index="title"
          :width="230"
        >
          <template #cell="{ record }">
            <a-link @click="openDetail(record.change_id)">{{ record.title }}</a-link>
          </template>
        </a-table-column>
        <a-table-column
          title="状态"
          :width="100"
        >
          <template #cell="{ record }">
            <a-tag :color="statusColor(record.status)">{{ statusLabel(record.status) }}</a-tag>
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
          title="应用"
          :width="150"
        >
          <template #cell="{ record }">
            {{ record.application_name || record.application_id || '-' }}
          </template>
        </a-table-column>
        <a-table-column
          title="版本"
          data-index="version"
          :width="110"
        />
        <a-table-column
          title="负责人"
          data-index="owner_name"
          :width="100"
        />
        <a-table-column
          title="创建时间"
          :width="165"
        >
          <template #cell="{ record }">
            {{ formatTime(record.created_at) }}
          </template>
        </a-table-column>
      </template>
    </a-table>

    <a-modal
      v-model:visible="createVisible"
      title="新建变更"
      :width="640"
      @before-ok="submitCreate"
    >
      <a-form
        :model="createForm"
        layout="vertical"
      >
        <a-form-item
          label="标题"
          required
        >
          <a-input
            v-model="createForm.title"
            placeholder="变更标题"
          />
        </a-form-item>
        <a-form-item label="描述">
          <a-textarea
            v-model="createForm.description"
            :rows="2"
            placeholder="变更目的与范围"
          />
        </a-form-item>
        <div class="form-row">
          <a-form-item label="变更类型">
            <a-select v-model="createForm.change_type">
              <a-option value="normal">常规</a-option>
              <a-option value="standard">标准</a-option>
              <a-option value="emergency">紧急</a-option>
            </a-select>
          </a-form-item>
          <a-form-item label="风险等级">
            <a-select v-model="createForm.risk_level">
              <a-option value="low">低</a-option>
              <a-option value="medium">中</a-option>
              <a-option value="high">高</a-option>
              <a-option value="critical">紧急</a-option>
            </a-select>
          </a-form-item>
        </div>
        <div class="form-row">
          <a-form-item label="应用 ID">
            <a-input
              v-model="createForm.application_id"
              placeholder="关联应用业务 ID"
            />
          </a-form-item>
          <a-form-item label="版本">
            <a-input
              v-model="createForm.version"
              placeholder="v2.1.0"
            />
          </a-form-item>
        </div>
        <a-form-item
          label="发布计划"
          required
        >
          <a-textarea
            v-model="createForm.release_plan"
            :rows="3"
            placeholder="发布步骤、批次、暂停点（提交审批前必填）"
          />
        </a-form-item>
        <a-form-item
          label="回滚方案"
          required
        >
          <a-textarea
            v-model="createForm.rollback_plan"
            :rows="2"
            placeholder="回滚触发条件与步骤（提交审批前必填）"
          />
        </a-form-item>
        <a-form-item label="发布后验证清单">
          <a-textarea
            v-model="createForm.verify_checklist"
            :rows="2"
            placeholder="每行一条验证项"
          />
        </a-form-item>
      </a-form>
    </a-modal>

    <ChangeDetailDrawer
      v-model:visible="detailVisible"
      :change-id="activeChangeId"
      @changed="reload"
    />
      </a-tab-pane>
      <a-tab-pane
        key="release-events"
        title="发版记录"
        lazy
      >
        <ReleaseEventsTab />
      </a-tab-pane>
    </a-tabs>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { Message } from '@arco-design/web-vue'
import { listChanges, createChange, type ChangeItem } from '@/api/change'
import { useDimensionContextStore } from '@/stores/dimensionContext'
import ChangeDetailDrawer from './components/ChangeDetailDrawer.vue'
import ReleaseEventsTab from './components/ReleaseEventsTab.vue'

const activeTab = ref('changes')
const items = ref<ChangeItem[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const createVisible = ref(false)
const detailVisible = ref(false)
const activeChangeId = ref('')

const filters = reactive({ keyword: '', status: '', risk_level: '', mine: false })
const createForm = reactive({
  title: '', description: '', change_type: 'normal', risk_level: 'medium',
  application_id: '', version: '', release_plan: '', rollback_plan: '', verify_checklist: ''
})

const pagination = reactive({ total: 0, current: 1, pageSize: pageSize.value, showTotal: true })

async function load() {
  loading.value = true
  try {
    const res = await listChanges({
      page: page.value,
      page_size: pageSize.value,
      keyword: filters.keyword || undefined,
      status: filters.status || undefined,
      risk_level: filters.risk_level || undefined,
      mine: filters.mine || undefined,
      // 维度透传（adr 决策 1.4）：变更三维快照全支持。
      business_line: dimensions.businessLine || undefined,
      environment: dimensions.environment || undefined,
      cluster: dimensions.cluster || undefined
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

const dimensions = useDimensionContextStore()
watch(
  () => dimensions.filterParams,
  () => {
    page.value = 1
    load()
  },
  { deep: true }
)

function reload() {
  page.value = 1
  load()
}

function onPageChange(next: number) {
  page.value = next
  load()
}

async function submitCreate() {
  if (!createForm.title.trim()) {
    Message.warning('请填写变更标题')
    return false
  }
  try {
    await createChange({
      title: createForm.title.trim(),
      description: createForm.description,
      change_type: createForm.change_type,
      risk_level: createForm.risk_level,
      application_id: createForm.application_id,
      version: createForm.version,
      release_plan: createForm.release_plan,
      rollback_plan: createForm.rollback_plan,
      verify_checklist: createForm.verify_checklist
    })
    Message.success('变更已创建（草稿）')
    createForm.title = ''
    createForm.description = ''
    createForm.release_plan = ''
    createForm.rollback_plan = ''
    reload()
    return true
  } catch {
    return false
  }
}

function openDetail(changeId: string) {
  activeChangeId.value = changeId
  detailVisible.value = true
}

function statusLabel(s: string) {
  return {
    draft: '草稿', pending_approval: '审批中', approved: '已批准', scheduled: '已排期',
    releasing: '发布中', verifying: '验证中', done: '已完成', rolled_back: '已回滚', cancelled: '已取消'
  }[s] || s
}

function statusColor(s: string) {
  return {
    draft: 'gray', pending_approval: 'orange', approved: 'arcoblue', scheduled: 'cyan',
    releasing: 'blue', verifying: 'purple', done: 'green', rolled_back: 'red', cancelled: 'gray'
  }[s] || 'gray'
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

const route = useRoute()

onMounted(() => {
  load()
  const focusId = route.query.change_id
  if (typeof focusId === 'string' && focusId) {
    openDetail(focusId)
  }
})
</script>

<style scoped>
.changes-page {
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
.tab-actions {
  display: flex;
  justify-content: flex-end;
  margin-bottom: 10px;
}
.filters {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-bottom: 12px;
  flex-wrap: wrap;
}
.form-row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}
</style>
