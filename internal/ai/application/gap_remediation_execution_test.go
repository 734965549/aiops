package application

import (
	"context"
	"testing"

	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeRemediationExecPort struct {
	createdReq  *GapRemediationTaskRequest
	createdUser string
	openTaskID  string
	createOut   *GapRemediationTaskResult
	createErr   error
	findErr     error
}

func (f *fakeRemediationExecPort) CreateRemediationTask(_ context.Context, actorUserID string, req GapRemediationTaskRequest) (*GapRemediationTaskResult, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	copied := req
	f.createdReq = &copied
	f.createdUser = actorUserID
	if f.createOut != nil {
		return f.createOut, nil
	}
	return &GapRemediationTaskResult{TaskID: "task-1", Status: "pending_confirm", RiskLevel: "medium"}, nil
}

func (f *fakeRemediationExecPort) FindOpenRemediationTask(_ context.Context, _ string) (string, error) {
	return f.openTaskID, f.findErr
}

type fakeGapAuditRecorder struct {
	records []AuditRecord
}

func (f *fakeGapAuditRecorder) Record(_ context.Context, rec AuditRecord) error {
	f.records = append(f.records, rec)
	return nil
}

func newRemediationSvc(exec *fakeRemediationExecPort, audit AuditRecorder) *GapRemediationExecutionService {
	return NewGapRemediationExecutionService(exec, audit)
}

func TestGapRemediationExecution_CreateExecution_RequiresExecutionGap(t *testing.T) {
	exec := &fakeRemediationExecPort{}
	audit := &fakeGapAuditRecorder{}
	svc := newRemediationSvc(exec, audit)

	out, err := svc.CreateExecution(context.Background(), "u-1", CreateRemediationExecutionInput{
		GapCode:    "rds_log_disconnections_off",
		TargetKeys: []string{"rds:acct-1/inst-9"},
	})
	if err != nil {
		t.Fatalf("create execution: %v", err)
	}
	if out == nil || out.TaskID != "task-1" || out.RiskLevel != "medium" {
		t.Fatalf("unexpected result: %+v", out)
	}
	if exec.createdUser != "u-1" {
		t.Fatalf("actor not propagated: %q", exec.createdUser)
	}
	req := exec.createdReq
	if req == nil {
		t.Fatal("no task request captured")
	}
	if req.SourceID != "evidence_gap:rds_log_disconnections_off" {
		t.Fatalf("unexpected dedupe source id: %q", req.SourceID)
	}
	if req.RiskLevel != "medium" {
		t.Fatalf("risk must be medium minimum (pending_confirm guaranteed): %q", req.RiskLevel)
	}
	if req.TargetName != "rds:acct-1/inst-9" {
		t.Fatalf("target name should carry first target key: %q", req.TargetName)
	}
	if req.Parameters["manual_execution"] != true {
		t.Fatalf("manual_execution honest marker missing: %+v", req.Parameters)
	}
	if req.Parameters["verification"] != "gap_probe" {
		t.Fatalf("probe verification semantics missing: %+v", req.Parameters)
	}
	if req.Parameters["gap_code"] != "rds_log_disconnections_off" {
		t.Fatalf("gap_code missing in parameters: %+v", req.Parameters)
	}
	if len(audit.records) != 1 {
		t.Fatalf("expected 1 audit record, got %d", len(audit.records))
	}
	if audit.records[0].ResourceType != "ai_evidence_gap" || audit.records[0].UserID != "u-1" {
		t.Fatalf("audit record mismatch: %+v", audit.records[0])
	}
}

func TestGapRemediationExecution_CreateExecution_RejectsConfigTypeGap(t *testing.T) {
	exec := &fakeRemediationExecPort{}
	svc := newRemediationSvc(exec, nil)

	// lts_not_configured 是 config 类整改（不要求执行），必须拒绝。
	_, err := svc.CreateExecution(context.Background(), "u-1", CreateRemediationExecutionInput{
		GapCode: "lts_not_configured",
	})
	if err == nil {
		t.Fatal("config-type gap must be rejected")
	}
	if got := apperr.CodeOf(err); got != apperr.CodeFailedPrecondition {
		t.Fatalf("expected FailedPrecondition, got %v (%v)", got, err)
	}
	if exec.createdReq != nil {
		t.Fatal("no task should be created for config-type gap")
	}
}

func TestGapRemediationExecution_CreateExecution_RejectsUnknownCode(t *testing.T) {
	svc := newRemediationSvc(&fakeRemediationExecPort{}, nil)
	_, err := svc.CreateExecution(context.Background(), "u-1", CreateRemediationExecutionInput{GapCode: "nonsense"})
	if err == nil || apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("unknown code must be invalid argument: %v", err)
	}
}

func TestGapRemediationExecution_CreateExecution_DedupeOpenTask(t *testing.T) {
	exec := &fakeRemediationExecPort{openTaskID: "task-open-1"}
	svc := newRemediationSvc(exec, nil)

	_, err := svc.CreateExecution(context.Background(), "u-1", CreateRemediationExecutionInput{
		GapCode: "rds_log_disconnections_off",
	})
	if err == nil {
		t.Fatal("open duplicate must be rejected")
	}
	if got := apperr.CodeOf(err); got != apperr.CodeAlreadyExists {
		t.Fatalf("expected AlreadyExists, got %v (%v)", got, err)
	}
	if exec.createdReq != nil {
		t.Fatal("duplicate open task must not create a new task")
	}
}

func TestGapRemediationExecution_CreateExecution_NilServiceUnavailable(t *testing.T) {
	var svc *GapRemediationExecutionService
	_, err := svc.CreateExecution(context.Background(), "u-1", CreateRemediationExecutionInput{GapCode: "rds_log_disconnections_off"})
	if err == nil || apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("nil service must be unavailable: %v", err)
	}
}

func TestGapRemediationExecution_CreateExecution_EmptyCode(t *testing.T) {
	svc := newRemediationSvc(&fakeRemediationExecPort{}, nil)
	_, err := svc.CreateExecution(context.Background(), "u-1", CreateRemediationExecutionInput{GapCode: "  "})
	if err == nil || apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("empty code must be invalid argument: %v", err)
	}
}

// TestGapRemediationExecution_ClosedSetAlignment 钉住契约 §10.30 的边界：
// 当前闭集内 requires_execution=true 的缺口均可转执行（逐一对照确定性映射）。
func TestGapRemediationExecution_ClosedSetAlignment(t *testing.T) {
	exec := &fakeRemediationExecPort{}
	svc := newRemediationSvc(exec, nil)
	execGaps := []string{"rds_log_disconnections_off", "error_log_pid_unparsed", "session_end_log_absent"}
	for _, code := range execGaps {
		if _, err := svc.CreateExecution(context.Background(), "u-1", CreateRemediationExecutionInput{GapCode: code}); err != nil {
			t.Fatalf("requires_execution gap %s must be convertible: %v", code, err)
		}
	}
}
