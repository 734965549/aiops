// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { headersToText, parseHeadersText } from './providerHeaders'

describe('headersToText', () => {
  it('renders empty or missing headers as blank text', () => {
    expect(headersToText(undefined)).toBe('')
    expect(headersToText({})).toBe('')
  })

  it('round-trips non-empty headers', () => {
    const text = headersToText({ 'X-Team': 'ops', 'X-Env': 'prod' })
    const parsed = parseHeadersText(text)
    expect(parsed).toEqual({ ok: true, headers: { 'X-Team': 'ops', 'X-Env': 'prod' } })
  })
})

describe('parseHeadersText', () => {
  it('treats blank input as explicit empty object', () => {
    // 全量 upsert 语义：留空 = 用户明确清除自定义头（契约 §upsert）。
    expect(parseHeadersText('')).toEqual({ ok: true, headers: {} })
    expect(parseHeadersText('   ')).toEqual({ ok: true, headers: {} })
  })

  it('accepts flat string-valued objects', () => {
    const res = parseHeadersText('{"X-Team":"ops"}')
    expect(res.ok).toBe(true)
    expect(res.headers).toEqual({ 'X-Team': 'ops' })
  })

  it('rejects invalid JSON', () => {
    const res = parseHeadersText('{not json')
    expect(res.ok).toBe(false)
    expect(res.error).toContain('JSON')
  })

  it('rejects arrays and scalars', () => {
    expect(parseHeadersText('["a"]').ok).toBe(false)
    expect(parseHeadersText('"str"').ok).toBe(false)
    expect(parseHeadersText('42').ok).toBe(false)
  })

  it('rejects non-string values and empty keys', () => {
    const nested = parseHeadersText('{"X-A":{"nested":1}}')
    expect(nested.ok).toBe(false)
    expect(nested.error).toContain('字符串')
    const numeric = parseHeadersText('{"X-A":1}')
    expect(numeric.ok).toBe(false)
    const emptyKey = parseHeadersText('{"":"v"}')
    expect(emptyKey.ok).toBe(false)
  })
})
