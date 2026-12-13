// 知识库实体关联编辑纯逻辑（批次 Z5，W8c 留待项收口）。
// 从视图组件抽出以便 vitest 覆盖；类型闭集与后端 domain 校验一致（ops/knowledge-contract.md §2.1）。

export interface EntityRow {
  type: string
  id: string
}

export const KNOWLEDGE_ENTITY_TYPES = ['alert', 'service', 'application', 'incident', 'ticket'] as const

// normalizeEntityRows 保存前归一化：trim id、剔除空行；不做去重——
// 后端按全量替换语义持久化，重复行由用户自行管理（v1 简单语义）。
export function normalizeEntityRows(rows: EntityRow[]): EntityRow[] {
  return (rows || [])
    .map((e) => ({ type: e.type, id: (e.id || '').trim() }))
    .filter((e) => e.id !== '')
}

// rowsFromDocument 详情回显：防御 null/undefined entities。
export function rowsFromDocument(entities?: EntityRow[] | null): EntityRow[] {
  return (entities || []).map((e) => ({ type: e.type, id: e.id }))
}
