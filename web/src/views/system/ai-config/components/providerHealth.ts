// Provider 健康状态与列表筛选纯逻辑（验收 9.7.16）。
// 健康数据源：0106 探测结果持久化字段——last_probe_at=0/缺省表示从未探测，
// 与"探测失败"严格区分（未知 vs 已知不可用的语义不能混淆）。
import type { AIProvider } from '@/api/ai'

export interface ProbeHealth {
  label: string
  color: string
  tip: string
}

export function formatProbeTime(unixSeconds: number | undefined): string {
  if (!unixSeconds) return ''
  return new Date(unixSeconds * 1000).toLocaleString()
}

// 类型 a/c 无语义探针（probe 层显式拒绝）——健康列如实说明"不支持探测"
// 而不是误导性的"未探测"，避免用户反复点击无效按钮后困惑。
export function probeHealthOf(provider: Pick<AIProvider, 'type' | 'last_probe_at' | 'last_probe_ok' | 'last_probe_detail' | 'last_probe_latency_ms'>): ProbeHealth {
  if (provider.type !== 'b') {
    return { label: '不支持探测', color: 'gray', tip: '类型 A/C 暂无语义化探针（ops/ai-contract.md §4）' }
  }
  if (!provider.last_probe_at) {
    return { label: '未探测', color: 'gray', tip: '尚未执行过测试连接' }
  }
  const at = formatProbeTime(provider.last_probe_at)
  if (provider.last_probe_ok) {
    const latency = provider.last_probe_latency_ms ? ` ${provider.last_probe_latency_ms}ms` : ''
    return { label: `正常${latency}`, color: 'green', tip: `最近探测 ${at}` }
  }
  const detail = provider.last_probe_detail || 'provider 不可用'
  return { label: '失败', color: 'red', tip: `最近探测 ${at}：${detail}` }
}

export type EnabledFilter = '' | 'enabled' | 'disabled'

// 客户端筛选：provider 数量级为个位数配置项，无分页，前端过滤即可（契约 §8.1）。
export function filterProviders(
  providers: AIProvider[],
  typeFilter: string,
  enabledFilter: EnabledFilter
): AIProvider[] {
  return providers.filter((p) => {
    if (typeFilter && p.type !== typeFilter) return false
    if (enabledFilter === 'enabled' && !p.enabled) return false
    if (enabledFilter === 'disabled' && p.enabled) return false
    return true
  })
}
