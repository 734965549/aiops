// 诊断根因状态的展示语义；AI 助手 AnswerCard 与告警 AI 分析弹窗共用。
// 单一实现，避免共享组件反向依赖具体视图模块。

export function rootCauseStatusLabel(status: string): string {
  const labels: Record<string, string> = {
    undetermined: '原因未定',
    suspected: '疑似根因（未人工确认）',
    confirmed: '分类已确认',
  }
  return labels[status] || status
}

export function rootCauseStatusColor(status: string): string {
  if (status === 'confirmed') return 'green'
  if (status === 'suspected') return 'orange'
  return 'gray'
}

// 覆盖度/证据采集状态的展示名单一实现。partial 与 not_applicable 也是
// 后端合法状态，不能在任一入口退化成机器键直接展示。
export function coverageStatusLabel(status: string): string {
  const labels: Record<string, string> = {
    ok: '可用',
    missing: '缺失',
    failed: '失败',
    partial: '部分可用',
    context_only: '仅上下文',
    optional_missing: '可选未采集',
    not_applicable: '不适用',
    skipped: '跳过',
    error: '失败',
  }
  return labels[status] || status
}

// 证据键展示名的单一实现。这里同时覆盖覆盖度 profile 的历史语义键
// （resource_saturation_metrics 等）与场景 EvidencePlan 派生的缺失证据键
// （metrics/resource_saturation/process_metrics 等），避免前端把机器键直接展示给用户。
export function evidenceKindLabel(evidence: string): string {
  const labels: Record<string, string> = {
    alert_rule_snapshot: '告警/规则快照',
    alert_snapshot: '告警快照',
    ces_metric_points: 'CES 指标点',
    unique_resource_resolution: '唯一资源定位',
    metrics: '告警主指标证据',
    postgres_activity: 'PostgreSQL 历史会话现场',
    postgres_lock: 'PostgreSQL 锁阻塞关系',
    postgres_top_sql: 'PostgreSQL Top SQL',
    postgres_wait_events: 'PostgreSQL 等待事件',
    postgres_db_logs: 'PostgreSQL 慢日志/错误日志',
    postgres_db_log: 'PostgreSQL 慢日志/错误日志',
    postgres_held_locks: 'PostgreSQL 持锁与 xid 现场',
    session_end: '事务结束方式（按 pid 关联的数据库日志）',
    client_workload_resolution: '客户端工作负载解析（身份链）',
    workload_resolution: '工作负载身份解析',
    call_chain_trace: '事务开启时刻的调用链',
    trace: '调用链证据',
    application_logs: '应用日志',
    application_log: '应用日志',
    resource_saturation_metrics: '资源饱和度伴随指标',
    resource_saturation: '资源饱和度伴随指标',
    process_metrics: '进程级指标',
    application_logs_changes: '应用日志/变更证据',
    recent_changes: '应用变更记录',
    rds_parameters: 'RDS 实例参数',
    application_metrics: '应用指标（连接池/JVM 线程）',
    metric_periodicity: '指标周期性画像',
    k8s_workload_events: 'K8s 工作负载事件与 rollout',
    topology: '关联资源拓扑',
    cmdb_topology: 'CMDB 资源关系（AI 织网/云同步）',
    elb_backend_health: 'ELB 后端健康明细',
  }
  return labels[evidence] || evidence
}
