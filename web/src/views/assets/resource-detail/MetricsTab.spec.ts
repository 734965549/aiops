// @vitest-environment jsdom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Resource } from '@/api/asset-resources'
import MetricsTab from './MetricsTab.vue'
import { getResourceMetrics } from '@/api/asset-resources'
import { useAIContextStore } from '@/stores/aiContext'

vi.mock('@/api/asset-resources', () => ({
  getResourceMetrics: vi.fn()
}))
vi.mock('@arco-design/web-vue', () => {
  const slot = { template: '<div><slot /></div>' }
  return {
    Alert: slot,
    Radio: slot,
    RadioGroup: slot,
    Spin: slot,
    Empty: slot,
    Button: {
      props: ['disabled'],
      emits: ['click'],
      template:
        '<button class="button-stub" :disabled="disabled" @click="$emit(\'click\')"><slot /></button>'
    },
    Tooltip: {
      props: ['content'],
      template: '<span class="tooltip-stub" :title="content"><slot /></span>'
    },
    Message: { error: vi.fn(), warning: vi.fn() }
  }
})

function sampleResource(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'res-1',
    application_id: 'app-1',
    name: 'ecs-prod-01',
    resource_type: 'host',
    cloud_resource_type: 'ecs',
    created_at: 1,
    updated_at: 1,
    ...overrides
  }
}

function mockMetrics() {
  vi.mocked(getResourceMetrics).mockResolvedValue({
    resource_id: 'res-1',
    window: '1h',
    degraded: false,
    metrics: [
      {
        display: 'CPU 使用率',
        metric: 'cpu_util',
        unit: 'Percent',
        degraded: false,
        series: {
          metric: 'cpu_util',
          unit: 'Percent',
          points: [
            { timestamp: 1798264800, value: 50 },
            { timestamp: 1798268400, value: 60 }
          ]
        }
      }
    ]
  })
}

function mountTab(resourceId = 'res-1', resource: Resource | null = sampleResource()) {
  const pinia = createPinia()
  setActivePinia(pinia)
  return mount(MetricsTab, {
    props: { resourceId, resource },
    global: { plugins: [pinia] }
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.useRealTimers()
  mockMetrics()
})

describe('MetricsTab analyze trend entry (step 10)', () => {
  it('writes resource metric context and prefill prompt when clicking 分析这段', async () => {
    const wrapper = mountTab()
    await flushPromises()

    const before = Math.floor(Date.now() / 1000)
    const button = wrapper.find('.analyze-trend-button')
    expect(button.exists()).toBe(true)
    expect(button.attributes('disabled')).toBeUndefined()
    await button.trigger('click')
    const after = Math.floor(Date.now() / 1000)

    const store = useAIContextStore()
    expect(store.current).toMatchObject({
      page: 'assets',
      resource_id: 'res-1',
      resource_type: 'ecs',
      namespace: 'SYS.ECS',
      metric: 'cpu_util'
    })
    expect(store.current.to! >= before && store.current.to! <= after).toBe(true)
    expect(store.current.to! - store.current.from!).toBe(3600)
    expect(store.overlayVisible).toBe(true)
    expect(store.prefillPrompt).toContain('分析 ecs-prod-01 的 CPU 使用率 在')
    expect(store.prefillPrompt).toContain('的变化，找出异常和可能原因。')
  })

  it('disables analyze button with reason when resource identifier is missing', async () => {
    const wrapper = mountTab('', null)
    await flushPromises()

    const button = wrapper.find('.analyze-trend-button')
    expect(button.exists()).toBe(true)
    expect(button.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('缺少资源标识')
  })
})
