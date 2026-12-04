// 诊断根因状态的展示语义；AI 助手 AnswerCard 与告警 AI 分析弹窗共用。
// 单一实现，避免共享组件反向依赖具体视图模块。

export function rootCauseStatusLabel(status: string): string {
  const labels: Record<string, string> = {
    undetermined: '原因未定',
    suspected: '疑似根因（未人工确认）',
    confirmed: '分类已确认',
  }
  return labels[status] || status
}

export function rootCauseStatusColor(status: string): string {
  if (status === 'confirmed') return 'green'
  if (status === 'suspected') return 'orange'
  return 'gray'
}
