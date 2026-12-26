// @vitest-environment jsdom
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import AlertAIAnalysisResult from './AlertAIAnalysisResult.vue'
import type { AnalyzeAlertResult } from '@/api/ai'

const stubs = {
  AAlert: { template: '<div><slot /></div>' },
  ATag: { template: '<span><slot /></span>' },
  ATooltip: { template: '<span><slot /></span>' },
  ALink: { template: '<a><slot /></a>' },
  // 证据抽屉依赖 Arco Drawer/Spin 等完整组件树，本组件测试只关心诊断内容渲染。
  EvidenceDrawer: { template: '<div />' },
}

function diagnosisFixture() {
  return {
    facts: [
      { statement: '最长事务已持续 47 分钟，超过阈值 10 分钟', evidence_id: 'ev-pg-1', pointer: '/sessions/0' },
    ],
    inferences: [
      { statement: '长事务持有大量行锁，阻塞了后续写入', confidence: 'high', evidence: [{ evidence_id: 'ev-pg-1', pointer: '/sessions/0' }] },
    ],
    root_cause: { status: 'confirmed', code: 'pg_long_transaction', statement: '根因分类：长事务未提交', evidence_ids: ['ev-pg-1'] },
    hypotheses: [
      { code: 'cron_job', statement: '可能存在未关闭事务的定时任务', missing_evidence: ['postgres_activity'] },
    ],
    missing_evidence: ['postgres_lock'],
    evidence_coverage: {
      profile: 'postgres.long_transaction.v1',
      status: 'ok',
      items: [],
    },
  }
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

  it('renders full diagnosis sections: root cause, facts, inferences and hypotheses', () => {
    const result: AnalyzeAlertResult = {
      conversation_id: 'conv-1',
      summary: 'summary',
      risk_level: 'high',
      recommendations: [],
      references: [],
      diagnosis: diagnosisFixture(),
    }
    const wrapper = mount(AlertAIAnalysisResult, {
      props: { result },
      global: { stubs },
    })
    const text = wrapper.text()
    // 根因结论（复核登记前弹窗完全缺失的四类诊断内容）。
    expect(text).toContain('诊断结论')
    expect(text).toContain('分类已确认')
    expect(text).toContain('根因分类：长事务未提交')
    // 平台事实。
    expect(text).toContain('已确认事实')
    expect(text).toContain('最长事务已持续 47 分钟')
    // 推断与置信度。
    expect(text).toContain('分析推断与置信度')
    expect(text).toContain('长事务持有大量行锁')
    // 待验证假设。
    expect(text).toContain('待验证假设')
    expect(text).toContain('可能存在未关闭事务的定时任务')
    // missing_evidence 经 AnswerEvidenceGaps 合并展示。
    expect(text).toContain('缺失/失败证据')
    expect(text).toContain('PostgreSQL 锁阻塞关系')
  })

  it('renders analysis window and user-skipped log notes', () => {
    const result: AnalyzeAlertResult = {
      conversation_id: 'conv-1',
      summary: 'summary',
      risk_level: 'low',
      recommendations: [],
      references: [],
      analysis_window: {
        from: 1798264800,
        to: 1798272000,
        source: 'time_range',
        timezone: 'Asia/Shanghai',
        label: '12-26 14:00–16:00（北京时间）'
      },
      evidence_notes: ['用户未选择日志，已跳过应用日志、数据库日志与调用链采集']
    }
    const wrapper = mount(AlertAIAnalysisResult, {
      props: { result },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('分析时段：12-26 14:00–16:00（北京时间）')
    expect(wrapper.text()).toContain('取证说明：用户未选择日志')
  })

  it('omits diagnosis sections when diagnosis is absent', () => {
    const result: AnalyzeAlertResult = {
      conversation_id: 'conv-1',
      summary: 'summary',
      risk_level: 'low',
      recommendations: [],
      references: [],
    }
    const wrapper = mount(AlertAIAnalysisResult, {
      props: { result },
      global: { stubs },
    })
    expect(wrapper.text()).not.toContain('诊断结论')
    expect(wrapper.text()).not.toContain('已确认事实')
  })
})
