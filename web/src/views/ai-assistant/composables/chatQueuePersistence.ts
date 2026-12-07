// AI 对话排队消息持久化（波次 2）：刷新页面不丢失尚未发送的排队提问。
//
// 安全语义（对齐 useChat 原"不写 localStorage"设计意图的折中）：
// - 只写 sessionStorage（标签页级，关闭即焚），不写跨会话持久的 localStorage；
// - 只持久化"未发送的排队消息"——已发送内容服务端会话本身已有，无新增暴露面；
// - 队列条目携带幂等键 client_message_id，恢复后重发命中服务端幂等重放，
//   不会重复落消息（契约 §10 幂等语义）。
// - 多标签页各自独立 sessionStorage，互不影响。
import type { QueuedChatMessage } from './chatSessionState'

const STORAGE_KEY = 'aiops.chat.queue.v1'

function storageAvailable(): boolean {
  try {
    return typeof sessionStorage !== 'undefined'
  } catch {
    return false
  }
}

function isValidItem(raw: unknown): raw is QueuedChatMessage {
  if (!raw || typeof raw !== 'object') return false
  const item = raw as Record<string, unknown>
  return (
    typeof item.queue_id === 'string' && item.queue_id.length > 0 &&
    typeof item.session_id === 'string' && item.session_id.length > 0 &&
    typeof item.content === 'string' &&
    typeof item.client_message_id === 'string' && item.client_message_id.length > 0 &&
    Array.isArray(item.images)
  )
}

/** 读取持久化队列；版本/形状不符的条目静默丢弃（坏数据不应阻断对话页）。 */
export function loadPersistedQueue(): QueuedChatMessage[] {
  if (!storageAvailable()) return []
  try {
    const raw = sessionStorage.getItem(STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed.filter(isValidItem)
  } catch {
    return []
  }
}

/** 持久化队列；空队列清除键。图片 base64 体积大，超配额时降级为去图重试，
 *  仍失败则放弃——丢失排队草稿不应影响对话主链路。 */
export function persistQueue(items: QueuedChatMessage[]): void {
  if (!storageAvailable()) return
  try {
    if (items.length === 0) {
      sessionStorage.removeItem(STORAGE_KEY)
      return
    }
    sessionStorage.setItem(STORAGE_KEY, JSON.stringify(items))
  } catch {
    try {
      const stripped = items.map((item) => ({ ...item, images: [] }))
      sessionStorage.setItem(STORAGE_KEY, JSON.stringify(stripped))
    } catch {
      /* 配额仍不足：放弃持久化，不阻断交互。 */
    }
  }
}

/** 按会话分组恢复队列，保持组内原始顺序。 */
export function groupQueueBySession(items: QueuedChatMessage[]): Map<string, QueuedChatMessage[]> {
  const grouped = new Map<string, QueuedChatMessage[]>()
  for (const item of items) {
    const list = grouped.get(item.session_id) ?? []
    list.push(item)
    grouped.set(item.session_id, list)
  }
  return grouped
}
