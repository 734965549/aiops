package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/inspection/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type writebackRecRepo struct {
	rec     *domain.Recommendation
	updates int
}

func (r *writebackRecRepo) CreateBatch(context.Context, []domain.Recommendation) error { return nil }
func (r *writebackRecRepo) ListByRunID(context.Context, string) ([]domain.Recommendation, error) {
	return nil, nil
}
func (r *writebackRecRepo) ListByFindingID(context.Context, string) ([]domain.Recommendation, error) {
	return nil, nil
}
func (r *writebackRecRepo) GetByID(_ context.Context, id string) (*domain.Recommendation, error) {
	if r.rec == nil || r.rec.RecommendationID != id {
		return nil, domain.ErrNotFound
	}
	cp := *r.rec
	return &cp, nil
}
func (r *writebackRecRepo) Update(_ context.Context, rec *domain.Recommendation) error {
	r.updates++
	cp := *rec
	r.rec = &cp
	return nil
}

func seedWritebackRec() *domain.Recommendation {
	return &domain.Recommendation{
		RecommendationID: "rec-1", FindingID: "f-1", RunID: "run-1", Title: "磁盘巡检建议",
		Status: domain.RecommendationExecutionCreated, CanCreateExecution: true, TaskID: "task-1",
	}
}

func TestRecordExecutionFinishedWritesTerminalStatus(t *testing.T) {
	repo := &writebackRecRepo{rec: seedWritebackRec()}
	svc := NewRecommendationService(repo, nil, nil)
	finished := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := svc.RecordExecutionFinished(context.Background(), "rec-1", "task-1", "success", finished); err != nil {
		t.Fatalf("writeback: %v", err)
	}
	if repo.rec.ExecutionStatus != "success" {
		t.Fatalf("expected execution_status=success, got %q", repo.rec.ExecutionStatus)
	}
	if repo.rec.ExecutionFinishedAt == nil || !repo.rec.ExecutionFinishedAt.Equal(finished) {
		t.Fatalf("expected finished_at recorded, got %v", repo.rec.ExecutionFinishedAt)
	}
}

func TestRecordExecutionFinishedRejectsTaskMismatch(t *testing.T) {
	repo := &writebackRecRepo{rec: seedWritebackRec()}
	svc := NewRecommendationService(repo, nil, nil)
	err := svc.RecordExecutionFinished(context.Background(), "rec-1", "task-other", "success", time.Now().UTC())
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected task mismatch precondition error, got %v", err)
	}
	if repo.rec.ExecutionStatus != "" {
		t.Fatalf("expected no write on mismatch, got %q", repo.rec.ExecutionStatus)
	}
}

func TestRecordExecutionFinishedIdempotent(t *testing.T) {
	repo := &writebackRecRepo{rec: seedWritebackRec()}
	svc := NewRecommendationService(repo, nil, nil)
	finished := time.Now().UTC()
	if err := svc.RecordExecutionFinished(context.Background(), "rec-1", "task-1", "failed", finished); err != nil {
		t.Fatalf("first writeback: %v", err)
	}
	updates := repo.updates
	if err := svc.RecordExecutionFinished(context.Background(), "rec-1", "task-1", "failed", finished); err != nil {
		t.Fatalf("repeat writeback: %v", err)
	}
	if repo.updates != updates {
		t.Fatalf("expected idempotent repeat (no extra update), got %d -> %d", updates, repo.updates)
	}
}

func TestCreateExecutionStoresTaskID(t *testing.T) {
	repo := &writebackRecRepo{rec: seedWritebackRec()}
	repo.rec.Status = domain.RecommendationOpen
	svc := NewRecommendationService(repo, &fakeExecCreator{taskID: "task-created"}, nil)
	out, err := svc.CreateExecution(context.Background(), Actor{UserID: "u1"}, "rec-1", CreateExecutionFromRecommendationInput{
		MediumID: "med-1",
	})
	if err != nil {
		t.Fatalf("create execution: %v", err)
	}
	if out.TaskID != "task-created" {
		t.Fatalf("unexpected task id %q", out.TaskID)
	}
	if repo.rec.TaskID != "task-created" {
		t.Fatalf("expected task_id persisted on recommendation, got %q", repo.rec.TaskID)
	}
	if repo.rec.Status != domain.RecommendationExecutionCreated {
		t.Fatalf("expected status execution_created, got %q", repo.rec.Status)
	}
}

type fakeExecCreator struct {
	taskID string
	err    error
}

func (f *fakeExecCreator) CreateAgentTask(context.Context, Actor, CreateAgentTaskRequest) (*CreateAgentTaskResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &CreateAgentTaskResult{TaskID: f.taskID, Status: "pending_confirm"}, nil
}
