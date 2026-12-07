// Provider 自定义请求头编辑辅助：JSON 文本 <-> Record<string, string> 双向转换与校验。
// headers 非敏感字段（ops/ai-contract.md：JSONB 原样保存并列表返回），
// 但值必须是字符串——后端 schema 为 map[string]string，嵌套/非字符串一律拒绝。

/** headers 对象 -> 表单文本；空对象/缺省返回空串（留空即无自定义头）。 */
export function headersToText(headers?: Record<string, string>): string {
  if (!headers || Object.keys(headers).length === 0) return ''
  return JSON.stringify(headers, null, 2)
}

export interface HeadersParseResult {
  ok: boolean
  headers?: Record<string, string>
  error?: string
}

/** 表单文本 -> headers 对象。空串视为空对象（明确清除）。 */
export function parseHeadersText(input: string): HeadersParseResult {
  const text = (input || '').trim()
  if (!text) {
    return { ok: true, headers: {} }
  }
  let parsed: unknown
  try {
    parsed = JSON.parse(text)
  } catch {
    return { ok: false, error: 'headers 必须是合法 JSON' }
  }
  if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
    return { ok: false, error: 'headers 必须是 JSON object，例如 {"X-Team":"ops"}' }
  }
  const out: Record<string, string> = {}
  for (const [key, value] of Object.entries(parsed as Record<string, unknown>)) {
    const name = key.trim()
    if (!name) {
      return { ok: false, error: 'headers 存在空键名' }
    }
    if (typeof value !== 'string') {
      return { ok: false, error: `headers.${name} 的值必须是字符串` }
    }
    out[name] = value
  }
  return { ok: true, headers: out }
}
