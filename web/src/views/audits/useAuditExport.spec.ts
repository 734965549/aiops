// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { buildExportParams, useAuditExport } from './useAuditExport'

const downloadMock = vi.fn()

vi.mock('@/api/audit', () => ({
  downloadAuditExport: (...args: unknown[]) => downloadMock(...args)
}))

vi.mock('@arco-design/web-vue/es/message', () => ({
  default: { success: vi.fn(), warning: vi.fn(), error: vi.fn() }
}))

describe('buildExportParams', () => {
  it('只透传非空筛选条件', () => {
    expect(
      buildExportParams({ resource_type: 'alert', resource_id: '', user_id: '  ', action: 'close', trace_id: undefined }),
    ).toEqual({ resource_type: 'alert', action: 'close' })
  })

  it('全空筛选返回空对象（全量导出）', () => {
    expect(buildExportParams({})).toEqual({})
  })

  it('空白字符裁剪', () => {
    expect(buildExportParams({ resource_type: ' alert ' })).toEqual({ resource_type: 'alert' })
  })
})

describe('useAuditExport（服务端导出）', () => {
  beforeEach(() => {
    downloadMock.mockReset()
  })

  it('调用服务端导出并触发 blob 下载', async () => {
    downloadMock.mockResolvedValue({ blob: new Blob(['x'], { type: 'text/csv' }), filename: 'audit-export-2026-12-14.csv' })
    const { exportCSV } = useAuditExport()
    await exportCSV({ resource_type: 'alert' })
    expect(downloadMock).toHaveBeenCalledWith({ resource_type: 'alert' })
  })

  it('空文件提示无数据且不触发下载', async () => {
    downloadMock.mockResolvedValue({ blob: new Blob([]), filename: 'x.csv' })
    const Message = (await import('@arco-design/web-vue/es/message')).default
    const { exportCSV } = useAuditExport()
    await exportCSV({})
    expect(Message.warning).toHaveBeenCalledWith('当前无数据可导出')
  })

  it('导出失败提示错误', async () => {
    downloadMock.mockRejectedValue(new Error('network down'))
    const Message = (await import('@arco-design/web-vue/es/message')).default
    const { exportCSV } = useAuditExport()
    await exportCSV({})
    expect(Message.error).toHaveBeenCalled()
  })
})
