import { ref } from 'vue'

// 批次 F6d：登录结果的 MFA 挑战分支判定（契约 §10.3）——
// 密码/外部/OAuth 三条登录路径共用；命中挑战时持有 mfa_token 进入二次校验步骤。
export function useMfaChallenge() {
  const mfaToken = ref('')

  // applyResult 返回 true 表示结果为 MFA 挑战（调用方应中断默认登录成功路径）。
  function applyResult(result: unknown): boolean {
    if (typeof result !== 'object' || result === null) {
      return false
    }
    const challenge = result as { mfa_required?: boolean; mfa_token?: string }
    if (challenge.mfa_required === true && typeof challenge.mfa_token === 'string' && challenge.mfa_token !== '') {
      mfaToken.value = challenge.mfa_token
      return true
    }
    return false
  }

  function reset() {
    mfaToken.value = ''
  }

  return { mfaToken, applyResult, reset }
}
