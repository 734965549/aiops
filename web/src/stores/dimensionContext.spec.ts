// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { DIMENSION_UNKNOWN, useDimensionContextStore } from './dimensionContext'
import { getDimensionOptions } from '@/api/asset-applications'

vi.mock('@/api/asset-applications', () => ({
  getDimensionOptions: vi.fn(async () => ({
    business_lines: ['line-a'],
    environments: ['prod'],
    clusters: ['c1']
  }))
}))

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
describe('dimensionContext loadOptions 缓存与强制刷新（批次 L8 字典刷新缺陷修复）', () => {
  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
    vi.mocked(getDimensionOptions).mockClear()
  })

  it('首次加载后重复调用不重复请求（缓存）', async () => {
    const store = useDimensionContextStore()
    await store.loadOptions()
    await store.loadOptions()
    expect(vi.mocked(getDimensionOptions)).toHaveBeenCalledTimes(1)
    expect(store.options.environments).toEqual(['prod'])
  })

  it('force=true 强制重新拉取字典（应用变更后顶栏即时反映）', async () => {
    const store = useDimensionContextStore()
    await store.loadOptions()
    vi.mocked(getDimensionOptions).mockResolvedValueOnce({
      business_lines: ['line-a', 'line-b'],
      environments: ['prod', 'staging'],
      clusters: ['c2']
    })
    await store.loadOptions(true)
    expect(vi.mocked(getDimensionOptions)).toHaveBeenCalledTimes(2)
    expect(store.options.business_lines).toEqual(['line-a', 'line-b'])
    expect(store.options.clusters).toEqual(['c2'])
  })

  it('字典拉取失败降级为空候选且不阻断', async () => {
    vi.mocked(getDimensionOptions).mockRejectedValueOnce(new Error('network'))
    const store = useDimensionContextStore()
    await store.loadOptions()
    expect(store.options.business_lines).toEqual([])
  })
})
