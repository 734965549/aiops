import { describe, expect, it } from 'vitest'
import {
  edgeMatchesTrustView,
  edgeTrustLabelSuffix,
  edgeTrustStyle,
  trustTierOfTrustLevel,
  trustViewOptions
} from './topologyTrust'

describe('trustTierOfTrustLevel', () => {
  it('maps T3/T4 to verified', () => {
    expect(trustTierOfTrustLevel('T3')).toBe('verified')
    expect(trustTierOfTrustLevel('T4')).toBe('verified')
  })
  it('maps T1/T2 to inferred', () => {
    expect(trustTierOfTrustLevel('T1')).toBe('inferred')
    expect(trustTierOfTrustLevel('T2')).toBe('inferred')
  })
  it('maps T0 to hypothesis', () => {
    expect(trustTierOfTrustLevel('T0')).toBe('hypothesis')
  })
  it('maps empty/unknown levels to structural', () => {
    expect(trustTierOfTrustLevel('')).toBe('structural')
    expect(trustTierOfTrustLevel(undefined)).toBe('structural')
    expect(trustTierOfTrustLevel('TX')).toBe('structural')
  })
})

describe('edgeMatchesTrustView', () => {
  const verified = { trust_level: 'T3' }
  const inferred = { trust_level: 'T1' }
  const hypothesis = { trust_level: 'T0' }
  const structural = { trust_level: '' }

  it('all view keeps every tier including hypothesis (Q6 default visible)', () => {
    for (const edge of [verified, inferred, hypothesis, structural]) {
      expect(edgeMatchesTrustView(edge, 'all')).toBe(true)
    }
  })
  it('diagnosis view hides hypothesis but keeps inferred and verified', () => {
    expect(edgeMatchesTrustView(verified, 'diagnosis')).toBe(true)
    expect(edgeMatchesTrustView(inferred, 'diagnosis')).toBe(true)
    expect(edgeMatchesTrustView(hypothesis, 'diagnosis')).toBe(false)
  })
  it('execution view keeps only verified', () => {
    expect(edgeMatchesTrustView(verified, 'execution')).toBe(true)
    expect(edgeMatchesTrustView(inferred, 'execution')).toBe(false)
    expect(edgeMatchesTrustView(hypothesis, 'execution')).toBe(false)
  })
  it('structural edges (contains) survive every view', () => {
    for (const view of ['all', 'diagnosis', 'execution'] as const) {
      expect(edgeMatchesTrustView(structural, view)).toBe(true)
    }
  })
})

describe('edgeTrustStyle', () => {
  it('verified edges are solid and colored by origin provenance', () => {
    const manual = edgeTrustStyle({ trust_level: 'T3', origin: 'manual' })
    expect(manual.lineDash).toBeUndefined()
    expect(manual.stroke).toBe('#2f6fed')
    const cloud = edgeTrustStyle({ trust_level: 'T4', origin: 'cloud_sync' })
    expect(cloud.stroke).toBe('#0891b2')
    const weave = edgeTrustStyle({ trust_level: 'T3', origin: 'ai_weave' })
    expect(weave.stroke).toBe('#7c3aed')
    expect(weave.lineDash).toBeUndefined()
  })
  it('inferred edges are amber dashed regardless of origin', () => {
    const style = edgeTrustStyle({ trust_level: 'T1', origin: 'ai_weave' })
    expect(style.stroke).toBe('#d97706')
    expect(style.lineDash).toBeDefined()
  })
  it('hypothesis edges are weakest rendering: thin grey dashed low opacity', () => {
    const style = edgeTrustStyle({ trust_level: 'T0', origin: 'ai_weave' })
    expect(style.stroke).toBe('#98a2b3')
    expect(style.lineWidth).toBe(1)
    expect(style.strokeOpacity).toBeLessThan(0.7)
    expect(style.lineDash).toBeDefined()
  })
  it('hypothesis renders strictly weaker than inferred', () => {
    const hyp = edgeTrustStyle({ trust_level: 'T0', origin: 'ai_weave' })
    const inf = edgeTrustStyle({ trust_level: 'T1', origin: 'ai_weave' })
    expect(hyp.lineWidth).toBeLessThan(inf.lineWidth)
    expect(hyp.strokeOpacity).toBeLessThan(inf.strokeOpacity)
  })
  it('structural edges stay thin grey without dash', () => {
    const style = edgeTrustStyle({ trust_level: '', origin: 'registry' })
    expect(style.lineDash).toBeUndefined()
    expect(style.lineWidth).toBe(1)
  })
})

describe('edgeTrustLabelSuffix', () => {
  it('verified edges carry no suffix (trusted by default)', () => {
    expect(edgeTrustLabelSuffix({ trust_level: 'T3' })).toBe('')
    expect(edgeTrustLabelSuffix({ trust_level: 'T4' })).toBe('')
  })
  it('inferred edges are labeled with tier and level', () => {
    expect(edgeTrustLabelSuffix({ trust_level: 'T1' })).toBe('·推断(T1)')
    expect(edgeTrustLabelSuffix({ trust_level: 'T2' })).toBe('·推断(T2)')
  })
  it('hypothesis edges are labeled as pure inference', () => {
    expect(edgeTrustLabelSuffix({ trust_level: 'T0' })).toBe('·纯推断(T0)')
  })
  it('structural edges carry no suffix', () => {
    expect(edgeTrustLabelSuffix({ trust_level: '' })).toBe('')
  })
})

describe('trustViewOptions', () => {
  it('offers three views mirroring consumption gates with all as default-first', () => {
    expect(trustViewOptions.map((o) => o.value)).toEqual(['all', 'diagnosis', 'execution'])
  })
})
