// 回答表现层纯函数：状态/风险/工具标签映射、追问 Markdown 最小渲染与复制全文拼装。
// 从 AnswerCard.vue 抽出以控制组件规模（架构 800 行上限）；全部为无状态纯函数。
import type { ChatAnswer } from '@/api/ai'
// 根因状态标签/颜色的单一实现已迁至 web/src/components/diagnosisPresentation.ts
// （供共享组件 DiagnosisSection 使用），此处导入后再导出，保持既有引用不变。
import { rootCauseStatusColor, rootCauseStatusLabel } from '@/components/diagnosisPresentation'

// markdownLite 是追问回答的安全最小渲染：先整体 HTML 转义，再套粗体/行内代码/标题/列表行，
// 不引入外部依赖、不支持原始 HTML，避免模型输出注入。
export function markdownLite(text: string): string {
  const escaped = text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
  const inline = (value: string) => value
    .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
    .replace(/`([^`]+)`/g, '<code>$1</code>')
  const blocks: string[] = []
  let listOpen = false
  for (const rawLine of escaped.split(String.fromCharCode(10))) {
    const line = rawLine.trimEnd()
    const trimmed = line.trim()
    if (/^[-*]\s+/.test(trimmed)) {
      if (!listOpen) {
        blocks.push('<ul>')
        listOpen = true
      }
      blocks.push(`<li>${inline(trimmed.replace(/^[-*]\s+/, ''))}</li>`)
      continue
    }
    if (listOpen) {
      blocks.push('</ul>')
      listOpen = false
    }
    if (!trimmed) {
      blocks.push('')
    } else if (/^#{1,4}\s+/.test(trimmed)) {
      blocks.push(`<p class="md-heading">${inline(trimmed.replace(/^#{1,4}\s+/, ''))}</p>`)
    } else {
      blocks.push(`<p>${inline(trimmed)}</p>`)
    }
  }
  if (listOpen) blocks.push('</ul>')
  return blocks.filter((b, i) => b !== '' || (blocks[i - 1] !== '' && i !== 0)).join('')
}

export function coverageEvidenceLabel(evidence: string): string {
  const labels: Record<string, string> = {
    alert_rule_snapshot: '告警/规则快照',
    ces_metric_points: 'CES 指标点',
    unique_resource_resolution: '唯一资源定位',
    postgres_activity: 'PostgreSQL 历史会话现场',
    postgres_lock: 'PostgreSQL 锁阻塞关系',
    postgres_top_sql: 'PostgreSQL Top SQL',
    postgres_wait_events: 'PostgreSQL 等待事件',
    postgres_db_logs: 'PostgreSQL 慢日志/错误日志',
    session_end: '事务结束方式（按 pid 关联的数据库日志）',
    client_workload_resolution: '客户端工作负载解析（身份链）',
    call_chain_trace: '事务开启时刻的调用链',
    application_logs: '应用日志',
    resource_saturation_metrics: '资源饱和度伴随指标',
    application_logs_changes: '应用日志/变更证据',
  }
  return labels[evidence] || evidence
}

export function coverageStatusLabel(status: string): string {
  const labels: Record<string, string> = {
    ok: '可用',
    missing: '缺失',
    failed: '失败',
    context_only: '仅上下文',
    optional_missing: '可选未采集',
    skipped: '跳过',
    error: '失败',
  }
  return labels[status] || status
}

export { rootCauseStatusColor, rootCauseStatusLabel }

export const RISK_COLORS: Record<string, string> = {
  low: 'green',
  medium: 'orange',
  high: 'red',
  info: 'gray'
}

export const RISK_LABELS: Record<string, string> = {
  low: '低风险',
  medium: '中风险',
  high: '高风险',
  info: '信息'
}

export const TOOL_LABELS: Record<string, string> = {
  'alarm.analyze': '读取告警快照',
  'metrics.query': '查询指标证据',
  'alert.rules.list': '查询告警规则',
  'alert.rules.health': '批量规则体检',
  'rds.backup.query': '查询 RDS 备份策略与记录',
  'accounts.list': '列出集成账号',
  'resource.analyze': '读取资源上下文',
  'resources.list': '发现云同步资源',
  // 批次 L5h：runbooks.list 为只读目录；execution.tasks.propose 既是回答收尾的权限校验条目
  // （其 summary 为"权限校验"），也是模型在 Agent Loop 内提议待确认任务的真实调用——悬浮提示以 summary 为准。
  'runbooks.list': '查询 Runbook 模板',
  'execution.tasks.propose': '提议执行计划（待人工确认）'
}

export function riskColor(level: string) {
  return RISK_COLORS[level] ?? 'gray'
}

export function riskLabel(level: string) {
  return RISK_LABELS[level] ?? level
}

export function toolLabel(code: string) {
  return TOOL_LABELS[code] ?? code
}

export function formatMarkdownList(items?: string[]): string {
  return (items ?? [])
    .map((item) => (item ?? '').trim())
    .filter(Boolean)
    .map((item) => `- ${item}`)
    .join('\n')
}

export function collectPendingItems(answer: ChatAnswer): string[] {
  const rootStatement = answer.diagnosis?.root_cause.statement.trim() || ''
  const missingEvidence = answer.diagnosis?.missing_evidence.filter(Boolean) ?? []
  const missingText = missingEvidence.length ? `缺失证据：${missingEvidence.join('、')}` : ''
  const items: string[] = []
  const seen = new Set<string>()
  for (const rawItem of answer.uncertainties) {
    const item = (rawItem ?? '').trim()
    if (!item || item === rootStatement || item === missingText || seen.has(item)) continue
    seen.add(item)
    items.push(item)
  }
  return items
}

/** 复制全文：拼成可直接贴入工单/值班报告的 Markdown。 */
export function answerMarkdown(answer: ChatAnswer): string {
  const sections: string[] = []
  sections.push(
    `# AI 运维分析\n\n风险等级：${riskLabel(answer.risk_level)}；${answer.require_confirm ? '需要人工确认' : '无需人工确认'}`
  )
  sections.push(`## 结论摘要\n${answer.summary || '（无）'}`)
  if (answer.diagnosis) {
    const diagnosis = answer.diagnosis
    sections.push(`## 诊断结论\n${rootCauseStatusLabel(diagnosis.root_cause.status)}：${diagnosis.root_cause.statement}`)
    const facts = diagnosis.facts.map((fact) => `${fact.statement}${fact.evidence_id ? `（${fact.evidence_id}${fact.pointer || ''}）` : ''}`)
    if (facts.length) sections.push(`## 已确认事实\n${facts.map((item) => `- ${item}`).join('\n')}`)
    if (diagnosis.hypotheses.length) {
      sections.push(`## 待验证假设\n${diagnosis.hypotheses.map((item) => `- ${item.statement}`).join('\n')}`)
    }
    if (diagnosis.missing_evidence.length) {
      sections.push(`## 缺失/失败证据\n${diagnosis.missing_evidence.map((item) => `- ${item}`).join('\n')}`)
    }
  }
  const evidence = formatMarkdownList(answer.evidence)
  if (evidence) sections.push(`## 分析依据\n${evidence}`)
  const impact = formatMarkdownList(answer.impact)
  if (impact) sections.push(`## 影响范围\n${impact}`)
const recommendations = formatMarkdownList(answer.recommendations)
  if (recommendations) sections.push(`## 推荐操作\n${recommendations}`)
  if (answer.rollback) sections.push(`## 回滚建议\n${answer.rollback}`)
  const pending = formatMarkdownList(collectPendingItems(answer))
  if (pending) sections.push(`## 待确认事项\n${pending}`)
  return sections.join('\n\n')
}

/** 降级原因 -> 无细节时的兜底文案；有服务端消毒细节时优先展示细节。
 *  键名以后端 ops/ai-contract.md §10.6.1 的 degraded_reason/incomplete_reason 枚举为准。 */
const FAILED_REASON_FALLBACKS: Record<string, string> = {
  model_failed: '模型调用失败，请检查模型 Provider 配置与网络可达性后重试',
  model_unavailable: '尚未配置可用的平台直连模型，请联系管理员在系统管理 / AI 配置中完成配置',
  model_output_invalid: '模型输出未通过平台结构校验，已降级丢弃；请重新提问',
  agent_loop_exhausted: '模型未能在限定轮数内完成取数与收敛，请缩小问题范围或稍后重试',
  turn_budget_exceeded: 'AI 回答生成超时，请缩小问题范围后重试',
  prompt_budget_exceeded: '会话上下文超出模型窗口，请新开会话或缩小问题范围后重试',
  stream_interrupted: 'AI 回答在生成过程中中断，请重新提问或缩小问题范围',
  output_truncated: 'AI 回答超出模型输出长度上限，请缩小问题范围后重试'
}

// failureNotice 计算失败横幅文案：优先服务端消毒后的真实失败原因
// （uncertainties 中形如「模型调用失败：…」的首条），其后按 degraded_reason 兜底；
// 非降级失败返回空串，由调用方继续回退到请求级 error 文本与通用文案。
export function failureNotice(answer: ChatAnswer | undefined | null): string {
  const reason = (answer?.degraded_reason || '').trim()
  if (reason === 'provider_rate_limited') {
    return answer?.uncertainties?.find((text) => text.includes('恢复')) || '模型服务当前限流，请稍后重试'
  }
  const detail = answer?.uncertainties?.find(
    (text) => text.startsWith('模型调用失败：') || text.startsWith('模型输出无法通过平台结构校验：')
  )
  if (detail) return detail
  if (reason && FAILED_REASON_FALLBACKS[reason]) return FAILED_REASON_FALLBACKS[reason]
  return ''
}

/** 工具调用时间线行：roundStart 标记本轮首个调用，供模板渲染轮次分隔。
 *  round>0 的连续段为一轮；round=0/缺省（预取/权限校验/历史数据）不成轮。 */
export interface ToolCallTimelineRow<T> {
  call: T
  index: number
  roundStart: boolean
  round: number
}

export function buildToolCallTimeline<T extends { round?: number }>(calls: T[]): ToolCallTimelineRow<T>[] {
  const rows: ToolCallTimelineRow<T>[] = []
  let lastRound = 0
  for (let index = 0; index < calls.length; index++) {
    const call = calls[index]
    const round = call.round ?? 0
    const roundStart = round > 0 && round !== lastRound
    rows.push({ call, index, roundStart, round })
    // 轮次边界按最近一次正轮次判定；非循环条目（0）不重置轮次连续性，
    // 避免预取条目插在一轮中间时错误拆分——实际序列中循环条目必然连续。
    if (round > 0) lastRound = round
  }
  return rows
}
