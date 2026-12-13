import { describe, expect, it } from 'vitest'
import {
  narrativePriorityColor,
  narrativeReasonLabel,
  sortedNarrativeItems
} from './useGapNarrative'

// 批次 G5：叙述卡片纯逻辑钉值——降级原因中文映射、优先级排序与颜色。

describe('sortedNarrativeItems', () => {
  it('orders high before medium before low', () => {
    const items = [
      { gap_code: 'a', priority: 'low', narrative: 'n', fact_basis: 'f' },
      { gap_code: 'b', priority: 'high', narrative: 'n', fact_basis: 'f' },
      { gap_code: 'c', priority: 'medium', narrative: 'n', fact_basis: 'f' }
    ]
    const sorted = sortedNarrativeItems(items)
    expect(sorted.map((i) => i.gap_code)).toEqual(['b', 'c', 'a'])
  })

  it('does not mutate input and tolerates unknown priorities last', () => {
    const items = [
      { gap_code: 'x', priority: 'unknown-priority', narrative: 'n', fact_basis: 'f' },
      { gap_code: 'y', priority: 'high', narrative: 'n', fact_basis: 'f' }
    ]
    const sorted = sortedNarrativeItems(items)
    expect(sorted[0].gap_code).toBe('y')
    expect(items[0].gap_code).toBe('x')
  })
})

describe('narrativeReasonLabel', () => {
  it('maps the five degradation classes', () => {
    expect(narrativeReasonLabel('service_disabled')).toContain('未启用')
    expect(narrativeReasonLabel('no_enabled_chat_model')).toContain('类型 b')
    expect(narrativeReasonLabel('input_collection_failed')).toContain('采集失败')
    expect(narrativeReasonLabel('model_call_failed')).toContain('模型调用失败')
    expect(narrativeReasonLabel('output_parse_failed')).toContain('臆造')
  })

  it('falls back for unknown or empty reasons', () => {
    expect(narrativeReasonLabel('brand_new_reason')).toBe('brand_new_reason')
    expect(narrativeReasonLabel(undefined)).toBe('未知原因')
  })
})

describe('narrativePriorityColor', () => {
  it('maps severity colors', () => {
    expect(narrativePriorityColor('high')).toBe('red')
    expect(narrativePriorityColor('medium')).toBe('orange')
    expect(narrativePriorityColor('low')).toBe('gray')
    expect(narrativePriorityColor('')).toBe('gray')
  })
})
