import axios, { type AxiosResponse } from 'axios'
import { installCsrfProtection } from './csrf'
import type { ApiResponse } from './request'
import type { CurrentUser } from '@/stores/auth'

const apiBase = import.meta.env.VITE_API_BASE || '/'

/** 公开接口使用独立 client，避免与鉴权拦截器循环依赖。 */
const publicClient = axios.create({
  baseURL: apiBase,
  timeout: 30_000,
  withCredentials: true
})
installCsrfProtection(publicClient)

/**
 * 公开接口（登录/刷新等）的 HTTP 错误。
 * 独立于 request.ts 的 ApiHttpError，避免引入 request -> stores/auth -> identity 的循环依赖。
 */
export class PublicApiError extends Error {
  status: number
  code: string
  traceId?: string

  constructor(status: number, code: string, message: string, traceId?: string) {
    super(message)
    this.name = 'PublicApiError'
    this.status = status
    this.code = code
    this.traceId = traceId
  }
}

export function isPublicApiError(error: unknown): error is PublicApiError {
  return error instanceof PublicApiError
}

async function unwrapPublic<T>(promise: Promise<AxiosResponse<ApiResponse<T>>>): Promise<T> {
  let resp: AxiosResponse<ApiResponse<T>>
  try {
    resp = await promise
  } catch (err) {
    if (axios.isAxiosError(err) && err.response) {
      const body = err.response.data as ApiResponse | undefined
      throw new PublicApiError(
        err.response.status,
        body?.code || 'UNKNOWN',
        body?.message || `request failed with status ${err.response.status}`,
        body?.trace_id
      )
    }
    throw new PublicApiError(0, 'NETWORK_ERROR', err instanceof Error ? err.message : 'network error')
  }
  const body = resp.data
  if (body?.code !== 'OK') {
    throw new PublicApiError(
      resp.status,
      body?.code || 'UNKNOWN',
      body?.message || body?.code || 'request failed',
      body?.trace_id
    )
  }
  return body.data as T
}

export interface TokenPair {
  access_token: string
  refresh_token: string
  access_expires_at: number
  refresh_expires_at: number
  token_type: string
  user: CurrentUser
}

export interface LoginInput {
  username: string
  password: string
  provider_id?: string
}

export interface ExternalLoginInput {
  provider_id: string
  username: string
  password: string
}

export interface IdentityProviderInfo {
  id: string
  type: 'ldap' | 'ad' | 'oauth2' | 'oidc' | 'sso' | 'local'
  name: string
  enabled: boolean
  priority: number
}

export interface LoginProvidersResponse {
  providers: IdentityProviderInfo[]
}

export interface OAuthAuthorizeResponse {
  authorization_url: string
  state: string
}

export interface RefreshInput {
  refresh_token: string
}

export interface AuthorizationInput {
  resource?: string
  action?: string
  object_owner?: string
  object_dept?: string
  object_team?: string
  object_region?: string
  object_tags?: string[]
  tool_code?: string
  require_confirmed?: boolean
  required_permission?: string
}

export interface AuthorizationResult {
  allowed: boolean
  reason?: string
  matched_role_names?: string[]
  matched_permissions?: string[]
  matched_scopes?: string[]
  tool_mode?: string
}

// 批次 F6d：主身份验证通过但用户已启用 MFA 时，后端返回挑战而非 TokenPair（契约 §10.3）。
export interface MFAChallenge {
  mfa_required: true
  mfa_token: string
}

export type LoginResult = TokenPair | MFAChallenge

export function isMFAChallenge(result: LoginResult): result is MFAChallenge {
  return (result as MFAChallenge).mfa_required === true
}

export function login(input: LoginInput) {
  return unwrapPublic(
    publicClient.post<ApiResponse<LoginResult>>('/api/identity/login', input)
  )
}

export function loginMFA(input: { mfa_token: string; code: string }) {
  return unwrapPublic(
    publicClient.post<ApiResponse<TokenPair>>('/api/identity/login/mfa', input)
  )
}

export function loginExternal(input: ExternalLoginInput) {
  return unwrapPublic(
    publicClient.post<ApiResponse<LoginResult>>('/api/identity/login/external', input)
  )
}

export function fetchLoginProviders() {
  return unwrapPublic(
    publicClient.get<ApiResponse<LoginProvidersResponse>>('/api/identity/login/providers')
  )
}

export function fetchOAuthAuthorizeURL(providerId: string) {
  return unwrapPublic(
    publicClient.get<ApiResponse<OAuthAuthorizeResponse>>(`/api/identity/oauth/${encodeURIComponent(providerId)}/authorize`)
  )
}

export function completeOAuthCallback(providerId: string, code: string, state?: string) {
  return unwrapPublic(
    publicClient.post<ApiResponse<LoginResult>>(`/api/identity/oauth/${encodeURIComponent(providerId)}/callback`, {
      provider_id: providerId,
      code,
      state
    })
  )
}

export function refresh(input?: RefreshInput) {
  // body 可省略：浏览器走 httpOnly cookie 通道，脚本/API 客户端仍可显式传 refresh_token。
  return unwrapPublic(
    publicClient.post<ApiResponse<TokenPair>>('/api/identity/refresh', input ?? {})
  )
}

export function logout(refreshToken?: string) {
  return unwrapPublic(
    publicClient.post<ApiResponse<{ logged_out: boolean }>>('/api/identity/logout', refreshToken ? { refresh_token: refreshToken } : {})
  )
}

export async function authorize(input: AuthorizationInput) {
  const { http } = await import('./request')
  return http<AuthorizationResult>({
    url: '/api/identity/authorize',
    method: 'post',
    data: input
  })
}

// ---- MFA 自助管理（批次 F6d，契约 §10.4-10.6）----

export interface MFAStatus {
  enabled: boolean
  enabled_at?: number
  backup_codes_remaining: number
}

export interface MFAEnrollResult {
  secret_base32: string
  otpauth_url: string
}

export async function fetchMFAStatus(): Promise<MFAStatus> {
  const { http } = await import('./request')
  return http<MFAStatus>({ url: '/api/identity/mfa/status', method: 'get' })
}

export async function enrollMFA(): Promise<MFAEnrollResult> {
  const { http } = await import('./request')
  return http<MFAEnrollResult>({ url: '/api/identity/mfa/enroll', method: 'post' })
}

export async function confirmMFA(code: string): Promise<{ backup_codes: string[] }> {
  const { http } = await import('./request')
  return http<{ backup_codes: string[] }>({ url: '/api/identity/mfa/confirm', method: 'post', data: { code } })
}

export async function disableMFA(code: string): Promise<{ disabled: boolean }> {
  const { http } = await import('./request')
  return http<{ disabled: boolean }>({ url: '/api/identity/mfa/disable', method: 'post', data: { code } })
}

export async function regenerateMFABackupCodes(code: string): Promise<{ backup_codes: string[] }> {
  const { http } = await import('./request')
  return http<{ backup_codes: string[] }>({ url: '/api/identity/mfa/backup-codes/regenerate', method: 'post', data: { code } })
}
