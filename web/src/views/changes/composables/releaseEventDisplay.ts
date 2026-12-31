// 发版记录展示映射（纯函数，与 ops/change-contract.md §7 枚举对齐）。

const KIND_LABELS: Record<string, string> = {
  release: '发版',
  rollback: '回滚',
  restart: '重启',
  config: '配置变更'
}

const KIND_COLORS: Record<string, string> = {
  release: 'arcoblue',
  rollback: 'red',
  restart: 'orange',
  config: 'purple'
}

const STATUS_LABELS: Record<string, string> = {
  running: '进行中',
  success: '成功',
  failed: '失败',
  canceled: '已取消'
}

const STATUS_COLORS: Record<string, string> = {
  running: 'blue',
  success: 'green',
  failed: 'red',
  canceled: 'gray'
}

const ORIGIN_LABELS: Record<string, string> = {
  cce: 'CCE 自动',
  codearts: 'CodeArts',
  webhook: 'Webhook',
  manual: '手工补录'
}

export function releaseKindLabel(kind: string): string {
  return KIND_LABELS[kind] || kind || '-'
}

export function releaseKindColor(kind: string): string {
  return KIND_COLORS[kind] || 'gray'
}

export function releaseStatusLabel(status: string): string {
  return STATUS_LABELS[status] || status || '-'
}

export function releaseStatusColor(status: string): string {
  return STATUS_COLORS[status] || 'gray'
}

export function releaseOriginLabel(origin: string): string {
  return ORIGIN_LABELS[origin] || origin || '-'
}

/** 镜像变化展示："repo/app:v1 → repo/app:v2"；空侧用 '-' 表示。 */
export function formatReleaseImages(before: string[], after: string[]): string {
  const left = (before || []).filter(Boolean).join(', ') || '-'
  const right = (after || []).filter(Boolean).join(', ') || '-'
  if (left === '-' && right === '-') return '-'
  return `${left} → ${right}`
}

export function formatReleaseTime(value?: string | null): string {
  if (!value) return '-'
  const parsed = new Date(value)
  if (Number.isNaN(parsed.getTime())) return value
  return parsed.toLocaleString()
}

/** 手工补录镜像输入：按换行或逗号拆分，去空去重。 */
export function parseReleaseImagesInput(raw: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const part of (raw || '').split(/[\n,，]+/)) {
    const value = part.trim()
    if (!value || seen.has(value)) continue
    seen.add(value)
    out.push(value)
  }
  return out
}

/** 最近成功读取 CCE 时间展示；从未成功时明确标注。 */
export function formatReleaseFreshness(lastSuccessAt?: string | null): string {
  if (!lastSuccessAt) return '尚未成功读取'
  return formatReleaseTime(lastSuccessAt)
}

/** 校验 RFC3339 时间输入并转换为 UTC ISO 字符串；非法返回 null。 */
export function normalizeReleaseTimeInput(raw: string): string | null {
  const value = (raw || '').trim()
  if (!value) return null
  const parsed = new Date(value)
  if (Number.isNaN(parsed.getTime())) return null
  return parsed.toISOString()
}
