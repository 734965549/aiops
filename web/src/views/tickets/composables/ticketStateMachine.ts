// 工单状态机前端映射：与 internal/ticket/domain/ticket.go validTransitions 逐条对齐。
// open -> in_progress -> resolved -> closed；resolved 可驳回重开，closed 终态不可变。
// 后端是唯一裁决方——前端表只控制按钮呈现，越序请求仍会被 409 拒绝。

const NEXT_STATUSES: Record<string, string[]> = {
  open: ['in_progress', 'closed'],
  in_progress: ['resolved', 'open'],
  resolved: ['in_progress', 'closed'],
  closed: []
}

const TRANSITION_LABELS: Record<string, string> = {
  in_progress: '开始处理',
  resolved: '标记解决',
  closed: '关闭',
  open: '退回未开始'
}

export function ticketNextStatuses(status: string): string[] {
  return NEXT_STATUSES[status] || []
}

export function ticketTransitionLabel(s: string): string {
  return TRANSITION_LABELS[s] || s
}
