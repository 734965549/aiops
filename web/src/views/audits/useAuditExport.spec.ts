// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AUDIT_EXPORT_CAP, useAuditExport } from './useAuditExport'
import type { OperationAudit } from '@/api/audit'

const fetchAuditsMock = vi.fn()

vi.mock('@/api/audit', () => ({
  fetchAudits: (...args: unknown[]) => fetchAuditsMock(...args)
}))

vi.mock('@arco-design/web-vue/es/message', () => ({
  default: { success: vi.fn(), warning: vi.fn(), error: vi.fn() }
}))

function item(id: number): OperationAudit {
  return {
    id: String(id),
    created_at: 1780000000,
    resource_type: 'alert',
    resource_id: 'a-1',
    action: 'acknowledge',
    user_id: 'u-1',
    payload: {}
  }
}

function page(items: OperationAudit[], total: number) {
  return Promise.resolve({ items, total, page: 1, page_size: 100 })
}

beforeEach(() => {
  fetchAuditsMock.mockReset()
  // jsdom 无 createObjectURL 实现；导出链路只需不抛错。
  URL.createObjectURL = vi.fn(() => 'blob:mock')
  URL.revokeObjectURL = vi.fn()
})

describe('useAuditExport 分页拉取（W4b）', () => {
  it('paginates until a short page is returned', async () => {
    // 后端 page_size 硬上限 100——须逐页拉取而非单次请求 1000。
    fetchAuditsMock
      .mockImplementationOnce(() => page(Array.from({ length: 100 }, (_, i) => item(i)), 150))
      .mockImplementationOnce(() => page(Array.from({ length: 50 }, (_, i) => item(100 + i)), 150))
    const { exportCSV } = useAuditExport()
    await exportCSV({})
    expect(fetchAuditsMock).toHaveBeenCalledTimes(2)
    expect(fetchAuditsMock.mock.calls[0][0]).toMatchObject({ page: 1, page_size: 100 })
    expect(fetchAuditsMock.mock.calls[1][0]).toMatchObject({ page: 2, page_size: 100 })
  })

  it('stops when accumulated items reach total', async () => {
    fetchAuditsMock.mockImplementation(() => page(Array.from({ length: 100 }, (_, i) => item(i)), 100))
    const { exportCSV } = useAuditExport()
    await exportCSV({})
    expect(fetchAuditsMock).toHaveBeenCalledTimes(1)
  })

  it('caps at AUDIT_EXPORT_CAP pages', async () => {
    // total 远超上限时最多拉取 CAP/100 页。
    fetchAuditsMock.mockImplementation(() => page(Array.from({ length: 100 }, (_, i) => item(i)), 99999))
    const { exportCSV } = useAuditExport()
    await exportCSV({})
    expect(fetchAuditsMock).toHaveBeenCalledTimes(AUDIT_EXPORT_CAP / 100)
  })

  it('does not create download when result is empty', async () => {
    fetchAuditsMock.mockImplementation(() => page([], 0))
    const { exportCSV } = useAuditExport()
    await exportCSV({})
    expect(URL.createObjectURL).not.toHaveBeenCalled()
  })
})
