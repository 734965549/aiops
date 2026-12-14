// 变更状态机前端映射：对齐 internal/change/domain/change.go CanTransition。
// 覆盖的是「审批后生命周期」的通用流转按钮；刻意不含：
//   draft -> pending_approval/cancelled（提交审批走 submitChangeApproval 专用流）
//   pending_approval -> approved/draft（由审批引擎驱动，非变更单上的用户动作）
// releasing/verifying 不可直接 cancel——必须先回滚（进行中的变更不能凭空消失）。

const NEXT_STATUSES: Record<string, string[]> = {
  draft: [],
  pending_approval: [],
  approved: ['scheduled', 'cancelled'],
  scheduled: ['releasing', 'cancelled'],
  releasing: ['verifying', 'rolled_back'],
  verifying: ['done', 'rolled_back'],
  done: [],
  rolled_back: [],
  cancelled: []
}

const TRANSITION_LABELS: Record<string, string> = {
  scheduled: '确认排期',
  releasing: '开始发布',
  verifying: '进入验证',
  done: '验证通过完成',
  rolled_back: '执行回滚',
  cancelled: '取消变更'
}

export function changeNextStatuses(status: string): string[] {
  return NEXT_STATUSES[status] || []
}

export function changeTransitionLabel(s: string): string {
  return TRANSITION_LABELS[s] || s
}

// 发布步骤定义窗口：draft（编排中）/approved（已批未排期）/scheduled（已排未发）可编辑；
// releasing 起步骤进入执行态，结构冻结。
export function canDefineReleaseSteps(status: string): boolean {
  return ['draft', 'approved', 'scheduled'].includes(status)
}
