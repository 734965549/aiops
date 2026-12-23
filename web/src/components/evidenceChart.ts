export interface EvidenceChartPoint {
  ts: number
  value: number
}

export interface EvidenceChartSeries {
  name: string
  unit?: string
  points: EvidenceChartPoint[]
  threshold?: number
  operator?: string
}

const MAX_CHART_POINTS = 480

interface RawSeriesLike {
  metric?: unknown
  unit?: unknown
  points?: unknown
  threshold?: unknown
  operator?: unknown
}

function asFiniteNumber(value: unknown): number | null {
  if (typeof value === 'number' && Number.isFinite(value)) return value
  if (typeof value === 'string' && value.trim() !== '') {
    const parsed = Number(value)
    if (Number.isFinite(parsed)) return parsed
  }
  return null
}

function normalizePoints(raw: unknown): EvidenceChartPoint[] {
  if (!Array.isArray(raw)) return []
  const points: EvidenceChartPoint[] = []
  for (const item of raw) {
    let ts: number | null = null
    let value: number | null = null
    if (Array.isArray(item) && item.length >= 2) {
      ts = asFiniteNumber(item[0])
      value = asFiniteNumber(item[1])
    } else if (item && typeof item === 'object') {
      const rec = item as Record<string, unknown>
      ts = asFiniteNumber(rec.ts ?? rec.timestamp ?? rec.time)
      value = asFiniteNumber(rec.value ?? rec.val)
    }
    if (ts == null || value == null) continue
    points.push({ ts, value })
  }
  points.sort((a, b) => a.ts - b.ts)
  if (points.length <= MAX_CHART_POINTS) return points
  // 超过上限时等距抽样并保留首末点，避免前端 SVG 过重。
  const stride = Math.ceil(points.length / MAX_CHART_POINTS)
  const sampled: EvidenceChartPoint[] = []
  for (let i = 0; i < points.length; i += stride) sampled.push(points[i])
  const last = points[points.length - 1]
  if (sampled[sampled.length - 1] !== last) sampled.push(last)
  return sampled
}

function toChartSeries(raw: unknown, index: number): EvidenceChartSeries | null {
  if (!raw || typeof raw !== 'object') return null
  const item = raw as RawSeriesLike
  const points = normalizePoints(item.points)
  if (points.length < 2) return null
  const series: EvidenceChartSeries = {
    name: typeof item.metric === 'string' && item.metric.trim() ? item.metric : `series-${index + 1}`,
    unit: typeof item.unit === 'string' ? item.unit : undefined,
    points,
  }
  const threshold = asFiniteNumber(item.threshold)
  if (threshold != null) series.threshold = threshold
  if (typeof item.operator === 'string' && item.operator.trim()) series.operator = item.operator
  return series
}

/**
 * 从证据 payload 中提取可绘制曲线。
 * 兼容 AI 指标证据（payload.metrics[]，points 为 [ts, value] 二元组）
 * 与观测指标结果（payload.series[]，points 为 {ts, value} 对象）。
 */
export function extractEvidenceCharts(payload: unknown): EvidenceChartSeries[] {
  if (!payload || typeof payload !== 'object') return []
  const record = payload as Record<string, unknown>
  const source = Array.isArray(record.metrics)
    ? record.metrics
    : Array.isArray(record.series)
      ? record.series
      : null
  if (!source) return []
  const out: EvidenceChartSeries[] = []
  for (let i = 0; i < source.length; i++) {
    const series = toChartSeries(source[i], i)
    if (series) out.push(series)
  }
  return out
}

export function evidenceChartDomain(series: EvidenceChartSeries): { min: number; max: number } {
  const values = series.points.map((p) => p.value)
  let min = Math.min(...values)
  let max = Math.max(...values)
  const isPercent = (series.unit || '').includes('%') || /util|percent|ratio/i.test(series.name)
  if (isPercent) {
    min = 0
    max = Math.max(100, max)
  } else {
    if (series.threshold != null && Number.isFinite(series.threshold)) {
      max = Math.max(max, series.threshold)
      min = Math.min(min, series.threshold)
    }
    const span = max - min || Math.abs(max) || 1
    min -= span * 0.05
    max += span * 0.05
  }
  if (max <= min) max = min + 1
  return { min, max }
}

export function evidenceSeriesPolyline(series: EvidenceChartSeries, width = 600, height = 140, padding = 34): string {
  const points = series.points
  if (points.length < 2) return ''
  const start = points[0].ts
  const end = points[points.length - 1].ts
  const span = end - start || 1
  const domain = evidenceChartDomain(series)
  const plotW = width - padding * 2
  const plotH = height - padding * 2
  return points
    .map((p) => {
      const x = padding + ((p.ts - start) / span) * plotW
      const y = padding + (1 - (p.value - domain.min) / (domain.max - domain.min)) * plotH
      return `${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(' ')
}
