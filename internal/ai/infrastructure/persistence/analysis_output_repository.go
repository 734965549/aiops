package persistence

import (
	"context"
	"errors"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type analysisOutputModel struct {
	database.BaseModel
	OutputID          string     `gorm:"column:output_id;type:varchar(64);uniqueIndex;not null"`
	RunType           string     `gorm:"column:run_type;type:varchar(32);not null"`
	RunID             string     `gorm:"column:run_id;type:varchar(64);not null"`
	UserID            string     `gorm:"column:user_id;type:varchar(64);not null;default:''"`
	AlertID           string     `gorm:"column:alert_id;type:varchar(64);not null;default:''"`
	SessionID         string     `gorm:"column:session_id;type:varchar(64);not null;default:''"`
	MessageID         string     `gorm:"column:message_id;type:varchar(64);not null;default:''"`
	TraceID           string     `gorm:"column:trace_id;type:varchar(128);not null;default:''"`
	ProviderID        string     `gorm:"column:provider_id;type:varchar(64);not null;default:''"`
	ProviderName      string     `gorm:"column:provider_name;type:varchar(128);not null;default:''"`
	Model             string     `gorm:"column:model;type:varchar(128);not null;default:''"`
	PromptVersion     string     `gorm:"column:prompt_version;type:varchar(64);not null;default:''"`
	Status            string     `gorm:"column:status;type:varchar(32);not null;default:''"`
	WindowStart       *time.Time `gorm:"column:window_start"`
	WindowEnd         *time.Time `gorm:"column:window_end"`
	RawOutput         []byte     `gorm:"column:raw_output;type:jsonb"`
	RawOutputHash     string     `gorm:"column:raw_output_hash;type:varchar(64);not null;default:''"`
	FinalAnswer       []byte     `gorm:"column:final_answer;type:jsonb"`
	FinalAnswerHash   string     `gorm:"column:final_answer_hash;type:varchar(64);not null;default:''"`
	Validation        []byte     `gorm:"column:validation;type:jsonb"`
	EvidenceRefs      []byte     `gorm:"column:evidence_refs;type:jsonb"`
	Coverage          []byte     `gorm:"column:coverage;type:jsonb"`
	OutputBytes       int        `gorm:"column:output_bytes;not null;default:0"`
	Truncated         bool       `gorm:"column:truncated;not null;default:false"`
	OutputPurgedAt    *time.Time `gorm:"column:output_purged_at"`
	OutputPurgeReason string     `gorm:"column:output_purge_reason;type:varchar(32);not null;default:''"`
}

func (analysisOutputModel) TableName() string { return "ai_analysis_output" }

// AnalysisOutputRepository 是 ai_analysis_output 的 GORM 实现。
type AnalysisOutputRepository struct {
	db *gorm.DB
}

func NewAnalysisOutputRepository(db *gorm.DB) *AnalysisOutputRepository {
	return &AnalysisOutputRepository{db: db}
}

func (r *AnalysisOutputRepository) Save(ctx context.Context, output *domain.AnalysisOutput) error {
	if r == nil || r.db == nil {
		return errors.New("ai analysis output repository is not configured")
	}
	if output == nil || output.OutputID == "" || output.RunType == "" || output.RunID == "" {
		return errors.New("analysis output id, run type and run id are required")
	}
	row := analysisOutputModel{
		OutputID: output.OutputID, RunType: output.RunType, RunID: output.RunID,
		UserID: output.UserID, AlertID: output.AlertID, SessionID: output.SessionID,
		MessageID: output.MessageID, TraceID: output.TraceID,
		ProviderID: output.ProviderID, ProviderName: output.ProviderName,
		Model: output.Model, PromptVersion: output.PromptVersion, Status: output.Status,
		WindowStart: output.WindowStart, WindowEnd: output.WindowEnd,
		RawOutput: output.RawOutput, RawOutputHash: output.RawOutputHash,
		FinalAnswer: output.FinalAnswer, FinalAnswerHash: output.FinalAnswerHash,
		Validation: output.Validation, EvidenceRefs: output.EvidenceRefs, Coverage: output.Coverage,
		OutputBytes: output.OutputBytes, Truncated: output.Truncated,
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "run_type"}, {Name: "run_id"}}, DoNothing: true,
	}).Create(&row).Error
}

func (r *AnalysisOutputRepository) ContentBytes(ctx context.Context) (int64, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("ai analysis output repository is not configured")
	}
	var total int64
	err := r.db.WithContext(ctx).Raw(
		"SELECT COALESCE(SUM(COALESCE(octet_length(raw_output::text), 0) + COALESCE(octet_length(final_answer::text), 0)), 0) FROM ai_analysis_output WHERE raw_output IS NOT NULL OR final_answer IS NOT NULL",
	).Scan(&total).Error
	return total, err
}

func (r *AnalysisOutputRepository) ListExpiredOutputs(ctx context.Context, cutoff time.Time, limit int) ([]domain.AnalysisOutputCandidate, error) {
	return r.listOutputCandidates(ctx, cutoff, limit)
}

func (r *AnalysisOutputRepository) ListOldestOutputs(ctx context.Context, limit int) ([]domain.AnalysisOutputCandidate, error) {
	return r.listOutputCandidates(ctx, time.Time{}, limit)
}

func (r *AnalysisOutputRepository) listOutputCandidates(ctx context.Context, cutoff time.Time, limit int) ([]domain.AnalysisOutputCandidate, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("ai analysis output repository is not configured")
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	query := r.db.WithContext(ctx).Model(&analysisOutputModel{}).
		Select("output_id, COALESCE(octet_length(raw_output::text), 0) + COALESCE(octet_length(final_answer::text), 0) AS bytes").
		Where("raw_output IS NOT NULL OR final_answer IS NOT NULL").
		Order("created_at ASC, id ASC").Limit(limit)
	if !cutoff.IsZero() {
		query = query.Where("created_at < ?", cutoff)
	}
	var rows []domain.AnalysisOutputCandidate
	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *AnalysisOutputRepository) PurgeOutputs(ctx context.Context, outputIDs []string, reason string, now time.Time) (int, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("ai analysis output repository is not configured")
	}
	if len(outputIDs) == 0 {
		return 0, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	res := r.db.WithContext(ctx).Model(&analysisOutputModel{}).
		Where("output_id IN ? AND (raw_output IS NOT NULL OR final_answer IS NOT NULL)", outputIDs).
		Updates(map[string]any{
			"raw_output": nil, "final_answer": nil,
			"output_purged_at": now.UTC(), "output_purge_reason": reason,
			"updated_at": now.UTC(),
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}
