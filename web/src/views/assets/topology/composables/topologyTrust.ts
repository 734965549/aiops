// 拓扑信任分级渲染与筛选纯函数（adr-huawei-native-first-sync W4，Q6）。
//
// 设计：信任级是消费主轴，三档映射复用 trust_level（W1 评审）：
//   verified    T3/T4 —— 执行/诊断/展示都可消费；实线，颜色按 origin 区分出处
//   inferred    T1/T2 —— 诊断可消费（带出处）；琥珀虚线
//   hypothesis  T0    —— 仅展示；灰细虚线低透明，最弱渲染（Q6）
//   structural  空级别 —— contains 归属等结构边无信任概念，不参与分级与筛选
//
// 筛选三档镜像消费门禁语义：全部（默认，hypothesis 可见）/ 诊断视角（隐藏纯推断）/
// 执行视角（仅已验证）——让用户一眼理解"同一张图，不同消费的可见集"。

export type TopologyTrustTier = 'verified' | 'inferred' | 'hypothesis' | 'structural'

export type TopologyTrustView = 'all' | 'diagnosis' | 'execution'

export const trustViewOptions: Array<{ label: string; value: TopologyTrustView }> = [
  { label: '全部（含纯推断）', value: 'all' },
  { label: '诊断视角（隐藏纯推断）', value: 'diagnosis' },
  { label: '执行视角（仅已验证）', value: 'execution' }
]

// trustTierOfTrustLevel 把 T0-T4 级别归并到消费档；空/非法级别是结构边。
export function trustTierOfTrustLevel(level: string | undefined): TopologyTrustTier {
  switch (level) {
    case 'T3':
    case 'T4':
      return 'verified'
    case 'T1':
    case 'T2':
      return 'inferred'
    case 'T0':
      return 'hypothesis'
    default:
      return 'structural'
  }
}

export function trustTierOfEdge(edge: { trust_level?: string }): TopologyTrustTier {
  return trustTierOfTrustLevel(edge.trust_level)
}

// edgeMatchesTrustView 筛选谓词：结构边（contains）是归属骨架不是信任关系，
// 任何视角都保留；信任边按视角门禁过滤。
export function edgeMatchesTrustView(
  edge: { trust_level?: string },
  view: TopologyTrustView
): boolean {
  const tier = trustTierOfEdge(edge)
  if (tier === 'structural') return true
  if (view === 'all') return true
  if (view === 'diagnosis') return tier !== 'hypothesis'
  return tier === 'verified'
}

export interface EdgeTrustStyle {
  stroke: string
  lineDash?: number[]
  lineWidth: number
  strokeOpacity: number
}

const verifiedOriginColors: Record<string, string> = {
  manual: '#2f6fed',
  cloud_sync: '#0891b2',
  ai_weave: '#7c3aed',
  ai_auto: '#7c3aed'
}

// edgeTrustStyle 信任分级样式：verified 按 origin 着色（出处可见）实线；
// inferred 琥珀虚线；hypothesis 灰细虚线低透明——最弱渲染但默认可见（Q6）。
export function edgeTrustStyle(edge: { trust_level?: string; origin?: string }): EdgeTrustStyle {
  const tier = trustTierOfEdge(edge)
  if (tier === 'hypothesis') {
    return { stroke: '#98a2b3', lineDash: [2, 4], lineWidth: 1, strokeOpacity: 0.5 }
  }
  if (tier === 'inferred') {
    return { stroke: '#d97706', lineDash: [6, 4], lineWidth: 1.5, strokeOpacity: 0.9 }
  }
  if (tier === 'verified') {
    return { stroke: verifiedOriginColors[edge.origin || ''] || '#b8c2cf', lineWidth: 1.5, strokeOpacity: 1 }
  }
  // 结构边：contains 归属骨架，细灰线（与分级前的 contains 渲染一致）。
  return { stroke: '#b8c2cf', lineWidth: 1, strokeOpacity: 0.8 }
}

// edgeTrustLabelSuffix 边标签的信任档后缀：verified 不标注（默认可信），
// inferred 标推断档，hypothesis 标纯推断——出处与级别随边可见（W4 设计价值）。
export function edgeTrustLabelSuffix(edge: { trust_level?: string }): string {
  const tier = trustTierOfEdge(edge)
  if (tier === 'inferred') return `·推断(${edge.trust_level})`
  if (tier === 'hypothesis') return '·纯推断(T0)'
  return ''
}
