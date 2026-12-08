package application

// 知识有效性反馈与分类管理（批次 W8a）。
//
// 设计口径：
//   - 反馈计数原子累加（仓储单条 UPDATE），同一用户可重复反馈——计数是群体信号而非一人一票，
//     平台不做用户级去重（去重需要额外的反馈明细表，超出 W8a 范围，已在契约中声明）。
//   - 仅 published 文档接受反馈：draft/archived 不面向消费场景，拒绝并返回 failed_precondition。
//   - 分类管理仅创建+列表：改名/停用会破坏文档按名引用的稳定性，W8a 不开放。

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/knowledge/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// SubmitFeedback 提交文档有效性反馈；useful=true 记"有用"，否则记"无用"。
func (s *DocumentService) SubmitFeedback(ctx context.Context, actor Actor, documentID string, useful bool) error {
	if s == nil || s.docs == nil {
		return apperr.New(apperr.CodeUnavailable, "knowledge service is not enabled")
	}
	doc, err := s.docs.GetByID(ctx, documentID)
	if err != nil {
		return wrapError(err, "knowledge document not found")
	}
	if doc.Status != domain.StatusPublished {
		return apperr.New(apperr.CodeFailedPrecondition, "feedback is only accepted for published documents")
	}
	if err := s.docs.IncrementFeedback(ctx, doc.DocumentID, useful); err != nil {
		return wrapError(err, "submit knowledge feedback failed")
	}
	s.recordAudit(ctx, doc.DocumentID, actor.UserID, "knowledge/feedback", map[string]any{"useful": useful})
	return nil
}

// CreateCategory 创建知识分类；name 全库唯一。
func (s *DocumentService) CreateCategory(ctx context.Context, actor Actor, name, description string, sortOrder int) (*domain.Category, error) {
	if s == nil || s.categories == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "knowledge category management is not enabled")
	}
	category := &domain.Category{
		CategoryID:  uuid.NewString(),
		Name:        name,
		Description: strings.TrimSpace(description),
		Enabled:     true,
		SortOrder:   sortOrder,
		CreatedBy:   strings.TrimSpace(actor.UserID),
	}
	if err := category.Validate(); err != nil {
		return nil, wrapError(err, "invalid knowledge category")
	}
	if err := s.categories.Create(ctx, category); err != nil {
		return nil, wrapError(err, "create knowledge category failed")
	}
	s.recordAudit(ctx, category.CategoryID, actor.UserID, "knowledge/category_create", map[string]any{"name": category.Name})
	return category, nil
}

// ListCategories 列出分类；enabledOnly=true 仅返回启用项（文档编辑/筛选场景）。
func (s *DocumentService) ListCategories(ctx context.Context, enabledOnly bool) ([]domain.Category, error) {
	if s == nil || s.categories == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "knowledge category management is not enabled")
	}
	out, err := s.categories.List(ctx, enabledOnly)
	if err != nil {
		return nil, wrapError(err, "list knowledge categories failed")
	}
	return out, nil
}
