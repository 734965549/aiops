// @vitest-environment jsdom
// 回归测试（批次 L8，203 前端验收实测缺陷）：Arco Modal 的确认前回调只能经
// onBeforeOk（模板 @before-ok）传入——误写为 :before-ok 会传入 Arco 未声明的
// beforeOk attr，点击确定时回调被静默吞掉、弹窗直接关闭且不发请求。
// ok-disabled 同理不是 Arco prop，禁用态必须走 ok-button-props。
// 说明：项目经 unplugin-vue-components 编译期解析 arco 组件，运行时 stub 无法拦截，
// 因此本测试直接挂载真实 Arco 组件并断言真实 Modal 收到的 props 契约。
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi, beforeAll } from 'vitest'
import Modal from '@arco-design/web-vue/es/modal'
import ServiceIdentityRegisterModal from './ServiceIdentityRegisterModal.vue'
import RelationFormModal from './RelationFormModal.vue'
import ServiceIdentityIgnoreModal from './ServiceIdentityIgnoreModal.vue'
import type { AssetServiceIdentityCandidate } from '@/api/asset-topology'

vi.mock('@/api/asset-topology', async (importOriginal) => {
  const original = await importOriginal<typeof import('@/api/asset-topology')>()
  return { ...original, getAssetTopology: vi.fn(async () => ({ nodes: [], edges: [] })) }
})

beforeAll(() => {
  // jsdom 缺失的浏览器 API——arco 栅格/响应式与浮层依赖
  if (!window.matchMedia) {
    window.matchMedia = (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => undefined,
      removeListener: () => undefined,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      dispatchEvent: () => false
    }) as unknown as typeof window.matchMedia
  }
  if (!window.ResizeObserver) {
    window.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    } as unknown as typeof window.ResizeObserver
  }
})

function makeIdentity(): AssetServiceIdentityCandidate {
  return {
    identity_name: 'usage-service',
    client_subnets: ['10.51.12.0/24'],
    status: 'pending',
    last_verification: null
  } as unknown as AssetServiceIdentityCandidate
}

function findModal(wrapper: ReturnType<typeof mount>) {
  const modal = wrapper.findComponent(Modal)
  expect(modal.exists()).toBe(true)
  return modal
}

describe('服务身份/关系弹窗 before-ok 绑定回归（203 实测缺陷）', () => {
  it('登记弹窗：真实 Modal 收到 onBeforeOk 函数、禁用态经 ok-button-props 传递', () => {
    const submit = vi.fn(async () => true)
    const wrapper = mount(ServiceIdentityRegisterModal, {
      props: { visible: true, identity: makeIdentity(), applications: [], loading: false, submit }
    })
    const modal = findModal(wrapper)
    expect(typeof modal.props('onBeforeOk')).toBe('function')
    // 禁用态：不存在 okDisabled 这个 prop 语义，禁用必须体现在 okButtonProps
    expect((modal.props('okButtonProps') as { disabled?: boolean } | undefined)?.disabled).toBe(true)
    wrapper.unmount()
  })

  it('登记弹窗：onBeforeOk 调用触发 submit（确认链路未被吞掉）', async () => {
    const submit = vi.fn(async () => true)
    // 与生产一致的使用方式：先挂载为关闭再打开（watch visible 触发 reset 预填表单）
    const wrapper = mount(ServiceIdentityRegisterModal, {
      props: { visible: false, identity: makeIdentity(), applications: [], loading: false, submit }
    })
    await wrapper.setProps({ visible: true })
    await flushPromises()
    const modal = findModal(wrapper)
    const beforeOk = modal.props('onBeforeOk') as (done: (closed: boolean) => void) => Promise<boolean | void>
    await beforeOk(() => undefined)
    expect(submit).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('忽略弹窗：真实 Modal 收到 onBeforeOk 函数', () => {
    const submit = vi.fn(async () => true)
    const wrapper = mount(ServiceIdentityIgnoreModal, {
      props: { visible: true, identity: makeIdentity(), loading: false, submit }
    })
    const modal = findModal(wrapper)
    expect(typeof modal.props('onBeforeOk')).toBe('function')
    wrapper.unmount()
  })

  it('关系弹窗：真实 Modal 收到 onBeforeOk 函数、禁用态经 ok-button-props 传递', async () => {
    const submit = vi.fn(async () => true)
    const wrapper = mount(RelationFormModal, {
      props: { visible: true, applications: [], currentApplicationId: '', loading: false, submit }
    })
    await flushPromises()
    const modal = findModal(wrapper)
    expect(typeof modal.props('onBeforeOk')).toBe('function')
    expect((modal.props('okButtonProps') as { disabled?: boolean } | undefined)?.disabled).toBe(true)
    wrapper.unmount()
  })
})
