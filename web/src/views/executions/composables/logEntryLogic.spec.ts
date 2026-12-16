import { describe, expect, it } from 'vitest'
import { appendLogEntry, logAttempt, logAttempts } from './logEntryLogic'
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

describe('appendLogEntry 重试轮次（批次 L5d）', () => {
  const attemptEntry = (attempt: number, sequence: number, stream = 'stdout'): ExecutionLogEntry =>
    ({ attempt, sequence, stream, content: `a${attempt}-${sequence}` }) as ExecutionLogEntry

  it('keeps a retried attempt whose sequence restarts at 1 instead of dropping it as a duplicate', () => {
    let entries: ExecutionLogEntry[] = []
    entries = appendLogEntry(entries, attemptEntry(1, 1))
    entries = appendLogEntry(entries, attemptEntry(1, 2))
    entries = appendLogEntry(entries, attemptEntry(2, 1))
    expect(entries.map((e) => e.content)).toEqual(['a1-1', 'a1-2', 'a2-1'])
  })

  it('orders by attempt first so a new attempt never interleaves with history', () => {
    let entries: ExecutionLogEntry[] = []
    entries = appendLogEntry(entries, attemptEntry(2, 1))
    entries = appendLogEntry(entries, attemptEntry(1, 5))
    expect(entries.map((e) => e.content)).toEqual(['a1-5', 'a2-1'])
  })

  it('treats entries without attempt as attempt 1 (historical rows)', () => {
    let entries: ExecutionLogEntry[] = [entry(1)]
    entries = appendLogEntry(entries, attemptEntry(1, 1))
    expect(entries.length).toBe(1)
    expect(logAttempt(entries[0])).toBe(1)
  })

  it('reports distinct attempts ascending', () => {
    expect(logAttempts([attemptEntry(2, 1), attemptEntry(1, 1), attemptEntry(2, 2)])).toEqual([1, 2])
    expect(logAttempts([])).toEqual([])
  })
})
