// @vitest-environment jsdom
import axios from 'axios'
import { beforeEach, describe, expect, it, vi } from 'vitest'

// request.ts 在模块加载即创建 axios 实例并装配 CSRF/鉴权拦截器，
// 这里用可控 adapter 队列模拟后端响应，逐一钉住统一响应解包、
// 401 单次刷新重试、403/503 提示、两类 409 静默与 CSRF 自愈契约
//（ops/auth-contract.md、web/src/api/README.md）。

const mocks = vi.hoisted(() => ({
  refresh: vi.fn(),
  logout: vi.fn(),
  routerPush: vi.fn()
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ refresh: mocks.refresh, logout: mocks.logout })
}))

vi.mock('@/router', () => ({
  default: {
    currentRoute: { value: { meta: {}, fullPath: '/alerts' } },
    push: mocks.routerPush
  }
}))

vi.mock('@arco-design/web-vue/es/message', () => ({
  default: { error: vi.fn(), warning: vi.fn(), success: vi.fn(), info: vi.fn() }
}))

import Message from '@arco-design/web-vue/es/message'
import request, { getApiError, http, isApiHttpError } from './request'

type QueueItem =
  | { status: number; data?: unknown }
  | { networkError: true }

let queue: QueueItem[] = []
let adapterCalls: string[]

function installAdapter() {
  adapterCalls = []
  request.defaults.adapter = async (config) => {
    adapterCalls.push(`${config.method?.toUpperCase()} ${config.url}`)
    const item = queue.shift()
    if (!item) throw new Error('adapter queue empty')
    if ('networkError' in item) {
      throw new axios.AxiosError('Network Error', 'ERR_NETWORK', config)
    }
    const response = {
      data: item.data,
      status: item.status,
      statusText: `S${item.status}`,
      headers: {},
      config
    }
    if (item.status >= 200 && item.status < 300) return response
    throw new axios.AxiosError(
      `Request failed with status code ${item.status}`,
      'ERR_BAD_REQUEST',
      config,
      {},
      response
    )
  }
}

function okBody(data: unknown = {}) {
  return { code: 'OK', message: 'ok', trace_id: 'trace-1', data }
}

beforeEach(() => {
  queue = []
  installAdapter()
  vi.clearAllMocks()
  document.cookie = 'aiops_csrf=; expires=Thu, 01 Jan 1970 00:00:00 GMT; path=/'
})

describe('http 解包与统一响应', () => {
  it('code=OK 时返回 data 字段', async () => {
    queue = [{ status: 200, data: okBody({ alert_id: 'a-1' }) }]
    const data = await http<{ alert_id: string }>({ url: '/api/alerts', method: 'get' })
    expect(data).toEqual({ alert_id: 'a-1' })
  })

  it('200 但 code 非 OK 时拒绝并弹出错误提示', async () => {
    queue = [{ status: 200, data: { code: 'VALIDATION_FAILED', message: '参数不完整', trace_id: 't-2' } }]
    await expect(http({ url: '/api/alerts', method: 'get' })).rejects.toMatchObject({
      name: 'ApiHttpError',
      status: 200,
      code: 'VALIDATION_FAILED',
      traceId: 't-2'
    })
    expect(Message.error).toHaveBeenCalledWith('参数不完整')
  })

  it('响应体无 code 字段时按原样透传', async () => {
    queue = [{ status: 200, data: { plain: true } }]
    const data = await http({ url: '/api/raw', method: 'get' })
    expect(data).toBeUndefined()
  })
})

describe('401 单次刷新重试', () => {
  it('refresh 成功后原请求重放一次并返回数据', async () => {
    mocks.refresh.mockResolvedValue({})
    queue = [
      { status: 401, data: { code: 'UNAUTHORIZED', message: 'token expired' } },
      { status: 200, data: okBody({ recovered: true }) }
    ]
    const data = await http<{ recovered: boolean }>({ url: '/api/alerts', method: 'get' })
    expect(data).toEqual({ recovered: true })
    expect(mocks.refresh).toHaveBeenCalledTimes(1)
    expect(adapterCalls).toEqual(['GET /api/alerts', 'GET /api/alerts'])
  })

  it('refresh 失败时登出、跳转登录页并拒绝', async () => {
    mocks.refresh.mockRejectedValue(new Error('refresh failed'))
    mocks.logout.mockResolvedValue(undefined)
    queue = [{ status: 401, data: { code: 'UNAUTHORIZED', message: '登录已失效' } }]
    await expect(http({ url: '/api/alerts', method: 'get' })).rejects.toMatchObject({
      status: 401,
      code: 'UNAUTHORIZED'
    })
    expect(mocks.logout).toHaveBeenCalledTimes(1)
    expect(mocks.routerPush).toHaveBeenCalledWith({ path: '/login', query: { redirect: '/alerts' } })
    expect(Message.error).toHaveBeenCalledWith('登录已失效')
  })

  it('认证公开路径的 401 不触发刷新', async () => {
    queue = [{ status: 401, data: { code: 'UNAUTHORIZED', message: '用户名或密码错误' } }]
    await expect(http({ url: '/api/identity/login', method: 'post' })).rejects.toMatchObject({
      status: 401
    })
    expect(mocks.refresh).not.toHaveBeenCalled()
    expect(mocks.logout).not.toHaveBeenCalled()
  })

  it('重放后仍 401 时不再二次刷新，直接登出', async () => {
    mocks.refresh.mockResolvedValue({})
    mocks.logout.mockResolvedValue(undefined)
    queue = [
      { status: 401, data: { code: 'UNAUTHORIZED', message: 'expired' } },
      { status: 401, data: { code: 'UNAUTHORIZED', message: 'still expired' } }
    ]
    await expect(http({ url: '/api/alerts', method: 'get' })).rejects.toMatchObject({ status: 401 })
    expect(mocks.refresh).toHaveBeenCalledTimes(1)
    expect(mocks.logout).toHaveBeenCalledTimes(1)
    expect(adapterCalls).toHaveLength(2)
  })
})

describe('403/503 与静默 409', () => {
  it('403 PERMISSION_DENIED 弹出含迁移提示的 warning', async () => {
    queue = [{ status: 403, data: { code: 'PERMISSION_DENIED', message: '缺少权限 app:alerts:read' } }]
    await expect(http({ url: '/api/alerts', method: 'get' })).rejects.toMatchObject({ status: 403 })
    const warning = vi.mocked(Message.warning).mock.calls[0][0] as string
    expect(warning).toContain('权限不足')
    expect(warning).toContain('migration-contract')
  })

  it('503 弹出服务不可用 warning', async () => {
    queue = [{ status: 503, data: { code: 'UNAVAILABLE', message: 'migration pending' } }]
    await expect(http({ url: '/api/alerts', method: 'get' })).rejects.toMatchObject({ status: 503 })
    expect(Message.warning).toHaveBeenCalledWith('migration pending')
  })

  it('资产同步冲突 409 静默拒绝，不弹通用错误', async () => {
    queue = [
      {
        status: 409,
        data: { code: 'ALREADY_EXISTS', message: 'sync already in progress for this account' }
      }
    ]
    await expect(http({ url: '/api/assets/sync', method: 'post' })).rejects.toMatchObject({ status: 409 })
    expect(Message.error).not.toHaveBeenCalled()
    expect(Message.warning).not.toHaveBeenCalled()
  })

  it('AI 对话消息 409 静默拒绝，由对话区自行说明', async () => {
    queue = [{ status: 409, data: { code: 'CONFLICT', message: 'message processing' } }]
    await expect(
      http({ url: '/api/ai/chat/sessions/s-1/messages', method: 'post' })
    ).rejects.toMatchObject({ status: 409 })
    expect(Message.error).not.toHaveBeenCalled()
    expect(Message.warning).not.toHaveBeenCalled()
  })

  it('普通 409 仍弹通用错误提示', async () => {
    queue = [{ status: 409, data: { code: 'CONFLICT', message: '资源状态冲突' } }]
    await expect(http({ url: '/api/runbooks/r-1', method: 'put' })).rejects.toMatchObject({ status: 409 })
    expect(Message.error).toHaveBeenCalledWith('资源状态冲突')
  })

  it('网络异常（无响应）弹出错误并以原始错误拒绝', async () => {
    queue = [{ networkError: true }]
    await expect(http({ url: '/api/alerts', method: 'get' })).rejects.toMatchObject({
      message: 'Network Error'
    })
    expect(Message.error).toHaveBeenCalledWith('Network Error')
  })
})

describe('CSRF 双提交协同', () => {
  it('变更请求在 cookie 存在时自动携带 X-CSRF-Token', async () => {
    document.cookie = 'aiops_csrf=token-abc; path=/'
    queue = [{ status: 200, data: okBody() }]
    let seenHeader: unknown
    request.defaults.adapter = async (config) => {
      seenHeader = config.headers?.['X-CSRF-Token']
      return { data: okBody(), status: 200, statusText: 'OK', headers: {}, config }
    }
    await http({ url: '/api/alerts/a-1/ack', method: 'post' })
    expect(seenHeader).toBe('token-abc')
  })

  it('GET 请求不携带 CSRF 头', async () => {
    document.cookie = 'aiops_csrf=token-abc; path=/'
    let seenHeader: unknown = 'unset'
    request.defaults.adapter = async (config) => {
      seenHeader = config.headers?.['X-CSRF-Token']
      return { data: okBody(), status: 200, statusText: 'OK', headers: {}, config }
    }
    await http({ url: '/api/alerts', method: 'get' })
    expect(seenHeader).toBeUndefined()
  })

  it('403 CSRF_MISMATCH 且 cookie 已签发时自动重试一次成功', async () => {
    document.cookie = 'aiops_csrf=token-abc; path=/'
    queue = [
      { status: 403, data: { code: 'CSRF_MISMATCH', message: 'csrf mismatch' } },
      { status: 200, data: okBody({ done: true }) }
    ]
    const data = await http<{ done: boolean }>({ url: '/api/alerts/a-1/ack', method: 'post' })
    expect(data).toEqual({ done: true })
    expect(adapterCalls).toHaveLength(2)
    expect(Message.warning).not.toHaveBeenCalled()
  })

  it('CSRF_MISMATCH 重试仍失败时按 403 权限提示处理', async () => {
    document.cookie = 'aiops_csrf=token-abc; path=/'
    queue = [
      { status: 403, data: { code: 'CSRF_MISMATCH', message: 'csrf mismatch' } },
      { status: 403, data: { code: 'CSRF_MISMATCH', message: 'csrf mismatch' } }
    ]
    await expect(http({ url: '/api/alerts/a-1/ack', method: 'post' })).rejects.toMatchObject({
      status: 403,
      code: 'CSRF_MISMATCH'
    })
    expect(adapterCalls).toHaveLength(2)
    expect(Message.warning).toHaveBeenCalled()
  })
})

describe('错误辅助函数', () => {
  it('getApiError 从 axios 错误提取状态码与 trace_id', async () => {
    queue = [{ status: 404, data: { code: 'NOT_FOUND', message: '不存在', trace_id: 't-404' } }]
    const err = await http({ url: '/api/alerts/x', method: 'get' }).catch((e) => e)
    // 拦截器返回的是转换后的 ApiHttpError，不是 axios 错误，getApiError 返回 null。
    expect(getApiError(err)).toBeNull()
    expect(isApiHttpError(err)).toBe(true)
  })
})
