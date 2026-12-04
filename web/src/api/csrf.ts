// CSRF 双提交校验的前端协同（契约见 ops/auth-contract.md）。
//
// 后端中间件在所有响应上确保 aiops_csrf cookie 存在（非 httpOnly）；
// 变更方法携带认证 cookie 或命中认证端点时，要求 X-CSRF-Token 头与 cookie 值一致。
// 首次变更请求可能因 cookie 尚未签发而 403 CSRF_MISMATCH——失败响应同样补发 cookie，
// 因此这里读取后自动重试一次即可自愈，调用方无感知。

import type { AxiosInstance, AxiosResponse, InternalAxiosRequestConfig } from 'axios'

const CSRF_COOKIE = 'aiops_csrf'
const CSRF_HEADER = 'X-CSRF-Token'
const CSRF_CODE = 'CSRF_MISMATCH'

type RetryableConfig = InternalAxiosRequestConfig & { _csrfRetried?: boolean }

/** 读取 aiops_csrf cookie；不存在时返回空串（通常首请求尚未收到响应）。 */
export function readCsrfToken(): string {
  if (typeof document === 'undefined') return ''
  for (const part of document.cookie.split(';')) {
    const [name, ...rest] = part.trim().split('=')
    if (name === CSRF_COOKIE) return decodeURIComponent(rest.join('='))
  }
  return ''
}

function isMutating(method?: string) {
  const m = (method || '').toUpperCase()
  return m === 'POST' || m === 'PUT' || m === 'PATCH' || m === 'DELETE'
}

function attachCsrfHeader(config: InternalAxiosRequestConfig) {
  if (!isMutating(config.method) || !config.headers) return config
  const token = readCsrfToken()
  if (token) config.headers[CSRF_HEADER] = token
  return config
}

function isCSRFMismatchResponse(status: number, body: unknown) {
  return (
    status === 403 &&
    typeof body === 'object' &&
    body !== null &&
    (body as { code?: string }).code === CSRF_CODE
  )
}

/**
 * 为 axios 实例安装 CSRF 支持：变更请求自动附 X-CSRF-Token；
 * 403 CSRF_MISMATCH 时重读 cookie 并重试一次（首次请求的自愈路径）。
 */
export function installCsrfProtection(client: AxiosInstance) {
  client.interceptors.request.use((config: InternalAxiosRequestConfig) => attachCsrfHeader(config))
  client.interceptors.response.use(undefined, async (error) => {
    const resp = error?.response as AxiosResponse | undefined
    const config = error?.config as RetryableConfig | undefined
    if (resp && config && !config._csrfRetried && isMutating(config.method) && isCSRFMismatchResponse(resp.status, resp.data)) {
      if (readCsrfToken()) {
        config._csrfRetried = true
        return client.request(config)
      }
    }
    return Promise.reject(error)
  })
}
