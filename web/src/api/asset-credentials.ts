import { http } from './request'
import type { PageResult } from './audit'

// ---- 数据库只读直连凭据（证据完备性 P2-2，批次 G4 前端） ----
// 口令只写不回显：响应只有 has_credential 元数据，更新时空 password 保留原口令。

export interface DBDirectCredential {
  credential_id: string
  integration_account_id: string
  region?: string
  instance_id: string
  resource_id?: string
  host: string
  port: number
  dbname: string
  username: string
  enabled: boolean
  last_verified_at?: number
  last_verify_status?: string
  last_collected_at?: number
  note?: string
  has_credential: boolean
}

export interface DBDirectCredentialInput {
  integration_account_id: string
  region?: string
  instance_id: string
  resource_id?: string
  host: string
  port: number
  dbname: string
  username: string
  password?: string
  enabled?: boolean
  note?: string
}

export interface DBDirectCredentialTestResult {
  credential_id: string
  status: string
  detail?: string
}

export function listDBDirectCredentials(query: { page?: number; page_size?: number; instance_id?: string; keyword?: string } = {}) {
  return http<PageResult<DBDirectCredential>>({ url: '/api/assets/db-direct-credentials', method: 'get', params: query })
}

export function upsertDBDirectCredential(input: DBDirectCredentialInput) {
  return http<DBDirectCredential>({ url: '/api/assets/db-direct-credentials', method: 'post', data: input })
}

export function deleteDBDirectCredential(credentialId: string) {
  return http<{ credential_id: string; deleted: boolean }>({ url: `/api/assets/db-direct-credentials/${credentialId}`, method: 'delete' })
}

export function testDBDirectCredential(credentialId: string) {
  return http<DBDirectCredentialTestResult>({ url: `/api/assets/db-direct-credentials/${credentialId}/test`, method: 'post' })
}
