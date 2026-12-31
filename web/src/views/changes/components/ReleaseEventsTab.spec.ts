// @vitest-environment jsdom
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import ReleaseEventsTab from './ReleaseEventsTab.vue'
import { createReleaseEvent, listReleaseEvents } from '@/api/change'
import { useAuthStore } from '@/stores/auth'

vi.mock('@/api/change', () => ({
  listReleaseEvents: vi.fn(),
  createReleaseEvent: vi.fn()
}))

vi.mock('@arco-design/web-vue', () => {
  const passthrough = { template: '<div><slot /></div>' }
  return {
    Alert: passthrough,
    Button: { emits: ['click'], template: '<button @click="$emit(\'click\')"><slot /></button>' },
    Empty: passthrough,
    Form: passthrough,
    FormItem: passthrough,
    Input: passthrough,
    Modal: passthrough,
    Option: passthrough,
    RangePicker: passthrough,
    Select: passthrough,
    Table: passthrough,
    TableColumn: passthrough,
    Tag: passthrough,
    Textarea: passthrough,
    Message: { success: vi.fn(), warning: vi.fn() }
  }
})

const stubs = {
  'a-alert': { template: '<div class="stub-alert"><slot /></div>' },
  'a-button': { template: '<button @click="$emit(\'click\')"><slot /></button>' },
  'a-empty': { template: '<div />' },
  'a-form': { template: '<div><slot /></div>' },
  'a-form-item': { template: '<div><slot /></div>' },
  'a-input': { template: '<input />' },
  'a-modal': { template: '<div><slot /></div>' },
  'a-option': { template: '<div><slot /></div>' },
  'a-range-picker': { template: '<div />' },
  'a-select': { template: '<div><slot /></div>' },
  'a-table': { template: '<div><slot name="columns" /></div>' },
  'a-table-column': { template: '<div><slot name="cell" :record="{}" /></div>' },
  'a-tag': { template: '<span><slot /></span>' },
  'a-textarea': { template: '<textarea />' }
}

const sampleEvent = {
  event_id: 'rel-1',
  source_id: 'cce',
  external_id: 'cce:cluster:prod:Deployment:order:rev:11',
  application_id: '',
  service_name: 'order',
  environment: 'test',
  cluster_id: 'cluster-1',
  namespace: 'prod',
  workload_kind: 'Deployment',
  workload_name: 'order',
  images_before: ['repo/app:v1'],
  images_after: ['repo/app:v2'],
  kind: 'release',
  started_at: '2026-12-02T09:00:00Z',
  finished_at: '2026-12-02T09:02:00Z',
  status: 'success',
  operator_name: '',
  commit_id: '',
  change_url: '',
  change_id: '',
  origin: 'cce',
  created_at: '2026-12-02T09:02:00Z',
  updated_at: '2026-12-02T09:02:00Z'
}

describe('ReleaseEventsTab', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(listReleaseEvents).mockReset()
    vi.mocked(createReleaseEvent).mockReset()
  })

  it('loads release events and shows stale warning', async () => {
    vi.mocked(listReleaseEvents).mockResolvedValue({
      items: [sampleEvent],
      total: 1,
      page: 1,
      page_size: 20,
      last_success_at: null,
      stale: true
    })
    const wrapper = mount(ReleaseEventsTab, { global: { stubs } })
    await flushPromises()
    expect(listReleaseEvents).toHaveBeenCalledWith(expect.objectContaining({ page: 1, page_size: 20 }))
    expect(wrapper.text()).toContain('发版数据超过 10 分钟未成功更新')
    expect(wrapper.text()).toContain('尚未成功读取')
  })

  it('hides manual backfill button without app:changes:write permission', async () => {
    vi.mocked(listReleaseEvents).mockResolvedValue({
      items: [],
      total: 0,
      page: 1,
      page_size: 20,
      last_success_at: '2026-12-31T09:55:00Z',
      stale: false
    })
    const auth = useAuthStore()
    auth.permissions = []
    auth.permissionsLoaded = true
    const wrapper = mount(ReleaseEventsTab, { global: { stubs } })
    await flushPromises()
    expect(wrapper.text()).not.toContain('发版数据超过 10 分钟未成功更新')
    expect(wrapper.text()).not.toContain('手工补录')
  })
})
