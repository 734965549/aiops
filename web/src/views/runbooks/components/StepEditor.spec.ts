// @vitest-environment jsdom
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import StepEditor from './StepEditor.vue'
import { emptyStep, type StepFormState } from './runbookFormLogic'

// Arco 组件最小桩：只保留测试涉及的交互面（点击/禁用/v-model 不需要真实实现）。
vi.mock('@arco-design/web-vue', () => ({
  Button: {
    props: ['disabled'],
    emits: ['click'],
    template: '<button :disabled="disabled" @click="$emit(\'click\')"><slot /></button>'
  },
  Input: { template: '<input />' },
  InputNumber: { template: '<input />' },
  Textarea: { template: '<textarea />' },
  Select: { template: '<div><slot /></div>' },
  Option: { template: '<div><slot /></div>' },
  Checkbox: { template: '<label><slot /></label>' },
  Space: { template: '<div><slot /></div>' },
  FormItem: { template: '<div><slot /></div>' },
  Collapse: { template: '<div><slot /></div>' },
  CollapseItem: { template: '<div><slot /></div>' },
  Popconfirm: {
    emits: ['ok'],
    // 桩把确认动作暴露在 wrapper 点击上：测试直接触发 ok 语义而不是气泡 UI。
    template: '<span class="popconfirm-stub" @click="$emit(\'ok\')"><slot /></span>'
  }
}))

vi.mock('@arco-design/web-vue/es/icon', () => ({
  IconArrowUp: { template: '<i />' },
  IconArrowDown: { template: '<i />' },
  IconDelete: { template: '<i />' },
  IconPlus: { template: '<i />' }
}))

function step(name: string): StepFormState {
  return { ...emptyStep(), name }
}

function mountEditor(modelValue: StepFormState[]) {
  return mount(StepEditor, { props: { modelValue } })
}

describe('StepEditor interactions', () => {
  it('add appends an empty step preserving existing entries', async () => {
    const wrapper = mountEditor([step('第一步')])
    const buttons = wrapper.findAll('button')
    const addButton = buttons[buttons.length - 1]
    expect(addButton.text()).toContain('添加步骤')

    await addButton.trigger('click')
    const emitted = wrapper.emitted('update:modelValue')
    expect(emitted).toHaveLength(1)
    const next = emitted![0][0] as StepFormState[]
    expect(next).toHaveLength(2)
    expect(next[0].name).toBe('第一步')
    expect(next[1].name).toBe('')
  })

  it('move up/down swaps step order; boundary buttons disabled', async () => {
    const wrapper = mountEditor([step('A'), step('B'), step('C')])
    const cards = wrapper.findAll('.step-card')
    // 第二张卡片的上移按钮是卡片内第一个按钮。
    const secondCardButtons = cards[1].findAll('button')
    await secondCardButtons[0].trigger('click') // 上移 B

    const emitted = wrapper.emitted('update:modelValue')
    const next = emitted![0][0] as StepFormState[]
    expect(next.map((item) => item.name)).toEqual(['B', 'A', 'C'])

    // 边界禁用：首卡上移与末卡下移按钮 disabled。
    expect(cards[0].findAll('button')[0].attributes('disabled')).toBeDefined()
    expect(cards[2].findAll('button')[1].attributes('disabled')).toBeDefined()
  })

  it('move down emits correct ordering', async () => {
    const wrapper = mountEditor([step('A'), step('B')])
    const firstCardButtons = wrapper.findAll('.step-card')[0].findAll('button')
    await firstCardButtons[1].trigger('click') // 下移 A
    const next = wrapper.emitted('update:modelValue')![0][0] as StepFormState[]
    expect(next.map((item) => item.name)).toEqual(['B', 'A'])
  })

  it('remove drops the step via popconfirm ok', async () => {
    const wrapper = mountEditor([step('A'), step('B')])
    const cards = wrapper.findAll('.step-card')
    await cards[0].find('.popconfirm-stub').trigger('click')

    const next = wrapper.emitted('update:modelValue')![0][0] as StepFormState[]
    expect(next).toHaveLength(1)
    expect(next[0].name).toBe('B')
  })

  it('remove button disabled when only one step remains', () => {
    const wrapper = mountEditor([step('A')])
    const card = wrapper.find('.step-card')
    const buttons = card.findAll('button')
    // 删除按钮在排序按钮之后（popconfirm 内）。
    const deleteButton = buttons[buttons.length - 1]
    expect(deleteButton.attributes('disabled')).toBeDefined()
  })
})
