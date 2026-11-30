// @vitest-environment jsdom
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import AlertAIAnalysisResult from './AlertAIAnalysisResult.vue'
import type { AnalyzeAlertResult } from '@/api/ai'

const stubs = {
  AAlert: { template: '<div><slot /></div>' },
  ATag: { template: '<span><slot /></span>' },
  ATooltip: { template: '<span><slot /></span>' },
}

describe('AlertAIAnalysisResult recommendation sources', () => {
  it('renders backend source labels in the alert analysis result', () => {
    const result: AnalyzeAlertResult = {
      conversation_id: 'conv-1',
      summary: 'summary',
      risk_level: 'medium',
      recommendations: ['平台建议', '通用建议'],
      recommendation_items: [
        { statement: '平台建议', source_type: 'platform_rule', source_id: 'postgres-long-transaction.v1' },
        { statement: '通用建议', source_type: 'general_practice' },
      ],
      references: [],
    }
    const wrapper = mount(AlertAIAnalysisResult, {
      props: { result },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('平台规则')
    expect(wrapper.text()).toContain('通用实践')
  })
})
