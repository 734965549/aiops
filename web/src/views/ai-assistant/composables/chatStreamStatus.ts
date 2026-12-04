import type {
  ChatAnswer,
  ChatMessage,
  ChatResultStatus,
  ChatStreamEvent
} from '@/api/ai'
import type { ChatStage, ChatUIStatus, SessionChatState } from './chatSessionState'

/** 服务端 SSE 阶段到前端阶段的映射。 */
export function mapServerStage(serverStage: string): ChatStage {
  if (serverStage === 'answering') return 'generating'
  // gathering（取数/权限校验）与 thinking（模型调用）都归入「思考中」。
  return 'thinking'
}

/** 把 SSE 事件应用到会话本地状态（阶段、工具观测、思考增量、字符计数）。 */
export function applyStreamEvent(state: SessionChatState, event: ChatStreamEvent) {
  if (event.type === 'stage') {
    state.stage = mapServerStage(event.stage)
  } else if (event.type === 'tool') {
    // 工具观测到达即说明正在取数，先于模型阶段给出提示；新一轮模型输出重新计数。
    state.stage = 'querying_tools'
    state.deltaChars = 0
    if (event.tool) state.liveTools = [...state.liveTools, event.tool]
  } else if (event.type === 'delta') {
    if (event.phase === 'thinking' && event.text) {
      // 思考增量实时展示在过程面板中（仅流中可见，不落库）。
      state.liveThinking += event.text
    } else if (event.phase === 'answer' && event.text) {
      state.deltaChars += Array.from(event.text).length
    }
  }
  // 未知事件类型（例如未来新增的通知）直接忽略，避免破坏现有流。
}

/** 由落库结果状态与回答推导 UI 状态。 */
export function deriveUIStatus(status: ChatResultStatus, answer?: ChatAnswer): ChatUIStatus {
  if (status === 'incomplete' || answer?.incomplete) return 'incomplete'
  if (status === 'degraded') {
    // 取数/上下文预算耗尽属于「已保留证据但未收敛」，按橙色未结论呈现，不当作模型失败。
    const reason = (answer?.degraded_reason || '').trim()
    if (
      reason === 'agent_loop_exhausted' ||
      reason === 'turn_budget_exceeded' ||
      reason === 'prompt_budget_exceeded'
    ) {
      return 'inconclusive'
    }
    return 'failed'
  }
  if (status === 'insufficient_context' || answer?.insufficient_context) return 'insufficient_context'
  const execution = answer?.actions?.find((action) => action.code === 'execution.propose')
  if (execution && !execution.allowed) return 'not_executable'
  if (answer?.require_confirm) return 'needs_confirm'
  return 'ok'
}

/** 按会话最近一条 assistant 消息推导界面状态（用于回读/切换会话）。 */
export function uiStatusFromMessages(messages: ChatMessage[]): ChatUIStatus {
  const lastAssistant = [...messages].reverse().find((message) => message.role === 'assistant')
  if (!lastAssistant?.answer) return 'idle'
  return deriveUIStatus(
    lastAssistant.answer.incomplete
      ? 'incomplete'
      : lastAssistant.answer.degraded
        ? 'degraded'
        : lastAssistant.answer.insufficient_context
          ? 'insufficient_context'
          : 'ok',
    lastAssistant.answer
  )
}
