// Package persistence 用 GORM 实现知识分类仓储，映射 kb_category 表（批次 W8a）。
package persistence

import (
	"context"
	"errors"
	"strings"

	"github.com/734965549/aiops/internal/knowledge/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

type categoryModel struct {
	database.BaseModel
	CategoryID  string `gorm:"column:category_id;type:varchar(36);uniqueIndex;not null"`
	Name        string `gorm:"column:name;type:varchar(128);uniqueIndex;not null"`
	Description string `gorm:"column:description;type:varchar(512);not null;default:''"`
	Enabled     bool   `gorm:"column:enabled;not null;default:true"`
	SortOrder   int    `gorm:"column:sort_order;not null;default:0"`
	CreatedBy   string `gorm:"column:created_by;type:varchar(36);not null;default:''"`
}

func (categoryModel) TableName() string { return "kb_category" }

// CategoryRepository GORM 仓储。
type CategoryRepository struct {
	db *gorm.DB
}

func NewCategoryRepository(db *gorm.DB) *CategoryRepository {
	return &CategoryRepository{db: db}
}

func (r *CategoryRepository) Create(ctx context.Context, category *domain.Category) error {
	if r == nil || r.db == nil {
		return errors.New("knowledge category repository is not configured")
	}
	m := categoryModel{
		CategoryID: category.CategoryID, Name: category.Name,
		Description: category.Description, Enabled: category.Enabled,
		SortOrder: category.SortOrder, CreatedBy: category.CreatedBy,
	}
	if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	category.CreatedAt = m.CreatedAt
	category.UpdatedAt = m.UpdatedAt
	return nil
}

func (r *CategoryRepository) GetByName(ctx context.Context, name string) (*domain.Category, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("knowledge category repository is not configured")
	}
	var m categoryModel
	if err := r.db.WithContext(ctx).Where("name = ?", strings.TrimSpace(name)).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return toCategoryDomain(&m), nil
}

func (r *CategoryRepository) List(ctx context.Context, enabledOnly bool) ([]domain.Category, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("knowledge category repository is not configured")
	}
	q := r.db.WithContext(ctx)
	if enabledOnly {
		q = q.Where("enabled = ?", true)
	}
	var rows []categoryModel
	if err := q.Order("sort_order ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Category, 0, len(rows))
	for i := range rows {
		out = append(out, *toCategoryDomain(&rows[i]))
	}
	return out, nil
}

func toCategoryDomain(m *categoryModel) *domain.Category {
	return &domain.Category{
		CategoryID: m.CategoryID, Name: m.Name, Description: m.Description,
		Enabled: m.Enabled, SortOrder: m.SortOrder, CreatedBy: m.CreatedBy,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}
