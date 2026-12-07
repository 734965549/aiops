import { describe, expect, it } from 'vitest'
import { buildToolCallTimeline } from './answerPresentation'

interface Call {
  tool_code: string
  round?: number
}

function call(toolCode: string, round?: number): Call {
  return { tool_code: toolCode, round }
}

describe('buildToolCallTimeline', () => {
  it('marks round boundaries for loop calls in order', () => {
    const rows = buildToolCallTimeline([
      call('metrics.query', 0),       // 预取
      call('alarm.analyze', 1),
      call('metrics.query', 1),
      call('postgres.activity.query', 2),
      call('execution.propose', 0)    // 权限校验收尾
    ])
    expect(rows.map((row) => row.roundStart)).toEqual([false, true, false, true, false])
    expect(rows.map((row) => row.round)).toEqual([0, 1, 1, 2, 0])
  })

  it('no round data (legacy messages) renders flat without separators', () => {
    const rows = buildToolCallTimeline([call('alarm.analyze'), call('metrics.query')])
    expect(rows.every((row) => !row.roundStart)).toBe(true)
  })

  it('same round consecutive calls do not repeat the separator', () => {
    const rows = buildToolCallTimeline([
      call('metrics.query', 1),
      call('metrics.query', 1),
      call('metrics.query', 2)
    ])
    expect(rows.map((row) => row.roundStart)).toEqual([true, false, true])
  })

  it('empty input yields empty timeline', () => {
    expect(buildToolCallTimeline([])).toEqual([])
  })
})
