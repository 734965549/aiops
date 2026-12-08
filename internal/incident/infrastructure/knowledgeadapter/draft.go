// Package knowledgeadapter 适配复盘知识沉淀到 knowledge 文档服务（批次 W3c）。
package knowledgeadapter

import (
	"context"

	"github.com/734965549/aiops/internal/incident/application"
	knowledgeapp "github.com/734965549/aiops/internal/knowledge/application"
	"github.com/734965549/aiops/internal/knowledge/domain"
)

type DraftCreator struct {
	docs *knowledgeapp.DocumentService
}

func NewDraftCreator(docs *knowledgeapp.DocumentService) *DraftCreator {
	return &DraftCreator{docs: docs}
}

// CreateDraft 创建知识库草稿（draft 状态——经知识库既有审核流发布）。
func (a *DraftCreator) CreateDraft(ctx context.Context, actor application.Actor, title, contentMD string, entities []application.KnowledgeEntity) (string, error) {
	if a == nil || a.docs == nil {
		return "", nil
	}
	refs := make([]domain.EntityRef, 0, len(entities))
	for _, e := range entities {
		refs = append(refs, domain.EntityRef{Type: e.Type, ID: e.ID})
	}
	doc, err := a.docs.Create(ctx, knowledgeapp.Actor{UserID: actor.UserID, DisplayName: actor.DisplayName}, knowledgeapp.DocumentInput{
		Title: title, ContentMD: contentMD, Entities: refs,
		// 批次 W8d：复盘草稿自动归类 postmortem（0088 种子分类；W8a 不开放改名/停用故引用稳定）。
		Category: "postmortem",
		Tags:     []string{"incident-postmortem"},
	})
	if err != nil {
		return "", err
	}
	return doc.DocumentID, nil
}
