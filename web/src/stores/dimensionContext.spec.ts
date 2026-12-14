// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { DIMENSION_UNKNOWN, useDimensionContextStore } from './dimensionContext'

describe('dimensionContext store（adr-global-context-switcher）', () => {
  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
  })

  it('默认为空维度且 filterParams 不含任何键（语义与不带参数一致）', () => {
    const store = useDimensionContextStore()
    expect(store.hasActive).toBe(false)
    expect(store.filterParams).toEqual({})
  })

  it('设置维度后 filterParams 仅含非空维度', () => {
    const store = useDimensionContextStore()
    store.setEnvironment('prod')
    store.setBusinessLine('支付')
    expect(store.filterParams).toEqual({ environment: 'prod', business_line: '支付' })
    expect(store.filterParams.cluster).toBeUndefined()
    expect(store.hasActive).toBe(true)
  })

  it('状态持久化到 localStorage 并在新 pinia 实例下恢复', () => {
    const store = useDimensionContextStore()
    store.setEnvironment('prod')
    store.setCluster('cn-east-3a')

    setActivePinia(createPinia())
    const restored = useDimensionContextStore()
    expect(restored.environment).toBe('prod')
    expect(restored.cluster).toBe('cn-east-3a')
    expect(restored.businessLine).toBe('')
  })

  it('清空后 localStorage 不写空键', () => {
    const store = useDimensionContextStore()
    store.setEnvironment('prod')
    store.clearAll()
    expect(store.hasActive).toBe(false)
    const raw = localStorage.getItem('aiops.dimension-context.v1')
    expect(raw).toBe('{}')
  })

  it('空白输入归一为空字符串', () => {
    const store = useDimensionContextStore()
    store.setEnvironment('  ')
    expect(store.environment).toBe('')
    expect(store.hasActive).toBe(false)
  })

  it('unknown 哨兵显示为未知/未指定', () => {
    const store = useDimensionContextStore()
    expect(store.displayValue(DIMENSION_UNKNOWN)).toBe('未知/未指定')
    expect(store.displayValue('prod')).toBe('prod')
  })

  it('activeSummary 汇总激活维度', () => {
    const store = useDimensionContextStore()
    store.setEnvironment(DIMENSION_UNKNOWN)
    store.setBusinessLine('支付')
    expect(store.activeSummary).toBe('业务线 支付 · 环境 未知/未指定')
  })
})
