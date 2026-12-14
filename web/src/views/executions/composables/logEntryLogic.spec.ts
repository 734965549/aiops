import { describe, expect, it } from 'vitest'
import { appendLogEntry } from './logEntryLogic'
import type { ExecutionLogEntry } from '@/api/execution-resources'

function entry(sequence: number, stream = 'stdout', content = `line-${sequence}`): ExecutionLogEntry {
  return { sequence, stream, content } as ExecutionLogEntry
}

describe('appendLogEntry（W2a SSE 日志流归并）', () => {
  it('appends new entries sorted by sequence', () => {
    let entries: ExecutionLogEntry[] = []
    entries = appendLogEntry(entries, entry(3))
    entries = appendLogEntry(entries, entry(1))
    entries = appendLogEntry(entries, entry(2))
    expect(entries.map((e) => e.sequence)).toEqual([1, 2, 3])
  })

  it('dedupes identical sequence+stream pairs on stream replay', () => {
    // SSE 重开时服务端整段重放——同一 (sequence, stream) 不得出现重复行。
    let entries: ExecutionLogEntry[] = []
    entries = appendLogEntry(entries, entry(1))
    entries = appendLogEntry(entries, entry(2))
    const replayed = appendLogEntry(appendLogEntry(entries, entry(1)), entry(2))
    expect(replayed.length).toBe(2)
    expect(replayed.map((e) => e.sequence)).toEqual([1, 2])
  })

  it('keeps same sequence across different streams as separate lines', () => {
    let entries: ExecutionLogEntry[] = []
    entries = appendLogEntry(entries, entry(1, 'stdout'))
    entries = appendLogEntry(entries, entry(1, 'stderr', 'err-line'))
    expect(entries.length).toBe(2)
  })

  it('does not mutate the original array', () => {
    const entries = [entry(1)]
    const out = appendLogEntry(entries, entry(2))
    expect(entries.length).toBe(1)
    expect(out.length).toBe(2)
  })
})
