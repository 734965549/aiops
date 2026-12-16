// 任务日志条目归并纯逻辑（W2a SSE 日志流）：(attempt, sequence, stream) 去重与保序。
// 重开流时服务端整段重放，必须按 (attempt, sequence, stream) 去重避免重复行；
// 批次 L5d 起步骤可重试，新轮次的 sequence 重新从 1 起——轮次必须参与去重键与排序，
// 否则重试日志会被当作重复行丢弃或与历史轮次交错。归并后按 (attempt, sequence) 升序渲染。
import type { ExecutionLogEntry } from '@/api/execution-resources'

export function logAttempt(entry: Pick<ExecutionLogEntry, 'attempt'>): number {
  return entry.attempt ?? 1
}

export function appendLogEntry(entries: ExecutionLogEntry[], entry: ExecutionLogEntry): ExecutionLogEntry[] {
  const attempt = logAttempt(entry)
  if (entries.some((e) => logAttempt(e) === attempt && e.sequence === entry.sequence && e.stream === entry.stream)) {
    return entries
  }
  return [...entries, entry].sort((a, b) => logAttempt(a) - logAttempt(b) || a.sequence - b.sequence)
}

/** 日志条目中出现的轮次集合（升序）——多于一轮时查看器显示轮次分隔。 */
export function logAttempts(entries: ExecutionLogEntry[]): number[] {
  return [...new Set(entries.map(logAttempt))].sort((a, b) => a - b)
}
