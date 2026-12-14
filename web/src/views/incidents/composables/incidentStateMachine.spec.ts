import { describe, expect, it } from 'vitest'
import { canPublishPostmortem, incidentNextStatuses, incidentTransitionLabel } from './incidentStateMachine'

// 通用流转表比后端 validTransitions 刻意少一条 resolved -> postmortem：
// 复盘走专用 API 携带结论文本。其余条目必须与 internal/incident/domain/incident.go 一致。
describe('incidentNextStatuses 事件状态机', () => {
  it('open can only start mitigating (no direct resolve)', () => {
    expect(incidentNextStatuses('open')).toEqual(['mitigating'])
  })

  it('mitigating can resolve or fall back to open', () => {
    expect(incidentNextStatuses('mitigating')).toEqual(['resolved', 'open'])
  })

  it('resolved can reopen to mitigating but NOT postmortem via generic transition', () => {
    // resolved -> postmortem 必须走 publishIncidentPostmortem 专用 API（结论载荷），
    // 通用流转按钮刻意不暴露该目标。
    expect(incidentNextStatuses('resolved')).toEqual(['mitigating'])
    expect(incidentNextStatuses('resolved')).not.toContain('postmortem')
  })

  it('postmortem is terminal (archive frozen)', () => {
    expect(incidentNextStatuses('postmortem')).toEqual([])
  })

  it('unknown status yields no buttons', () => {
    expect(incidentNextStatuses('')).toEqual([])
  })
})

describe('canPublishPostmortem 复盘入口门禁', () => {
  it('only resolved incidents can publish postmortem', () => {
    expect(canPublishPostmortem('resolved')).toBe(true)
    for (const s of ['open', 'mitigating', 'postmortem', '']) {
      expect(canPublishPostmortem(s)).toBe(false)
    }
  })
})

describe('incidentTransitionLabel', () => {
  it('labels every reachable transition target', () => {
    expect(incidentTransitionLabel('mitigating')).toBe('开始处置')
    expect(incidentTransitionLabel('resolved')).toBe('标记解决')
    expect(incidentTransitionLabel('open')).toBe('退回待处置')
  })

  it('falls back to raw status for unknown targets', () => {
    expect(incidentTransitionLabel('other')).toBe('other')
  })
})
