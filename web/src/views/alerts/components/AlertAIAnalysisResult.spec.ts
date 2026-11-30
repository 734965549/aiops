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

  it('renders partial resource saturation evidence gap', () => {
    const result: AnalyzeAlertResult = {
      conversation_id: 'conv-1',
      summary: 'summary',
      risk_level: 'medium',
      recommendations: [],
      references: [],
      diagnosis: {
        facts: [],
        root_cause: { status: 'undetermined', code: 'undetermined', statement: '根因未定', evidence_ids: [] },
        hypotheses: [],
        missing_evidence: [],
        evidence_coverage: {
          profile: 'postgres.long_transaction.v1',
          status: 'ok',
          items: [
            { evidence: 'resource_saturation_metrics', level: 'optional', status: 'partial', purpose: '判断资源瓶颈', reason: 'io:no_data_points', evidence_id: 'ev-cpu' },
          ],
        },
      },
    }
    const wrapper = mount(AlertAIAnalysisResult, {
      props: { result },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('资源饱和度伴随指标')
    expect(wrapper.text()).toContain('部分可用')
    expect(wrapper.text()).toContain('io:no_data_points')
  })
})
