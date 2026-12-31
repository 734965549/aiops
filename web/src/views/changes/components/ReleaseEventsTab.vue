<template>
  <div class="release-events-tab">
    <a-alert
      v-if="stale"
      type="warning"
      class="freshness-alert"
    >
      发版数据超过 10 分钟未成功更新（最近成功读取 CCE：{{ formatReleaseFreshness(lastSuccessAt) }}），记录可能不完整，不代表“没有发版”。
    </a-alert>
    <div class="toolbar">
      <div class="filters">
        <a-input
          v-model="filters.service_name"
          placeholder="服务名"
          allow-clear
          style="width: 180px"
          @press-enter="reload"
        />
        <a-input
          v-model="filters.environment"
          placeholder="环境"
          allow-clear
          style="width: 120px"
          @press-enter="reload"
        />
        <a-select
          v-model="filters.kind"
          placeholder="类型"
          allow-clear
          style="width: 130px"
          @change="reload"
        >
          <a-option value="release">发版</a-option>
          <a-option value="rollback">回滚</a-option>
          <a-option value="restart">重启</a-option>
          <a-option value="config">配置变更</a-option>
        </a-select>
        <a-select
          v-model="filters.status"
          placeholder="状态"
          allow-clear
          style="width: 120px"
          @change="reload"
        >
          <a-option value="running">进行中</a-option>
          <a-option value="success">成功</a-option>
          <a-option value="failed">失败</a-option>
          <a-option value="canceled">已取消</a-option>
        </a-select>
        <a-range-picker
          v-model="filters.range"
          show-time
          style="width: 360px"
          @change="reload"
        />
        <a-button @click="reload">查询</a-button>
        <span class="freshness-hint">最近成功读取 CCE：{{ formatReleaseFreshness(lastSuccessAt) }}</span>
      </div>
      <a-button
        v-if="canWrite"
        type="primary"
        @click="createVisible = true"
      >
        手工补录
      </a-button>
    </div>

    <a-table
      :data="items"
      :loading="loading"
      :pagination="pagination"
      row-key="event_id"
      @page-change="onPageChange"
    >
      <template #empty>
        <a-empty description="暂无发版记录" />
      </template>
      <template #columns>
        <a-table-column
          title="开始时间"
          :width="170"
        >
          <template #cell="{ record }">
            {{ formatReleaseTime(record.started_at) }}
          </template>
        </a-table-column>
        <a-table-column
          title="服务"
          :width="180"
        >
          <template #cell="{ record }">
            <div>{{ record.service_name }}</div>
            <div
              v-if="record.namespace || record.workload_name"
              class="sub-text"
            >
              {{ [record.namespace, record.workload_kind, record.workload_name].filter(Boolean).join(' / ') }}
            </div>
          </template>
        </a-table-column>
        <a-table-column
          title="环境"
          data-index="environment"
          :width="90"
        />
        <a-table-column
          title="类型"
          :width="100"
        >
          <template #cell="{ record }">
            <a-tag :color="releaseKindColor(record.kind)">{{ releaseKindLabel(record.kind) }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column
          title="镜像变化"
          :width="300"
        >
          <template #cell="{ record }">
            <span class="mono">{{ formatReleaseImages(record.images_before, record.images_after) }}</span>
          </template>
        </a-table-column>
        <a-table-column
          title="状态"
          :width="90"
        >
          <template #cell="{ record }">
            <a-tag :color="releaseStatusColor(record.status)">{{ releaseStatusLabel(record.status) }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column
          title="来源"
          :width="110"
        >
          <template #cell="{ record }">
            {{ releaseOriginLabel(record.origin) }}
          </template>
        </a-table-column>
        <a-table-column
          title="操作人 / 提交"
          :width="160"
        >
          <template #cell="{ record }">
            <div>{{ record.operator_name || '-' }}</div>
            <div
              v-if="record.commit_id || record.change_id"
              class="sub-text"
            >
              {{ [record.commit_id, record.change_id].filter(Boolean).join(' / ') }}
            </div>
          </template>
        </a-table-column>
      </template>
    </a-table>

    <a-modal
      v-model:visible="createVisible"
      title="手工补录发版事件"
      :width="680"
      @before-ok="submitCreate"
    >
      <a-form
        :model="createForm"
        layout="vertical"
      >
        <div class="form-row">
          <a-form-item
            label="服务名"
            required
          >
            <a-input
              v-model="createForm.service_name"
              placeholder="不在 CCE 上的服务名"
            />
          </a-form-item>
          <a-form-item label="环境">
            <a-input
              v-model="createForm.environment"
              placeholder="prod / test"
            />
          </a-form-item>
        </div>
        <div class="form-row">
          <a-form-item label="类型">
            <a-select v-model="createForm.kind">
              <a-option value="release">发版</a-option>
              <a-option value="rollback">回滚</a-option>
              <a-option value="restart">重启</a-option>
              <a-option value="config">配置变更</a-option>
            </a-select>
          </a-form-item>
          <a-form-item label="状态">
            <a-select v-model="createForm.status">
              <a-option value="success">成功</a-option>
              <a-option value="running">进行中</a-option>
              <a-option value="failed">失败</a-option>
              <a-option value="canceled">已取消</a-option>
            </a-select>
          </a-form-item>
        </div>
        <div class="form-row">
          <a-form-item
            label="开始时间（RFC3339，可补录过去时间）"
            required
          >
            <a-input
              v-model="createForm.started_at"
              placeholder="2026-12-01T03:00:00+08:00"
            />
          </a-form-item>
          <a-form-item label="结束时间（可选）">
            <a-input
              v-model="createForm.finished_at"
              placeholder="2026-12-01T03:10:00+08:00"
            />
          </a-form-item>
        </div>
        <div class="form-row">
          <a-form-item label="变更前镜像（逗号/换行分隔）">
            <a-textarea
              v-model="createForm.images_before"
              :rows="2"
              placeholder="repo/app:v1"
            />
          </a-form-item>
          <a-form-item label="变更后镜像（逗号/换行分隔）">
            <a-textarea
              v-model="createForm.images_after"
              :rows="2"
              placeholder="repo/app:v2"
            />
          </a-form-item>
        </div>
        <div class="form-row">
          <a-form-item label="集群 ID">
            <a-input v-model="createForm.cluster_id" />
          </a-form-item>
          <a-form-item label="命名空间">
            <a-input v-model="createForm.namespace" />
          </a-form-item>
        </div>
        <div class="form-row">
          <a-form-item label="应用 ID（可选）">
            <a-input v-model="createForm.application_id" />
          </a-form-item>
          <a-form-item label="操作人">
            <a-input v-model="createForm.operator_name" />
          </a-form-item>
        </div>
        <div class="form-row">
          <a-form-item label="提交号（可选）">
            <a-input v-model="createForm.commit_id" />
          </a-form-item>
          <a-form-item label="变更单 ID（可选）">
            <a-input v-model="createForm.change_id" />
          </a-form-item>
        </div>
        <a-form-item label="幂等外部 ID（可选，重复提交会被拒绝）">
          <a-input v-model="createForm.external_id" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import {
  createReleaseEvent,
  listReleaseEvents,
  type ReleaseEventItem,
  type ReleaseEventListQuery
} from '@/api/change'
import { useAuthStore } from '@/stores/auth'
import {
  formatReleaseFreshness,
  formatReleaseImages,
  formatReleaseTime,
  normalizeReleaseTimeInput,
  parseReleaseImagesInput,
  releaseKindColor,
  releaseKindLabel,
  releaseOriginLabel,
  releaseStatusColor,
  releaseStatusLabel
} from '../composables/releaseEventDisplay'

const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('app:changes:write'))

const items = ref<ReleaseEventItem[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const lastSuccessAt = ref<string | null>(null)
const stale = ref(true)
const createVisible = ref(false)

const filters = reactive({
  service_name: '',
  environment: '',
  kind: '',
  status: '',
  range: [] as number[]
})
const createForm = reactive({
  service_name: '',
  environment: '',
  kind: 'release',
  status: 'success',
  started_at: '',
  finished_at: '',
  images_before: '',
  images_after: '',
  cluster_id: '',
  namespace: '',
  application_id: '',
  operator_name: '',
  commit_id: '',
  change_id: '',
  external_id: ''
})

const pagination = reactive({ total: 0, current: 1, pageSize: pageSize.value, showTotal: true })

async function load() {
  loading.value = true
  try {
    const params: ReleaseEventListQuery = {
      page: page.value,
      page_size: pageSize.value,
      service_name: filters.service_name.trim() || undefined,
      environment: filters.environment.trim() || undefined,
      kind: filters.kind || undefined,
      status: filters.status || undefined
    }
    if (filters.range.length === 2) {
      const from = new Date(filters.range[0])
      const to = new Date(filters.range[1])
      if (!Number.isNaN(from.getTime())) params.started_from = from.toISOString()
      if (!Number.isNaN(to.getTime())) params.started_to = to.toISOString()
    }
    const res = await listReleaseEvents(params)
    items.value = res.items || []
    pagination.total = res.total
    pagination.current = page.value
    lastSuccessAt.value = res.last_success_at || null
    stale.value = Boolean(res.stale)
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

async function submitCreate() {
  if (!createForm.service_name.trim()) {
    Message.warning('请填写服务名')
    return false
  }
  const startedAt = normalizeReleaseTimeInput(createForm.started_at)
  if (!startedAt) {
    Message.warning('开始时间格式不正确，请使用 RFC3339（如 2026-12-01T03:00:00+08:00）')
    return false
  }
  let finishedAt: string | undefined
  if (createForm.finished_at.trim()) {
    const normalized = normalizeReleaseTimeInput(createForm.finished_at)
    if (!normalized) {
      Message.warning('结束时间格式不正确')
      return false
    }
    if (new Date(normalized).getTime() < new Date(startedAt).getTime()) {
      Message.warning('结束时间不能早于开始时间')
      return false
    }
    finishedAt = normalized
  }
  try {
    await createReleaseEvent({
      service_name: createForm.service_name.trim(),
      environment: createForm.environment.trim(),
      kind: createForm.kind,
      status: createForm.status,
      started_at: startedAt,
      finished_at: finishedAt,
      images_before: parseReleaseImagesInput(createForm.images_before),
      images_after: parseReleaseImagesInput(createForm.images_after),
      cluster_id: createForm.cluster_id.trim(),
      namespace: createForm.namespace.trim(),
      application_id: createForm.application_id.trim(),
      operator_name: createForm.operator_name.trim(),
      commit_id: createForm.commit_id.trim(),
      change_id: createForm.change_id.trim(),
      external_id: createForm.external_id.trim() || undefined
    })
    Message.success('发版事件已补录')
    createForm.service_name = ''
    createForm.started_at = ''
    createForm.finished_at = ''
    createForm.images_before = ''
    createForm.images_after = ''
    createForm.external_id = ''
    createVisible.value = false
    reload()
    return true
  } catch {
    return false
  }
}

onMounted(load)
</script>

<style scoped>
.release-events-tab {
  padding-top: 4px;
}
.freshness-alert {
  margin-bottom: 10px;
}
.toolbar {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 12px;
  margin-bottom: 12px;
  flex-wrap: wrap;
}
.filters {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
}
.freshness-hint {
  color: var(--color-text-3);
  font-size: 12px;
}
.sub-text {
  color: var(--color-text-3);
  font-size: 12px;
}
.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
  word-break: break-all;
}
.form-row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}
</style>
