// 任务日志条目归并纯逻辑（W2a SSE 日志流）：sequence+stream 去重与保序。
// 重开流时服务端整段重放，必须按 (sequence, stream) 去重避免重复行；
// 归并后按 sequence 升序渲染。
import type { ExecutionLogEntry } from '@/api/execution-resources'

export function appendLogEntry(entries: ExecutionLogEntry[], entry: ExecutionLogEntry): ExecutionLogEntry[] {
  if (entries.some((e) => e.sequence === entry.sequence && e.stream === entry.stream)) {
    return entries
  }
  return [...entries, entry].sort((a, b) => a.sequence - b.sequence)
}
