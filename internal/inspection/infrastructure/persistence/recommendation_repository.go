package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/734965549/aiops/internal/inspection/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

type recommendationModel struct {
	database.BaseModel
	RecommendationID    string     `gorm:"column:recommendation_id;type:varchar(64);uniqueIndex;not null"`
	FindingID           string     `gorm:"column:finding_id;type:varchar(64);not null;index"`
	RunID               string     `gorm:"column:run_id;type:varchar(64);not null;index"`
	Title               string     `gorm:"column:title;type:varchar(256);not null"`
	Reason              string     `gorm:"column:reason;type:text;not null;default:''"`
	SuggestedAction     string     `gorm:"column:suggested_action;type:text;not null;default:''"`
	RiskLevel           string     `gorm:"column:risk_level;type:varchar(16);not null"`
	Status              string     `gorm:"column:status;type:varchar(16);not null;default:'open'"`
	CanCreateExecution  bool       `gorm:"column:can_create_execution;not null;default:false"`
	Confidence          float64    `gorm:"column:confidence;not null;default:0"`
	Uncertainty         string     `gorm:"column:uncertainty;type:varchar(512);not null;default:''"`
	Steps               []byte     `gorm:"column:steps;type:jsonb;not null"`
	Impact              string     `gorm:"column:impact;type:text;not null;default:''"`
	Verification        string     `gorm:"column:verification;type:text;not null;default:''"`
	Rollback            string     `gorm:"column:rollback;type:text;not null;default:''"`
	ExpectedEffect      string     `gorm:"column:expected_effect;type:text;not null;default:''"`
	TaskID              string     `gorm:"column:task_id;type:varchar(64);not null;default:''"`
	ExecutionStatus     string     `gorm:"column:execution_status;type:varchar(16);not null;default:''"`
	ExecutionFinishedAt *time.Time `gorm:"column:execution_finished_at"`
	RunbookTemplateID   string     `gorm:"column:runbook_template_id;type:varchar(64);not null;default:''"`
	KnowledgeDocumentID string     `gorm:"column:knowledge_document_id;type:varchar(64);not null;default:''"`
	EffectStatus        string     `gorm:"column:effect_status;type:varchar(16);not null;default:''"`
	EffectNote          string     `gorm:"column:effect_note;type:text;not null;default:''"`
	EffectVerifiedBy    string     `gorm:"column:effect_verified_by;type:varchar(64);not null;default:''"`
	EffectVerifiedAt    *time.Time `gorm:"column:effect_verified_at"`
}

func (recommendationModel) TableName() string { return "inspection_recommendation" }

type RecommendationRepository struct {
	db *gorm.DB
}

func NewRecommendationRepository(db *gorm.DB) *RecommendationRepository {
	return &RecommendationRepository{db: db}
}

func (r *RecommendationRepository) CreateBatch(ctx context.Context, recs []domain.Recommendation) error {
	if r == nil || r.db == nil {
		return errors.New("inspection recommendation repository is not configured")
	}
	if len(recs) == 0 {
		return nil
	}
	models := make([]recommendationModel, 0, len(recs))
	for i := range recs {
		m, err := toRecommendationModel(&recs[i])
		if err != nil {
			return err
		}
		models = append(models, m)
	}
	return database.MapUniqueViolation(r.db.WithContext(ctx).Create(&models).Error, domain.ErrAlreadyExists)
}

func (r *RecommendationRepository) ListByRunID(ctx context.Context, runID string) ([]domain.Recommendation, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("inspection recommendation repository is not configured")
	}
	var rows []recommendationModel
	if err := r.db.WithContext(ctx).Where("run_id = ?", runID).Order("created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return fromRecommendationModels(rows)
}

func (r *RecommendationRepository) ListByFindingID(ctx context.Context, findingID string) ([]domain.Recommendation, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("inspection recommendation repository is not configured")
	}
	var rows []recommendationModel
	if err := r.db.WithContext(ctx).Where("finding_id = ?", findingID).Order("created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return fromRecommendationModels(rows)
}

func (r *RecommendationRepository) GetByID(ctx context.Context, recommendationID string) (*domain.Recommendation, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("inspection recommendation repository is not configured")
	}
	var m recommendationModel
	err := r.db.WithContext(ctx).Where("recommendation_id = ?", recommendationID).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rec := fromRecommendationModel(&m)
	return &rec, nil
}

func (r *RecommendationRepository) Update(ctx context.Context, rec *domain.Recommendation) error {
	if r == nil || r.db == nil {
		return errors.New("inspection recommendation repository is not configured")
	}
	if rec == nil {
		return domain.ErrInvalidArgument
	}
	m, err := toRecommendationModel(rec)
	if err != nil {
		return err
	}
	now := time.Now()
	res := r.db.WithContext(ctx).Model(&recommendationModel{}).Where("recommendation_id = ?", rec.RecommendationID).Updates(map[string]any{
		"status": m.Status, "title": m.Title, "reason": m.Reason, "suggested_action": m.SuggestedAction,
		"task_id": m.TaskID, "execution_status": m.ExecutionStatus, "execution_finished_at": m.ExecutionFinishedAt,
		"runbook_template_id": m.RunbookTemplateID, "knowledge_document_id": m.KnowledgeDocumentID,
		"effect_status": m.EffectStatus, "effect_note": m.EffectNote,
		"effect_verified_by": m.EffectVerifiedBy, "effect_verified_at": m.EffectVerifiedAt,
		"updated_at": now,
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	rec.UpdatedAt = now
	return nil
}

func toRecommendationModel(r *domain.Recommendation) (recommendationModel, error) {
	steps := r.Solution.Steps
	if steps == nil {
		steps = []string{}
	}
	rawSteps, err := marshalJSON(steps)
	if err != nil {
		return recommendationModel{}, err
	}
	return recommendationModel{
		RecommendationID: r.RecommendationID, FindingID: r.FindingID, RunID: r.RunID,
		Title: r.Title, Reason: r.Reason, SuggestedAction: r.SuggestedAction,
		RiskLevel: string(r.RiskLevel), Status: string(r.Status),
		CanCreateExecution: r.CanCreateExecution, Confidence: r.Confidence, Uncertainty: r.Uncertainty,
		Steps: rawSteps, Impact: r.Solution.Impact, Verification: r.Solution.Verification,
		Rollback: r.Solution.Rollback, ExpectedEffect: r.Solution.ExpectedEffect,
		TaskID: r.TaskID, ExecutionStatus: r.ExecutionStatus, ExecutionFinishedAt: r.ExecutionFinishedAt,
		RunbookTemplateID: r.RunbookTemplateID, KnowledgeDocumentID: r.KnowledgeDocumentID,
		EffectStatus: string(r.Effect.Status), EffectNote: r.Effect.Note,
		EffectVerifiedBy: r.Effect.VerifiedBy, EffectVerifiedAt: r.Effect.VerifiedAt,
	}, nil
}

func fromRecommendationModel(m *recommendationModel) domain.Recommendation {
	var steps []string
	if len(m.Steps) > 0 {
		_ = json.Unmarshal(m.Steps, &steps)
	}
	return domain.Recommendation{
		RecommendationID: m.RecommendationID, FindingID: m.FindingID, RunID: m.RunID,
		Title: m.Title, Reason: m.Reason, SuggestedAction: m.SuggestedAction,
		RiskLevel: domain.RiskLevel(m.RiskLevel), Status: domain.RecommendationStatus(m.Status),
		CanCreateExecution: m.CanCreateExecution, Confidence: m.Confidence, Uncertainty: m.Uncertainty,
		Solution: domain.RecommendationSolution{
			Steps: steps, Impact: m.Impact, Verification: m.Verification,
			Rollback: m.Rollback, ExpectedEffect: m.ExpectedEffect,
		},
		TaskID: m.TaskID, ExecutionStatus: m.ExecutionStatus, ExecutionFinishedAt: m.ExecutionFinishedAt,
		RunbookTemplateID: m.RunbookTemplateID, KnowledgeDocumentID: m.KnowledgeDocumentID,
		Effect: domain.RecommendationEffect{
			Status: domain.RecommendationEffectStatus(m.EffectStatus), Note: m.EffectNote,
			VerifiedBy: m.EffectVerifiedBy, VerifiedAt: m.EffectVerifiedAt,
		},
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

func fromRecommendationModels(rows []recommendationModel) ([]domain.Recommendation, error) {
	out := make([]domain.Recommendation, 0, len(rows))
	for i := range rows {
		out = append(out, fromRecommendationModel(&rows[i]))
	}
	return out, nil
}
