// 告警详情动作可见性：由告警状态机派生的纯逻辑（从 index.vue 抽取——
// 文件规模基线约束下的职责内聚，批次 W2d）。无权限语义：RBAC 服务端强制。
import { computed, type ComputedRef } from 'vue'

export interface AlertActionAvailability {
  canAcknowledge: ComputedRef<boolean>
  canStartProcessing: ComputedRef<boolean>
  canRecover: ComputedRef<boolean>
  canClose: ComputedRef<boolean>
  canSilence: ComputedRef<boolean>
  canUnsilence: ComputedRef<boolean>
  canAssign: ComputedRef<boolean>
  canComment: ComputedRef<boolean>
  canAIAnalysis: ComputedRef<boolean>
  canCreateExecution: ComputedRef<boolean>
}

export function useAlertActionAvailability(currentStatus: ComputedRef<string>): AlertActionAvailability {
  const notClosed = () => currentStatus.value !== 'closed' && currentStatus.value !== ''
  return {
    canAcknowledge: computed(() => currentStatus.value === 'new'),
    canStartProcessing: computed(() => currentStatus.value === 'acknowledged'),
    canRecover: computed(() => currentStatus.value === 'processing'),
    canClose: computed(() => ['new', 'acknowledged', 'processing', 'recovered'].includes(currentStatus.value)),
    canSilence: computed(() => ['new', 'acknowledged', 'processing'].includes(currentStatus.value)),
    canUnsilence: computed(() => currentStatus.value === 'silenced'),
    canAssign: computed(notClosed),
    canComment: computed(notClosed),
    canAIAnalysis: computed(notClosed),
    canCreateExecution: computed(() => currentStatus.value === 'processing')
  }
}
