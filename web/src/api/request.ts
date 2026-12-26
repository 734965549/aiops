import axios, { AxiosError, type AxiosInstance, type AxiosResponse, type InternalAxiosRequestConfig } from 'axios'
import Message from '@arco-design/web-vue/es/message'
import { useAuthStore } from '@/stores/auth'
import { installCsrfProtection } from './csrf'

// 与后端 pkg/transport/http.Response 对齐的统一响应结构。
export interface ApiResponse<T = unknown> {
  code: string
  message: string
  trace_id?: string
  data?: T
}

export class ApiHttpError extends Error {
  status: number
  code: string
  traceId?: string

  constructor(status: number, code: string, message: string, traceId?: string) {
    super(message)
    this.name = 'ApiHttpError'
    this.status = status
    this.code = code
    this.traceId = traceId
  }
}

export function isApiHttpError(error: unknown): error is ApiHttpError {
  return error instanceof ApiHttpError
}

type RetryableConfig = InternalAxiosRequestConfig & { _retry?: boolean }

const MIGRATION_HINT =
  '若已登录仍持续 403，请确认已执行迁移 0002（admin 权限）与 0004（域账号导入权限），参见 ops/migration-contract.md'

const apiBase = import.meta.env.VITE_API_BASE || '/'

const request: AxiosInstance = axios.create({
  baseURL: apiBase,
  timeout: 30_000,
  // 同源部署下浏览器默认携带 cookie；显式开启以兼容未来跨域 API base 形态。
  withCredentials: true
})

function isAuthPublicPath(url?: string) {
  if (!url) return false
  return (
    url.includes('/api/identity/login') ||
    url.includes('/api/identity/refresh') ||
    url.includes('/api/identity/logout')
  )
}

export function getApiError(error: unknown): ApiHttpError | null {
  if (!axios.isAxiosError(error) || !error.response) return null
  const body = error.response.data as ApiResponse | undefined
  return new ApiHttpError(
    error.response.status,
    body?.code || 'UNKNOWN',
    body?.message || error.message,
    body?.trace_id
  )
}

async function redirectToLogin() {
  if (window.location.pathname === '/login') return
  const { default: router } = await import('@/router')
  const current = router.currentRoute.value
  if (current.meta.public) return
  router.push({ path: '/login', query: { redirect: current.fullPath } })
}

function permissionDeniedMessage(body?: ApiResponse) {
  const detail = body?.message || '当前账号缺少所需权限'
  if (body?.code === 'PERMISSION_DENIED') {
    return `权限不足：${detail}。${MIGRATION_HINT}`
  }
  return `权限不足：${detail}`
}

function isAssetSyncInProgressResponse(status: number, body?: ApiResponse, url?: string) {
  return (
    status === 409 &&
    body?.code === 'ALREADY_EXISTS' &&
    body?.message === 'sync already in progress for this account' &&
    url === '/api/assets/sync'
  )
}

/**
 * AI 对话发送的 409 属于业务语义（会话已归档 / 幂等键对应上一次请求仍在处理），
 * 由对话区给出中文说明，这里不再重复弹通用错误 toast。
 */
function isChatMessageConflict(status: number, url?: string) {
  return (
    status === 409 &&
    typeof url === 'string' &&
    url.includes('/api/ai/chat/sessions/') &&
    url.endsWith('/messages')
  )
}

// 认证走 httpOnly cookie 通道（浏览器自动携带），不再注入 Authorization 头；
// installCsrfProtection 负责变更请求的 X-CSRF-Token 与 403 CSRF_MISMATCH 自愈重试。
installCsrfProtection(request)

request.interceptors.response.use(
  (response: AxiosResponse<ApiResponse>) => {
    const body = response.data
    if (body && typeof body === 'object' && 'code' in body) {
      if (body.code === 'OK') return response
      Message.error(body.message || '请求失败')
      return Promise.reject(new ApiHttpError(200, body.code, body.message || body.code, body.trace_id))
    }
    return response
  },
  async (error: AxiosError<ApiResponse>) => {
    // 主动取消（AbortController）不是网络故障：静默拒绝，由调用方展示取消态。
    if (axios.isCancel(error) || error.code === 'ERR_CANCELED') {
      return Promise.reject(error)
    }
    if (error.response) {
      const body = error.response.data
      const status = error.response.status
      const original = error.config as RetryableConfig | undefined
      const apiError = new ApiHttpError(
        status,
        body?.code || 'UNKNOWN',
        body?.message || `${status} ${error.response.statusText}`,
        body?.trace_id
      )

      if (status === 401 && original && !isAuthPublicPath(original.url)) {
        const auth = useAuthStore()
        if (!original._retry) {
          original._retry = true
          try {
            // cookie 通道刷新：新 cookie 随响应自动写入，原请求原样重放即可。
            await auth.refresh()
            return request(original)
          } catch {
            /* refresh 失败，继续走登出逻辑。 */
          }
        }
        await auth.logout()
        redirectToLogin()
        Message.error(body?.message || '登录已失效，请重新登录')
        return Promise.reject(apiError)
      }

      if (status === 403) {
        Message.warning(permissionDeniedMessage(body))
        return Promise.reject(apiError)
      }

      if (status === 503 || body?.code === 'UNAVAILABLE') {
        Message.warning(body?.message || '服务暂不可用，请检查后端配置与依赖')
        return Promise.reject(apiError)
      }

      if (isAssetSyncInProgressResponse(status, body, original?.url) || isChatMessageConflict(status, original?.url)) {
        return Promise.reject(apiError)
      }

      Message.error(body?.message || `${status} ${error.response.statusText}`)
      return Promise.reject(apiError)
    }

    Message.error(error.message || '网络异常')
    return Promise.reject(error)
  }
)

// 业务调用方期望直接拿到 data 字段，这里做一层泛型解包。
export async function http<T = unknown>(config: Parameters<AxiosInstance['request']>[0]): Promise<T> {
  const resp = await request.request<ApiResponse<T>>(config)
  return resp.data.data as T
}

export default request
