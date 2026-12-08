// Package knowledge 适配 AI 知识库文档检索端口到 Knowledge 模块（批次 N4d）。
package knowledge

import (
	"context"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	knowledgeapp "github.com/734965549/aiops/internal/knowledge/application"
)

// DocSearchAdapter 将 Knowledge DocumentService 适配为 AI KnowledgeDocSearcher 端口。
type DocSearchAdapter struct {
	docs *knowledgeapp.DocumentService
}

func NewDocSearchAdapter(docs *knowledgeapp.DocumentService) *DocSearchAdapter {
	return &DocSearchAdapter{docs: docs}
}

func (a *DocSearchAdapter) SearchPublishedForInjection(ctx context.Context, keyword string, limit int) ([]aiapp.KnowledgeDoc, error) {
	if a == nil || a.docs == nil {
		return nil, nil
	}
	// 批次 W8b RAG-lite：改调正文分片检索——注入从"仅摘要"升级为"摘要+正文最优分片"，
	// 排序按关键字命中数确定性降序（Knowledge 侧保证）。
	excerpts, err := a.docs.SearchPublishedExcerpts(ctx, keyword, limit)
	if err != nil {
		return nil, err
	}
	out := make([]aiapp.KnowledgeDoc, 0, len(excerpts))
	for _, doc := range excerpts {
		out = append(out, aiapp.KnowledgeDoc{
			DocumentID: doc.DocumentID, Title: doc.Title, Summary: doc.Summary, Excerpt: doc.Excerpt, Tags: doc.Tags,
		})
	}
	return out, nil
}
