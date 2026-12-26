import { describe, expect, it, vi } from 'vitest'

const { httpMock } = vi.hoisted(() => ({ httpMock: vi.fn(() => Promise.resolve({})) }))

vi.mock('./request', () => ({
  http: httpMock,
  ApiHttpError: class ApiHttpError extends Error {},
  isApiHttpError: () => false
}))
vi.mock('./csrf', () => ({ installCsrfProtection: vi.fn(), readCsrfToken: () => '' }))

import { analyzeAlert, CHAT_SYNC_TIMEOUT_MS } from './ai'

describe('analyzeAlert 步骤 9', () => {
  it('与 AI 助手同步请求共用超时上限并透传取消信号', async () => {
    const controller = new AbortController()
    await analyzeAlert({ alert_id: 'alert-1', include_metrics: true }, controller.signal)
    expect(CHAT_SYNC_TIMEOUT_MS).toBe(660_000)
    expect(httpMock).toHaveBeenCalledWith(
      expect.objectContaining({
        url: '/api/ai/analyze-alert',
        method: 'post',
        timeout: CHAT_SYNC_TIMEOUT_MS,
        signal: controller.signal
      })
    )
  })
})
