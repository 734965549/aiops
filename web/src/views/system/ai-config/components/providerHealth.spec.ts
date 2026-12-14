import { describe, expect, it } from 'vitest'
import { filterProviders, formatProbeTime, probeHealthOf } from './providerHealth'
import type { AIProvider } from '@/api/ai'

function provider(partial: Partial<AIProvider>): AIProvider {
  return {
    id: 'p1', name: '测试', type: 'b', base_url: 'https://x', enabled: true,
    ...partial
  } as AIProvider
}

describe('probeHealthOf 健康状态语义（0106 持久化）', () => {
  it('type a/c renders not-supported rather than misleading never-probed', () => {
    expect(probeHealthOf(provider({ type: 'a' })).label).toBe('不支持探测')
    expect(probeHealthOf(provider({ type: 'c' })).label).toBe('不支持探测')
    expect(probeHealthOf(provider({ type: 'a' })).tip).toContain('语义化探针')
  })

  it('never-probed type b renders 未探测 distinct from failure', () => {
    const health = probeHealthOf(provider({ type: 'b', last_probe_at: 0 }))
    expect(health.label).toBe('未探测')
    expect(health.color).toBe('gray')
    // 未探测（未知）与失败（已知不可用）语义不得混淆。
    expect(health.label).not.toBe('失败')
  })

  it('successful probe renders green with latency', () => {
    const health = probeHealthOf(provider({ last_probe_at: 1734000000, last_probe_ok: true, last_probe_latency_ms: 120 }))
    expect(health.label).toBe('正常 120ms')
    expect(health.color).toBe('green')
    expect(health.tip).toContain('最近探测')
  })

  it('failed probe renders red with sanitized detail in tip', () => {
    const health = probeHealthOf(provider({ last_probe_at: 1734000000, last_probe_ok: false, last_probe_detail: 'provider unreachable' }))
    expect(health.label).toBe('失败')
    expect(health.color).toBe('red')
    expect(health.tip).toContain('provider unreachable')
  })

  it('failed probe without detail falls back to generic text', () => {
    const health = probeHealthOf(provider({ last_probe_at: 1734000000, last_probe_ok: false }))
    expect(health.tip).toContain('provider 不可用')
  })
})

describe('formatProbeTime', () => {
  it('renders empty string for zero/undefined', () => {
    expect(formatProbeTime(0)).toBe('')
    expect(formatProbeTime(undefined)).toBe('')
  })

  it('renders locale string for valid unix seconds', () => {
    expect(formatProbeTime(1734000000)).toBeTruthy()
    expect(formatProbeTime(1734000000)).not.toBe('')
  })
})

describe('filterProviders 客户端筛选（契约 §8.1）', () => {
  const providers: AIProvider[] = [
    provider({ id: 'p1', type: 'a', enabled: true }),
    provider({ id: 'p2', type: 'b', enabled: true }),
    provider({ id: 'p3', type: 'b', enabled: false }),
    provider({ id: 'p4', type: 'c', enabled: false })
  ]

  it('no filters returns everything', () => {
    expect(filterProviders(providers, '', '').length).toBe(4)
  })

  it('filters by type', () => {
    expect(filterProviders(providers, 'b', '').map((p) => p.id)).toEqual(['p2', 'p3'])
  })

  it('filters by enabled state', () => {
    expect(filterProviders(providers, '', 'enabled').map((p) => p.id)).toEqual(['p1', 'p2'])
    expect(filterProviders(providers, '', 'disabled').map((p) => p.id)).toEqual(['p3', 'p4'])
  })

  it('combines type and enabled filters', () => {
    expect(filterProviders(providers, 'b', 'disabled').map((p) => p.id)).toEqual(['p3'])
  })
})
