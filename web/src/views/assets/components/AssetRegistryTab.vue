<template>
  <div class="registry-layout">
    <!-- 左栏：应用选择器。内容少、字段短，固定为窄栏，不再与右侧宽表平分宽度 -->
    <section class="registry-panel registry-panel--apps">
      <a-card
        title="应用"
        :bordered="false"
        class="assets-card"
      >
        <template #extra>
          <a-space :size="6">
            <a-button
              size="small"
              aria-label="刷新应用"
              @click="emit('refresh-apps')"
            >
              <template #icon>
                <IconRefresh />
              </template>
            </a-button>
            <a-button
              type="primary"
              size="small"
              @click="emit('create-app')"
            >
              新建应用
            </a-button>
          </a-space>
        </template>

        <a-table
          class="page-table page-table-fit"
          :style="appFitStyle"
          :table-layout-fixed="true"
          :columns="appColumns"
          :data="applications"
          :loading="appsLoading"
          row-key="id"
          :pagination="appPagination"
          :bordered="false"
          :row-class="appRowClass"
          @page-change="(page: number) => emit('app-page-change', page)"
          @page-size-change="(size: number) => emit('app-page-size-change', size)"
          @row-click="(record: TableData) => emit('select-app', record)"
        >
          <template #name="{ record }">
            <a-tooltip :content="appDetail(record as Application)">
              <div class="app-cell">
                <span class="app-cell-name">{{ record.name }}</span>
                <span class="app-cell-meta">{{ appMeta(record as Application) }}</span>
              </div>
            </a-tooltip>
          </template>
          <template #actions="{ record }">
            <a-space
              :size="0"
              @click.stop
            >
              <a-tooltip content="应用详情">
                <a-button
                  type="text"
                  size="mini"
                  aria-label="应用详情"
                  @click="goApplicationDetail((record as Application).id)"
                >
                  <template #icon>
                    <IconEye />
                  </template>
                </a-button>
              </a-tooltip>
              <a-tooltip content="编辑应用">
                <a-button
                  type="text"
                  size="mini"
                  aria-label="编辑应用"
                  @click="emit('edit-app', record as Application)"
                >
                  <template #icon>
                    <IconEdit />
                  </template>
                </a-button>
              </a-tooltip>
              <a-tooltip content="删除应用（预检阻塞项，支持级联删除）">
                <a-button
                  type="text"
                  size="mini"
                  status="danger"
                  aria-label="删除应用"
                  @click="openDeleteWizard('application', (record as Application).id, (record as Application).name)"
                >
                  <template #icon>
                    <IconDelete />
                  </template>
                </a-button>
              </a-tooltip>
            </a-space>
          </template>
        </a-table>
      </a-card>
    </section>

    <!-- 右栏：资源清单。占满剩余宽度，筛选与操作分层，默认视图不产生横向滚动 -->
    <section class="registry-panel registry-panel--resources">
      <a-card
        :title="resourceCardTitle"
        :bordered="false"
        class="assets-card"
      >
        <template #extra>
          <a-space :size="6">
            <a-popover
              trigger="click"
              position="br"
            >
              <a-button size="small">
                <template #icon>
                  <IconSettings />
                </template>
                列设置
              </a-button>
              <template #content>
                <div class="assets-column-settings">
                  <div class="assets-column-settings-title">
                    附加列
                  </div>
                  <a-checkbox-group
                    :model-value="visibleExtraColumns"
                    direction="vertical"
                    :options="optionalColumnOptions"
                    @change="onVisibleColumnsChange"
                  />
                  <div class="assets-column-settings-hint">
                    勾选后表格转为横向滚动模式；设置会保存在本机
                  </div>
                </div>
              </template>
            </a-popover>
            <a-button
              size="small"
              :disabled="!selectedAppId"
              @click="emit('refresh-resources')"
            >
              <template #icon>
                <IconRefresh />
              </template>
              刷新
            </a-button>
            <a-button
              size="small"
              :disabled="!selectedAppId"
              :loading="exportingResources"
              @click="emit('export-resources')"
            >
              <template #icon>
                <IconDownload />
              </template>
              导出 CSV
            </a-button>
            <a-button
              type="primary"
              size="small"
              :disabled="!selectedAppId"
              @click="emit('create-resource')"
            >
              新建资源
            </a-button>
          </a-space>
        </template>

        <!-- 筛选独立成行：不再挤在 Arco 卡片 header（固定高度会裁掉换行内容） -->
        <div class="registry-toolbar">
          <div class="registry-toolbar-row">
            <a-space
              wrap
              :size="8"
            >
              <a-input
                v-model="filterKeyword"
                :disabled="!selectedAppId"
                allow-clear
                placeholder="搜索资源名 / ID / 账号"
                size="small"
                style="width: 200px"
                @press-enter="emit('apply-filters')"
                @clear="emit('apply-filters')"
              >
                <template #prefix>
                  <IconSearch />
                </template>
              </a-input>
              <a-select
                v-model="filterSource"
                :disabled="!selectedAppId"
                allow-clear
                placeholder="来源"
                size="small"
                style="width: 108px"
                @change="emit('apply-filters')"
                @clear="emit('apply-filters')"
              >
                <a-option value="cloud_sync">
                  云同步
                </a-option>
                <a-option value="manual">
                  手工
                </a-option>
              </a-select>
              <a-select
                v-model="filterCloudResourceType"
                :disabled="!selectedAppId"
                :loading="filterOptionsLoading"
                allow-clear
                allow-search
                allow-create
                placeholder="云类型"
                size="small"
                style="width: 118px"
                @change="emit('apply-filters')"
                @clear="emit('apply-filters')"
              >
                <a-option
                  v-for="item in resourceFilterOptions.cloud_resource_types"
                  :key="item"
                  :value="item"
                >
                  {{ item }}
                </a-option>
              </a-select>
              <a-select
                v-model="filterRegion"
                :disabled="!selectedAppId"
                :loading="filterOptionsLoading"
                allow-clear
                allow-search
                allow-create
                placeholder="Region"
                size="small"
                style="width: 138px"
                @change="emit('apply-filters')"
                @clear="emit('apply-filters')"
              >
                <a-option
                  v-for="item in resourceFilterOptions.regions"
                  :key="item"
                  :value="item"
                >
                  {{ item }}
                </a-option>
              </a-select>
              <a-select
                v-model="filterSyncStatus"
                :disabled="!selectedAppId"
                allow-clear
                placeholder="同步状态"
                size="small"
                style="width: 118px"
                @change="emit('apply-filters')"
                @clear="emit('apply-filters')"
              >
                <a-option value="active">
                  active
                </a-option>
                <a-option value="stale">
                  stale
                </a-option>
              </a-select>
              <a-button
                type="primary"
                size="small"
                :disabled="!selectedAppId"
                @click="emit('apply-filters')"
              >
                筛选
              </a-button>
              <a-button
                size="small"
                :disabled="!selectedAppId"
                @click="emit('reset-filters')"
              >
                重置
              </a-button>
            </a-space>
            <span class="registry-toolbar-count">
              共 {{ resourcePagination.total }} 条资源
              <template v-if="activeFilterChips.length">
                · {{ activeFilterChips.length }} 个筛选条件
              </template>
            </span>
          </div>
          <div
            v-if="activeFilterChips.length"
            class="registry-filter-chips"
          >
            <span class="registry-filter-chips-label">已筛选</span>
            <a-tag
              v-for="chip in activeFilterChips"
              :key="chip.key"
              size="small"
              closable
              @close="removeFilter(chip.key)"
            >
              {{ chip.label }}
            </a-tag>
            <a-button
              type="text"
              size="mini"
              @click="emit('reset-filters')"
            >
              清空
            </a-button>
          </div>
        </div>

        <a-empty
          v-if="!selectedAppId"
          class="assets-empty"
          description="请先在左侧选择应用"
        />
        <a-table
          v-else
          :class="['page-table', { 'page-table-fit': fitResourceTable }]"
          :style="fitResourceTable ? resourceFitStyle : undefined"
          :table-layout-fixed="true"
          :columns="resourceColumns"
          :data="resources"
          :loading="resourcesLoading"
          row-key="id"
          :pagination="resourcePagination"
          :scroll="resourceTableScroll"
          :bordered="false"
          :row-class="resourceRowClass"
          @page-change="(page: number) => emit('resource-page-change', page)"
          @page-size-change="(size: number) => emit('resource-page-size-change', size)"
          @sorter-change="(field: string, direction: string) => emit('resource-sorter-change', field, direction)"
        >
          <template #empty>
            <div
              v-if="!resourcesLoading"
              class="assets-table-empty"
            >
              <a-empty :description="activeFilterChips.length ? '没有符合当前筛选条件的资源' : '该应用下还没有资源'" />
              <a-button
                v-if="activeFilterChips.length"
                size="small"
                @click="emit('reset-filters')"
              >
                清空筛选条件
              </a-button>
              <a-button
                v-else
                type="primary"
                size="small"
                @click="emit('create-resource')"
              >
                新建资源
              </a-button>
            </div>
          </template>
          <template #source="{ record }">
            <a-tag
              v-if="(record as Resource).source === 'cloud_sync'"
              color="arcoblue"
              size="small"
            >
              云同步
            </a-tag>
            <a-tooltip
              v-else-if="(record as Resource).source === 'identity_registration' && !(record as Resource).verified"
              content="身份登记产物，名称来自客户端自报，尚未被 SigNoz/云资源等独立证据验证；可在拓扑页「服务身份」重新验证提升"
            >
              <a-tag
                color="orange"
                size="small"
              >
                未验证
              </a-tag>
            </a-tooltip>
            <a-tag
              v-else-if="(record as Resource).source === 'identity_registration'"
              color="green"
              size="small"
            >
              身份登记
            </a-tag>
            <a-tag
              v-else
              size="small"
            >
              手工
            </a-tag>
          </template>
          <template #relation_count="{ record }">
            <span v-if="(record as Resource).relation_count">{{ (record as Resource).relation_count }}</span>
            <span v-else>-</span>
          </template>
          <template #cloud_resource_id="{ record }">
            <a-tooltip
              v-if="(record as Resource).cloud_resource_id"
              :content="(record as Resource).cloud_resource_id"
            >
              <span class="assets-id">{{ shortId((record as Resource).cloud_resource_id) }}</span>
            </a-tooltip>
            <span v-else>-</span>
          </template>
          <template #integration_account_id="{ record }">
            <a-tooltip
              v-if="(record as Resource).integration_account_id"
              :content="(record as Resource).integration_account_id"
            >
              <span class="assets-id">{{ shortId((record as Resource).integration_account_id) }}</span>
            </a-tooltip>
            <span v-else>-</span>
          </template>
          <template #cloud_resource_type="{ record }">
            {{ (record as Resource).cloud_resource_type || '-' }}
          </template>
          <template #region="{ record }">
            <a-tooltip
              v-if="(record as Resource).region"
              :content="(record as Resource).region"
            >
              <span class="assets-id">{{ (record as Resource).region }}</span>
            </a-tooltip>
            <span v-else>-</span>
          </template>
          <template #sync_status="{ record }">
            <a-tag
              v-if="(record as Resource).sync_status"
              :color="(record as Resource).sync_status === 'stale' ? 'orangered' : 'green'"
              size="small"
            >
              {{ (record as Resource).sync_status }}
            </a-tag>
            <span v-else>-</span>
          </template>
          <template #last_synced_at="{ record }">
            {{ formatTs((record as Resource).last_synced_at) }}
          </template>
          <template #created_at="{ record }">
            {{ formatTs((record as Resource).created_at) }}
          </template>
          <template #updated_at="{ record }">
            {{ formatTs((record as Resource).updated_at) }}
          </template>
          <template #sync_batch_id="{ record }">
            <a-tooltip
              v-if="(record as Resource).sync_batch_id"
              :content="(record as Resource).sync_batch_id"
            >
              <span class="assets-id">{{ shortId((record as Resource).sync_batch_id) }}</span>
            </a-tooltip>
            <span v-else>-</span>
          </template>
          <template #labels="{ record }">
            <a-popover
              v-if="labelEntries((record as Resource).labels).length"
              title="Labels"
            >
              <template #content>
                <div class="asset-label-popover">
                  <div
                    v-for="item in labelEntries((record as Resource).labels)"
                    :key="item.key"
                    class="asset-label-row"
                  >
                    <span class="asset-label-key">{{ item.key }}</span>
                    <span class="asset-label-value">{{ item.displayValue }}</span>
                  </div>
                </div>
              </template>
              <div class="asset-label-tags">
                <a-tag
                  v-for="item in labelPreviewEntries(record as Resource)"
                  :key="item.key"
                  size="small"
                >
                  {{ item.key }}={{ item.displayValue }}
                </a-tag>
                <a-tag
                  v-if="labelEntries((record as Resource).labels).length > 3"
                  size="small"
                >
                  +{{ labelEntries((record as Resource).labels).length - 3 }}
                </a-tag>
              </div>
            </a-popover>
            <span v-else>-</span>
          </template>
          <template #actions="{ record }">
            <a-space :size="2">
              <a-button
                type="text"
                size="mini"
                @click="goResourceDetail((record as Resource).id)"
              >
                详情
              </a-button>
              <a-button
                type="text"
                size="mini"
                @click="emit('edit-resource', record as Resource)"
              >
                编辑
              </a-button>
              <a-button
                type="text"
                size="mini"
                status="danger"
                @click="openDeleteWizard('resource', (record as Resource).id, (record as Resource).name || (record as Resource).cloud_resource_id || '')"
              >
                删除
              </a-button>
            </a-space>
          </template>
        </a-table>
      </a-card>
    </section>
    <AssetDeleteWizard
      v-model:visible="deleteWizardVisible"
      :target-type="deleteWizardType"
      :target-id="deleteWizardId"
      :target-name="deleteWizardName"
      @done="onDeleteWizardDone"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import type { CSSProperties } from 'vue'
import {
  IconDelete,
  IconDownload,
  IconEdit,
  IconEye,
  IconRefresh,
  IconSearch,
  IconSettings
} from '@arco-design/web-vue/es/icon'
import type { TableInstance } from '@arco-design/web-vue/es/table'
import type { TableData } from '@arco-design/web-vue/es/table/interface'
import type { Application } from '@/api/asset-applications'
import type { Resource, ResourceFilterOptions } from '@/api/asset-resources'
import {
  OPTIONAL_RESOURCE_COLUMNS,
  labelEntries,
  shortId
} from '../composables/assetUtils'
import type { OptionalResourceColumnKey, ResourceFilterState } from '../composables/assetUtils'
import AssetDeleteWizard from './AssetDeleteWizard.vue'

interface PaginationConfig {
  current: number
  pageSize: number
  total: number
  showTotal: boolean
  showPageSize: boolean
}

type ResourceFilterKey = keyof ResourceFilterState

const props = defineProps<{
  applications: Application[]
  appsLoading: boolean
  appColumns: TableInstance['columns']
  appPagination: PaginationConfig
  appRowClass: (record: TableData) => string
  selectedAppId: string
  resourceCardTitle: string
  resources: Resource[]
  resourcesLoading: boolean
  resourceColumns: TableInstance['columns']
  resourcePagination: PaginationConfig
  resourceTableScroll: Record<string, unknown>
  resourceRowClass: (record: TableData) => string
  resourceFilters: ResourceFilterState
  resourceFilterOptions: ResourceFilterOptions
  filterOptionsLoading: boolean
  exportingResources: boolean
  visibleExtraColumns: OptionalResourceColumnKey[]
}>()

const router = useRouter()

const emit = defineEmits<{
  'refresh-apps': []
  'create-app': []
  'edit-app': [app: Application]
  'delete-app': [app: Application]
  'refresh-resources': []
  'create-resource': []
  'edit-resource': [res: Resource]
  'delete-resource': [res: Resource]
  'apply-filters': []
  'reset-filters': []
  'export-resources': []
  'resource-sorter-change': [dataIndex: string, direction: string]
  'column-visibility-change': [keys: OptionalResourceColumnKey[]]
  'select-app': [record: TableData]
  'app-page-change': [page: number]
  'app-page-size-change': [size: number]
  'resource-page-change': [page: number]
  'resource-page-size-change': [size: number]
  'update:resourceFilters': [filters: ResourceFilterState]
}>()

// 删除向导：预检阻塞项（拓扑关系/匹配规则/告警引用），支持逐个或级联删除。
const deleteWizardVisible = ref(false)
const deleteWizardType = ref<'resource' | 'application'>('resource')
const deleteWizardId = ref('')
const deleteWizardName = ref('')

function goApplicationDetail(id: string) {
  if (!id) return
  router.push({ path: `/assets/applications/${id}` })
}

function goResourceDetail(id: string) {
  if (!id) return
  router.push({ path: `/assets/resources/${id}` })
}

function openDeleteWizard(type: 'resource' | 'application', id: string, name: string) {
  deleteWizardType.value = type
  deleteWizardId.value = id
  deleteWizardName.value = name || id
  deleteWizardVisible.value = true
}

function onDeleteWizardDone() {
  if (deleteWizardType.value === 'application') {
    emit('refresh-apps')
  }
  emit('refresh-resources')
}


const filterKeyword = computed({
  get: () => props.resourceFilters.keyword,
  set: (val: string) => emit('update:resourceFilters', { ...props.resourceFilters, keyword: val })
})

const filterSource = computed({
  get: () => props.resourceFilters.source,
  set: (val: string) => emit('update:resourceFilters', { ...props.resourceFilters, source: val })
})

const filterCloudResourceType = computed({
  get: () => props.resourceFilters.cloud_resource_type,
  set: (val: string) => emit('update:resourceFilters', { ...props.resourceFilters, cloud_resource_type: val })
})

const filterRegion = computed({
  get: () => props.resourceFilters.region,
  set: (val: string) => emit('update:resourceFilters', { ...props.resourceFilters, region: val })
})

const filterSyncStatus = computed({
  get: () => props.resourceFilters.sync_status,
  set: (val: string) => emit('update:resourceFilters', { ...props.resourceFilters, sync_status: val })
})

const filterFieldLabels: Record<ResourceFilterKey, string> = {
  keyword: '关键词',
  source: '来源',
  cloud_resource_type: '云类型',
  region: 'Region',
  sync_status: '同步状态'
}

const filterValueLabels: Partial<Record<ResourceFilterKey, Record<string, string>>> = {
  source: { cloud_sync: '云同步', manual: '手工' }
}

// 已生效条件显式回显，避免「点了筛选但看不出有没有生效」。
const activeFilterChips = computed(() =>
  (Object.keys(filterFieldLabels) as ResourceFilterKey[])
    .filter((key) => (props.resourceFilters[key] || '').trim())
    .map((key) => {
      const value = props.resourceFilters[key].trim()
      return {
        key,
        label: `${filterFieldLabels[key]}：${filterValueLabels[key]?.[value] || value}`
      }
    })
)

function removeFilter(key: ResourceFilterKey) {
  emit('update:resourceFilters', { ...props.resourceFilters, [key]: '' })
  emit('apply-filters')
}

// 列宽按百分比交给 .page-table-fit，表格随容器缩放，始终 100% 铺满。
// 顺序与 appColumns / 默认 resourceColumns 一一对应；勾选附加列后不再套用 fit。
const appFitStyle: CSSProperties = {
  '--aiops-col-1': '76%',
  '--aiops-col-2': '24%'
}

const resourceFitStyle: CSSProperties = {
  '--aiops-col-1': '16%',
  '--aiops-col-2': '8%',
  '--aiops-col-3': '8%',
  '--aiops-col-4': '9%',
  '--aiops-col-5': '14%',
  '--aiops-col-6': '15%',
  '--aiops-col-7': '10%',
  '--aiops-col-8': '9%',
  '--aiops-col-9': '11%'
}

const fitResourceTable = computed(() => !('x' in props.resourceTableScroll))

const optionalColumnOptions = OPTIONAL_RESOURCE_COLUMNS.map((col) => ({
  label: col.label,
  value: col.key
}))

const optionalColumnKeys = OPTIONAL_RESOURCE_COLUMNS.map((col) => col.key)

function onVisibleColumnsChange(values: unknown[]) {
  // 只回传白名单内的 key，保持列定义与勾选状态严格对齐。
  emit('column-visibility-change', optionalColumnKeys.filter((key) => values.includes(key)))
}

function appMeta(app: Application) {
  const env = app.environment || 'default'
  return app.namespace ? `${env} · ${app.namespace}` : env
}

function appDetail(app: Application) {
  const services = (app.observability_service_names || []).join(', ')
  return [app.name, appMeta(app), services ? `观测服务 ${services}` : '', app.description].filter(Boolean).join(' · ')
}

function formatTs(ts?: number) {
  if (!ts) return '-'
  return new Date(ts * 1000).toLocaleString()
}

function labelPreviewEntries(resource: Resource) {
  return labelEntries(resource.labels).slice(0, 3)
}
</script>
