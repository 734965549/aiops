import { http } from './request'

export interface VersionInfo {
  app: string
  env: string
  version: {
    version: string
    commit: string
    build_at: string
  }
}

/** 与 identity-api-contract.md §5.4 / 后端 CurrentUserDTO 对齐。 */
export interface CurrentUserDTO {
  id: string
  username: string
  display_name?: string
  email?: string
  status: string
}

export interface HealthCheck {
  name: string
  status: string
  error?: string
  details?: Record<string, unknown>
}

export interface ReadinessInfo {
  status: 'ready' | 'not_ready' | string
  checks: HealthCheck[]
  uptime_ms: number
}

export function fetchVersion() {
  return http<VersionInfo>({ url: '/version', method: 'get' })
}

export function fetchReadiness() {
  return http<ReadinessInfo>({ url: '/readyz', method: 'get' })
}

export function fetchCurrentUser() {
  return http<CurrentUserDTO>({ url: '/api/identity/me', method: 'get' })
}

/** 当前用户有效权限码全集（批次 3 动态菜单数据源；会话级加载，见 stores/auth）。 */
export function fetchMyPermissions() {
  return http<{ permissions: string[] }>({ url: '/api/identity/me/permissions', method: 'get' })
}

/** 当前用户实授 AI 工具权限条目（验收 9.7.16 ToolConsole 角色实授目录）。 */
export interface MyAIToolPermission {
  id: string
  tool_code: string
  tool_name: string
  permission_mode: 'read_only' | 'require_confirm' | 'deny' | string
  permits_unconfirmed_invoke: boolean
  description?: string
}

export function fetchMyAIToolPermissions() {
  return http<{ items: MyAIToolPermission[] }>({ url: '/api/identity/me/ai-tool-permissions', method: 'get' })
}
