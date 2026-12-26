// @vitest-environment jsdom
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const { requestAlertAIAnalysisMock, analyzeAlertMock, messageMock } = vi.hoisted(() => ({
  requestAlertAIAnalysisMock: vi.fn(),
  analyzeAlertMock: vi.fn(),
  messageMock: {
    success: vi.fn(),
    error: vi.fn(),
    warning: vi.fn(),
    info: vi.fn()
  }
}))

vi.mock('@/api/alert', () => ({ requestAlertAIAnalysis: requestAlertAIAnalysisMock }))
vi.mock('@/api/ai', () => ({ analyzeAlert: analyzeAlertMock }))
vi.mock('@arco-design/web-vue/es/message', () => ({ default: messageMock }))
vi.mock('./AlertAIAnalysisResult.vue', () => ({
  default: {
    props: ['result', 'alertId'],
    template: '<div class="result-stub">{{ result.summary }}</div>'
  }
}))
vi.mock('@arco-design/web-vue', () => {
  const slotStub = { template: '<div><slot /></div>' }
  const modalStub = {
    props: ['visible', 'okLoading', 'title', 'width'],
    template: `<div v-if="visible" class="modal-stub" :data-ok-loading="String(okLoading)">
      <button class="modal-ok" @click="ok">ok</button>
      <button class="modal-cancel" @click="cancel">cancel</button>
      <slot />
    </div>`,
    methods: {
      attrs(): Record<string, unknown> {
        return (this as unknown as { $attrs: Record<string, unknown> }).$attrs
      },
      ok() {
        const handler = this.attrs().onBeforeOk as
          | ((done: (closed: boolean) => void) => unknown)
          | undefined
        handler?.(() => undefined)
      },
      cancel() {
        const handler = this.attrs().onCancel as (() => void) | undefined
        handler?.()
      }
    }
  }
  const inputStub = {
    props: ['modelValue', 'placeholder'],
    emits: ['update:modelValue'],
    template:
      '<input class="input-stub" :value="modelValue" :placeholder="placeholder" @input="$emit(\'update:modelValue\', $event.target.value)" />'
  }
  const checkboxStub = {
    props: ['modelValue'],
    emits: ['update:modelValue'],
    template:
      '<label class="checkbox-stub"><input type="checkbox" :checked="modelValue" @change="$emit(\'update:modelValue\', $event.target.checked)" /><slot /></label>'
  }
  const alertStub = {
    props: ['type'],
    template: '<div class="alert-stub" :data-type="type"><slot /></div>'
  }
  const buttonStub = {
    emits: ['click'],
    template: '<button class="btn-stub" @click="$emit(\'click\')"><slot /></button>'
  }
  return {
    Modal: modalStub,
    Form: slotStub,
    FormItem: slotStub,
    Space: slotStub,
    Input: inputStub,
    Checkbox: checkboxStub,
    Alert: alertStub,
    Button: buttonStub
  }
})

import AlertAIAnalysisModal from './AlertAIAnalysisModal.vue'

function mountModal() {
  return mount(AlertAIAnalysisModal, {
    props: { visible: true, alertId: 'alert-1' }
  })
}

function okResult() {
  return {
    conversation_id: 'conv-1',
    summary: 'ok',
    risk_level: 'low',
    recommendations: [],
    references: []
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  requestAlertAIAnalysisMock.mockResolvedValue({})
  analyzeAlertMock.mockResolvedValue(okResult())
})

describe('AlertAIAnalysisModal 步骤 9', () => {
  it('默认勾选日志/指标/变更，时间范围默认按告警时间自动', () => {
    const wrapper = mountModal()
    const checkboxes = wrapper.findAll('input[type="checkbox"]')
    expect(checkboxes).toHaveLength(3)
    for (const checkbox of checkboxes) {
      expect((checkbox.element as HTMLInputElement).checked).toBe(true)
    }
    const input = wrapper.find('input.input-stub')
    expect((input.element as HTMLInputElement).value).toBe('')
    expect(input.attributes('placeholder')).toContain('按告警时间自动')
  })

  it('不修改选项直接提交时携带三项 true 和自动时间范围', async () => {
    const wrapper = mountModal()
    await wrapper.find('.modal-ok').trigger('click')
    await flushPromises()

    expect(requestAlertAIAnalysisMock).toHaveBeenCalledWith('alert-1', {
      time_range: '',
      include_logs: true,
      include_metrics: true,
      include_changes: true
    })
    expect(analyzeAlertMock).toHaveBeenCalledWith(
      {
        alert_id: 'alert-1',
        time_range: '',
        include_logs: true,
        include_metrics: true,
        include_changes: true
      },
      expect.anything()
    )
  })

  it('取消勾选日志并填写具体时间范围时提交新值', async () => {
    const wrapper = mountModal()
    const checkboxes = wrapper.findAll('input[type="checkbox"]')
    await checkboxes[0].setValue(false)
    await wrapper.find('input.input-stub').setValue('昨天 14:00-16:00')
    await wrapper.find('.modal-ok').trigger('click')
    await flushPromises()

    expect(analyzeAlertMock).toHaveBeenCalledWith(
      {
        alert_id: 'alert-1',
        time_range: '昨天 14:00-16:00',
        include_logs: false,
        include_metrics: true,
        include_changes: true
      },
      expect.anything()
    )
  })

  it('分析失败时在弹窗内保留失败原因', async () => {
    analyzeAlertMock.mockRejectedValue(new Error('模型服务超时'))
    const wrapper = mountModal()
    await wrapper.find('.modal-ok').trigger('click')
    await flushPromises()
    await wrapper.vm.$nextTick()

    const errorBox = wrapper.find('.alert-stub[data-type="error"]')
    expect(errorBox.exists()).toBe(true)
    expect(errorBox.text()).toContain('模型服务超时')
  })

  it('等待时显示进度提示并支持取消', async () => {
    let capturedSignal: AbortSignal | undefined
    analyzeAlertMock.mockImplementation(
      (_input: unknown, signal?: AbortSignal) =>
        new Promise((_resolve, reject) => {
          capturedSignal = signal
          signal?.addEventListener('abort', () => {
            reject(Object.assign(new Error('canceled'), { name: 'CanceledError', code: 'ERR_CANCELED' }))
          })
        })
    )
    const wrapper = mountModal()
    await wrapper.find('.modal-ok').trigger('click')
    await wrapper.vm.$nextTick()
    expect(wrapper.text()).toContain('AI 正在分析')

    const cancelButton = wrapper.find('.cancel-analysis')
    expect(cancelButton.exists()).toBe(true)
    await cancelButton.trigger('click')
    await flushPromises()
    expect(capturedSignal?.aborted).toBe(true)
    expect(wrapper.text()).toContain('已取消分析')
    expect(wrapper.find('.alert-stub[data-type="error"]').exists()).toBe(false)
  })
})
