// @vitest-environment jsdom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AppMetricsTab from './AppMetricsTab.vue'
import { getApplicationMetrics } from '@/api/asset-applications'
import { useAIContextStore } from '@/stores/aiContext'

vi.mock('@/api/asset-applications', () => ({
  getApplicationMetrics: vi.fn()
}))
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: vi.fn() })
}))
vi.mock('@arco-design/web-vue', () => {
  const slot = { template: '<div><slot /></div>' }
  return {
    Alert: slot,
    Empty: slot,
    Link: slot,
    Radio: slot,
    RadioGroup: slot,
    Spin: slot,
    Tag: slot,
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

function mockAppMetrics(resourceId = 'res-row-1') {
  vi.mocked(getApplicationMetrics).mockResolvedValue({
    application_id: 'app-1',
    window: '1h',
    degraded: false,
    truncated_resources: false,
    resources: [
      {
        resource_id: resourceId,
        resource_name: 'orders-rds',
        resource_type: 'database',
        cloud_resource_type: 'rds',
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
                { timestamp: 1798264800, value: 40 },
                { timestamp: 1798268400, value: 55 }
              ]
            }
          }
        ]
      }
    ]
  })
}

function mountTab() {
  const pinia = createPinia()
  setActivePinia(pinia)
  return mount(AppMetricsTab, {
    props: { applicationId: 'app-1' },
    global: { plugins: [pinia] }
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  mockAppMetrics()
})

describe('AppMetricsTab analyze trend entry (step 10)', () => {
  it('writes row resource metric context and prefill prompt when clicking 分析这段', async () => {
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
      resource_id: 'res-row-1',
      resource_type: 'rds',
      namespace: 'SYS.RDS',
      metric: 'cpu_util'
    })
    expect(store.current.to! >= before && store.current.to! <= after).toBe(true)
    expect(store.current.to! - store.current.from!).toBe(3600)
    expect(store.overlayVisible).toBe(true)
    expect(store.prefillPrompt).toContain('分析 orders-rds 的 CPU 使用率 在')
    expect(store.prefillPrompt).toContain('的变化，找出异常和可能原因。')
  })

  it('disables analyze button with reason when row resource identifier is missing', async () => {
    mockAppMetrics('')
    const wrapper = mountTab()
    await flushPromises()

    const button = wrapper.find('.analyze-trend-button')
    expect(button.exists()).toBe(true)
    expect(button.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('缺少资源标识')
  })
})
