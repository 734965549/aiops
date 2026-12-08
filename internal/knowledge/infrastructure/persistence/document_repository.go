// Package persistence 用 GORM 实现 Knowledge 仓储，映射 kb_document/kb_document_version 表。
package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/734965549/aiops/internal/knowledge/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

type documentModel struct {
	database.BaseModel
	DocumentID     string `gorm:"column:document_id;type:varchar(36);uniqueIndex;not null"`
	Title          string `gorm:"column:title;type:varchar(255);not null"`
	Summary        string `gorm:"column:summary;type:varchar(1024);not null;default:''"`
	ContentMD      string `gorm:"column:content_md;type:text;not null;default:''"`
	Category       string `gorm:"column:category;type:varchar(128);not null;default:'';index"`
	Tags           []byte `gorm:"column:tags;type:jsonb;not null;default:'[]'::jsonb"`
	Entities       []byte `gorm:"column:entities;type:jsonb;not null;default:'[]'::jsonb"`
	UsefulCount    int    `gorm:"column:useful_count;not null;default:0"`
	NotUsefulCount int    `gorm:"column:not_useful_count;not null;default:0"`
	Status         string `gorm:"column:status;type:varchar(32);not null;default:'draft';index"`
	CurrentVersion int    `gorm:"column:current_version;not null;default:1"`
	CreatedBy      string `gorm:"column:created_by;type:varchar(36);not null;default:''"`
	UpdatedBy      string `gorm:"column:updated_by;type:varchar(36);not null;default:''"`
}

func (documentModel) TableName() string { return "kb_document" }

type versionModel struct {
	database.BaseModel
	VersionID     string `gorm:"column:version_id;type:varchar(36);uniqueIndex;not null"`
	DocumentID    string `gorm:"column:document_id;type:varchar(36);not null;index:idx_kb_docver,priority:1"`
	Version       int    `gorm:"column:version;not null;index:idx_kb_docver,priority:2"`
	Title         string `gorm:"column:title;type:varchar(255);not null"`
	ContentMD     string `gorm:"column:content_md;type:text;not null;default:''"`
	Tags          []byte `gorm:"column:tags;type:jsonb;not null;default:'[]'::jsonb"`
	ChangeSummary string `gorm:"column:change_summary;type:varchar(512);not null;default:''"`
	CreatedBy     string `gorm:"column:created_by;type:varchar(36);not null;default:''"`
}

func (versionModel) TableName() string { return "kb_document_version" }

// DocumentRepository GORM 仓储。
type DocumentRepository struct {
	db *gorm.DB
}

func NewDocumentRepository(db *gorm.DB) *DocumentRepository {
	return &DocumentRepository{db: db}
}

func marshalJSON(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (r *DocumentRepository) Create(ctx context.Context, doc *domain.Document) error {
	if r == nil || r.db == nil {
		return errors.New("knowledge repository is not configured")
	}
	m, err := toDocumentModel(doc)
	if err != nil {
		return err
	}
	if err := r.db.WithContext(ctx).Create(m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	doc.CreatedAt = m.CreatedAt
	doc.UpdatedAt = m.UpdatedAt
	return nil
}

func (r *DocumentRepository) Update(ctx context.Context, doc *domain.Document) error {
	if r == nil || r.db == nil {
		return errors.New("knowledge repository is not configured")
	}
	var existing documentModel
	if err := r.db.WithContext(ctx).Where("document_id = ?", doc.DocumentID).First(&existing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.ErrNotFound
		}
		return err
	}
	m, err := toDocumentModel(doc)
	if err != nil {
		return err
	}
	m.ID = existing.ID
	m.CreatedAt = existing.CreatedAt
	if err := r.db.WithContext(ctx).Save(m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	doc.CreatedAt = m.CreatedAt
	doc.UpdatedAt = m.UpdatedAt
	return nil
}

func (r *DocumentRepository) GetByID(ctx context.Context, documentID string) (*domain.Document, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("knowledge repository is not configured")
	}
	var m documentModel
	if err := r.db.WithContext(ctx).Where("document_id = ?", strings.TrimSpace(documentID)).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return toDocumentDomain(&m), nil
}

func applyDocumentFilter(q *gorm.DB, filter domain.DocumentFilter) *gorm.DB {
	if domain.Status(strings.TrimSpace(filter.Status)).IsValid() {
		q = q.Where("status = ?", strings.TrimSpace(filter.Status))
	}
	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		like := "%" + kw + "%"
		q = q.Where("title ILIKE ? OR summary ILIKE ? OR content_md ILIKE ?", like, like, like)
	}
	// 批次 X9：注入检索分词多词 OR——任一词命中任一字段即算相关。
	// 扁平 OR 串作单一 Where 条件，GORM 与其他条件组合时自动加括号分组。
	if len(filter.Keywords) > 0 {
		conds := make([]string, 0, len(filter.Keywords)*3)
		args := make([]any, 0, len(filter.Keywords)*3)
		for _, term := range filter.Keywords {
			term = strings.TrimSpace(term)
			if term == "" {
				continue
			}
			like := "%" + term + "%"
			conds = append(conds, "title ILIKE ?", "summary ILIKE ?", "content_md ILIKE ?")
			args = append(args, like, like, like)
		}
		if len(conds) > 0 {
			q = q.Where(strings.Join(conds, " OR "), args...)
		}
	}

	if tag := strings.TrimSpace(filter.Tag); tag != "" {
		q = q.Where("tags @> ?::jsonb", `["`+tag+`"]`)
	}
	if category := strings.TrimSpace(filter.Category); category != "" {
		q = q.Where("category = ?", category)
	}
	return q
}

func (r *DocumentRepository) List(ctx context.Context, filter domain.DocumentFilter) ([]domain.Document, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("knowledge repository is not configured")
	}
	var rows []documentModel
	q := applyDocumentFilter(r.db.WithContext(ctx), filter)
	if err := q.Order("updated_at DESC, id DESC").Limit(filter.Limit).Offset(filter.Offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Document, 0, len(rows))
	for i := range rows {
		out = append(out, *toDocumentDomain(&rows[i]))
	}
	return out, nil
}

func (r *DocumentRepository) Count(ctx context.Context, filter domain.DocumentFilter) (int64, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("knowledge repository is not configured")
	}
	var n int64
	q := applyDocumentFilter(r.db.WithContext(ctx).Model(&documentModel{}), filter)
	if err := q.Count(&n).Error; err != nil {
		return 0, err
	}
	return n, nil
}

func toDocumentModel(doc *domain.Document) (*documentModel, error) {
	tags, err := marshalJSON(doc.Tags)
	if err != nil {
		return nil, err
	}
	entities, err := marshalJSON(doc.Entities)
	if err != nil {
		return nil, err
	}
	return &documentModel{
		DocumentID: doc.DocumentID, Title: doc.Title, Summary: doc.Summary,
		ContentMD: doc.ContentMD, Category: doc.Category, Tags: tags, Entities: entities,
		UsefulCount: doc.UsefulCount, NotUsefulCount: doc.NotUsefulCount,
		Status: string(doc.Status), CurrentVersion: doc.CurrentVersion,
		CreatedBy: doc.CreatedBy, UpdatedBy: doc.UpdatedBy,
	}, nil
}

func toDocumentDomain(m *documentModel) *domain.Document {
	out := &domain.Document{
		DocumentID: m.DocumentID, Title: m.Title, Summary: m.Summary,
		ContentMD: m.ContentMD, Category: m.Category,
		UsefulCount: m.UsefulCount, NotUsefulCount: m.NotUsefulCount,
		Status: domain.Status(m.Status),
		CurrentVersion: m.CurrentVersion, CreatedBy: m.CreatedBy, UpdatedBy: m.UpdatedBy,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
		Tags:     []string{},
		Entities: []domain.EntityRef{},
	}
	_ = json.Unmarshal(m.Tags, &out.Tags)
	_ = json.Unmarshal(m.Entities, &out.Entities)
	return out
}

// VersionRepository 版本快照仓储。
type VersionRepository struct {
	db *gorm.DB
}

func NewVersionRepository(db *gorm.DB) *VersionRepository {
	return &VersionRepository{db: db}
}

func (r *VersionRepository) Create(ctx context.Context, v *domain.Version) error {
	if r == nil || r.db == nil {
		return errors.New("knowledge repository is not configured")
	}
	tags, err := marshalJSON(v.Tags)
	if err != nil {
		return err
	}
	m := versionModel{
		VersionID: v.VersionID, DocumentID: v.DocumentID, Version: v.Version,
		Title: v.Title, ContentMD: v.ContentMD, Tags: tags,
		ChangeSummary: v.ChangeSummary, CreatedBy: v.CreatedBy,
	}
	if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	v.CreatedAt = m.CreatedAt
	v.UpdatedAt = m.UpdatedAt
	return nil
}

func (r *VersionRepository) ListByDocument(ctx context.Context, documentID string) ([]domain.Version, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("knowledge repository is not configured")
	}
	var rows []versionModel
	if err := r.db.WithContext(ctx).Where("document_id = ?", strings.TrimSpace(documentID)).
		Order("version DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Version, 0, len(rows))
	for i := range rows {
		out = append(out, toVersionDomain(&rows[i]))
	}
	return out, nil
}

func (r *VersionRepository) GetByVersion(ctx context.Context, documentID string, version int) (*domain.Version, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("knowledge repository is not configured")
	}
	var m versionModel
	if err := r.db.WithContext(ctx).Where("document_id = ? AND version = ?", strings.TrimSpace(documentID), version).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toVersionDomain(&m)
	return &out, nil
}

func toVersionDomain(m *versionModel) domain.Version {
	out := domain.Version{
		VersionID: m.VersionID, DocumentID: m.DocumentID, Version: m.Version,
		Title: m.Title, ContentMD: m.ContentMD, ChangeSummary: m.ChangeSummary,
		CreatedBy: m.CreatedBy, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
		Tags: []string{},
	}
	_ = json.Unmarshal(m.Tags, &out.Tags)
	return out
}

// IncrementFeedback 原子累加反馈计数（批次 W8a）；useful=true 加 useful_count，否则加 not_useful_count。
// 用单条 UPDATE ... SET count = count + 1 避免读改写并发丢失。
func (r *DocumentRepository) IncrementFeedback(ctx context.Context, documentID string, useful bool) error {
	if r == nil || r.db == nil {
		return errors.New("knowledge repository is not configured")
	}
	column := "useful_count"
	if !useful {
		column = "not_useful_count"
	}
	result := r.db.WithContext(ctx).Model(&documentModel{}).
		Where("document_id = ?", strings.TrimSpace(documentID)).
		Update(column, gorm.Expr(column+" + 1"))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}
