package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

// 编织批次仓储（adr-huawei-native-first-sync W3，迁移 0120）。

type topologyWeaveRunModel struct {
	database.BaseModel
	RunID               string     `gorm:"column:run_id;type:varchar(36);not null"`
	TriggerType         string     `gorm:"column:trigger_type;type:varchar(16);not null"`
	Status              string     `gorm:"column:status;type:varchar(16);not null;default:running"`
	ProviderID          string     `gorm:"column:provider_id;type:varchar(64);not null;default:''"`
	Model               string     `gorm:"column:model;type:varchar(128);not null;default:''"`
	ResourceCount       int        `gorm:"column:resource_count;not null;default:0"`
	BatchCount          int        `gorm:"column:batch_count;not null;default:0"`
	BatchOffset         int        `gorm:"column:batch_offset;not null;default:0"`
	BatchesCompleted    int        `gorm:"column:batches_completed;not null;default:0"`
	BatchesFailed       int        `gorm:"column:batches_failed;not null;default:0"`
	BatchesCapped       int        `gorm:"column:batches_capped;not null;default:0"`
	TokensUsed          int        `gorm:"column:tokens_used;not null;default:0"`
	EdgesVerified       int        `gorm:"column:edges_verified;not null;default:0"`
	EdgesInferred       int        `gorm:"column:edges_inferred;not null;default:0"`
	EdgesHypothesis     int        `gorm:"column:edges_hypothesis;not null;default:0"`
	EdgesDroppedInvalid int        `gorm:"column:edges_dropped_invalid;not null;default:0"`
	EdgesConflictYield  int        `gorm:"column:edges_conflict_yield;not null;default:0"`
	EdgesAlreadyPresent int        `gorm:"column:edges_already_present;not null;default:0"`
	Message             string     `gorm:"column:message;type:varchar(512);not null;default:''"`
	TriggeredBy         string     `gorm:"column:triggered_by;type:varchar(64);not null;default:''"`
	StartedAt           time.Time  `gorm:"column:started_at;not null"`
	FinishedAt          *time.Time `gorm:"column:finished_at"`
	RolledBackAt        *time.Time `gorm:"column:rolled_back_at"`
	RolledBackBy        string     `gorm:"column:rolled_back_by;type:varchar(64);not null;default:''"`
}

func (topologyWeaveRunModel) TableName() string { return "asset_topology_weave_run" }

// WeaveRunRepository 编织批次 GORM 仓储。
type WeaveRunRepository struct {
	db *gorm.DB
}

func NewWeaveRunRepository(db *gorm.DB) *WeaveRunRepository {
	return &WeaveRunRepository{db: db}
}

func (r *WeaveRunRepository) Create(ctx context.Context, run *domain.TopologyWeaveRun) error {
	if r == nil || r.db == nil {
		return errors.New("asset weave run repository is not configured")
	}
	if run == nil {
		return errors.New("topology weave run is nil")
	}
	m := toWeaveRunModel(run)
	if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	run.CreatedAt = m.CreatedAt
	run.UpdatedAt = m.UpdatedAt
	return nil
}

func (r *WeaveRunRepository) Update(ctx context.Context, run *domain.TopologyWeaveRun) error {
	if r == nil || r.db == nil {
		return errors.New("asset weave run repository is not configured")
	}
	if run == nil || strings.TrimSpace(run.RunID) == "" {
		return errors.New("topology weave run is nil")
	}
	m := toWeaveRunModel(run)
	// 按 run_id 全量更新计数字段；message 超宽按字符截断（与列宽 512 对齐）。
	m.Message = truncateWeaveRunMessage(m.Message)
	result := r.db.WithContext(ctx).Model(&topologyWeaveRunModel{}).
		Where("run_id = ?", run.RunID).
		Updates(map[string]any{
			"status":                m.Status,
			"provider_id":           m.ProviderID,
			"model":                 m.Model,
			"resource_count":        m.ResourceCount,
			"batch_count":           m.BatchCount,
			"batch_offset":          m.BatchOffset,
			"batches_completed":     m.BatchesCompleted,
			"batches_failed":        m.BatchesFailed,
			"batches_capped":        m.BatchesCapped,
			"tokens_used":           m.TokensUsed,
			"edges_verified":        m.EdgesVerified,
			"edges_inferred":        m.EdgesInferred,
			"edges_hypothesis":      m.EdgesHypothesis,
			"edges_dropped_invalid": m.EdgesDroppedInvalid,
			"edges_conflict_yield":  m.EdgesConflictYield,
			"edges_already_present": m.EdgesAlreadyPresent,
			"message":               m.Message,
			"finished_at":           m.FinishedAt,
			"updated_at":            time.Now().UTC(),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// MarkRolledBack 在批次行上留痕回滚动作（W5）。与 Update 分离是有意的：
// 管道收尾的计数器全量更新不得触碰回滚列，否则并发/乱序会把回滚状态抹掉。
// 已回滚批次重复标记时覆盖为最新操作者与时间——幂等且如实反映最后一次动作。
func (r *WeaveRunRepository) MarkRolledBack(ctx context.Context, runID, userID string, at time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("asset weave run repository is not configured")
	}
	result := r.db.WithContext(ctx).Model(&topologyWeaveRunModel{}).
		Where("run_id = ?", strings.TrimSpace(runID)).
		Updates(map[string]any{
			"rolled_back_at": at.UTC(),
			"rolled_back_by": strings.TrimSpace(userID),
			"updated_at":     time.Now().UTC(),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *WeaveRunRepository) GetByID(ctx context.Context, runID string) (*domain.TopologyWeaveRun, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset weave run repository is not configured")
	}
	var m topologyWeaveRunModel
	if err := r.db.WithContext(ctx).Where("run_id = ?", strings.TrimSpace(runID)).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toWeaveRunDomain(&m)
	return &out, nil
}

func (r *WeaveRunRepository) List(ctx context.Context, filter domain.WeaveRunFilter) ([]domain.TopologyWeaveRun, int64, error) {
	if r == nil || r.db == nil {
		return nil, 0, errors.New("asset weave run repository is not configured")
	}
	q := r.db.WithContext(ctx).Model(&topologyWeaveRunModel{})
	if status := strings.TrimSpace(filter.Status); status != "" {
		q = q.Where("status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	var models []topologyWeaveRunModel
	if err := q.Order("created_at DESC, id DESC").Limit(limit).Offset(filter.Offset).Find(&models).Error; err != nil {
		return nil, 0, err
	}
	out := make([]domain.TopologyWeaveRun, 0, len(models))
	for i := range models {
		out = append(out, toWeaveRunDomain(&models[i]))
	}
	return out, total, nil
}

// LatestFinishedByTrigger 返回指定触发渠道最近一个已结束批次（按 started_at/id 倒序），
// 排除当前运行批次；周期容量窗轮转据此推进起始偏移。
func (r *WeaveRunRepository) LatestFinishedByTrigger(ctx context.Context, triggerType, excludeRunID string) (*domain.TopologyWeaveRun, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset weave run repository is not configured")
	}
	triggerType = strings.TrimSpace(triggerType)
	if triggerType == "" {
		return nil, domain.ErrNotFound
	}
	q := r.db.WithContext(ctx).Model(&topologyWeaveRunModel{}).
		Where("trigger_type = ? AND status IN ?", triggerType, []string{domain.WeaveRunStatusSuccess, domain.WeaveRunStatusFailed})
	if exclude := strings.TrimSpace(excludeRunID); exclude != "" {
		q = q.Where("run_id <> ?", exclude)
	}
	var m topologyWeaveRunModel
	if err := q.Order("started_at DESC, id DESC").First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toWeaveRunDomain(&m)
	return &out, nil
}

func toWeaveRunModel(run *domain.TopologyWeaveRun) topologyWeaveRunModel {
	return topologyWeaveRunModel{
		RunID:               strings.TrimSpace(run.RunID),
		TriggerType:         strings.TrimSpace(run.TriggerType),
		Status:              strings.TrimSpace(run.Status),
		ProviderID:          strings.TrimSpace(run.ProviderID),
		Model:               strings.TrimSpace(run.Model),
		ResourceCount:       run.ResourceCount,
		BatchCount:          run.BatchCount,
		BatchOffset:         run.BatchOffset,
		BatchesCompleted:    run.BatchesCompleted,
		BatchesFailed:       run.BatchesFailed,
		BatchesCapped:       run.BatchesCapped,
		TokensUsed:          run.TokensUsed,
		EdgesVerified:       run.EdgesVerified,
		EdgesInferred:       run.EdgesInferred,
		EdgesHypothesis:     run.EdgesHypothesis,
		EdgesDroppedInvalid: run.EdgesDroppedInvalid,
		EdgesConflictYield:  run.EdgesConflictYield,
		EdgesAlreadyPresent: run.EdgesAlreadyPresent,
		Message:             truncateWeaveRunMessage(run.Message),
		TriggeredBy:         strings.TrimSpace(run.TriggeredBy),
		StartedAt:           run.StartedAt,
		FinishedAt:          run.FinishedAt,
	}
}

func toWeaveRunDomain(m *topologyWeaveRunModel) domain.TopologyWeaveRun {
	return domain.TopologyWeaveRun{
		RunID:               m.RunID,
		TriggerType:         m.TriggerType,
		Status:              m.Status,
		ProviderID:          m.ProviderID,
		Model:               m.Model,
		ResourceCount:       m.ResourceCount,
		BatchCount:          m.BatchCount,
		BatchOffset:         m.BatchOffset,
		BatchesCompleted:    m.BatchesCompleted,
		BatchesFailed:       m.BatchesFailed,
		BatchesCapped:       m.BatchesCapped,
		TokensUsed:          m.TokensUsed,
		EdgesVerified:       m.EdgesVerified,
		EdgesInferred:       m.EdgesInferred,
		EdgesHypothesis:     m.EdgesHypothesis,
		EdgesDroppedInvalid: m.EdgesDroppedInvalid,
		EdgesConflictYield:  m.EdgesConflictYield,
		EdgesAlreadyPresent: m.EdgesAlreadyPresent,
		Message:             m.Message,
		TriggeredBy:         m.TriggeredBy,
		StartedAt:           m.StartedAt,
		FinishedAt:          m.FinishedAt,
		RolledBackAt:        m.RolledBackAt,
		RolledBackBy:        m.RolledBackBy,
		CreatedAt:           m.CreatedAt,
		UpdatedAt:           m.UpdatedAt,
	}
}

// truncateWeaveRunMessage 按字符截断批次摘要（列宽 512 兜底；中文等多字节字符按 rune 计）。
func truncateWeaveRunMessage(value string) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= 512 {
		return string(runes)
	}
	return string(runes[:512])
}
