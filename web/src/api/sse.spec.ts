import { describe, expect, it } from 'vitest'
import { SSEParser, consumeSSE, isAbortError, type SSEFrame } from './sse'

describe('SSEParser', () => {
  it('跨分片拼接 JSON 后产出完整帧', () => {
    const parser = new SSEParser()
    expect(parser.push('data: {"type":"stage"')).toEqual([])
    const frames = parser.push(',"stage":"thinking"}\n\n')
    expect(frames).toEqual([{ event: '', data: '{"type":"stage","stage":"thinking"}' }])
  })

  it('一次推入多帧，兼容 CRLF 与注释行', () => {
    const parser = new SSEParser()
    const frames = parser.push(': keep-alive\r\ndata: {"a":1}\r\n\r\ndata: {"b":2}\r\n\r\n')
    expect(frames.map((frame) => frame.data)).toEqual(['{"a":1}', '{"b":2}'])
  })

  it('合并多行 data 并保留 event 字段', () => {
    const parser = new SSEParser()
    const frames = parser.push('event: message\ndata: line1\ndata: line2\n\n')
    expect(frames).toEqual([{ event: 'message', data: 'line1\nline2' }])
  })

  it('flush 兜底解析缺少结尾空行的最后一帧', () => {
    const parser = new SSEParser()
    expect(parser.push('data: tail')).toEqual([])
    expect(parser.flush()).toEqual([{ event: '', data: 'tail' }])
    expect(parser.flush()).toEqual([])
  })

  it('忽略无 data 的帧', () => {
    const parser = new SSEParser()
    expect(parser.push('event: ping\n\n')).toEqual([])
  })
})

describe('isAbortError', () => {
  it('识别主动取消错误', () => {
    expect(isAbortError({ name: 'AbortError' })).toBe(true)
    expect(isAbortError({ name: 'CanceledError' })).toBe(true)
  })

  it('普通错误与空值不算取消', () => {
    expect(isAbortError(new Error('boom'))).toBe(false)
    expect(isAbortError(null)).toBe(false)
    expect(isAbortError('aborted')).toBe(false)
  })
})
function streamResponse(chunks: string[], close = true): Response {
  const encoder = new TextEncoder()
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(encoder.encode(chunk))
      if (close) controller.close()
    }
  })
  return new Response(stream)
}

describe('consumeSSE', () => {
  it('端到端按序产出全部帧（含跨分片与 CRLF）', async () => {
    const frames: SSEFrame[] = []
    const response = streamResponse(['event: message\r\ndata: {"a"', ':1}\r\n\r\ndata: second\n\n'])
    await consumeSSE(response, (frame) => frames.push(frame))
    expect(frames).toEqual([
      { event: 'message', data: '{"a":1}' },
      { event: '', data: 'second' }
    ])
  })

  it('流结束缺少结尾空行时 flush 兜底产出尾帧', async () => {
    const frames: SSEFrame[] = []
    await consumeSSE(streamResponse(['data: tail-no-newline']), (frame) => frames.push(frame))
    expect(frames).toEqual([{ event: '', data: 'tail-no-newline' }])
  })

  it('onFrame 抛错会中断读取并向上传播', async () => {
    const frames: SSEFrame[] = []
    const boom = new Error('handler boom')
    await expect(
      consumeSSE(streamResponse(['data: first\n\ndata: second\n\n']), (frame) => {
        frames.push(frame)
        throw boom
      })
    ).rejects.toBe(boom)
    expect(frames).toEqual([{ event: '', data: 'first' }])
  })

  it('响应无 body 时抛出明确错误', async () => {
    await expect(consumeSSE(new Response(null), () => undefined)).rejects.toThrow(
      'SSE response has no body'
    )
  })

  it('已中止的 signal 使读取以 AbortError 拒绝', async () => {
    const controller = new AbortController()
    controller.abort()
    const err = await consumeSSE(streamResponse([], false), () => undefined, controller.signal).catch(
      (e: unknown) => e
    )
    expect(isAbortError(err)).toBe(true)
  })
})
