// Dashboard 指标卡构建纯逻辑（W4a 语义）：degraded 数组中的区块计数为 0 时
// 语义是"数据不可用"而非真实 0——渲染 — 并标注降级，不与真实 0 混淆。
import type { DashboardSummary } from '@/api/dashboard'
import type { ReadinessInfo } from '@/api/system'

export interface MetricCard {
  key: string
  title: string
  display: string
  tip: string
  link: string
  valueClass: string
}

function displayCount(value: number | null) {
  return value === null ? '—' : String(value)
}

// 卡片 key 到 summary 区块名的映射；不在映射内的卡片不参与降级判断。
const BLOCK_OF: Record<string, string> = {
  active: 'alerts',
  p0: 'alerts',
  p1: 'alerts',
  pending: 'executions',
  assets: 'assets'
}

export function buildMetricCards(summary: DashboardSummary | null, readiness: ReadinessInfo | null): MetricCard[] {
  const ready = readiness?.status === 'ready'
  const degradedSet = new Set(summary?.degraded ?? [])
  const base: MetricCard[] = [
    {
      key: 'active',
      title: '活跃告警',
      display: displayCount(summary?.alerts.active_total ?? null),
      tip: '当前未关闭告警',
      link: '/alerts',
      valueClass: summary?.alerts.active_total ? 'value-warn' : ''
    },
    {
      key: 'p0',
      title: 'P0 告警',
      display: displayCount(summary?.alerts.p0 ?? null),
      tip: '最高优先级',
      link: '/alerts',
      valueClass: summary?.alerts.p0 ? 'value-danger' : ''
    },
    {
      key: 'p1',
      title: 'P1 告警',
      display: displayCount(summary?.alerts.p1 ?? null),
      tip: '高优先级',
      link: '/alerts',
      valueClass: summary?.alerts.p1 ? 'value-warn' : ''
    },
    {
      key: 'pending',
      title: '待确认执行',
      display: displayCount(summary?.executions.pending_confirm ?? null),
      tip: '等待人工 CONFIRM',
      link: '/executions',
      valueClass: summary?.executions.pending_confirm ? 'value-warn' : ''
    },
    {
      key: 'assets',
      title: '注册资源',
      display: summary ? String(summary.assets.resources) : '—',
      tip: summary ? `${summary.assets.applications} 个应用` : '应用与资源总数',
      link: '/assets',
      valueClass: ''
    },
    {
      key: 'ready',
      title: '平台状态',
      display: readiness ? (ready ? '就绪' : '未就绪') : '—',
      tip: readiness ? `运行 ${Math.round((readiness.uptime_ms || 0) / 1000)}s` : '等待 /readyz',
      link: '',
      valueClass: readiness ? (ready ? 'value-ok' : 'value-warn') : ''
    }
  ]
  return base.map((card) => {
    const block = BLOCK_OF[card.key]
    if (block && degradedSet.has(block)) {
      return { ...card, display: '—', tip: '数据不可用（后端查询降级）', valueClass: 'value-degraded' }
    }
    return card
  })
}
