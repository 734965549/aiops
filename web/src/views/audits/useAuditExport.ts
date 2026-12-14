// 审计 CSV 导出用例（批次 F6a 重写）：服务端流式全量导出替代浏览器端分页拉取。
// W4b 旧实现（page_size=100 循环翻页、1000 条硬顶、前端拼 CSV）已退役——
// 行序/掩码/编码由服务端统一保证，前端只负责触发下载。
import { ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import { downloadAuditExport, type AuditListQuery } from '@/api/audit'

type ExportFilter = Pick<AuditListQuery, 'resource_type' | 'resource_id' | 'user_id' | 'action' | 'trace_id'>

// buildExportParams 只透传非空筛选条件（纯函数，测试钉住参数形态）。
export function buildExportParams(filter: ExportFilter): ExportFilter {
  const out: ExportFilter = {}
  for (const key of ['resource_type', 'resource_id', 'user_id', 'action', 'trace_id'] as const) {
    const value = filter[key]?.trim()
    if (value) out[key] = value
  }
  return out
}

export function useAuditExport() {
  const exporting = ref(false)

  async function exportCSV(filter: ExportFilter) {
    exporting.value = true
    try {
      const { blob, filename } = await downloadAuditExport(buildExportParams(filter))
      if (!blob.size) {
        Message.warning('当前无数据可导出')
        return
      }
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = filename
      document.body.appendChild(link)
      link.click()
      document.body.removeChild(link)
      URL.revokeObjectURL(url)
      Message.success('导出完成——文件末行含行数标记，缺失即为中断的部分导出')
    } catch (e) {
      Message.error('导出审计记录失败: ' + (e as Error).message)
    } finally {
      exporting.value = false
    }
  }

  return { exporting, exportCSV }
}
