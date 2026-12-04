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
    } catch {
      setUser(null)
    } finally {
      bootstrapped.value = true
    }
  }

  async function login(username: string, password: string, providerId?: string) {
    const pair = providerId
      ? await identityApi.loginExternal({ provider_id: providerId, username, password })
      : await identityApi.login({ username, password })
    applyTokenPair(pair)
    return pair
  }

  async function loginWithOAuthCallback(providerId: string, code: string, state?: string) {
    const pair = await identityApi.completeOAuthCallback(providerId, code, state)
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
    setUser,
    applyTokenPair,
    loadFromStorage,
    bootstrap,
    login,
    loginWithOAuthCallback,
    refresh,
    logout
  }
})
