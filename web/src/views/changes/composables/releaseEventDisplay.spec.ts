import { describe, expect, it } from 'vitest'
import {
  formatReleaseFreshness,
  formatReleaseImages,
  formatReleaseTime,
  normalizeReleaseTimeInput,
  parseReleaseImagesInput,
  releaseKindColor,
  releaseKindLabel,
  releaseOriginLabel,
  releaseStatusColor,
  releaseStatusLabel
} from './releaseEventDisplay'

describe('releaseEventDisplay 发版记录展示映射', () => {
  it('maps release kinds, statuses and origins to labels/colors', () => {
    expect(releaseKindLabel('release')).toBe('发版')
    expect(releaseKindLabel('rollback')).toBe('回滚')
    expect(releaseKindLabel('restart')).toBe('重启')
    expect(releaseKindLabel('config')).toBe('配置变更')
    expect(releaseKindColor('rollback')).toBe('red')
    expect(releaseKindColor('unknown')).toBe('gray')

    expect(releaseStatusLabel('running')).toBe('进行中')
    expect(releaseStatusLabel('success')).toBe('成功')
    expect(releaseStatusColor('failed')).toBe('red')
    expect(releaseOriginLabel('cce')).toBe('CCE 自动')
    expect(releaseOriginLabel('manual')).toBe('手工补录')
  })

  it('formats image before/after transitions', () => {
    expect(formatReleaseImages(['repo/app:v1'], ['repo/app:v2'])).toBe('repo/app:v1 → repo/app:v2')
    expect(formatReleaseImages([], ['repo/app:v2'])).toBe('- → repo/app:v2')
    expect(formatReleaseImages(['repo/app:v1'], [])).toBe('repo/app:v1 → -')
    expect(formatReleaseImages([], [])).toBe('-')
  })

  it('parses manual image input split by comma/newline and dedupes', () => {
    expect(parseReleaseImagesInput('a:v1, b:v2\nc:v3, a:v1, ,')).toEqual(['a:v1', 'b:v2', 'c:v3'])
    expect(parseReleaseImagesInput('')).toEqual([])
  })

  it('formats freshness and handles never-succeeded state', () => {
    expect(formatReleaseFreshness(null)).toBe('尚未成功读取')
    expect(formatReleaseFreshness(undefined)).toBe('尚未成功读取')
    expect(formatReleaseFreshness('2026-12-31T09:55:00Z')).not.toBe('-')
    expect(formatReleaseTime('')).toBe('-')
    expect(formatReleaseTime('not-a-date')).toBe('not-a-date')
  })

  it('normalizes RFC3339 time inputs for manual backfill', () => {
    expect(normalizeReleaseTimeInput('2026-12-01T03:00:00+08:00')).toBe('2026-11-30T19:00:00.000Z')
    expect(normalizeReleaseTimeInput('')).toBeNull()
    expect(normalizeReleaseTimeInput('yesterday')).toBeNull()
  })
})
