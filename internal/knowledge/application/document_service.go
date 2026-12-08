// Package application 实现知识库用例编排（批次 N4b）。
package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/knowledge/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// Actor 操作者。
type Actor struct {
	UserID      string
	DisplayName string
}

// AuditRecorder 审计端口。
type AuditRecorder interface {
	Record(ctx context.Context, rec AuditRecord) error
}

// AuditRecord 审计条目。
type AuditRecord struct {
	ResourceType string
	ResourceID   string
	Action       string
	UserID       string
	Payload      map[string]any
}

// NoopAuditRecorder 空实现。
type NoopAuditRecorder struct{}

func (NoopAuditRecorder) Record(context.Context, AuditRecord) error { return nil }

// DocumentInput 创建/更新文档入参。
type DocumentInput struct {
	Title         string
	Summary       string
	ContentMD     string
	Category      string // 分类名（批次 W8a）；空=未分类，非空必须引用已启用分类
	Tags          []string
	Entities      []domain.EntityRef
	ChangeSummary string
}

// DocumentService 知识文档服务。
type DocumentService struct {
	docs       domain.DocumentRepository
	versions   domain.VersionRepository
	categories domain.CategoryRepository
	audit      AuditRecorder
	now        func() time.Time
}

// SetCategoryRepository 注入分类仓储（批次 W8a）；装配层在构建后注入以保持构造签名稳定。
func (s *DocumentService) SetCategoryRepository(categories domain.CategoryRepository) {
	if s != nil {
		s.categories = categories
	}
}

// validateCategory 校验分类引用语义：空=未分类放行；非空必须存在且 enabled，否则拒绝（不猜测不自动创建）。
func (s *DocumentService) validateCategory(ctx context.Context, category string) error {
	category = strings.TrimSpace(category)
	if category == "" {
		return nil
	}
	if s.categories == nil {
		return apperr.New(apperr.CodeFailedPrecondition, "knowledge category validation is unavailable; category must be empty")
	}
	existing, err := s.categories.GetByName(ctx, category)
	if err != nil {
		if err == domain.ErrNotFound {
			return apperr.Wrap(domain.ErrNotFound, apperr.CodeNotFound, "knowledge category not found")
		}
		return wrapError(err, "resolve knowledge category failed")
	}
	if !existing.Enabled {
		return apperr.New(apperr.CodeFailedPrecondition, "knowledge category is disabled")
	}
	return nil
}

func NewDocumentService(docs domain.DocumentRepository, versions domain.VersionRepository, audit AuditRecorder) *DocumentService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &DocumentService{docs: docs, versions: versions, audit: audit, now: time.Now}
}

func wrapError(err error, message string) error {
	if err == nil {
		return nil
	}
	switch err {
	case domain.ErrNotFound:
		return apperr.Wrap(err, apperr.CodeNotFound, message)
	case domain.ErrInvalidArgument:
		return apperr.Wrap(err, apperr.CodeInvalidArgument, message)
	case domain.ErrFailedPrecondition, domain.ErrInvalidTransition:
		return apperr.Wrap(err, apperr.CodeFailedPrecondition, message)
	case domain.ErrAlreadyExists:
		return apperr.Wrap(err, apperr.CodeAlreadyExists, message)
	default:
		return apperr.Wrap(err, apperr.CodeInternal, message)
	}
}

func (s *DocumentService) recordAudit(ctx context.Context, docID, userID, action string, payload map[string]any) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "knowledge_document", ResourceID: docID,
		Action: action, UserID: userID, Payload: payload,
	})
}

// Create 创建文档（初始 draft，version 1 快照同行写入）。
func (s *DocumentService) Create(ctx context.Context, actor Actor, in DocumentInput) (*domain.Document, error) {
	if s == nil || s.docs == nil || s.versions == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "knowledge service is not enabled")
	}
	doc := &domain.Document{
		DocumentID: uuid.NewString(), Title: strings.TrimSpace(in.Title),
		Summary: strings.TrimSpace(in.Summary), ContentMD: in.ContentMD,
		Category: strings.TrimSpace(in.Category),
		Tags:     normalizeTags(in.Tags), Entities: in.Entities,
		Status: domain.StatusDraft, CurrentVersion: 1,
		CreatedBy: strings.TrimSpace(actor.UserID), UpdatedBy: strings.TrimSpace(actor.UserID),
	}
	if err := doc.Validate(); err != nil {
		return nil, wrapError(err, "invalid knowledge document")
	}
	if err := s.validateCategory(ctx, in.Category); err != nil {
		return nil, err
	}
	if err := s.docs.Create(ctx, doc); err != nil {
		return nil, wrapError(err, "create knowledge document failed")
	}
	if err := s.snapshotVersion(ctx, doc, strings.TrimSpace(in.ChangeSummary), actor.UserID); err != nil {
		return nil, wrapError(err, "snapshot initial version failed")
	}
	s.recordAudit(ctx, doc.DocumentID, actor.UserID, "knowledge/create", map[string]any{"title": doc.Title})
	return doc, nil
}

// Update 更新文档内容（版本递增+快照；状态不变）。
func (s *DocumentService) Update(ctx context.Context, actor Actor, documentID string, in DocumentInput) (*domain.Document, error) {
	if s == nil || s.docs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "knowledge service is not enabled")
	}
	doc, err := s.docs.GetByID(ctx, documentID)
	if err != nil {
		return nil, wrapError(err, "knowledge document not found")
	}
	doc.Title = strings.TrimSpace(in.Title)
	doc.Summary = strings.TrimSpace(in.Summary)
	doc.ContentMD = in.ContentMD
	doc.Category = strings.TrimSpace(in.Category)
	doc.Tags = normalizeTags(in.Tags)
	doc.Entities = in.Entities
	doc.UpdatedBy = strings.TrimSpace(actor.UserID)
	doc.CurrentVersion++
	if err := doc.Validate(); err != nil {
		return nil, wrapError(err, "invalid knowledge document")
	}
	if err := s.validateCategory(ctx, in.Category); err != nil {
		return nil, err
	}
	if err := s.docs.Update(ctx, doc); err != nil {
		return nil, wrapError(err, "update knowledge document failed")
	}
	if err := s.snapshotVersion(ctx, doc, strings.TrimSpace(in.ChangeSummary), actor.UserID); err != nil {
		return nil, wrapError(err, "snapshot version failed")
	}
	s.recordAudit(ctx, doc.DocumentID, actor.UserID, "knowledge/update", map[string]any{"version": doc.CurrentVersion})
	return doc, nil
}

// TransitionStatus 状态迁移（发布/归档/撤回/恢复）。
func (s *DocumentService) TransitionStatus(ctx context.Context, actor Actor, documentID string, target domain.Status) (*domain.Document, error) {
	if s == nil || s.docs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "knowledge service is not enabled")
	}
	doc, err := s.docs.GetByID(ctx, documentID)
	if err != nil {
		return nil, wrapError(err, "knowledge document not found")
	}
	if !doc.Status.CanTransitionTo(target) {
		return nil, wrapError(domain.ErrInvalidTransition, "invalid status transition")
	}
	if target == domain.StatusPublished {
		if err := doc.ValidateForPublish(); err != nil {
			return nil, wrapError(err, "document content is required for publish")
		}
	}
	doc.Status = target
	doc.UpdatedBy = strings.TrimSpace(actor.UserID)
	if err := s.docs.Update(ctx, doc); err != nil {
		return nil, wrapError(err, "update document status failed")
	}
	s.recordAudit(ctx, doc.DocumentID, actor.UserID, "knowledge/"+string(target), nil)
	return doc, nil
}

// Get 查询单个文档。
func (s *DocumentService) Get(ctx context.Context, documentID string) (*domain.Document, error) {
	if s == nil || s.docs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "knowledge service is not enabled")
	}
	doc, err := s.docs.GetByID(ctx, documentID)
	if err != nil {
		return nil, wrapError(err, "knowledge document not found")
	}
	return doc, nil
}

// List 检索文档。
func (s *DocumentService) List(ctx context.Context, filter domain.DocumentFilter) ([]domain.Document, int64, error) {
	if s == nil || s.docs == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "knowledge service is not enabled")
	}
	items, err := s.docs.List(ctx, filter)
	if err != nil {
		return nil, 0, wrapError(err, "list knowledge documents failed")
	}
	total, err := s.docs.Count(ctx, filter)
	if err != nil {
		return nil, 0, wrapError(err, "count knowledge documents failed")
	}
	return items, total, nil
}

// ListVersions 版本历史（新到旧）。
func (s *DocumentService) ListVersions(ctx context.Context, documentID string) ([]domain.Version, error) {
	if s == nil || s.versions == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "knowledge service is not enabled")
	}
	versions, err := s.versions.ListByDocument(ctx, documentID)
	if err != nil {
		return nil, wrapError(err, "list versions failed")
	}
	return versions, nil
}

// SearchPublishedForInjection AI 注入检索（批次 N4d）：published 文档按关键字取 top-N。
func (s *DocumentService) SearchPublishedForInjection(ctx context.Context, keyword string, limit int) ([]domain.Document, error) {
	if s == nil || s.docs == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 10 {
		limit = 3
	}
	// 批次 X9：分词 OR 检索——整句单模式 ILIKE 在自然语言提问下几乎永不命中（活体验收发现）。
	// 无有效词（纯符号/单字符）时回退原单模式语义，保持短关键字查询行为不变。
	trimmed := strings.TrimSpace(keyword)
	filter := domain.DocumentFilter{Status: string(domain.StatusPublished), Limit: limit}
	if terms := extractInjectionTerms(trimmed); len(terms) > 0 {
		filter.Keywords = terms
	} else {
		filter.Keyword = trimmed
	}
	return s.docs.List(ctx, filter)
}

func (s *DocumentService) snapshotVersion(ctx context.Context, doc *domain.Document, changeSummary, userID string) error {
	v := &domain.Version{
		VersionID: uuid.NewString(), DocumentID: doc.DocumentID, Version: doc.CurrentVersion,
		Title: doc.Title, ContentMD: doc.ContentMD, Tags: doc.Tags,
		ChangeSummary: changeSummary, CreatedBy: strings.TrimSpace(userID),
	}
	return s.versions.Create(ctx, v)
}

func normalizeTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := map[string]struct{}{}
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if _, ok := seen[tag]; ok {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
	}
	return out
}
