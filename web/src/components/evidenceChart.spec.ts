import { describe, expect, it } from 'vitest'
import { evidenceChartDomain, extractEvidenceCharts } from './evidenceChart'

describe('extractEvidenceCharts', () => {
  it('extracts AI metric evidence payload points stored as [ts, value] pairs', () => {
    const payload = {
      status: 'ok',
      metrics: [
        {
          metric: 'cpu_util',
          unit: '%',
          threshold: 80,
          operator: '>=',
          points: [[1700003600, 55], [1700000000, 42], [1700001800, '71.5']],
        },
        { metric: 'ignored', points: [[1700000000, 1]] },
      ],
    }
    const charts = extractEvidenceCharts(payload)
    expect(charts).toHaveLength(1)
    expect(charts[0].name).toBe('cpu_util')
    expect(charts[0].unit).toBe('%')
    expect(charts[0].threshold).toBe(80)
    expect(charts[0].operator).toBe('>=')
    expect(charts[0].points.map((p) => p.ts)).toEqual([1700000000, 1700001800, 1700003600])
    expect(charts[0].points[1].value).toBe(71.5)
  })

  it('extracts observability series payload points stored as objects', () => {
    const charts = extractEvidenceCharts({
      series: [
        {
          metric: 'mem_util',
          unit: '%',
          points: [
            { ts: 1700000000, value: 61 },
            { ts: 1700000600, value: 68 },
          ],
        },
      ],
    })
    expect(charts).toHaveLength(1)
    expect(charts[0].points).toEqual([
      { ts: 1700000000, value: 61 },
      { ts: 1700000600, value: 68 },
    ])
  })

  it('returns no charts for unknown or invalid payloads', () => {
    expect(extractEvidenceCharts(null)).toEqual([])
    expect(extractEvidenceCharts({ metrics: [{ metric: 'bad', points: [[1700000000, 'x']] }] })).toEqual([])
    expect(extractEvidenceCharts({ arbitrary: { points: [[1, 2], [2, 3]] } })).toEqual([])
  })

  it('builds a percent domain bounded at 100 and uses fixed-width sampling for large series', () => {
    const points: [number, number][] = []
    for (let i = 0; i < 1000; i++) points.push([1700000000 + i * 60, i % 90])
    const chart = extractEvidenceCharts({ metrics: [{ metric: 'cpu_util', unit: '%', points }] })[0]
    expect(chart.points.length).toBeLessThanOrEqual(482)
    expect(chart.points[0].ts).toBe(1700000000)
    expect(chart.points[chart.points.length - 1].ts).toBe(1700000000 + 999 * 60)
    expect(evidenceChartDomain(chart)).toEqual({ min: 0, max: 100 })
  })
})
