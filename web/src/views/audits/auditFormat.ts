// 审计展示/导出共享格式化助手（从 index.vue 抽取，60-module-maintainability 渐进拆分）。
import type { OperationAudit } from '@/api/audit'

export function isSensitiveKey(key: string) {
  const normalized = key.toLowerCase().replace(/[-_\s]/g, '')
  if (normalized === 'ak' || normalized === 'sk') return true
  return /password|secret|token|apikey|authorization|jwt|accesskey/.test(normalized)
}

export function isPlainObject(value: unknown): value is Record<string, unknown> {
  return Object.prototype.toString.call(value) === '[object Object]'
}

export function redactPayload(value: unknown): unknown {
  if (Array.isArray(value)) {
    return value.map((item) => redactPayload(item))
  }
  if (isPlainObject(value)) {
    return Object.fromEntries(
      Object.entries(value).map(([key, item]) => [key, isSensitiveKey(key) ? '******' : redactPayload(item)])
    )
  }
  return value
}

export function extractTraceID(record: OperationAudit): string {
  if (!record.payload) return ''
  const tid = record.payload['trace_id']
  if (typeof tid === 'string') return tid
  return ''
}

export function formatTime(val: number | string | undefined): string {
  if (!val) return '-'
  const date = typeof val === 'number' ? new Date(val * 1000) : new Date(val)
  if (isNaN(date.getTime())) return '-'
  return date.toLocaleString('zh-CN', {
    hour12: false,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit'
  })
}

export function csvCell(value: unknown): string {
  const str = value == null ? '' : String(value)
  return `"${str.replace(/"/g, '""')}"`
}
