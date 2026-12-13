import { describe, expect, it } from 'vitest'
import { normalizeEntityRows, rowsFromDocument, KNOWLEDGE_ENTITY_TYPES } from './entityEditor'

describe('knowledge entityEditor', () => {
  it('normalizeEntityRows trims ids and drops empty rows', () => {
    const rows = [
      { type: 'alert', id: '  alert-1  ' },
      { type: 'service', id: '' },
      { type: 'incident', id: '   ' },
      { type: 'ticket', id: 't-9' }
    ]
    expect(normalizeEntityRows(rows)).toEqual([
      { type: 'alert', id: 'alert-1' },
      { type: 'ticket', id: 't-9' }
    ])
  })

  it('normalizeEntityRows handles undefined input', () => {
    expect(normalizeEntityRows(undefined as unknown as never[])).toEqual([])
  })

  it('rowsFromDocument defends null entities', () => {
    expect(rowsFromDocument(null)).toEqual([])
    expect(rowsFromDocument(undefined)).toEqual([])
    expect(rowsFromDocument([{ type: 'alert', id: 'a1' }])).toEqual([{ type: 'alert', id: 'a1' }])
  })

  it('entity types closed set matches contract', () => {
    expect(KNOWLEDGE_ENTITY_TYPES).toEqual(['alert', 'service', 'application', 'incident', 'ticket'])
  })
})
