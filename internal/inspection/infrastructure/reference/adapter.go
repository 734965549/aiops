// Package reference 把 Runbook / 知识库只读用例适配为巡检建议关联端口。
// 方向：inspection 定义端口，装配层注入；巡检不反向依赖对方上下文实现。
package reference

import (
	"context"

	inspectionapp "github.com/734965549/aiops/internal/inspection/application"
	knowledgeapp "github.com/734965549/aiops/internal/knowledge/application"
	knowledgedomain "github.com/734965549/aiops/internal/knowledge/domain"
	rbapp "github.com/734965549/aiops/internal/runbook/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// Adapter 实现 inspection.application.RecommendationReferencePort 与
// KnowledgeEffectFeedbackPort。
type Adapter struct {
	runbooks  *rbapp.TemplateService
	knowledge *knowledgeapp.DocumentService
}

func NewAdapter(runbooks *rbapp.TemplateService, knowledge *knowledgeapp.DocumentService) *Adapter {
	return &Adapter{runbooks: runbooks, knowledge: knowledge}
}

var (
	_ inspectionapp.RecommendationReferencePort = (*Adapter)(nil)
	_ inspectionapp.KnowledgeEffectFeedbackPort = (*Adapter)(nil)
)

// RunbookTemplateExists 判断模板是否存在；跨上下文未配置或不存在返回 false。
func (a *Adapter) RunbookTemplateExists(ctx context.Context, templateID string) (bool, error) {
	if a == nil || a.runbooks == nil {
		return false, nil
	}
	if _, err := a.runbooks.GetDetail(ctx, templateID); err != nil {
		if apperr.CodeOf(err) == apperr.CodeNotFound {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// KnowledgeDocumentExists 判断文档是否存在且未归档（归档文档不再承接新关联）。
func (a *Adapter) KnowledgeDocumentExists(ctx context.Context, documentID string) (bool, error) {
	if a == nil || a.knowledge == nil {
		return false, nil
	}
	doc, err := a.knowledge.Get(ctx, documentID)
	if err != nil {
		if apperr.CodeOf(err) == apperr.CodeNotFound {
			return false, nil
		}
		return false, err
	}
	return doc != nil && doc.Status != knowledgedomain.StatusArchived, nil
}

// RecordKnowledgeEffectFeedback 把建议效果验证回写为知识文档有效性反馈（best-effort）。
func (a *Adapter) RecordKnowledgeEffectFeedback(ctx context.Context, actor inspectionapp.Actor, documentID string, useful bool) error {
	if a == nil || a.knowledge == nil {
		return nil
	}
	return a.knowledge.SubmitFeedback(ctx, knowledgeapp.Actor{
		UserID: actor.UserID, DisplayName: actor.DisplayName,
	}, documentID, useful)
}
