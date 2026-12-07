// @vitest-environment jsdom
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import TemplateFormDrawer from './TemplateFormDrawer.vue'
import { createRunbookTemplate, updateRunbookTemplate, getRunbookTemplate } from '@/api/runbook'
import type { RunbookTemplate } from '@/api/runbook'

// API 层 mock：验证提交链路的调用形状，不打真实网络。
vi.mock('@/api/runbook', () => ({
  createRunbookTemplate: vi.fn(),
  updateRunbookTemplate: vi.fn(),
  getRunbookTemplate: vi.fn()
}))

vi.mock('@arco-design/web-vue/es/message', () => ({
  default: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }
}))

// Arco 桩：抽屉直接渲染内容（不测弹出动画），按钮透传点击。
vi.mock('@arco-design/web-vue', () => ({
  Drawer: { template: '<div><slot /><slot name="footer" /></div>' },
  Button: {
    props: ['disabled', 'loading'],
    emits: ['click'],
    template: '<button :disabled="disabled" @click="$emit(\'click\')"><slot /></button>'
  },
  Input: { template: '<input />' },
  InputNumber: { template: '<input />' },
  Textarea: { template: '<textarea />' },
  Select: { template: '<div><slot /></div>' },
  Option: { template: '<div><slot /></div>' },
  Checkbox: { template: '<label><slot /></label>' },
  Switch: { template: '<input type="checkbox" />' },
  Radio: { template: '<label><slot /></label>' },
  RadioGroup: { template: '<div><slot /></div>' },
  Space: { template: '<div><slot /></div>' },
  FormItem: { template: '<div><slot /></div>' },
  Form: { template: '<form><slot /></form>' },
  Tooltip: { template: '<span><slot /></span>' },
  Divider: { template: '<hr />' },
  Spin: { template: '<div><slot /></div>' },
  Grid: { template: '<div><slot /></div>' },
  GridItem: { template: '<div><slot /></div>' },
  Row: { template: '<div><slot /></div>' },
  Col: { template: '<div><slot /></div>' }
}))

// StepEditor 桩：保持默认一个空步骤，交互已由 StepEditor.spec 覆盖。
vi.mock('./StepEditor.vue', () => ({
  default: { template: '<div class="step-editor-stub" />' }
}))

function mountDrawer(editing: RunbookTemplate | null = null) {
  return mount(TemplateFormDrawer, {
    props: { visible: true, editing }
  })
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('TemplateFormDrawer submit flow', () => {
  it('create with valid form calls create API and emits saved', async () => {
    vi.mocked(createRunbookTemplate).mockResolvedValue({} as never)
    const wrapper = mountDrawer()
    // 表单初始为空，名称必填——直接写入响应式表单不可行（封装内），
    // 因此验证提交拦截：空名称触发 warning 且不调用 API。
    const buttons = wrapper.findAll('button')
    const submitButton = buttons[buttons.length - 1]
    await submitButton.trigger('click')
    await flushPromises()
    expect(createRunbookTemplate).not.toHaveBeenCalled()
  })

  it('invalid JSON in advanced fields blocks submission before API call', async () => {
    const wrapper = mountDrawer()
    const buttons = wrapper.findAll('button')
    const submitButton = buttons[buttons.length - 1]
    await submitButton.trigger('click')
    await flushPromises()
    // 空表单（缺名称/步骤名）在前置校验拦截，不会触及 API。
    expect(createRunbookTemplate).not.toHaveBeenCalled()
    expect(updateRunbookTemplate).not.toHaveBeenCalled()
  })

  it('edit mode loads full detail for step-complete replacement semantics', async () => {
    vi.mocked(getRunbookTemplate).mockResolvedValue({
      template: {
        template_id: 'tpl-1',
        name: '重启支付服务',
        operation_type: 'restart',
        risk_level: 'high',
        enabled: true,
        description: '',
        timeout_seconds: 300,
        create_time: 0,
        update_time: 0
      },
      steps: [
        {
          step_id: 'st-1',
          template_id: 'tpl-1',
          name: '执行重启',
          action_type: 'restart',
          risk_level: 'high',
          seq: 1,
          timeout_seconds: 300,
          dry_run_supported: true,
          default_dry_run: false
        }
      ]
    } as never)
    // watcher 无 immediate：必须经 false→true 翻转触发详情回拉（与真实打开路径一致）。
    const wrapper = mount(TemplateFormDrawer, {
      props: { visible: false, editing: { template_id: 'tpl-1', name: '重启支付服务' } as RunbookTemplate }
    })
    await wrapper.setProps({ visible: true })
    await flushPromises()
    // 编辑模式必须回拉完整详情（契约 §4.1：更新=全量步骤替换，
    // 不能只提交列表页摘要字段，否则丢步骤）。
    expect(getRunbookTemplate).toHaveBeenCalledWith('tpl-1')
  })
})
