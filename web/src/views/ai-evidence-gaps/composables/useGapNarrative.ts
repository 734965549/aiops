import { ref } from 'vue'
import { getEvidenceGapNarrative, type EvidenceGapNarrative, type EvidenceGapNarrativeItem } from '@/api/ai-evidence-gaps'

// 批次 G5：缺口整改 AI 叙述卡片状态编排。
// 叙述仅在用户点击时生成（契约 §10.30：不落库不缓存，每次实时单发）；
// degraded=true 时 items 为空的语义是"不可用"而非"无缺口"，卡片必须显式呈现降级原因。

const PRIORITY_ORDER: Record<string, number> = { high: 0, medium: 1, low: 2 }

// sortedNarrativeItems 防御性排序：模型输出已要求按优先级排序，前端仍钉住 high→medium→low。
export function sortedNarrativeItems(items: EvidenceGapNarrativeItem[]): EvidenceGapNarrativeItem[] {
  return [...items].sort((a, b) => (PRIORITY_ORDER[a.priority] ?? 3) - (PRIORITY_ORDER[b.priority] ?? 3))
}

// narrativeReasonLabel 把后端五类降级原因映射为中文说明（与 ai-focus 对齐的语义）。
export function narrativeReasonLabel(reason?: string): string {
  const labels: Record<string, string> = {
    service_disabled: '叙述服务未启用',
    no_enabled_chat_model: '无可用类型 b 对话模型，请在 AI 设置中启用',
    input_collection_failed: '聚合事实采集失败',
    model_call_failed: '模型调用失败，请稍后重试',
    output_parse_failed: '模型输出未通过事实校验（可能含臆造内容），已丢弃',
  }
  return (reason && labels[reason]) || reason || '未知原因'
}

export function narrativePriorityColor(priority?: string): string {
  if (priority === 'high') return 'red'
  if (priority === 'medium') return 'orange'
  return 'gray'
}

export function narrativePriorityLabel(priority?: string): string {
  const labels: Record<string, string> = { high: '高', medium: '中', low: '低' }
  return (priority && labels[priority]) || priority || '—'
}

export function useGapNarrative() {
  const narrative = ref<EvidenceGapNarrative | null>(null)
  const loading = ref(false)
  const requested = ref(false)

  // generate 用户触发生成；失败（网络/权限）保持已有内容、由全局拦截器提示。
  async function generate(windowHours: number) {
    loading.value = true
    requested.value = true
    try {
      narrative.value = await getEvidenceGapNarrative(windowHours)
    } catch {
      narrative.value = null
    } finally {
      loading.value = false
    }
  }

  return { narrative, loading, requested, generate }
}
