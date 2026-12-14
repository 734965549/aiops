import { defineStore } from 'pinia'
import { ref } from 'vue'
import * as identityApi from '@/api/identity'
import type { TokenPair } from '@/api/identity'

// 认证 token 只经 httpOnly cookie 通道（ops/auth-contract.md），前端任何持久化存储
// 都不再落 access/refresh token；localStorage 仅存非敏感的用户展示信息。
const USER_KEY = 'aiops_user'

export interface CurrentUser {
  id: string
  username: string
  display_name?: string
  email?: string
  status: string
}

export const useAuthStore = defineStore('auth', () => {
  const user = ref<CurrentUser | null>(null)
  // bootstrapped 标记是否已用 /me 探测过 cookie 会话；路由守卫依赖它做首次判定。
  const bootstrapped = ref(false)
  // 批次 3 动态菜单：有效权限码全集随会话加载（bootstrap/登录），注销清空；
  // 权限变更下次登录生效，不做路由级轮询（与 JWT 会话语义一致）。
  const permissions = ref<string[]>([])
  const permissionsLoaded = ref(false)

  function setUser(u: CurrentUser | null) {
    user.value = u
    if (u) localStorage.setItem(USER_KEY, JSON.stringify(u))
    else localStorage.removeItem(USER_KEY)
  }

  // 登录/刷新成功后 cookie 已由服务端签发，前端只接管用户展示信息；
  // token 本体不进入 JS 可读的任何存储。
  function applyTokenPair(pair: TokenPair) {
    setUser(pair.user)
    bootstrapped.value = true
    // 登录成功后异步加载权限码；失败回退 fail-open（见 loadPermissions）。
    void loadPermissions()
  }

  function loadFromStorage() {
    const u = localStorage.getItem(USER_KEY)
    if (u) {
      try {
        user.value = JSON.parse(u)
      } catch {
        user.value = null
      }
    }
  }

  /**
   * 页面刷新后的会话恢复：localStorage 里的 user 只是渲染快照，
   * 真实性以 GET /me 探测 cookie 会话为准；401 表示会话失效，清空本地快照。
   */
  async function bootstrap() {
    loadFromStorage()
    try {
      const { fetchCurrentUser } = await import('@/api/system')
      const me = await fetchCurrentUser()
      setUser(me)
      await loadPermissions()
    } catch {
      setUser(null)
      permissions.value = []
      permissionsLoaded.value = false
    } finally {
      bootstrapped.value = true
    }
  }

  /**
   * 加载有效权限码（批次 3）。失败不阻断会话：菜单层按 permissionsLoaded=false
   * 回退为全量显示——菜单只是导航层，真实鉴权始终在 API/路由 RBAC。
   */
  async function loadPermissions() {
    try {
      const { fetchMyPermissions } = await import('@/api/system')
      const resp = await fetchMyPermissions()
      permissions.value = resp.permissions || []
      permissionsLoaded.value = true
    } catch {
      permissions.value = []
      permissionsLoaded.value = false
    }
  }

  /** 菜单项可见性：未加载完成（或加载失败）时全量显示（fail-open 导航层）。 */
  function hasPermission(code?: string) {
    if (!code) return true
    if (!permissionsLoaded.value) return true
    return permissions.value.includes(code)
  }

  // 批次 F6d：返回 LoginResult——启用 MFA 的用户拿到的是挑战而非 TokenPair，
  // 调用方（登录页）必须检查 isMFAChallenge 分支进入二次校验。
  async function login(username: string, password: string, providerId?: string) {
    const result = providerId
      ? await identityApi.loginExternal({ provider_id: providerId, username, password })
      : await identityApi.login({ username, password })
    if (identityApi.isMFAChallenge(result)) {
      return result
    }
    applyTokenPair(result)
    return result
  }

  async function loginWithOAuthCallback(providerId: string, code: string, state?: string) {
    const result = await identityApi.completeOAuthCallback(providerId, code, state)
    if (identityApi.isMFAChallenge(result)) {
      return result
    }
    applyTokenPair(result)
    return result
  }

  // 二次校验完成：mfa_token + TOTP/备份码换正式 TokenPair 并建立会话。
  async function completeMFA(mfaToken: string, code: string) {
    const pair = await identityApi.loginMFA({ mfa_token: mfaToken, code })
    applyTokenPair(pair)
    return pair
  }

  let refreshInFlight: Promise<TokenPair> | null = null

  async function refresh() {
    if (refreshInFlight) {
      return refreshInFlight
    }
    refreshInFlight = identityApi
      .refresh()
      .then((pair) => {
        applyTokenPair(pair)
        return pair
      })
      .finally(() => {
        refreshInFlight = null
      })
    return refreshInFlight
  }

  async function logout() {
    setUser(null)
    permissions.value = []
    permissionsLoaded.value = false
    try {
      // cookie 通道登出：服务端吊销 refresh 并过期两个认证 cookie。
      await identityApi.logout()
    } catch {
      /* 本地会话已清除，远端吊销失败可忽略。 */
    }
  }

  return {
    user,
    bootstrapped,
    permissions,
    permissionsLoaded,
    hasPermission,
    setUser,
    applyTokenPair,
    loadFromStorage,
    bootstrap,
    login,
    loginWithOAuthCallback,
    completeMFA,
    refresh,
    logout
  }
})
