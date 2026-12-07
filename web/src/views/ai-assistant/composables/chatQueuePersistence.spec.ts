// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from 'vitest'
import { groupQueueBySession, loadPersistedQueue, persistQueue } from './chatQueuePersistence'
import type { QueuedChatMessage } from './chatSessionState'

function item(partial: Partial<QueuedChatMessage> = {}): QueuedChatMessage {
  return {
    queue_id: 'q-1',
    session_id: 's-1',
    content: 'hello',
    images: [],
    context: {},
    client_message_id: 'cm-1',
    ...partial
  }
}

beforeEach(() => {
  sessionStorage.clear()
})

describe('persistQueue / loadPersistedQueue roundtrip', () => {
  it('round-trips queued items', () => {
    const items = [item(), item({ queue_id: 'q-2', session_id: 's-2', client_message_id: 'cm-2' })]
    persistQueue(items)
    expect(loadPersistedQueue()).toEqual(items)
  })

  it('clears the key when queue becomes empty', () => {
    persistQueue([item()])
    persistQueue([])
    expect(loadPersistedQueue()).toEqual([])
    expect(sessionStorage.getItem('aiops.chat.queue.v1')).toBeNull()
  })
})

describe('loadPersistedQueue validation', () => {
  it('drops malformed entries but keeps valid ones', () => {
    sessionStorage.setItem(
      'aiops.chat.queue.v1',
      JSON.stringify([
        item(),
        { queue_id: 'q-bad' },
        null,
        item({ queue_id: 'q-2', client_message_id: 'cm-2' })
      ])
    )
    const loaded = loadPersistedQueue()
    expect(loaded).toHaveLength(2)
    expect(loaded.map((i) => i.queue_id)).toEqual(['q-1', 'q-2'])
  })

  it('returns empty for non-array or broken json', () => {
    sessionStorage.setItem('aiops.chat.queue.v1', '{broken')
    expect(loadPersistedQueue()).toEqual([])
    sessionStorage.setItem('aiops.chat.queue.v1', '{"a":1}')
    expect(loadPersistedQueue()).toEqual([])
  })
})

describe('groupQueueBySession', () => {
  it('groups items preserving per-session order', () => {
    const items = [
      item({ queue_id: 'q1', session_id: 's-1' }),
      item({ queue_id: 'q2', session_id: 's-2' }),
      item({ queue_id: 'q3', session_id: 's-1' })
    ]
    const grouped = groupQueueBySession(items)
    expect(grouped.get('s-1')?.map((i) => i.queue_id)).toEqual(['q1', 'q3'])
    expect(grouped.get('s-2')?.map((i) => i.queue_id)).toEqual(['q2'])
  })
})
