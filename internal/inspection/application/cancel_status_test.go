package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/inspection/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// --- 测试辅助 ---

type testAuditRecorder struct {
	records []AuditRecord
}

func (r *testAuditRecorder) Record(_ context.Context, rec AuditRecord) error {
	r.records = append(r.records, rec)
	return nil
}

// memRecRepo 支持 GetByID/Update 的内存实现（既有 testRecRepo 只覆盖 CreateBatch）。
type memRecRepo struct {
	testRecRepo
	items map[string]*domain.Recommendation
}

func (r *memRecRepo) GetByID(_ context.Context, id string) (*domain.Recommendation, error) {
	if rec, ok := r.items[id]; ok {
		cp := *rec
		return &cp, nil
	}
	return nil, domain.ErrNotFound
}

func (r *memRecRepo) Update(_ context.Context, rec *domain.Recommendation) error {
	if r.items == nil {
		r.items = map[string]*domain.Recommendation{}
	}
	cp := *rec
	r.items[rec.RecommendationID] = &cp
	return nil
}

func seedRecRepo(t *testing.T, repo *memRecRepo, rec *domain.Recommendation) {
	t.Helper()
	if repo.items == nil {
		repo.items = map[string]*domain.Recommendation{}
	}
	cp := *rec
	repo.items[rec.RecommendationID] = &cp
}

// --- 取消 API（W1b） ---

func TestCancelRunSuccess(t *testing.T) {
	runRepo := &testRunRepo{}
	seeded := &domain.InspectionRun{RunID: "run-1", PolicyID: "pol-1", Status: domain.RunStatusRunning}
	if err := runRepo.Create(context.Background(), seeded); err != nil {
		t.Fatal(err)
	}
	audit := &testAuditRecorder{}
	svc := NewRunService(&testPolicyRepo{}, runRepo, &testFindingRepo{}, &testRecRepo{}, testAnalyzer{}, audit, nil, nil, nil, nil, nil)

	dto, err := svc.CancelRun(context.Background(), Actor{UserID: "op-1"}, "run-1")
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if dto.Status != string(domain.RunStatusCancelled) {
		t.Fatalf("status = %q, want cancelled", dto.Status)
	}
	if !strings.Contains(dto.Summary, "cancelled") {
		t.Fatalf("summary = %q", dto.Summary)
	}
	foundTimeline := false
	for _, ev := range dto.Timeline {
		if ev.Event == "cancelled" {
			foundTimeline = true
		}
	}
	if !foundTimeline {
		t.Fatalf("missing cancelled timeline: %+v", dto.Timeline)
	}
	if len(audit.records) == 0 || audit.records[0].Action != AuditRunCancel {
		t.Fatalf("missing cancel audit: %+v", audit.records)
	}
}

func TestCancelRunFinishedRejected(t *testing.T) {
	runRepo := &testRunRepo{}
	seeded := &domain.InspectionRun{RunID: "run-2", PolicyID: "pol-1", Status: domain.RunStatusSuccess}
	_ = runRepo.Create(context.Background(), seeded)
	svc := NewRunService(&testPolicyRepo{}, runRepo, &testFindingRepo{}, &testRecRepo{}, testAnalyzer{}, nil, nil, nil, nil, nil, nil)

	_, err := svc.CancelRun(context.Background(), Actor{UserID: "op-1"}, "run-2")
	if err == nil || apperr.FromError(err).Code != apperr.CodeFailedPrecondition {
		t.Fatalf("terminal run must reject cancel with 412 semantics, got %v", err)
	}
}

// 协作式取消：首个 check 采集期间外部取消，第二个 check 前检测到——
// 在途工作中止，触发方如实收到 cancelled 运行而非错误。
type cancelingAnalyzer struct {
	runs    *testRunRepo
	flipped bool
}

func (a *cancelingAnalyzer) CollectEvidence(ctx context.Context, actor Actor, in CheckEvidenceInput) (*EvidenceSummary, error) {
	if !a.flipped {
		a.flipped = true
		for _, run := range a.runs.items {
			run.Status = domain.RunStatusCancelled
		}
	}
	return &EvidenceSummary{Check: in.Check, Type: "metrics", EvidenceID: "ev-x", Metric: "cpu_util", MaxValue: 90}, nil
}
func (a *cancelingAnalyzer) Analyze(context.Context, []string, []EvidenceSummary) (*AnalysisOutcome, error) {
	return &AnalysisOutcome{Mode: AnalysisModeRule}, nil
}

func TestTriggerRunCooperativeCancel(t *testing.T) {
	policy := enabledTestPolicy()
	policy.Checks = []string{"metrics.cpu", "metrics.memory"}
	policy.Scope.ApplicationIDs = []string{"app-1"} // 批次 N7 维度解析依赖应用范围
	runRepo := &testRunRepo{}
	analyzer := &cancelingAnalyzer{runs: runRepo}
	svc := NewRunService(&testPolicyRepo{policy: policy}, runRepo, &testFindingRepo{}, &testRecRepo{}, analyzer, nil, nil, nil, nil, nil, nil)
	// 批次 N7：协作式取消依赖在途采集迭代，需 CMDB 维度资源触发真实采集循环。
	svc.SetResourceCatalog(&fakeResourceCatalog{byApp: cloudResources("ecs-1")})

	dto, err := svc.TriggerRun(context.Background(), Actor{UserID: "user-1"}, "pol-1", domain.TriggerManual)
	if err != nil {
		t.Fatalf("cancelled run is a truthful terminal state, not error: %v", err)
	}
	if dto.Status != string(domain.RunStatusCancelled) {
		t.Fatalf("status = %q, want cancelled", dto.Status)
	}
}

// --- 建议 accepted/dismissed（W1b） ---

func TestRecommendationAcceptDismissFlow(t *testing.T) {
	recs := &memRecRepo{}
	rec := &domain.Recommendation{
		RecommendationID: "rec-1", FindingID: "fnd-1", RunID: "run-1",
		Title: "t", Status: domain.RecommendationOpen,
	}
	seedRecRepo(t, recs, rec)
	audit := &testAuditRecorder{}
	svc := NewRecommendationService(recs, nil, audit)

	got, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "op-1"}, "rec-1", "accepted")
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if got.Status != domain.RecommendationAccepted {
		t.Fatalf("status = %q", got.Status)
	}
	// 幂等：重复 accept 返回当前状态而非错误。
	if _, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "op-1"}, "rec-1", "accepted"); err != nil {
		t.Fatalf("idempotent re-accept must succeed: %v", err)
	}
	// 冲突：accepted 后 dismiss 拒绝。
	if _, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "op-1"}, "rec-1", "dismissed"); err == nil ||
		apperr.FromError(err).Code != apperr.CodeFailedPrecondition {
		t.Fatalf("conflicting transition must be 412, got %v", err)
	}
	if len(audit.records) == 0 || audit.records[0].Action != AuditRecAccept {
		t.Fatalf("missing accept audit: %+v", audit.records)
	}
}

func TestRecommendationExecutionCreatedNotAcceptable(t *testing.T) {
	recs := &memRecRepo{}
	seedRecRepo(t, recs, &domain.Recommendation{
		RecommendationID: "rec-2", FindingID: "fnd-1", RunID: "run-1",
		Title: "t", Status: domain.RecommendationExecutionCreated,
	})
	svc := NewRecommendationService(recs, nil, nil)
	if _, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "op-1"}, "rec-2", "accepted"); err == nil ||
		apperr.FromError(err).Code != apperr.CodeFailedPrecondition {
		t.Fatalf("execution_created must reject accept with 412, got %v", err)
	}
	if _, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "op-1"}, "rec-2", "bogus"); err == nil ||
		apperr.FromError(err).Code != apperr.CodeInvalidArgument {
		t.Fatalf("invalid target must be 400, got %v", err)
	}
}

// --- 转执行事务合并（W1c） ---

func TestCreateExecutionMergesTransaction(t *testing.T) {
	recs := &memRecRepo{}
	seedRecRepo(t, recs, &domain.Recommendation{
		RecommendationID: "rec-tx", FindingID: "fnd-1", RunID: "run-1",
		Title: "t", Status: domain.RecommendationOpen, CanCreateExecution: true,
	})
	execFake := &fakeExecCreator{taskID: "task-1"}
	uow := &testArtifactUOW{repos: domain.ArtifactRepositories{Recommendations: recs}}
	svc := NewRecommendationService(recs, execFake, nil)
	svc.SetArtifactUnitOfWork(uow)

	out, err := svc.CreateExecution(context.Background(), Actor{UserID: "op-1"}, "rec-tx", CreateExecutionFromRecommendationInput{
		ExecutionMode: "agent", MediumID: "med-1",
	})
	if err != nil {
		t.Fatalf("create execution: %v", err)
	}
	if out.TaskID != "task-1" {
		t.Fatalf("task id = %q", out.TaskID)
	}
	if !uow.called {
		t.Fatal("transactional path must go through artifact UoW")
	}
	stored, _ := recs.GetByID(context.Background(), "rec-tx")
	if stored.Status != domain.RecommendationExecutionCreated || stored.TaskID != "task-1" {
		t.Fatalf("rec not updated atomically: %+v", stored)
	}
}

func TestCreateExecutionRecUpdateFailurePropagates(t *testing.T) {
	recs := &memRecRepo{}
	seedRecRepo(t, recs, &domain.Recommendation{
		RecommendationID: "rec-fail", FindingID: "fnd-1", RunID: "run-1",
		Title: "t", Status: domain.RecommendationOpen, CanCreateExecution: true,
	})
	execFake := &fakeExecCreator{taskID: "task-x"}
	// rec 更新失败：事务回滚语义下错误必须传播（真实 rollback 由 SQL 层保证，
	// 此测试钉住编排层的错误传播与状态未固化）。
	failRecs := &failingUpdateRecRepo{memRecRepo: memRecRepo{items: recs.items}}
	uow := &testArtifactUOW{repos: domain.ArtifactRepositories{Recommendations: failRecs}}
	svc := NewRecommendationService(failRecs, execFake, nil)
	svc.SetArtifactUnitOfWork(uow)

	_, err := svc.CreateExecution(context.Background(), Actor{UserID: "op-1"}, "rec-fail", CreateExecutionFromRecommendationInput{
		ExecutionMode: "agent", MediumID: "med-1",
	})
	if err == nil {
		t.Fatal("rec update failure must propagate as error")
	}
}

type failingUpdateRecRepo struct {
	memRecRepo
}

func (r *failingUpdateRecRepo) Update(context.Context, *domain.Recommendation) error {
	return domain.ErrNotFound
}
