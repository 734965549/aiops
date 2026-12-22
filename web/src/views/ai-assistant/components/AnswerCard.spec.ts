// @vitest-environment jsdom
import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AnswerCard from './AnswerCard.vue'
import type { ChatAnswer } from '@/api/ai'
import { copyText } from '../composables/useCopy'

vi.mock('../composables/useCopy', () => ({ copyText: vi.fn() }))

const stubs = {
  ATag: { template: '<span><slot /></span>' },
  AButton: { template: '<button><slot /></button>' },
  ATooltip: { template: '<span><slot /></span>' },
}

beforeEach(() => {
  vi.clearAllMocks()
})

function answerWithDiagnosis(diagnosis: ChatAnswer['diagnosis']): ChatAnswer {
  return {
    summary: 'test summary',
    evidence: [],
    impact: [],
    recommendations: [],
    risk_level: 'high',
    require_confirm: true,
    actions: [],
    rollback: '无变更动作',
    uncertainties: [],
    insufficient_context: false,
    diagnosis,
  }
}

const pendingRootStatement = '已确认存在空闲长事务；应用原因未定'

function answerWithPending(): ChatAnswer {
  return {
    ...answerWithDiagnosis({
      facts: [],
      root_cause: { status: 'confirmed', code: 'idle_in_transaction', statement: pendingRootStatement, evidence_ids: [] },
      hypotheses: [],
      missing_evidence: ['application_logs'],
    }),
    uncertainties: [pendingRootStatement, '缺失证据：application_logs', '还需核对连接池', '还需核对连接池'],
  }
}

describe('AnswerCard diagnosis', () => {
  it('renders suspected root cause with empty hypothesis arrays', () => {
    const wrapper = mount(AnswerCard, {
      props: {
        answer: answerWithDiagnosis({
          facts: [{ statement: '会话 42；Query ID query-42', evidence_id: 'ev-1', pointer: '/sessions/0' }],
          root_cause: { status: 'suspected', code: 'idle_in_transaction', statement: '存在空闲长事务', evidence_ids: ['ev-1'] },
          hypotheses: [],
          missing_evidence: [],
        }),
      },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('疑似根因（未人工确认）')
    expect(wrapper.text()).toContain('query-42')
    expect(wrapper.text()).toContain('ev-1')
  })

  it('renders confirmed category without claiming the application reason', () => {
    const wrapper = mount(AnswerCard, {
      props: {
        answer: answerWithDiagnosis({
          facts: [{ statement: '会话 42；脱敏 SQL 摘要 UPDATE orders SET status = ?', evidence_id: 'ev-1', pointer: '/sessions/0' }],
          root_cause: { status: 'confirmed', code: 'idle_in_transaction', statement: '已确认存在空闲长事务；应用为何未结束事务仍未定', evidence_ids: ['ev-1'] },
          hypotheses: [],
          missing_evidence: ['application_logs'],
        }),
      },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('分类已确认')
    expect(wrapper.text()).toContain('应用为何未结束事务仍未定')
    expect(wrapper.text()).toContain('UPDATE orders SET status = ?')
    expect(wrapper.text()).toContain('应用日志')
    expect(wrapper.text()).not.toContain('已确认根因')
  })

  it('renders undetermined root cause and missing evidence', () => {
    const wrapper = mount(AnswerCard, {
      props: {
        answer: answerWithDiagnosis({
          facts: [],
          root_cause: { status: 'undetermined', code: 'undetermined', statement: '根因未定', evidence_ids: [] },
          hypotheses: [{ code: 'lock_wait', statement: '可能存在锁等待', missing_evidence: ['postgres_activity'] }],
          missing_evidence: ['postgres_activity', 'postgres_wait_events'],
        }),
      },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('原因未定')
    expect(wrapper.text()).toContain('待验证假设')
    expect(wrapper.text()).toContain('postgres_activity')
    expect(wrapper.text()).toContain('PostgreSQL 等待事件')
  })

  it('renders fixed evidence gap section, collection entry, and generation metadata', () => {
    const answer = answerWithDiagnosis({
      facts: [],
      root_cause: { status: 'undetermined', code: 'undetermined', statement: '根因未定', evidence_ids: [] },
      hypotheses: [],
      missing_evidence: ['postgres_activity', 'process_metrics'],
      evidence_coverage: {
        profile: 'postgres.long_transaction.v1',
        status: 'root_evidence_missing',
        items: [
          { evidence: 'postgres_activity', level: 'root_classification_required', status: 'failed', purpose: '区分 idle / active / wait', reason: 'collector failed' },
          { evidence: 'postgres_lock', level: 'lock_conclusion_required', status: 'missing', purpose: '证明 blocked / blocking 关系' },
          { evidence: 'resource_saturation_metrics', level: 'optional', status: 'partial', purpose: '判断资源瓶颈', reason: 'io:no_data_points', evidence_id: 'ev-cpu' },
        ],
      },
    })
    answer.analysis = {
      provider_id: 'provider-1', provider_name: '生产模型', model: 'ep-1',
      prompt_version: 'chat.system.v1', analyzed_at: 1767225600, trace_id: 'trace-1',
    }
    const wrapper = mount(AnswerCard, {
      props: { answer, sessionId: 's-1', messageId: 'm-1' },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('缺失/失败证据')
    expect(wrapper.text()).toContain('PostgreSQL 历史会话现场')
    expect(wrapper.text()).toContain('collector failed')
    expect(wrapper.text()).toContain('资源饱和度伴随指标')
    expect(wrapper.text()).toContain('进程级指标')
    expect(wrapper.text()).toContain('部分可用')
    expect(wrapper.text()).toContain('io:no_data_points')
    expect(wrapper.text()).toContain('补充采集 PostgreSQL 现场')
    expect(wrapper.text()).toContain('生成与追踪')
    expect(wrapper.text()).toContain('生产模型 / ep-1')
    expect(wrapper.text()).toContain('chat.system.v1')
    expect(wrapper.text()).toContain('trace-1')
  })
})

describe('AnswerCard session end coverage', () => {
  it('shows the session_end gap with a readable label and the unparsed-pid reason', () => {
    const wrapper = mount(AnswerCard, {
      props: {
        answer: answerWithDiagnosis({
          facts: [],
          root_cause: { status: 'confirmed', code: 'idle_in_transaction', statement: pendingRootStatement, evidence_ids: [] },
          hypotheses: [],
          missing_evidence: [],
          evidence_coverage: {
            profile: 'postgres.long_transaction.v1',
            status: 'ok',
            items: [
              { evidence: 'session_end', level: 'application_cause_required', status: 'partial', purpose: '证明 Top 会话/事务如何结束', reason: 'error_log_pid_unparsed', evidence_id: 'ev-dblog', gap_code: 'error_log_pid_unparsed' },
              { evidence: 'client_workload_resolution', level: 'application_cause_required', status: 'missing', purpose: '把连接来源解析到工作负载', gap_code: 'workload_resolution_unavailable' },
            ],
          },
        }),
      },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('事务结束方式')
    expect(wrapper.text()).toContain('error_log_pid_unparsed')
    expect(wrapper.text()).toContain('缺口码 error_log_pid_unparsed')
    expect(wrapper.text()).toContain('客户端工作负载解析')
    expect(wrapper.text()).toContain('缺口码 workload_resolution_unavailable')
  })
})

describe('AnswerCard pending items and footer', () => {
  it('merges and deduplicates missing evidence and uncertainties', () => {
    const wrapper = mount(AnswerCard, {
      props: { answer: answerWithPending() },
      global: { stubs },
    })

    expect(wrapper.find('.answer-uncertainty h4').text()).toBe('待确认事项')
    expect(wrapper.text()).not.toContain('不确定性说明')
    expect(wrapper.text()).not.toContain('缺失 / 失败证据')
    expect(wrapper.text().split(pendingRootStatement)).toHaveLength(2)
    expect(wrapper.text().split('应用日志')).toHaveLength(2)
    expect(wrapper.text().split('还需核对连接池')).toHaveLength(2)
  })

  it('places copy and feedback actions at the bottom of the answer', () => {
    const wrapper = mount(AnswerCard, {
      props: { answer: answerWithDiagnosis(undefined), messageId: 'message-1' },
      global: { stubs },
    })

    const footer = wrapper.find('.answer-card').element.lastElementChild
    expect(footer?.classList.contains('answer-feedback--bottom')).toBe(true)
    expect(footer?.textContent).toContain('复制全文')
    expect(footer?.textContent).toContain('有效')
    expect(wrapper.find('.answer-head').text()).not.toContain('复制全文')
  })

  it('uses the same deduplicated pending section in copied markdown', async () => {
    const wrapper = mount(AnswerCard, {
      props: { answer: answerWithPending(), messageId: 'message-1' },
      global: { stubs },
    })

    await wrapper.find('.answer-feedback--bottom button').trigger('click')
    const markdown = vi.mocked(copyText).mock.calls[0][0]
    expect(markdown).toContain('## 待确认事项')
    expect(markdown).not.toContain('## 不确定性')
    expect(markdown).not.toContain('## 缺失 / 失败证据')
    expect(markdown.split(pendingRootStatement)).toHaveLength(2)
    expect(markdown.split('application_logs')).toHaveLength(2)
    expect(markdown.split('还需核对连接池')).toHaveLength(2)
  })
})

describe('AnswerCard recommendation sources', () => {
  it('renders distinct labels for platform, evidence, knowledge and general practice', () => {
    const answer = answerWithDiagnosis(undefined)
    answer.recommendations = ['平台建议', '证据建议', '知识建议', '通用建议']
    answer.recommendation_items = [
      { statement: '平台建议', source_type: 'platform_rule', source_id: 'postgres-long-transaction.v1' },
      { statement: '证据建议', source_type: 'evidence', source_id: 'ev-1' },
      { statement: '知识建议', source_type: 'knowledge_item', source_id: 'item-1' },
      { statement: '通用建议', source_type: 'general_practice' },
    ]
    const wrapper = mount(AnswerCard, {
      props: { answer },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('平台规则')
    expect(wrapper.text()).toContain('证据')
    expect(wrapper.text()).toContain('知识')
    expect(wrapper.text()).not.toContain('通用建议')

    const generalOnly = answerWithDiagnosis(undefined)
    generalOnly.recommendations = ['通用建议']
    generalOnly.recommendation_items = [{ statement: '通用建议', source_type: 'general_practice' }]
    const generalWrapper = mount(AnswerCard, { props: { answer: generalOnly }, global: { stubs } })
    expect(generalWrapper.text()).toContain('通用实践')
  })
})

describe('AnswerCard concise layout', () => {
  it('collapses analysis details and hides low-risk status tags by default', () => {
    const answer = answerWithDiagnosis(undefined)
    answer.risk_level = 'low'
    answer.require_confirm = false
    answer.evidence = ['证据一']
    const wrapper = mount(AnswerCard, { props: { answer }, global: { stubs } })
    expect(wrapper.find('.answer-head').exists()).toBe(false)
    expect(wrapper.find('details.answer-details').exists()).toBe(true)
    expect(wrapper.text()).toContain('查看分析依据')
  })
})

describe('AnswerCard casual conversation', () => {
  it('renders a plain bubble without diagnostic sections or status tags', () => {
    const answer: ChatAnswer = {
      summary: '你好，我可以帮你分析告警和资产。',
      evidence: [], impact: [], recommendations: [], risk_level: 'info', require_confirm: false,
      actions: [], rollback: '', uncertainties: [], insufficient_context: false,
      conversation_mode: 'casual',
      analysis: { provider_id: 'p1', prompt_version: 'chat.system.casual.v1' },
    }
    const wrapper = mount(AnswerCard, {
      props: { answer, messageId: 'm-1' },
      global: { stubs },
    })

    expect(wrapper.find('.answer-card--casual').exists()).toBe(true)
    expect(wrapper.text()).toContain(answer.summary)
    expect(wrapper.text()).not.toContain('风险等级')
    expect(wrapper.text()).not.toContain('结论摘要')
    expect(wrapper.text()).not.toContain('分析依据')
    expect(wrapper.text()).not.toContain('推荐操作')
    expect(wrapper.text()).not.toContain('上下文不足')
    expect(wrapper.text()).not.toContain('生成与追踪')
  })
})
