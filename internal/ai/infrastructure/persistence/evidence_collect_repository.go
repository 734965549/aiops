package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type evidenceCollectJobModel struct {
	database.BaseModel
	JobID           string     `gorm:"column:job_id;type:varchar(64);uniqueIndex;not null"`
	AlertID         string     `gorm:"column:alert_id;type:varchar(64);not null;index"`
	LifecycleSeq    int        `gorm:"column:lifecycle_seq;not null"`
	OccurrenceCount int        `gorm:"column:occurrence_count;not null"`
	Collector       string     `gorm:"column:collector;type:varchar(64);not null"`
	Timing          string     `gorm:"column:timing;type:varchar(32);not null"`
	DedupKey        string     `gorm:"column:dedup_key;type:varchar(255);uniqueIndex;not null"`
	QueryParams     []byte     `gorm:"column:query_params;type:jsonb"`
	Status          string     `gorm:"column:status;type:varchar(16);not null;default:'pending'"`
	Reason          string     `gorm:"column:reason;type:varchar(512);not null;default:''"`
	EvidenceID      string     `gorm:"column:evidence_id;type:varchar(64);not null;default:''"`
	Attempts        int        `gorm:"column:attempts;not null;default:0"`
	RunAfter        *time.Time `gorm:"column:run_after"`
	StartedAt       *time.Time `gorm:"column:started_at"`
	FinishedAt      *time.Time `gorm:"column:finished_at"`
}

func (evidenceCollectJobModel) TableName() string { return "ai_evidence_collect_job" }

type EvidenceCollectJobRepository struct {
	db *gorm.DB
}

func NewEvidenceCollectJobRepository(db *gorm.DB) *EvidenceCollectJobRepository {
	return &EvidenceCollectJobRepository{db: db}
}

func (r *EvidenceCollectJobRepository) Enqueue(ctx context.Context, job *aiapp.EvidenceCollectJob) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("evidence collect job repository is not configured")
	}
	var querySource any = job.Query
	if job.Collector == aiapp.EvidenceCollectCollectorMetricRecoveryV1 && job.MetricQuery != nil {
		querySource = *job.MetricQuery
	} else if job.Collector == aiapp.EvidenceCollectCollectorPostgresV2 && job.MetricQuery != nil {
		querySource = postgresCollectQueryParams{Postgres: job.Query, Metric: job.MetricQuery}
	}
	queryParams, err := json.Marshal(querySource)
	if err != nil {
		return false, err
	}
	m := evidenceCollectJobModel{
		JobID: job.JobID, AlertID: job.AlertID,
		LifecycleSeq: job.LifecycleSeq, OccurrenceCount: job.OccurrenceCount,
		Collector: job.Collector, Timing: job.Timing, DedupKey: job.DedupKey,
		QueryParams: queryParams, Status: job.Status, Reason: job.Reason,
		RunAfter: job.RunAfter, FinishedAt: job.FinishedAt,
	}
	tx := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "dedup_key"}},
		DoNothing: true,
	}).Create(&m)
	if tx.Error != nil {
		return false, tx.Error
	}
	return tx.RowsAffected > 0, nil
}

func (r *EvidenceCollectJobRepository) HasActiveJob(ctx context.Context, alertID, collector string) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("evidence collect job repository is not configured")
	}
	var count int64
	err := r.db.WithContext(ctx).Model(&evidenceCollectJobModel{}).
		Where("alert_id = ? AND collector = ? AND status IN ?", alertID, collector,
			[]string{aiapp.EvidenceCollectStatusPending, aiapp.EvidenceCollectStatusRunning}).
		Count(&count).Error
	return count > 0, err
}

func (r *EvidenceCollectJobRepository) LatestFinishedAt(ctx context.Context, alertID, collector string) (*time.Time, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("evidence collect job repository is not configured")
	}
	var m evidenceCollectJobModel
	err := r.db.WithContext(ctx).
		Where("alert_id = ? AND collector = ? AND status IN ? AND finished_at IS NOT NULL", alertID, collector,
			[]string{aiapp.EvidenceCollectStatusDone, aiapp.EvidenceCollectStatusFailed}).
		Order("finished_at DESC").First(&m).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return m.FinishedAt, nil
}

func (r *EvidenceCollectJobRepository) ListDuePending(ctx context.Context, now time.Time, limit int) ([]*aiapp.EvidenceCollectJob, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("evidence collect job repository is not configured")
	}
	var rows []evidenceCollectJobModel
	err := r.db.WithContext(ctx).
		Where("status = ? AND (run_after IS NULL OR run_after <= ?)", aiapp.EvidenceCollectStatusPending, now).
		Order("id ASC").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]*aiapp.EvidenceCollectJob, 0, len(rows))
	for i := range rows {
		job, err := toDomainCollectJob(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, nil
}

// Claim 原子抢占：只有仍处于 pending 的行才会转 running，保证多实例/重入安全。
func (r *EvidenceCollectJobRepository) Claim(ctx context.Context, jobID string, now time.Time) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("evidence collect job repository is not configured")
	}
	tx := r.db.WithContext(ctx).Model(&evidenceCollectJobModel{}).
		Where("job_id = ? AND status = ?", jobID, aiapp.EvidenceCollectStatusPending).
		Updates(map[string]any{
			"status":     aiapp.EvidenceCollectStatusRunning,
			"started_at": now,
			"attempts":   gorm.Expr("attempts + 1"),
			"updated_at": now,
		})
	if tx.Error != nil {
		return false, tx.Error
	}
	return tx.RowsAffected > 0, nil
}

func (r *EvidenceCollectJobRepository) Finish(ctx context.Context, jobID, status, reason, evidenceID string, now time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("evidence collect job repository is not configured")
	}
	if len(reason) > 512 {
		reason = reason[:512]
	}
	return r.db.WithContext(ctx).Model(&evidenceCollectJobModel{}).
		Where("job_id = ?", jobID).
		Updates(map[string]any{
			"status":      status,
			"reason":      reason,
			"evidence_id": evidenceID,
			"finished_at": now,
			"updated_at":  now,
		}).Error
}

func (r *EvidenceCollectJobRepository) FailStaleRunning(ctx context.Context, staleBefore time.Time, now time.Time) (int, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("evidence collect job repository is not configured")
	}
	tx := r.db.WithContext(ctx).Model(&evidenceCollectJobModel{}).
		Where("status = ? AND started_at IS NOT NULL AND started_at < ?", aiapp.EvidenceCollectStatusRunning, staleBefore).
		Updates(map[string]any{
			"status":      aiapp.EvidenceCollectStatusFailed,
			"reason":      "worker_restart",
			"finished_at": now,
			"updated_at":  now,
		})
	if tx.Error != nil {
		return 0, tx.Error
	}
	return int(tx.RowsAffected), nil
}

type postgresCollectQueryParams struct {
	Postgres aiapp.PostgresEvidenceQuery `json:"postgres"`
	Metric   *aiapp.MetricEvidenceQuery  `json:"metric,omitempty"`
}

func toDomainCollectJob(m *evidenceCollectJobModel) (*aiapp.EvidenceCollectJob, error) {
	job := &aiapp.EvidenceCollectJob{
		JobID: m.JobID, AlertID: m.AlertID,
		LifecycleSeq: m.LifecycleSeq, OccurrenceCount: m.OccurrenceCount,
		Collector: m.Collector, Timing: m.Timing, DedupKey: m.DedupKey,
		Status: m.Status, Reason: m.Reason, EvidenceID: m.EvidenceID,
		Attempts: m.Attempts, RunAfter: m.RunAfter, StartedAt: m.StartedAt, FinishedAt: m.FinishedAt,
	}
	if len(m.QueryParams) > 0 {
		if m.Collector == aiapp.EvidenceCollectCollectorMetricRecoveryV1 {
			var query aiapp.MetricEvidenceQuery
			if err := json.Unmarshal(m.QueryParams, &query); err != nil {
				return nil, err
			}
			job.MetricQuery = &query
		} else {
			var wrapped postgresCollectQueryParams
			if err := json.Unmarshal(m.QueryParams, &wrapped); err == nil && (wrapped.Postgres.AccountID != "" || wrapped.Metric != nil) {
				job.Query = wrapped.Postgres
				job.MetricQuery = wrapped.Metric
			} else if err := json.Unmarshal(m.QueryParams, &job.Query); err != nil {
				return nil, err
			}
		}
	}
	return job, nil
}
