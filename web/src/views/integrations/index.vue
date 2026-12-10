<template>
  <div class="page-shell">
    <PageHeader
      title="云账号接入"
      description="管理云厂商与可观测平台连接，凭据仅由后端加密保存。"
    >
      <template #actions>
        <a-button
          :loading="loading"
          @click="loadAccounts"
        >刷新</a-button>
        <a-button
          type="primary"
          @click="openCreate"
        >新建账号</a-button>
      </template>
    </PageHeader>

    <a-card
      :bordered="false"
      class="page-card"
    >

      <IntegrationFilterForm
        v-model:provider="filters.provider"
        v-model:enabled="filters.enabled"
        v-model:keyword="filters.keyword"
        @search="onSearch"
        @reset="onResetFilters"
      />

      <a-table
        class="page-table page-table-fit"
        :style="fitTableStyle"
        :columns="columns"
        :data="accounts"
        :loading="loading"
        row-key="account_id"
        :pagination="pagination"
        :table-layout-fixed="true"
        @page-change="onPageChange"
        @page-size-change="onPageSizeChange"
      >
        <template #provider="{ record }">
          <a-tag
            class="cell-tag"
            :title="record.provider"
          >
            {{ record.provider }}
          </a-tag>
        </template>
        <template #enabled="{ record }">
          <a-tag :color="record.enabled ? 'green' : 'gray'">
            {{ record.enabled ? '启用' : '禁用' }}
          </a-tag>
        </template>
        <template #capabilities="{ record }">
          <a-space
            wrap
            :size="4"
          >
            <a-tag
              v-for="cap in record.capabilities || []"
              :key="cap"
              size="small"
            >
              {{ cap }}
            </a-tag>
            <span v-if="!record.capabilities?.length">—</span>
          </a-space>
        </template>
        <template #last_check="{ record }">
          {{ record.last_check_status || '—' }}
        </template>
        <template #actions="{ record }">
          <a-space
            class="row-actions"
            wrap
            :size="4"
          >
            <a-button
              type="text"
              size="small"
              :loading="checkingId === record.account_id"
              @click="onCheck(record.account_id)"
            >
              连通性
            </a-button>
            <a-button
              type="text"
              size="small"
              :loading="syncingIds.has(record.account_id)"
              @click="onSyncAssets(record.account_id)"
            >
              同步资源
            </a-button>
            <a-button
              type="text"
              size="small"
              @click="openEdit(record)"
            >
              编辑
            </a-button>
            <a-popconfirm
              content="确定删除该接入账号？"
              @ok="onDelete(record.account_id)"
            >
              <a-button
                type="text"
                size="small"
                status="danger"
              >
                删除
              </a-button>
            </a-popconfirm>
          </a-space>
        </template>
      </a-table>
    </a-card>

    <a-modal
      v-model:visible="formVisible"
      :title="editingId ? '编辑接入账号' : '新建接入账号'"
      :ok-loading="saving"
      width="560px"
      @ok="onSubmit"
      @cancel="closeForm"
    >
      <a-form
        :model="form"
        layout="vertical"
      >
        <a-form-item
          label="名称"
          required
        >
          <a-input
            v-model="form.name"
            placeholder="显示名称"
          />
        </a-form-item>
        <a-form-item
          label="Provider"
          required
        >
          <a-select
            v-model="form.provider"
            :disabled="!!editingId"
          >
            <a-option value="huawei_cloud">
              huawei_cloud
            </a-option>
            <a-option value="signoz">
              signoz
            </a-option>
            <a-option value="prometheus">
              prometheus
            </a-option>
            <a-option value="loki">
              loki
            </a-option>
            <a-option value="elasticsearch">
              elasticsearch
            </a-option>
            <a-option value="kubernetes">
              kubernetes
            </a-option>
          </a-select>
        </a-form-item>
        <a-form-item
          label="认证方式"
          required
        >
          <a-select v-model="form.auth_type">
            <a-option value="none">
              none（联调占位）
            </a-option>
            <a-option value="ak_sk">
              ak_sk
            </a-option>
            <a-option value="api_token">
              api_token
            </a-option>
            <a-option value="agency">
              agency
            </a-option>
            <a-option value="kubeconfig">
              kubeconfig
            </a-option>
          </a-select>
        </a-form-item>
        <a-form-item label="区域">
          <a-input
            v-model="regionsText"
            placeholder="逗号分隔，如 cn-north-4"
          />
        </a-form-item>
        <a-form-item
          label="Project ID"
          :required="needsHuaweiProjectID"
        >
          <a-input
            v-model="form.project_id"
            :placeholder="needsHuaweiProjectID ? '华为云 project_id（必填）' : '华为云 project_id（可选）'"
          />
        </a-form-item>

        <HuaweiExtraConfigForm
          v-if="isHuaweiCloud"
          v-model:region-projects-text="regionProjectsText"
          :huawei-extra="huaweiExtra"
          :regions-text="regionsText"
        />

        <a-form-item
          v-if="form.auth_type === 'ak_sk'"
          :label="(form.provider === 'loki' || form.provider === 'elasticsearch') ? '用户名' : 'Access Key'"
        >
          <a-input
            v-model="credential.access_key"
            :placeholder="(form.provider === 'loki' || form.provider === 'elasticsearch') ? 'basic auth 用户名，仅写入，不回显' : '仅写入，不回显'"
          />
        </a-form-item>
        <a-form-item
          v-if="form.auth_type === 'ak_sk'"
          :label="(form.provider === 'loki' || form.provider === 'elasticsearch') ? '密码' : 'Secret Key'"
        >
          <a-input-password
            v-model="credential.secret_key"
            :placeholder="(form.provider === 'loki' || form.provider === 'elasticsearch') ? 'basic auth 密码，仅写入，不回显' : '仅写入，不回显'"
          />
        </a-form-item>
        <a-form-item
          v-if="form.auth_type === 'api_token'"
          label="API Token"
        >
          <a-input-password
            v-model="credential.api_token"
            placeholder="仅写入，不回显"
          />
        </a-form-item>
        <a-form-item
          v-if="form.auth_type === 'agency'"
          label="Agency Name"
          required
        >
          <a-input
            v-model="credential.agency_name"
            placeholder="华为云委托名，仅写入，不回显"
          />
        </a-form-item>
        <a-form-item
          v-if="form.auth_type === 'agency'"
          label="Domain Name"
          required
        >
          <a-input
            v-model="credential.domain_name"
            placeholder="华为云账号名（domain），仅写入，不回显"
          />
        </a-form-item>
        <a-form-item
          v-if="form.auth_type === 'kubeconfig'"
          label="Kubeconfig"
          required
        >
          <a-textarea
            v-model="credential.kubeconfig"
            placeholder="kubeconfig YAML 全文，仅写入不回显；Vault 加密存储。v1 仅支持静态形态（client-cert/token/basic），exec-plugin 不支持"
            :auto-size="{ minRows: 4, maxRows: 10 }"
          />
        </a-form-item>
        <a-form-item
          v-if="needsBaseURL"
          label="Base URL"
          required
        >
          <a-input
            v-model="credential.base_url"
            :placeholder="baseURLPlaceholder"
          />
        </a-form-item>
        <a-form-item
          v-if="form.provider === 'loki'"
          label="Org ID（可选）"
        >
          <a-input
            v-model="credential.org_id"
            placeholder="多租户 Loki 的 X-Scope-OrgID，单租户留空"
          />
        </a-form-item>
        <a-form-item
          v-if="form.provider === 'elasticsearch' && form.auth_type === 'api_token'"
          label="API Key（可选）"
        >
          <a-input-password
            v-model="credential.api_key"
            placeholder="原生 ES ApiKey；填了优先于上方 Token 使用"
          />
        </a-form-item>
        <a-form-item
          v-if="form.provider === 'elasticsearch'"
          label="索引模式（可选）"
        >
          <a-input
            v-model="credential.index"
            placeholder="默认 logs-*；如 filebeat-* 或 app-logs-*"
          />
        </a-form-item>
        <a-form-item label="归属团队">
          <a-input v-model="form.owner_team" />
        </a-form-item>
        <a-form-item label="描述">
          <a-textarea
            v-model="form.description"
            :auto-size="{ minRows: 2, maxRows: 4 }"
          />
        </a-form-item>
        <a-form-item label="启用">
          <a-switch v-model="form.enabled" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, type CSSProperties } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import {
  checkIntegrationAccount,
  createIntegrationAccount,
  deleteIntegrationAccount,
  listIntegrationAccounts,
  updateIntegrationAccount,
  type HuaweiCloudExtraConfig,
  type HuaweiCloudSyncMode,
  type IntegrationAccount
} from '@/api/integration'
import {
  getSyncBatchNotice,
  isAssetSyncInProgressError,
  pollSyncBatch,
  SyncStillRunningError,
  triggerAssetSync
} from '@/api/asset'
import { getApiError } from '@/api/request'
import PageHeader from '@/components/PageHeader.vue'
import IntegrationFilterForm from './components/IntegrationFilterForm.vue'
import HuaweiExtraConfigForm from './components/HuaweiExtraConfigForm.vue'
import {
  extractUnknownExtraConfig,
  formatRegionProjects,
  mergeHuaweiExtraConfig,
  parseRegionProjects,
  parseRegions
} from './composables/huaweiConfig'

const loading = ref(false)
const saving = ref(false)
const checkingId = ref('')
const syncingIds = ref(new Set<string>())
const accounts = ref<IntegrationAccount[]>([])
const formVisible = ref(false)
const editingId = ref('')

const filters = reactive<{ provider?: string; enabled?: boolean; keyword?: string }>({})
const pagination = reactive({ current: 1, pageSize: 20, total: 0, showTotal: true })

const form = reactive({
  name: '',
  provider: 'huawei_cloud',
  auth_type: 'none',
  project_id: '',
  owner_team: '',
  description: '',
  enabled: true
})
const regionsText = ref('')
const regionProjectsText = ref('')
const credential = reactive({ access_key: '', secret_key: '', api_token: '', api_key: '', agency_name: '', domain_name: '', base_url: '', org_id: '', index: '', kubeconfig: '' })
const huaweiExtra = reactive({
  sync_mode: 'ces' as HuaweiCloudSyncMode,
  resource_group_name: '',
  resource_group_id: '',
  enterprise_project_id: '',
  max_resources: 20000,
  lts_log_group_id: '',
  lts_log_stream_id: '',
  lts_service_name: '',
  apm_business_id: '',
  apm_env_id: ''
})
const preservedExtraConfig = ref<Record<string, unknown>>({})

const isHuaweiCloud = computed(() => form.provider === 'huawei_cloud')

// signoz 任意认证方式都必须有 base_url（none 时凭证材料只含 base_url），
// prometheus 除 none 外需要；huawei_cloud 由平台按 region 拼接不需要手填。
const needsBaseURL = computed(
  () => form.provider === 'signoz' || form.provider === 'loki' || form.provider === 'elasticsearch' || (form.provider === 'prometheus' && form.auth_type !== 'none')
)

const baseURLPlaceholder = computed(() => {
  if (form.provider === 'signoz') return 'http://127.0.0.1:8080'
  if (form.provider === 'loki') return 'http://127.0.0.1:3100'
  if (form.provider === 'elasticsearch') return 'http://127.0.0.1:9200'
  return 'http://127.0.0.1:9090'
})

const needsHuaweiAKSK = computed(
  () => form.provider === 'huawei_cloud' && form.auth_type === 'ak_sk'
)

const parsedRegionProjects = computed(() => parseRegionProjects(regionProjectsText.value).items)

const missingRegionProjects = computed(() => {
  const configured = new Set(parsedRegionProjects.value.map((item) => item.region.toLowerCase()))
  return parseRegions(regionsText.value).filter((region) => !configured.has(region.toLowerCase()))
})

// 顶层 project_id 作为未在 region_projects 中配置的 region 的回落值，
// 仅当存在未覆盖 region 时才必填；全部 region 已由 region_projects 提供时不强制。
const needsHuaweiProjectID = computed(
  () => needsHuaweiAKSK.value && missingRegionProjects.value.length > 0
)


// 列宽不再写死 px：比例由 fitTableStyle 以百分比注入，表格随容器自动缩放，
// 始终 100% 铺满、不产生横向滚动条。顺序与 columns 一一对应。
const fitTableStyle: CSSProperties = {
  '--aiops-col-1': '16%',
  '--aiops-col-2': '12%',
  '--aiops-col-3': '13%',
  '--aiops-col-4': '9%',
  '--aiops-col-5': '18%',
  '--aiops-col-6': '10%',
  '--aiops-col-7': '22%'
}

const columns = [
  { title: '账号 ID', dataIndex: 'account_id', ellipsis: true, tooltip: true },
  { title: '名称', dataIndex: 'name', ellipsis: true, tooltip: true },
  { title: 'Provider', slotName: 'provider' },
  { title: '状态', slotName: 'enabled' },
  { title: '能力', slotName: 'capabilities' },
  { title: '最近检查', slotName: 'last_check' },
  { title: '操作', slotName: 'actions' }
]

function resetHuaweiExtra() {
  huaweiExtra.sync_mode = 'ces'
  huaweiExtra.resource_group_name = ''
  huaweiExtra.resource_group_id = ''
  huaweiExtra.enterprise_project_id = ''
  huaweiExtra.max_resources = 20000
  huaweiExtra.lts_log_group_id = ''
  huaweiExtra.lts_log_stream_id = ''
  huaweiExtra.lts_service_name = ''
  huaweiExtra.apm_business_id = ''
  huaweiExtra.apm_env_id = ''
  regionProjectsText.value = ''
  preservedExtraConfig.value = {}
}

function readHuaweiExtraConfig(record: IntegrationAccount) {
  resetHuaweiExtra()
  const extra = record.extra_config
  if (!extra || typeof extra !== 'object' || Array.isArray(extra)) return
  const config = extra as HuaweiCloudExtraConfig
  preservedExtraConfig.value = extractUnknownExtraConfig(config as Record<string, unknown>)
  if (config.sync_mode) huaweiExtra.sync_mode = config.sync_mode
  // 编辑回显时，resource_group_name 只有在真实显式值时才回填；
  // 占位提示不作为提交值，避免前端把“未指定”短路成“显式全部资源”。
  if (typeof config.resource_group_name === 'string') {
    const trimmed = config.resource_group_name.trim()
    huaweiExtra.resource_group_name = trimmed && trimmed !== '全部资源' && trimmed !== 'All resources' && trimmed !== 'All Resources'
      ? trimmed
      : ''
  } else {
    huaweiExtra.resource_group_name = ''
  }
  if (typeof config.resource_group_id === 'string') huaweiExtra.resource_group_id = config.resource_group_id
  if (typeof config.enterprise_project_id === 'string') huaweiExtra.enterprise_project_id = config.enterprise_project_id
  if (typeof config.max_resources === 'number') huaweiExtra.max_resources = config.max_resources
  if (typeof config.lts_log_group_id === 'string') huaweiExtra.lts_log_group_id = config.lts_log_group_id
  if (typeof config.lts_log_stream_id === 'string') huaweiExtra.lts_log_stream_id = config.lts_log_stream_id
  if (typeof config.lts_service_name === 'string') huaweiExtra.lts_service_name = config.lts_service_name
  if (typeof config.apm_business_id === 'number') huaweiExtra.apm_business_id = String(config.apm_business_id)
  if (typeof config.apm_env_id === 'number') huaweiExtra.apm_env_id = String(config.apm_env_id)
  regionProjectsText.value = formatRegionProjects(config.region_projects)
}

function buildHuaweiExtraConfig(): HuaweiCloudExtraConfig | undefined {
  if (!isHuaweiCloud.value) return undefined
  const regionProjects = parseRegionProjects(regionProjectsText.value).items
  return mergeHuaweiExtraConfig(preservedExtraConfig.value, {
    sync_mode: huaweiExtra.sync_mode,
    resource_group_name: huaweiExtra.resource_group_name,
    resource_group_id: huaweiExtra.resource_group_id,
    enterprise_project_id: huaweiExtra.enterprise_project_id,
    max_resources: huaweiExtra.max_resources,
    region_projects: regionProjects,
    lts_log_group_id: huaweiExtra.lts_log_group_id.trim(),
    lts_log_stream_id: huaweiExtra.lts_log_stream_id.trim(),
    lts_service_name: huaweiExtra.lts_service_name.trim(),
    apm_business_id: huaweiExtra.apm_business_id.trim(),
    apm_env_id: huaweiExtra.apm_env_id.trim()
  })
}

function buildCredential(): Record<string, string> | undefined {
  const out: Record<string, string> = {}
  const baseURL = credential.base_url.trim()
  if (baseURL) {
    out.base_url = baseURL
  }
  if (form.auth_type === 'ak_sk' && (credential.access_key || credential.secret_key)) {
    out.access_key = credential.access_key
    out.secret_key = credential.secret_key
  }
  if (form.auth_type === 'agency' && (credential.agency_name || credential.domain_name)) {
    out.agency_name = credential.agency_name
    out.domain_name = credential.domain_name
  }
  if (form.auth_type === 'api_token' && credential.api_token) {
    out.api_token = credential.api_token
  }
  if (form.provider === 'loki' && credential.org_id.trim()) {
    out.org_id = credential.org_id.trim()
  }
  if (form.provider === 'elasticsearch') {
    if (credential.api_key.trim()) {
      out.api_key = credential.api_key.trim()
    }
    if (credential.index.trim()) {
      out.index = credential.index.trim()
    }
  }
  if (form.auth_type === 'kubeconfig' && credential.kubeconfig.trim()) {
    out.kubeconfig = credential.kubeconfig
  }
  if (Object.keys(out).length === 0) {
    return undefined
  }
  return out
}

async function loadAccounts() {
  loading.value = true
  try {
    const res = await listIntegrationAccounts({
      page: pagination.current,
      page_size: pagination.pageSize,
      provider: filters.provider,
      enabled: filters.enabled,
      keyword: filters.keyword?.trim() || undefined
    })
    accounts.value = res.items
    pagination.total = res.total
  } catch (err) {
    Message.error(getApiError(err)?.message || '加载账号失败')
  } finally {
    loading.value = false
  }
}

function onSearch() {
  pagination.current = 1
  loadAccounts()
}

function onResetFilters() {
  filters.provider = undefined
  filters.enabled = undefined
  filters.keyword = undefined
  onSearch()
}

function onPageChange(page: number) {
  pagination.current = page
  loadAccounts()
}

function onPageSizeChange(size: number) {
  pagination.pageSize = size
  pagination.current = 1
  loadAccounts()
}

function resetForm() {
  editingId.value = ''
  form.name = ''
  form.provider = 'huawei_cloud'
  form.auth_type = 'none'
  form.project_id = ''
  form.owner_team = ''
  form.description = ''
  form.enabled = true
  regionsText.value = ''
  resetHuaweiExtra()
  credential.access_key = ''
  credential.secret_key = ''
  credential.api_token = ''
  credential.base_url = ''
}

function openCreate() {
  resetForm()
  formVisible.value = true
}

function openEdit(record: IntegrationAccount) {
  editingId.value = record.account_id
  form.name = record.name
  form.provider = record.provider
  form.auth_type = record.auth_type
  form.project_id = record.project_id || ''
  form.owner_team = record.owner_team || ''
  form.description = record.description || ''
  form.enabled = record.enabled
  regionsText.value = (record.regions || []).join(', ')
  readHuaweiExtraConfig(record)
  credential.access_key = ''
  credential.secret_key = ''
  credential.api_token = ''
  credential.base_url = ''
  formVisible.value = true
}

function closeForm() {
  formVisible.value = false
}

async function onSubmit() {
  if (!form.name.trim()) {
    Message.warning('请填写名称')
    return
  }
  if (needsBaseURL.value && !credential.base_url.trim()) {
    Message.warning('Prometheus 非 none 认证必须填写 Base URL')
    return
  }
  if (needsHuaweiAKSK.value) {
    if (parseRegions(regionsText.value).length === 0) {
      Message.warning('华为云 ak_sk 账号必须填写至少一个区域')
      return
    }
    if (!form.project_id.trim() && missingRegionProjects.value.length > 0) {
      Message.warning('存在未在 region_projects 中配置的区域，必须填写顶层 Project ID 作为回落')
      return
    }
    if (!editingId.value && (!credential.access_key.trim() || !credential.secret_key.trim())) {
      Message.warning('新建华为云 ak_sk 账号必须填写 Access Key 与 Secret Key')
      return
    }
  }
  if (isHuaweiCloud.value) {
    if (!huaweiExtra.max_resources || huaweiExtra.max_resources < 1 || huaweiExtra.max_resources > 20000) {
      Message.warning('单次同步上限必须在 1 到 20000 之间')
      return
    }
    const parsedRegionProjectResult = parseRegionProjects(regionProjectsText.value)
    if (parsedRegionProjectResult.errors.length > 0) {
      Message.warning(parsedRegionProjectResult.errors[0])
      return
    }
  }
  saving.value = true
  try {
    const regions = parseRegions(regionsText.value)
    const cred = buildCredential()
    const extraConfig = buildHuaweiExtraConfig()
    if (editingId.value) {
      await updateIntegrationAccount(editingId.value, {
        name: form.name,
        auth_type: form.auth_type,
        regions,
        project_id: form.project_id,
        owner_team: form.owner_team,
        description: form.description,
        enabled: form.enabled,
        ...(extraConfig ? { extra_config: extraConfig } : {}),
        ...(cred ? { credential: cred } : {})
      })
      Message.success('账号已更新')
    } else {
      await createIntegrationAccount({
        name: form.name,
        provider: form.provider,
        auth_type: form.auth_type,
        regions,
        project_id: form.project_id,
        owner_team: form.owner_team,
        description: form.description,
        enabled: form.enabled,
        ...(extraConfig ? { extra_config: extraConfig } : {}),
        ...(cred ? { credential: cred } : {})
      })
      Message.success('账号已创建')
    }
    formVisible.value = false
    await loadAccounts()
  } catch (err) {
    Message.error(getApiError(err)?.message || '保存失败')
  } finally {
    saving.value = false
  }
}

// 组件卸载时取消进行中的同步轮询，避免泄漏与对已销毁组件的 Message 调用。
let syncPollingStopped = false
onBeforeUnmount(() => {
  syncPollingStopped = true
})

async function onSyncAssets(accountId: string) {
  syncingIds.value.add(accountId)
  try {
    // 触发同步：后端立即返回 running 批次，随后轮询到终态。
    const running = await triggerAssetSync(accountId)
    const batch = await pollSyncBatch(running.batch_id, { shouldStop: () => syncPollingStopped })
    const notice = getSyncBatchNotice(batch)
    Message[notice.type](notice.content)
  } catch (err) {
    if (isAssetSyncInProgressError(err)) {
      Message.warning('该账号正在同步，请稍后重试')
      return
    }
    if (err instanceof SyncStillRunningError) {
      Message.info(err.message)
      return
    }
    if (err instanceof Error && err.message === 'polling cancelled') {
      // 组件卸载取消，不提示
      return
    }
    Message.error(getApiError(err)?.message || '资源同步失败')
  } finally {
    syncingIds.value.delete(accountId)
  }
}

async function onCheck(accountId: string) {
  checkingId.value = accountId
  try {
    const res = await checkIntegrationAccount(accountId)
    const detail = (res.capabilities || []).join(', ') || res.message
    // HTTP 200 不代表检查通过：failed/unsupported 等业务失败不得用成功样式提示。
    if (res.status === 'ok' || res.status === 'passed' || res.status === 'success') {
      Message.success(`连通性 ${res.status}：${detail}`)
    } else {
      Message.warning(`连通性 ${res.status}：${detail}`)
    }
    await loadAccounts()
  } catch (err) {
    Message.error(getApiError(err)?.message || '连通性检查失败')
  } finally {
    checkingId.value = ''
  }
}

async function onDelete(accountId: string) {
  try {
    await deleteIntegrationAccount(accountId)
    Message.success('已删除')
    await loadAccounts()
  } catch (err) {
    Message.error(getApiError(err)?.message || '删除失败')
  }
}

onMounted(loadAccounts)
</script>

<style scoped lang="scss">
.sync-config-alert {
  margin-bottom: 16px;
}

/* 操作列四个动作在窄窗口下自动换行，压紧内边距保证全部可见 */
:deep(.row-actions .arco-btn) {
  padding-right: 4px;
  padding-left: 4px;
}

/* Provider 值较长（huawei_cloud），列被压窄时截断并保留原生 title 提示 */
:deep(.cell-tag) {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
</style>
