// 审计资源类型字典：与 ops/audit-contract.md §5 真实写入目录对齐。
// 查询 API 只支持单类型精确匹配，下拉选项必须是真实写入的 resource_type，
// 否则选项永远查不到目标模块记录（复核登记差距，2026-12-04 修复）。

export interface ResourceTypeOption {
  value: string
  label: string
}

export interface ResourceTypeGroup {
  module: string
  options: ResourceTypeOption[]
}

export const RESOURCE_TYPE_GROUPS: ResourceTypeGroup[] = [
  {
    module: '认证',
    options: [
      { value: 'auth_session', label: '认证会话 (auth_session)' },
    ],
  },
  {
    module: '告警',
    options: [
      { value: 'alert', label: '告警 (alert)' },
      { value: 'alert_source', label: '告警源 (alert_source)' },
    ],
  },
  {
    module: '资产',
    options: [
      { value: 'application', label: '应用 (application)' },
      { value: 'resource', label: '资源 (resource)' },
      { value: 'match_rule', label: '匹配规则 (match_rule)' },
      { value: 'resource_relation', label: '资源关系 (resource_relation)' },
      { value: 'asset_sync_batch', label: '同步批次 (asset_sync_batch)' },
      { value: 'dependency_candidate', label: '依赖候选 (dependency_candidate)' },
      { value: 'service_identity_candidate', label: '服务身份候选 (service_identity_candidate)' },
    ],
  },
  {
    module: '工单',
    options: [
      { value: 'ticket', label: '工单 (ticket)' },
    ],
  },
  {
    module: '事件',
    options: [
      { value: 'incident', label: '事件 (incident)' },
    ],
  },
  {
    module: '变更',
    options: [
      { value: 'change', label: '变更单 (change)' },
    ],
  },
  {
    module: '审批',
    options: [
      { value: 'approval', label: '审批单 (approval)' },
    ],
  },
  {
    module: '知识库',
    options: [
      { value: 'knowledge_document', label: '知识文档 (knowledge_document)' },
    ],
  },
  {
    module: '预案',
    options: [
      { value: 'runbook', label: '预案模板 (runbook)' },
    ],
  },
  {
    module: '执行',
    options: [
      { value: 'execution', label: '执行任务 (execution)' },
      { value: 'execution_medium', label: '执行介体 (execution_medium)' },
      { value: 'execution_agent', label: '执行代理 (execution_agent)' },
    ],
  },
  {
    module: '身份权限',
    options: [
      { value: 'identity_user', label: '用户 (identity_user)' },
      { value: 'identity_role', label: '角色 (identity_role)' },
    ],
  },
  {
    module: 'AI',
    options: [
      { value: 'ai', label: 'AI 调用 (ai)' },
    ],
  },
  {
    module: '接入',
    options: [
      { value: 'integration_account', label: '接入账号 (integration_account)' },
    ],
  },
  {
    module: '观测',
    options: [
      { value: 'observability_query', label: '观测查询 (observability_query)' },
    ],
  },
  {
    module: '巡检',
    options: [
      { value: 'inspection_policy', label: '巡检策略 (inspection_policy)' },
      { value: 'inspection_run', label: '巡检运行 (inspection_run)' },
      { value: 'inspection_recommendation', label: '巡检建议 (inspection_recommendation)' },
    ],
  },
]

// 颜色按模块族归一；同一模块的资源类型共享颜色，未知类型兜底 gray。
const MODULE_COLORS: Record<string, string> = {
  alert: 'orangered',
  asset: 'cyan',
  runbook: 'blue',
  execution: 'green',
  identity: 'gold',
  ai: 'purple',
  integration: 'lime',
  observability: 'arcoblue',
  inspection: 'magenta',
}

const TYPE_TO_MODULE: Record<string, string> = {
  alert: 'alert',
  alert_source: 'alert',
  application: 'asset',
  resource: 'asset',
  match_rule: 'asset',
  resource_relation: 'asset',
  asset_sync_batch: 'asset',
  runbook: 'runbook',
  execution: 'execution',
  execution_medium: 'execution',
  execution_agent: 'execution',
  identity_user: 'identity',
  identity_role: 'identity',
  ai: 'ai',
  integration_account: 'integration',
  observability_query: 'observability',
  inspection_policy: 'inspection',
  inspection_run: 'inspection',
  inspection_recommendation: 'inspection',
}

export function resourceTypeColor(type: string | number): string {
  const module = TYPE_TO_MODULE[String(type)]
  return (module && MODULE_COLORS[module]) || 'gray'
}
