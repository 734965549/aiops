// 事件状态机前端映射：对齐 internal/incident/domain/incident.go validTransitions。
// 刻意不对称：后端 resolved -> postmortem 合法，但不进通用流转按钮——
// 复盘必须经 publishIncidentPostmortem 专用 API 提交结论文本，
// 通用 transition 接口无法携带结论载荷。postmortem 为终态（档案冻结）。

const NEXT_STATUSES: Record<string, string[]> = {
  open: ['mitigating'],
  mitigating: ['resolved', 'open'],
  resolved: ['mitigating'],
  postmortem: []
}

const TRANSITION_LABELS: Record<string, string> = {
  mitigating: '开始处置',
  resolved: '标记解决',
  open: '退回待处置'
}

export function incidentNextStatuses(status: string): string[] {
  return NEXT_STATUSES[status] || []
}

export function incidentTransitionLabel(s: string): string {
  return TRANSITION_LABELS[s] || s
}

// 发布复盘入口仅在 resolved 状态可用（对齐后端 resolved -> postmortem 唯一入口）。
export function canPublishPostmortem(status: string): boolean {
  return status === 'resolved'
}
