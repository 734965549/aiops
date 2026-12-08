// 知识库 API（批次 N4，ops/knowledge-contract.md）。
import { http } from './request'
import type { PageResult } from './audit'

export type KnowledgeStatus = 'draft' | 'published' | 'archived'

export interface KnowledgeEntityRef {
  type: 'alert' | 'service' | 'application' | string
  id: string
}

export interface KnowledgeDocument {
  document_id: string
  title: string
  summary: string
  content_md: string
  category?: string
  tags: string[]
  entities: KnowledgeEntityRef[]
  useful_count?: number
  not_useful_count?: number
  status: KnowledgeStatus
  current_version: number
  created_by?: string
  updated_by?: string
  created_at?: string
  updated_at?: string
}

export interface KnowledgeCategory {
  category_id: string
  name: string
  description: string
  enabled: boolean
  sort_order: number
}

export interface KnowledgeVersion {
  version_id: string
  document_id: string
  version: number
  title: string
  content_md: string
  tags: string[]
  change_summary: string
  created_by?: string
  created_at?: string
}

export interface KnowledgeDocumentInput {
  title: string
  summary?: string
  content_md?: string
  category?: string
  tags?: string[]
  entities?: KnowledgeEntityRef[]
  change_summary?: string
}

export function listKnowledgeDocuments(params?: {
  page?: number
  page_size?: number
  status?: string
  keyword?: string
  tag?: string
  category?: string
}) {
  return http<PageResult<KnowledgeDocument>>({ url: '/api/knowledge/documents', method: 'get', params })
}

export function getKnowledgeDocument(documentId: string) {
  return http<KnowledgeDocument>({
    url: `/api/knowledge/documents/${encodeURIComponent(documentId)}`,
    method: 'get'
  })
}

export function createKnowledgeDocument(input: KnowledgeDocumentInput) {
  return http<KnowledgeDocument>({ url: '/api/knowledge/documents', method: 'post', data: input })
}

export function updateKnowledgeDocument(documentId: string, input: KnowledgeDocumentInput) {
  return http<KnowledgeDocument>({
    url: `/api/knowledge/documents/${encodeURIComponent(documentId)}`,
    method: 'put',
    data: input
  })
}

export function listKnowledgeVersions(documentId: string) {
  return http<KnowledgeVersion[]>({
    url: `/api/knowledge/documents/${encodeURIComponent(documentId)}/versions`,
    method: 'get'
  })
}

export function transitionKnowledgeDocument(documentId: string, target: KnowledgeStatus) {
  return http<KnowledgeDocument>({
    url: `/api/knowledge/documents/${encodeURIComponent(documentId)}/transition`,
    method: 'post',
    data: { target }
  })
}

// 批次 W8a：有效性反馈（仅 published 文档接受；群体计数无用户级去重——契约口径）。
export function submitKnowledgeFeedback(documentId: string, useful: boolean) {
  return http<{ document_id: string }>({
    url: `/api/knowledge/documents/${encodeURIComponent(documentId)}/feedback`,
    method: 'post',
    data: { useful }
  })
}

// 批次 W8a：分类列表（默认仅启用项）。
export function listKnowledgeCategories(enabledOnly = true) {
  return http<{ items: KnowledgeCategory[] }>({
    url: '/api/knowledge/categories',
    method: 'get',
    params: { enabled_only: enabledOnly }
  })
}

// 批次 W8a：创建分类。
export function createKnowledgeCategory(data: { name: string; description?: string; sort_order?: number }) {
  return http<KnowledgeCategory>({ url: '/api/knowledge/categories', method: 'post', data })
}
