// 发送失败的错误分类（纯函数，可测）：从各色错误来源提炼用户可读文案
// 与恢复语义。返回 isProcessingConflict=true 表示 409 暂时态冲突——
// 调用方应把消息重排队首而不是丢弃（契约 §10 前端段）。
import { getApiError, isApiHttpError } from '@/api/request'
import { isAbortError } from '@/api/sse'

export interface SendErrorClassification {
  message: string
  /** true = 用户主动停止（不发错误提示）。 */
  userAborted: boolean
  /** true = 409 处理中冲突（暂时态，消息应重排队首）。 */
  isProcessingConflict: boolean
}

export function classifySendError(err: unknown): SendErrorClassification {
  if (isAbortError(err)) {
    return { message: '', userAborted: true, isProcessingConflict: false }
  }
  const apiError = getApiError(err) ?? (isApiHttpError(err) ? err : null)
  let message = 'AI 回答失败，请稍后重试'
  let isProcessingConflict = false
  if (apiError?.status === 200 && apiError.message) {
    // SSE error 事件：后端在流中主动推送的失败原因（业务错误文案），直接展示。
    message = apiError.message
  } else if (apiError?.code === 'ABORTED') {
    // 流在 answer 事件前中断（非用户主动停止）：说明是连接或服务端中断。
    message = apiError.message || 'AI 对话已中断，未收到回答'
  } else if (apiError?.code === 'FAILED_PRECONDITION') {
    // 409 有两种业务语义：会话被归档（永久态），或幂等键对应的上一次请求仍在处理/已中断（暂时态）。
    const detail = apiError.message || ''
    if (!detail.includes('archived')) {
      isProcessingConflict = true
    }
    message = detail.includes('archived')
      ? '会话已归档，请先恢复归档或新建会话再继续提问'
      : '上一次相同提问仍在处理或已中断；请刷新会话查看结果后再决定是否重新提问'
  } else if (apiError?.status === 403) {
    // 流式接口不经过 axios 拦截器，这里补齐权限提示。
    message = '当前账号缺少 AI 对话权限，请联系管理员'
  } else if (apiError?.status === 503) {
    message = 'AI 对话服务暂不可用，请检查后端配置与模型 Provider'
  }
  return { message, userAborted: false, isProcessingConflict }
}
