// @vitest-environment jsdom
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  createChatSession,
  getChatSession,
  listChatModels,
  listChatSessions,
  streamChatMessage,
  type ChatSession,
  type SendChatMessageResult
} from '@/api/ai'
import { useChat } from './useChat'

vi.mock('@/api/ai', () => ({
  archiveChatSession: vi.fn(),
  createChatSession: vi.fn(),
  deleteChatSession: vi.fn(),
  getChatSession: vi.fn(),
  listChatModels: vi.fn(),
  listChatSessions: vi.fn(),
  sendChatFeedback: vi.fn(),
  streamChatMessage: vi.fn(),
  unarchiveChatSession: vi.fn()
}))
vi.mock('@/api/execution', () => ({ createExecutionTask: vi.fn() }))
vi.mock('@/api/request', () => ({
  getApiError: vi.fn(() => null),
  isApiHttpError: vi.fn(() => false)
}))
vi.mock('@/api/sse', () => ({ isAbortError: vi.fn(() => false) }))
vi.mock('vue-router', () => ({
  useRouter: vi.fn(() => ({ push: vi.fn() }))
}))
vi.mock('@arco-design/web-vue/es/message', () => ({
  default: {
    success: vi.fn(),
    warning: vi.fn(),
    info: vi.fn()
  }
}))

interface PendingStream {
  sessionId: string
  content: string
  resolve: (result: SendChatMessageResult) => void
}

let controller!: ReturnType<typeof useChat>
let serverSessions: ChatSession[] = []
let pendingStreams: PendingStream[] = []
let createdCount = 0

function makeSession(sessionId: string, title = sessionId): ChatSession {
  return {
    session_id: sessionId,
    title,
    status: 'active',
    context: {},
    created_at: '2026-11-23T10:00:00Z',
    updated_at: '2026-11-23T10:00:00Z'
  }
}

function makeResult(sessionId: string, summary: string): SendChatMessageResult {
  return {
    session_id: sessionId,
    message_id: `msg-${summary}`,
    status: 'ok',
    answer: {
      summary,
      evidence: [],
      impact: [],
      recommendations: [],
      risk_level: 'info',
      require_confirm: false,
      actions: [],
      rollback: '无变更动作',
      uncertainties: [],
      insufficient_context: false
    },
    tool_calls: [],
    references: [],
    context: {},
    created_at: '2026-11-23T10:00:00Z'
  }
}

function mountHost() {
  const Host = defineComponent({
    setup() {
      controller = useChat()
      return () => h('div')
    }
  })
  return mount(Host)
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  createdCount = 0
  pendingStreams = []
  serverSessions = [makeSession('session-1', '会话一'), makeSession('session-2', '会话二')]
  vi.mocked(listChatModels).mockResolvedValue([])
  vi.mocked(listChatSessions).mockImplementation(async () => [...serverSessions])
  vi.mocked(getChatSession).mockImplementation(async (sessionId) => ({
    session: serverSessions.find((session) => session.session_id === sessionId) ?? makeSession(sessionId),
    messages: [],
    has_more_messages: false
  }))
  vi.mocked(createChatSession).mockImplementation(async () => {
    const session = makeSession(`new-session-${++createdCount}`, '新会话')
    serverSessions = [session, ...serverSessions]
    return session
  })
  vi.mocked(streamChatMessage).mockImplementation((sessionId, input) => {
    return new Promise<SendChatMessageResult>((resolve) => {
      pendingStreams.push({ sessionId, content: input.content, resolve })
    })
  })
})

describe('useChat per-session concurrency', () => {
  it('runs different sessions concurrently and keeps same-session messages queued', async () => {
    const wrapper = mountHost()
    await flushPromises()
    await controller.loadSessions()
    await flushPromises()
    expect(controller.activeSessionId.value).toBe('session-1')

    const firstSend = controller.send('first question')
    await flushPromises()
    expect(pendingStreams).toHaveLength(1)
    expect(pendingStreams[0].sessionId).toBe('session-1')
    expect(controller.sending.value).toBe(true)

    // 生成中仍可新建并切换到另一个会话。
    const created = await controller.startNewSession()
    expect(created?.session_id).toBe('new-session-1')
    expect(controller.activeSessionId.value).toBe('new-session-1')

    const secondSend = controller.send('second question')
    await flushPromises()
    expect(pendingStreams).toHaveLength(2)
    expect(pendingStreams[1].sessionId).toBe('new-session-1')
    expect(controller.sendingSessionIds.value).toEqual(
      expect.arrayContaining(['session-1', 'new-session-1'])
    )

    // 同一会话继续提问进入队列，不并发。
    await controller.send('third question')
    expect(controller.queuedMessages.value).toHaveLength(1)
    expect(controller.queuedMessages.value[0].content).toBe('third question')

    // 后台会话完成，不应影响当前会话的生成状态。
    pendingStreams[0].resolve(makeResult('session-1', 'first answer'))
    await firstSend
    await flushPromises()
    expect(controller.activeSessionId.value).toBe('new-session-1')
    expect(controller.sending.value).toBe(true)

    // 切回后台会话可直接看到已完成回答。
    await controller.selectSession('session-1')
    expect(controller.messages.value.some((message) => message.answer?.summary === 'first answer')).toBe(true)
    expect(controller.sending.value).toBe(false)

    // 切回仍在生成的会话：完成后自动发送队列中的第三条。
    await controller.selectSession('new-session-1')
    expect(controller.sending.value).toBe(true)
    pendingStreams[1].resolve(makeResult('new-session-1', 'second answer'))
    await secondSend
    await flushPromises()
    expect(pendingStreams).toHaveLength(3)
    expect(pendingStreams[2].content).toBe('third question')
    pendingStreams[2].resolve(makeResult('new-session-1', 'third answer'))
    await flushPromises()
    expect(controller.queuedMessages.value).toHaveLength(0)
    expect(controller.messages.value.some((message) => message.answer?.summary === 'third answer')).toBe(true)

    wrapper.unmount()
  })
})
describe('useChat refreshActiveSession', () => {
  it('reloads the active session detail and updates messages', async () => {
    const wrapper = mountHost()
    await flushPromises()
    await controller.loadSessions()
    await flushPromises()
    expect(controller.activeSessionId.value).toBe('session-1')

    // 服务端出现新消息（例如另一标签页写入）。
    vi.mocked(getChatSession).mockImplementation(async (sessionId) => ({
      session: serverSessions.find((session) => session.session_id === sessionId) ?? makeSession(sessionId),
      messages: [
        {
          message_id: 'msg-new',
          session_id: sessionId,
          role: 'user',
          content: 'new question',
          tool_calls: [],
          references: [],
          created_at: '2026-11-23T10:01:00Z'
        }
      ],
      has_more_messages: false
    }))
    vi.mocked(getChatSession).mockClear()

    await controller.refreshActiveSession()

    expect(getChatSession).toHaveBeenCalledWith('session-1')
    expect(controller.messages.value.some((message) => message.message_id === 'msg-new')).toBe(true)
    expect(controller.loadingMessages.value).toBe(false)

    wrapper.unmount()
  })

  it('skips refresh while the active session is generating', async () => {
    const wrapper = mountHost()
    await flushPromises()
    await controller.loadSessions()
    await flushPromises()

    controller.send('question')
    await flushPromises()
    expect(controller.sending.value).toBe(true)
    vi.mocked(getChatSession).mockClear()

    await controller.refreshActiveSession()

    expect(getChatSession).not.toHaveBeenCalled()

    // 收尾：完成生成，避免悬挂的流。
    pendingStreams[0].resolve(makeResult('session-1', 'answer'))
    await flushPromises()
    wrapper.unmount()
  })

  it('is a no-op when no session is active', async () => {
    const wrapper = mountHost()
    await flushPromises()
    vi.mocked(getChatSession).mockClear()

    await controller.refreshActiveSession()

    expect(getChatSession).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})

describe('useChat image attachment path', () => {
  const PNG_DATA_URL = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='

  it('passes images through to the stream payload and optimistic user echo', async () => {
    const wrapper = mountHost()
    await flushPromises()
    await controller.loadSessions()
    await flushPromises()

    const sending = controller.send('看图分析', undefined, [PNG_DATA_URL])
    await flushPromises()

    expect(streamChatMessage).toHaveBeenCalledTimes(1)
    const input = vi.mocked(streamChatMessage).mock.calls[0][1] as { images?: string[]; content: string }
    expect(input.images).toEqual([PNG_DATA_URL])
    expect(input.content).toBe('看图分析')

    const userEcho = controller.messages.value.find((message) => message.role === 'user')
    expect(userEcho?.images).toEqual([PNG_DATA_URL])

    pendingStreams[0].resolve(makeResult('session-1', 'image answer'))
    await sending
    await flushPromises()
    wrapper.unmount()
  })

  it('uses the image-only prompt when content is empty but images exist', async () => {
    const wrapper = mountHost()
    await flushPromises()
    await controller.loadSessions()
    await flushPromises()

    const sending = controller.send('   ', undefined, [PNG_DATA_URL])
    await flushPromises()

    expect(streamChatMessage).toHaveBeenCalledTimes(1)
    const input = vi.mocked(streamChatMessage).mock.calls[0][1] as { images?: string[]; content: string }
    expect(input.content).toBe('请分析这张图片。')
    expect(input.images).toEqual([PNG_DATA_URL])

    pendingStreams[0].resolve(makeResult('session-1', 'image answer'))
    await sending
    await flushPromises()
    wrapper.unmount()
  })

  it('omits the images field entirely when no image is attached', async () => {
    const wrapper = mountHost()
    await flushPromises()
    await controller.loadSessions()
    await flushPromises()

    const sending = controller.send('纯文本提问')
    await flushPromises()

    const input = vi.mocked(streamChatMessage).mock.calls[0][1] as { images?: string[] }
    expect(input.images).toBeUndefined()
    const userEcho = controller.messages.value.find((message) => message.role === 'user')
    expect(userEcho?.images).toBeUndefined()

    pendingStreams[0].resolve(makeResult('session-1', 'plain answer'))
    await sending
    await flushPromises()
    wrapper.unmount()
  })

  it('does not send when both content and images are empty', async () => {
    const wrapper = mountHost()
    await flushPromises()
    await controller.loadSessions()
    await flushPromises()

    await controller.send('   ')
    await flushPromises()

    expect(streamChatMessage).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('keeps images on queued messages so serial resend preserves them', async () => {
    const wrapper = mountHost()
    await flushPromises()
    await controller.loadSessions()
    await flushPromises()

    const firstSend = controller.send('first question')
    await flushPromises()
    expect(controller.sending.value).toBe(true)

    // 生成中第二条带图提问进入队列。
    await controller.send('queued with image', undefined, [PNG_DATA_URL])
    expect(controller.queuedMessages.value).toHaveLength(1)
    expect(controller.queuedMessages.value[0].images).toEqual([PNG_DATA_URL])

    // 第一条完成后自动发送队列消息：图片必须随重发放行。
    pendingStreams[0].resolve(makeResult('session-1', 'first answer'))
    await firstSend
    await flushPromises()
    expect(streamChatMessage).toHaveBeenCalledTimes(2)
    const secondInput = vi.mocked(streamChatMessage).mock.calls[1][1] as { images?: string[]; content: string }
    expect(secondInput.content).toBe('queued with image')
    expect(secondInput.images).toEqual([PNG_DATA_URL])

    pendingStreams[1].resolve(makeResult('session-1', 'second answer'))
    await flushPromises()
    wrapper.unmount()
  })
})
