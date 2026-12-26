// @vitest-environment jsdom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ObservabilityView from './index.vue'
import { listIntegrationAccounts } from '@/api/integration'
import { queryMetrics } from '@/api/observability'
import { useAIContextStore } from '@/stores/aiContext'

vi.mock('@/api/integration', () => ({
  listIntegrationAccounts: vi.fn()
}))
vi.mock('@/api/observability', () => ({
  queryMetrics: vi.fn(),
  queryTopology: vi.fn(),
  queryTraces: vi.fn(),
  searchLogs: vi.fn()
}))
vi.mock('@/api/request', () => ({ getApiError: vi.fn(() => null) }))
vi.mock('@/components/EvidenceMetricChart.vue', () => ({
  default: {
    props: ['series'],
    template: '<div class="chart-stub">{{ series?.name }}</div>'
  }
}))
vi.mock('@arco-design/web-vue', () => {
  const slot = { template: '<div><slot /></div>' }
  return {
    Alert: slot,
    Card: slot,
    Col: slot,
    Empty: slot,
    Form: slot,
    FormItem: slot,
    Input: {
      props: ['modelValue', 'placeholder'],
      emits: ['update:modelValue'],
      template:
        '<input class="input-stub" :value="modelValue" :placeholder="placeholder" @input="$emit(\'update:modelValue\', $event.target.value)" />'
    },
    InputNumber: {
      props: ['modelValue'],
      emits: ['update:modelValue'],
      template: '<input class="number-stub" :value="modelValue" />'
    },
    Option: slot,
    RangePicker: {
      props: ['modelValue'],
      template: '<div class="range-stub" />'
    },
    Row: slot,
    Select: slot,
    Switch: slot,
    TabPane: slot,
    Table: slot,
    Tabs: slot,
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

function mockAccounts() {
  vi.mocked(listIntegrationAccounts).mockResolvedValue({
    items: [
      {
        account_id: 'acc-1',
        name: 'Huawei Real',
        provider: 'huawei_cloud',
        auth_type: 'ak_sk',
        regions: ['cn-north-4'],
        project_id: 'project-1',
        has_credential: true,
        enabled: true,
        capabilities: ['metrics'],
        created_at: 1710000000,
        updated_at: 1710000000
      }
    ],
    total: 1,
    page: 1,
    page_size: 100
  })
}

function mountView() {
  const pinia = createPinia()
  setActivePinia(pinia)
  return mount(ObservabilityView, {
    global: { plugins: [pinia] }
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  mockAccounts()
  vi.mocked(queryMetrics).mockResolvedValue({
    evidence_id: 'ev-metrics-1',
    series: [
      {
        metric: 'rds001_cpu_util',
        unit: 'Percent',
        labels: {},
        points: [
          { ts: 1798264800, value: 68.2 },
          { ts: 1798268400, value: 87.3 },
          { ts: 1798272000, value: 71.1 }
        ]
      }
    ]
  })
})

function findButton(wrapper: ReturnType<typeof mount>, text: string) {
  return wrapper.findAll('button').find((button) => button.text().includes(text))
}

describe('observability trend analyze entry (step 10)', () => {
  it('writes resource metric window context and prefilled prompt when analyzing selected trend', async () => {
    const wrapper = mountView()
    await flushPromises()

    const vm = wrapper.vm as unknown as {
      metricsForm: { namespace: string; metric: string; dimensionsText: string }
      timeRange: [Date, Date]
    }
    vm.metricsForm.namespace = 'SYS.RDS'
    vm.metricsForm.metric = 'rds001_cpu_util'
    vm.metricsForm.dimensionsText = 'rds_cluster_id=96dbcc3bc9404b8da52f32f9c74bb625in01'
    const fromDate = new Date(2026, 11, 26, 14, 0, 0)
    const toDate = new Date(2026, 11, 26, 16, 0, 0)
    vm.timeRange = [fromDate, toDate]
    await flushPromises()

    const queryButton = findButton(wrapper, '查询')
    expect(queryButton).toBeTruthy()
    await queryButton!.trigger('click')
    await flushPromises()

    expect(queryMetrics).toHaveBeenCalledWith(
      expect.objectContaining({
        namespace: 'SYS.RDS',
        metric: 'rds001_cpu_util',
        dimensions: { rds_cluster_id: '96dbcc3bc9404b8da52f32f9c74bb625in01' },
        from: Math.floor(fromDate.getTime() / 1000),
        to: Math.floor(toDate.getTime() / 1000)
      })
    )
    expect(wrapper.find('.chart-stub').text()).toContain('rds001_cpu_util')

    const analyzeButton = wrapper.find('.analyze-trend-button')
    expect(analyzeButton.exists()).toBe(true)
    expect(analyzeButton.attributes('disabled')).toBeUndefined()
    await analyzeButton.trigger('click')

    const store = useAIContextStore()
    expect(store.current).toMatchObject({
      page: 'observability',
      resource_id: '96dbcc3bc9404b8da52f32f9c74bb625in01',
      resource_type: 'rds',
      namespace: 'SYS.RDS',
      metric: 'rds001_cpu_util',
      from: Math.floor(fromDate.getTime() / 1000),
      to: Math.floor(toDate.getTime() / 1000)
    })
    expect(store.overlayVisible).toBe(true)
    expect(store.prefillPrompt).toContain('rds001_cpu_util')
    expect(store.prefillPrompt).toContain('14:00–16:00')
    expect(store.prefillPrompt).toContain('的变化，找出异常和可能原因。')
  })

  it('disables analyze button and explains when dimensions lack a resource identifier', async () => {
    const wrapper = mountView()
    await flushPromises()

    const vm = wrapper.vm as unknown as {
      metricsForm: { namespace: string; metric: string; dimensionsText: string }
    }
    vm.metricsForm.namespace = 'SYS.ECS'
    vm.metricsForm.metric = 'cpu_util'
    vm.metricsForm.dimensionsText = 'foo=bar'
    await flushPromises()

    const queryButton = findButton(wrapper, '查询')
    await queryButton!.trigger('click')
    await flushPromises()

    const analyzeButton = wrapper.find('.analyze-trend-button')
    expect(analyzeButton.exists()).toBe(true)
    expect(analyzeButton.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('缺少资源标识')

    await analyzeButton.trigger('click')
    expect(useAIContextStore().overlayVisible).toBe(false)
  })
})
