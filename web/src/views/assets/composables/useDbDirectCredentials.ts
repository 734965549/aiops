import { reactive, ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import Notification from '@arco-design/web-vue/es/notification'
import type { TableInstance } from '@arco-design/web-vue/es/table'
import * as assetApi from '@/api/asset-credentials'

// useDbDirectCredentials 数据库只读直连凭据登记（批次 G4，证据完备性 P2-2 前端）。
// 口令只写不回显：编辑回显时 password 恒为空，空值提交即保留原口令（后端语义）。

export interface CredentialFormState {
  integration_account_id: string
  region: string
  instance_id: string
  resource_id: string
  host: string
  port: number | undefined
  dbname: string
  username: string
  password: string
  enabled: boolean
  note: string
}

export function emptyCredentialForm(): CredentialFormState {
  return {
    integration_account_id: '', region: '', instance_id: '', resource_id: '',
    host: '', port: 5432, dbname: '', username: '', password: '', enabled: true, note: ''
  }
}

// buildUpsertPayload 构造提交载荷：编辑态空 password 剔除（保留原口令），
// 新建态必须有 password；trim 字符串字段。
export function buildUpsertPayload(form: CredentialFormState, isEdit: boolean): assetApi.DBDirectCredentialInput {
  const payload: assetApi.DBDirectCredentialInput = {
    integration_account_id: form.integration_account_id.trim(),
    instance_id: form.instance_id.trim(),
    host: form.host.trim(),
    port: form.port ?? 5432,
    dbname: form.dbname.trim(),
    username: form.username.trim(),
    enabled: form.enabled
  }
  if (form.region.trim()) payload.region = form.region.trim()
  if (form.resource_id.trim()) payload.resource_id = form.resource_id.trim()
  if (form.note.trim()) payload.note = form.note.trim()
  if (form.password !== '' || !isEdit) payload.password = form.password
  return payload
}

// validateCredentialForm 表单纯校验；返回空串表示通过。
export function validateCredentialForm(form: CredentialFormState, isEdit: boolean): string {
  if (!form.integration_account_id.trim()) return '请选择接入账号'
  if (!form.instance_id.trim()) return '实例 ID 必填'
  if (!form.host.trim()) return '主机地址必填'
  if (!form.port || form.port <= 0 || form.port > 65535) return '端口须在 1-65535'
  if (!form.dbname.trim()) return '数据库名必填'
  if (!form.username.trim()) return '用户名必填'
  if (!isEdit && form.password === '') return '首次登记必须输入口令'
  return ''
}

// probeStatusMeta 连通测试分类码 → 展示形态（五分类与后端一致）。
export function probeStatusMeta(status: string): { label: string; color: string } {
  switch (status) {
    case 'ok':
      return { label: '连通正常', color: 'green' }
    case 'ok_with_warnings':
      return { label: '连通（含警告）', color: 'orange' }
    case 'connect_failed':
      return { label: '连接失败', color: 'red' }
    case 'auth_failed':
      return { label: '认证失败', color: 'red' }
    case 'readonly_degraded':
      return { label: '只读权限不足', color: 'orange' }
    default:
      return { label: status || '未知', color: 'gray' }
  }
}

export function useDbDirectCredentials() {
  const items = ref<assetApi.DBDirectCredential[]>([])
  const loading = ref(false)
  const keyword = ref('')
  const pagination = reactive({ current: 1, pageSize: 10, total: 0, showTotal: true, showPageSize: true })

  const modalVisible = ref(false)
  const modalIsEdit = ref(false)
  const saving = ref(false)
  const form = reactive<CredentialFormState>(emptyCredentialForm())

  const testingId = ref('')
  const deletingId = ref('')
  // 行级连通测试结果：credential_id → 结果（不持久化，刷新即失）。
  const testResults = reactive<Record<string, assetApi.DBDirectCredentialTestResult>>({})

  const columns: TableInstance['columns'] = [
    { title: '实例 ID', dataIndex: 'instance_id', ellipsis: true, tooltip: true },
    { title: '账号', dataIndex: 'integration_account_id', width: 170, ellipsis: true, tooltip: true },
    { title: '主机', slotName: 'host', width: 180, ellipsis: true, tooltip: true },
    { title: '库/用户', slotName: 'dbuser', width: 150, ellipsis: true, tooltip: true },
    { title: '口令', slotName: 'credential', width: 80 },
    { title: '启用', slotName: 'enabled', width: 70 },
    { title: '连通测试', slotName: 'verify', width: 170 },
    { title: '最近采集', slotName: 'collected', width: 150 },
    { title: '操作', slotName: 'actions', width: 150, fixed: 'right' }
  ]

  async function load() {
    loading.value = true
    try {
      const res = await assetApi.listDBDirectCredentials({
        page: pagination.current, page_size: pagination.pageSize,
        keyword: keyword.value.trim() || undefined
      })
      items.value = res.items || []
      pagination.total = res.total || 0
    } finally {
      loading.value = false
    }
  }

  function onPageChange(page: number) {
    pagination.current = page
    void load()
  }

  function onPageSizeChange(size: number) {
    pagination.pageSize = size
    pagination.current = 1
    void load()
  }

  function applyFilter() {
    pagination.current = 1
    void load()
  }

  function openCreate() {
    Object.assign(form, emptyCredentialForm())
    modalIsEdit.value = false
    modalVisible.value = true
  }

  function openEdit(row: assetApi.DBDirectCredential) {
    Object.assign(form, emptyCredentialForm(), {
      integration_account_id: row.integration_account_id,
      region: row.region || '',
      instance_id: row.instance_id,
      resource_id: row.resource_id || '',
      host: row.host,
      port: row.port,
      dbname: row.dbname,
      username: row.username,
      // 口令永不回显——空值提交即保留原口令。
      password: '',
      enabled: row.enabled,
      note: row.note || ''
    })
    modalIsEdit.value = true
    modalVisible.value = true
  }

  async function submit() {
    const invalid = validateCredentialForm(form, modalIsEdit.value)
    if (invalid) {
      Message.warning(invalid)
      return false
    }
    saving.value = true
    try {
      await assetApi.upsertDBDirectCredential(buildUpsertPayload(form, modalIsEdit.value))
      Message.success(modalIsEdit.value ? '凭据已更新' : '凭据已登记')
      modalVisible.value = false
      await load()
      return true
    } catch {
      return false
    } finally {
      saving.value = false
    }
  }

  async function testConnection(row: assetApi.DBDirectCredential) {
    testingId.value = row.credential_id
    try {
      const res = await assetApi.testDBDirectCredential(row.credential_id)
      testResults[row.credential_id] = res
      const meta = probeStatusMeta(res.status)
      const notify = res.status === 'ok'
        ? Notification.success
        : res.status === 'ok_with_warnings' || res.status === 'readonly_degraded'
          ? Notification.warning
          : Notification.error
      notify({
        title: `连通测试：${meta.label}`,
        // detail 是后端脱敏分类文案（不含原始错误/坐标），可直接展示。
        content: res.detail || `实例 ${row.instance_id} 测试完成`,
        duration: 6000
      })
      await load()
    } catch {
      // 全局错误提示已弹出；行级结果保留旧值。
    } finally {
      testingId.value = ''
    }
  }

  async function remove(row: assetApi.DBDirectCredential) {
    deletingId.value = row.credential_id
    try {
      await assetApi.deleteDBDirectCredential(row.credential_id)
      Message.success('凭据已删除')
      delete testResults[row.credential_id]
      await load()
    } finally {
      deletingId.value = ''
    }
  }

  return {
    items, loading, keyword, pagination, columns,
    modalVisible, modalIsEdit, saving, form,
    testingId, deletingId, testResults,
    load, onPageChange, onPageSizeChange, applyFilter,
    openCreate, openEdit, submit, testConnection, remove
  }
}
