import request, { http } from './request'

export interface PageResult<T> {
  items: T[]
  total: number
  page: number
  page_size: number
}

export interface OperationAudit {
  id: string
  user_id?: string
  resource_type: string
  resource_id: string
  action: string
  payload: Record<string, unknown>
  ip?: string
  user_agent?: string
  created_at: number
}

export interface AuditListQuery {
  page?: number
  page_size?: number
  resource_type?: string
  resource_id?: string
  user_id?: string
  action?: string
  trace_id?: string
}

export function fetchAudits(query: AuditListQuery = {}) {
  return http<PageResult<OperationAudit>>({
    url: '/api/audits',
    method: 'get',
    params: query
  })
}

// ===== 服务端全量导出（批次 F6a，ops/audit-contract.md §6.3）=====

export interface AuditExportResult {
  blob: Blob
  filename: string
}

// 从 Content-Disposition 提取文件名；缺失时回退到日期命名。
export function exportFilename(disposition: string | undefined): string {
  const fallback = `audit-export-${new Date().toISOString().slice(0, 10)}.csv`
  if (!disposition) return fallback
  const match = /filename="?([^";]+)"?/.exec(disposition)
  return match?.[1] || fallback
}

// 服务端流式导出：无行数硬顶、敏感键已掩码、行序与列表一致。
// timeout=0——全量导出是长连接下载，30s 默认超时对大数据集必然误杀（如实登记）。
export async function downloadAuditExport(filter: Omit<AuditListQuery, 'page' | 'page_size'>): Promise<AuditExportResult> {
  const resp = await request.request<Blob>({
    url: '/api/audits/export',
    method: 'get',
    params: filter,
    responseType: 'blob',
    timeout: 0,
  })
  return {
    blob: resp.data,
    filename: exportFilename(resp.headers['content-disposition'] as string | undefined),
  }
}
