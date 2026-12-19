package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

type resourceRelationModel struct {
	database.BaseModel
	RelationID        string     `gorm:"column:relation_id;type:varchar(36);not null"`
	SourceResourceID  string     `gorm:"column:source_resource_id;type:varchar(36);not null"`
	TargetResourceID  string     `gorm:"column:target_resource_id;type:varchar(36);not null"`
	RelationType      string     `gorm:"column:relation_type;type:varchar(32);not null"`
	Origin            string     `gorm:"column:origin;type:varchar(32);not null"`
	TrustLevel        string     `gorm:"column:trust_level;type:varchar(4);not null;default:'T4'"`
	EvidenceRefs      []byte     `gorm:"column:evidence_refs;type:jsonb;not null;default:'[]'::jsonb"`
	DecidedBy         string     `gorm:"column:decided_by;type:varchar(64);not null;default:''"`
	AutomationBatchID string     `gorm:"column:automation_batch_id;type:varchar(36);not null;default:''"`
	Confidence        *float64   `gorm:"column:confidence"`
	ReasoningSummary  string     `gorm:"column:reasoning_summary;type:varchar(200);not null;default:''"`
	AIRunID           string     `gorm:"column:ai_run_id;type:varchar(36);not null;default:''"`
	VerifiedAt        *time.Time `gorm:"column:verified_at"`
}

func (resourceRelationModel) TableName() string { return "asset_resource_relation" }

type ResourceRelationRepository struct {
	db *gorm.DB
}

func NewResourceRelationRepository(db *gorm.DB) *ResourceRelationRepository {
	return &ResourceRelationRepository{db: db}
}

func (r *ResourceRelationRepository) Create(ctx context.Context, relation *domain.ResourceRelation) error {
	if r == nil || r.db == nil {
		return errors.New("asset resource relation repository is not configured")
	}
	if relation == nil {
		return errors.New("resource relation is nil")
	}
	evidenceRefs, err := marshalRelationEvidenceRefs(relation.EvidenceRefs)
	if err != nil {
		return err
	}
	model := resourceRelationModel{
		RelationID:        relation.ID,
		SourceResourceID:  relation.SourceResourceID,
		TargetResourceID:  relation.TargetResourceID,
		RelationType:      relation.RelationType,
		Origin:            relation.Origin,
		TrustLevel:        normalizeRelationTrustLevel(relation.TrustLevel, relation.Origin),
		EvidenceRefs:      evidenceRefs,
		DecidedBy:         strings.TrimSpace(relation.DecidedBy),
		AutomationBatchID: strings.TrimSpace(relation.AutomationBatchID),
		Confidence:        relation.Confidence,
		ReasoningSummary:  truncateRelationReasoningSummary(relation.ReasoningSummary),
		AIRunID:           strings.TrimSpace(relation.AIRunID),
		VerifiedAt:        relation.VerifiedAt,
	}
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	relation.CreatedAt = model.CreatedAt
	relation.UpdatedAt = model.UpdatedAt
	return nil
}

func (r *ResourceRelationRepository) GetByID(ctx context.Context, id string) (*domain.ResourceRelation, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource relation repository is not configured")
	}
	var model resourceRelationModel
	if err := r.db.WithContext(ctx).Where("relation_id = ?", id).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	relation := toResourceRelationDomain(&model)
	return &relation, nil
}

func (r *ResourceRelationRepository) Delete(ctx context.Context, id string) error {
	if r == nil || r.db == nil {
		return errors.New("asset resource relation repository is not configured")
	}
	result := r.db.WithContext(ctx).Where("relation_id = ?", id).Delete(&resourceRelationModel{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *ResourceRelationRepository) ListByResourceIDs(ctx context.Context, resourceIDs []string) ([]domain.ResourceRelation, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource relation repository is not configured")
	}
	if len(resourceIDs) == 0 {
		return []domain.ResourceRelation{}, nil
	}
	var rows []resourceRelationModel
	if err := r.db.WithContext(ctx).
		Where("source_resource_id IN ? OR target_resource_id IN ?", resourceIDs, resourceIDs).
		Order("created_at ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.ResourceRelation, 0, len(rows))
	for i := range rows {
		out = append(out, toResourceRelationDomain(&rows[i]))
	}
	return out, nil
}

// ListByOrigin 按写入渠道分页扫描（W5 生命周期 worker 扫描 ai_weave 边）。
// 按 id 升序确定性排序——重验/重放对比要求输入顺序稳定。
func (r *ResourceRelationRepository) ListByOrigin(ctx context.Context, origin string, limit, offset int) ([]domain.ResourceRelation, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource relation repository is not configured")
	}
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return []domain.ResourceRelation{}, nil
	}
	if limit <= 0 {
		limit = 200
	}
	query := r.db.WithContext(ctx).Where("origin = ?", origin).Order("id ASC").Limit(limit)
	if offset > 0 {
		query = query.Offset(offset)
	}
	var rows []resourceRelationModel
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.ResourceRelation, 0, len(rows))
	for i := range rows {
		out = append(out, toResourceRelationDomain(&rows[i]))
	}
	return out, nil
}

// UpdateTrustAndEvidence 只更新信任级/证据引用/达到时间——生命周期 worker 升降档
// 的专用写入通道；map 更新绕过 hook 故手动维护 updated_at（与批次仓储先例一致）。
func (r *ResourceRelationRepository) UpdateTrustAndEvidence(ctx context.Context, id, trustLevel string, evidenceRefs []string, verifiedAt *time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("asset resource relation repository is not configured")
	}
	encoded, err := marshalRelationEvidenceRefs(evidenceRefs)
	if err != nil {
		return err
	}
	updates := map[string]any{
		"trust_level":   strings.TrimSpace(trustLevel),
		"evidence_refs": encoded,
		"verified_at":   verifiedAt,
		"updated_at":    time.Now().UTC(),
	}
	result := r.db.WithContext(ctx).Model(&resourceRelationModel{}).Where("relation_id = ?", id).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteByAIRunID 删除指定编织批次产出的全部边（W5 批次回滚）；返回删除行数。
// 0 行不是错误——批次可能本就没有产出边（或已被重复回滚），回滚幂等。
func (r *ResourceRelationRepository) DeleteByAIRunID(ctx context.Context, aiRunID string) (int64, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("asset resource relation repository is not configured")
	}
	aiRunID = strings.TrimSpace(aiRunID)
	if aiRunID == "" {
		return 0, nil
	}
	result := r.db.WithContext(ctx).Where("ai_run_id = ?", aiRunID).Delete(&resourceRelationModel{})
	if result.Error != nil {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}

func (r *ResourceRelationRepository) CountByResourceID(ctx context.Context, resourceID string) (int64, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("asset resource relation repository is not configured")
	}
	var count int64
	if err := r.db.WithContext(ctx).Model(&resourceRelationModel{}).
		Where("source_resource_id = ? OR target_resource_id = ?", resourceID, resourceID).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func toResourceRelationDomain(model *resourceRelationModel) domain.ResourceRelation {
	return domain.ResourceRelation{
		ID:                model.RelationID,
		SourceResourceID:  model.SourceResourceID,
		TargetResourceID:  model.TargetResourceID,
		RelationType:      model.RelationType,
		Origin:            model.Origin,
		TrustLevel:        normalizeRelationTrustLevel(model.TrustLevel, model.Origin),
		EvidenceRefs:      unmarshalRelationEvidenceRefs(model.EvidenceRefs),
		DecidedBy:         model.DecidedBy,
		AutomationBatchID: model.AutomationBatchID,
		Confidence:        model.Confidence,
		ReasoningSummary:  model.ReasoningSummary,
		AIRunID:           model.AIRunID,
		VerifiedAt:        model.VerifiedAt,
		CreatedAt:         model.CreatedAt,
		UpdatedAt:         model.UpdatedAt,
	}
}

// normalizeRelationTrustLevel 空级别按写入渠道推导默认值（adr-cmdb-trust-provenance 决策 2）。
func normalizeRelationTrustLevel(level, origin string) string {
	level = strings.TrimSpace(level)
	if domain.IsTrustLevel(level) {
		return level
	}
	return domain.DefaultTrustForRelationOrigin(origin)
}

// marshalRelationEvidenceRefs 序列化证据 ID 列表；超过 10 条截断（与候选表口径一致）。
func marshalRelationEvidenceRefs(values []string) ([]byte, error) {
	if len(values) == 0 {
		return []byte("[]"), nil
	}
	if len(values) > 10 {
		values = values[:10]
	}
	return json.Marshal(values)
}

// truncateRelationReasoningSummary 按字符截断到 VARCHAR(200) 存储边界
// （adr-huawei-native-first-sync §3.4 上限 200 字符；PG VARCHAR 按字符计数，必须 rune 安全）。
func truncateRelationReasoningSummary(value string) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) > 200 {
		runes = runes[:200]
	}
	return string(runes)
}

func unmarshalRelationEvidenceRefs(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	out := []string{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil
	}
	return out
}
