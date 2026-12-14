// 批次 F6d：MFA enrollment 流程状态机（纯逻辑，视图只负责渲染与 API 编排）。
// 流程：idle → enrolling（已取秘密待验码）→ enabled（验码通过，展示一次性备份码）；
// 备份码明文只存在于 shownBackupCodes 且永不二次拉取——关闭即丢弃。

export type MfaFlowStep = 'idle' | 'enrolling' | 'codes_shown'

export interface MfaFlowState {
  step: MfaFlowStep
  secretBase32: string
  otpauthUrl: string
  shownBackupCodes: string[]
}

export function initialMfaFlow(): MfaFlowState {
  return { step: 'idle', secretBase32: '', otpauthUrl: '', shownBackupCodes: [] }
}

// beginEnroll 进入待验码步骤（秘密材料仅此步骤展示）。
export function beginEnroll(state: MfaFlowState, secretBase32: string, otpauthUrl: string): MfaFlowState {
  return { step: 'enrolling', secretBase32, otpauthUrl, shownBackupCodes: [] }
}

// completeEnroll 验码通过——进入备份码展示步骤并丢弃秘密材料（不再需要）。
export function completeEnroll(state: MfaFlowState, backupCodes: string[]): MfaFlowState {
  return { step: 'codes_shown', secretBase32: '', otpauthUrl: '', shownBackupCodes: [...backupCodes] }
}

// cancelEnroll 放弃 enrollment——秘密材料一并丢弃（服务端 pending 行可被下次 enroll 覆盖）。
export function cancelEnroll(): MfaFlowState {
  return initialMfaFlow()
}

// formatBackupCodesForCopy 备份码导出文本（一行一码，含一次性警示头）。
export function formatBackupCodesForCopy(codes: string[]): string {
  const header = '# AIOPS MFA 备份码（每个仅可使用一次，请离线妥善保存）'
  return [header, ...codes].join('\n')
}
