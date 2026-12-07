// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'

const httpMock = vi.hoisted(() => vi.fn())
vi.mock('./request', () => ({ http: httpMock }))

import { confirmExecutionTask, rejectExecutionTask } from './execution'

describe('execution api confirm/reject payloads', () => {
  beforeEach(() => {
    httpMock.mockReset()
    httpMock.mockResolvedValue({})
  })

  it('confirm posts confirm=true with CONFIRM text', async () => {
    await confirmExecutionTask('task-1', 'CONFIRM')
    expect(httpMock).toHaveBeenCalledWith({
      url: '/api/executions/tasks/task-1/confirm',
      method: 'post',
      data: { confirm: true, confirm_text: 'CONFIRM' }
    })
  })

  it('reject posts confirm=false without confirm_text', async () => {
    // 钉住契约 §5.3：拒绝只携带 confirm=false，后端据此流转 cancelled 并写 reject 审计。
    await rejectExecutionTask('task-2')
    expect(httpMock).toHaveBeenCalledWith({
      url: '/api/executions/tasks/task-2/confirm',
      method: 'post',
      data: { confirm: false }
    })
  })

  it('escapes task id in url', async () => {
    await rejectExecutionTask('task/with space')
    expect(httpMock).toHaveBeenCalledWith(
      expect.objectContaining({ url: '/api/executions/tasks/task%2Fwith%20space/confirm' })
    )
  })
})
