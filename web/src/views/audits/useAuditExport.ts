// 审计 CSV 导出用例（W4b 抽取）：分页拉取、上限语义、BOM CSV 生成与下载触发。
import { ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import { fetchAudits, type OperationAudit, type AuditListQuery } from '@/api/audit'
import { csvCell, extractTraceID, formatTime, redactPayload } from './auditFormat'

/** 单次导出上限——超出时明示截断，引导缩小筛选。 */
export const AUDIT_EXPORT_CAP = 1000

type ExportFilter = Pick<AuditListQuery, 'resource_type' | 'resource_id' | 'user_id' | 'action' | 'trace_id'>

export function useAuditExport() {
  const exporting = ref(false)

  async function exportCSV(filter: ExportFilter) {
    exporting.value = true
    try {
      // 后端 page_size 硬上限 100——分页拉取直至耗尽或达导出上限；
      // 旧实现单次请求 1000 被静默截为 100 且用户无感知。
      const exportItems: OperationAudit[] = []
      let total = 0
      for (let page = 1; page * 100 - 100 < AUDIT_EXPORT_CAP; page += 1) {
        const res = await fetchAudits({ page, page_size: 100, ...filter })
        const batch = res.items ?? []
        total = res.total ?? 0
        exportItems.push(...batch)
        if (batch.length < 100 || exportItems.length >= total || exportItems.length >= AUDIT_EXPORT_CAP) {
          break
        }
      }
      if (!exportItems.length) {
        Message.warning('当前无数据可导出')
        return
      }
      if (total > exportItems.length) {
        Message.warning(`筛选共 ${total} 条，已导出前 ${exportItems.length} 条（单次导出上限 ${AUDIT_EXPORT_CAP}），请缩小筛选范围`)
      }

      const header = ['ID', '时间', '资源类型', '资源ID', '动作', '用户ID', 'TraceID', '客户端IP', 'UserAgent', '载荷Payload']
      const rows = exportItems.map((it: OperationAudit) => [
        it.id,
        formatTime(it.created_at),
        it.resource_type,
        it.resource_id,
        it.action,
        it.user_id || '',
        extractTraceID(it),
        it.ip || '',
        it.user_agent || '',
        JSON.stringify(redactPayload(it.payload || {}))
      ].map(csvCell).join(','))

      const csvContent = [header.map(csvCell).join(','), ...rows].join('\r\n')
      const blob = new Blob(['\uFEFF', csvContent], { type: 'text/csv;charset=utf-8;' })
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = `audit-export-${new Date().toISOString().slice(0, 10)}.csv`
      document.body.appendChild(link)
      link.click()
      document.body.removeChild(link)
      URL.revokeObjectURL(url)
      Message.success(`成功导出 ${exportItems.length} 条审计记录`)
    } catch (e) {
      Message.error('导出审计记录失败: ' + (e as Error).message)
    } finally {
      exporting.value = false
    }
  }

  return { exporting, exportCSV }
}
