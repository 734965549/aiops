package application

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
)

// fakeDBExecClient 脚本化只读执行客户端——记录端口输入，按脚本回放行/结果。
type fakeDBExecClient struct {
	mu        sync.Mutex
	input     DBExecInput
	outcome   *DBExecOutcome
	err       error
	lines     []string
	execCalls int
}

func (c *fakeDBExecClient) ExecuteReadOnly(_ context.Context, in DBExecInput, emit func(line string) error) (*DBExecOutcome, error) {
	c.mu.Lock()
	c.input = in
	c.execCalls++
	c.mu.Unlock()
	for _, line := range c.lines {
		if emit != nil {
			if err := emit(line); err != nil {
				return nil, err
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.outcome, c.err
}

type fakeDBCredResolver struct {
	cred *DBConnCredential
	err  error
}

func (r fakeDBCredResolver) ResolveDatabase(_ context.Context, _ string) (*DBConnCredential, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.cred, nil
}

func dbexecFixture() (*DBExecWorker, *fakeAdapterTaskRepo, *fakeStepRepo, *fakeDBExecClient, *recordingLogRepo) {
	steps := newFakeStepRepo()
	agentRepo := &fakeAgentTaskRepo{fakeTaskRepo: newFakeTaskRepo(), stepsOf: steps}
	tasks := &fakeAdapterTaskRepo{fakeAgentTaskRepo: agentRepo}
	media := &fakeMediumLister{media: []domain.ExecutionMedium{
		{
			MediumID: "med-db", MediumType: domain.MediumDBReadonly, Enabled: true,
			IntegrationAccountID: "acc-db", MaxRiskLevel: domain.RiskHigh,
		},
	}}
	specs := &fakeSpecReader{specs: map[string]*domain.CommandSpec{
		"spec-db": {
			CommandSpecID: "spec-db", Name: "db步骤", MediumTypes: []string{"database_readonly"},
			Enabled: true, TimeoutSeconds: 60, CommandTemplate: "SELECT * FROM alerts WHERE severity = {sev}",
			RiskLevel: domain.RiskLow,
		},
	}}
	logRepo := &recordingLogRepo{}
	svc := NewDispatchService(tasks, steps, newFakeLeaseRepo(), logRepo, specs, media, NoopAuditRecorder{}, 300)
	client := &fakeDBExecClient{outcome: &DBExecOutcome{Rows: 3}}
	worker := NewDBExecWorker(svc, media, client,
		fakeDBCredResolver{cred: &DBConnCredential{
			Dialect: DBDialectPostgreSQL, Host: "pg.internal", Port: 5432,
			Database: "aiops", Username: "ro_user", Password: "secret",
		}}, NoopAuditRecorder{}, 15*time.Second)
	worker.SetAdapterTasks(tasks)
	worker.rootCtx = context.Background()
	worker.now = func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) }
	return worker, tasks, steps, client, logRepo
}

func seedDBTask(tasks *fakeAdapterTaskRepo, steps *fakeStepRepo, stepIDs ...string) {
	now := time.Now()
	task := &domain.Task{
		ID: "task-db", Name: "db任务", Status: domain.StatusPendingExecute,
		ExecutionMode: domain.ModeAdapter, MediumID: "med-db", DispatchStatus: domain.DispatchPending,
		OperationType: domain.OpCommand, RiskLevel: domain.RiskLow,
		Parameters: map[string]any{}, CreatedAt: now, UpdatedAt: now,
	}
	_ = tasks.Create(context.Background(), task)
	// 批次 13 物化现实：步骤恒携 medium_id，多步按线性链合成依赖。
	for i, id := range stepIDs {
		deps := []string{}
		if i > 0 {
			deps = []string{stepIDs[i-1]}
		}
		_ = steps.Create(context.Background(), &domain.Step{
			ID: id, TaskID: "task-db", StepOrder: i + 1, Name: id,
			ActionType: "command", Status: domain.StepPending, CommandSpecID: "spec-db",
			MediumID: "med-db", DependsOn: deps,
			CommandTemplate: "SELECT * FROM alerts WHERE severity = {sev}",
			Arguments:       map[string]any{"sev": "critical"},
			TimeoutSeconds:  60,
			CreatedAt:       now, UpdatedAt: now,
		})
	}
}

func TestDBExecHappyPathStreamsRowsAndSettles(t *testing.T) {
	worker, tasks, steps, client, logRepo := dbexecFixture()
	seedDBTask(tasks, steps, "step-1")
	client.lines = []string{
		`{"type":"columns","names":["id","severity"]}`,
		`{"type":"row","values":["1","critical"]}`,
		`{"type":"summary","rows":1,"truncated":false}`,
	}

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		task, _ := tasks.GetByID(context.Background(), "task-db")
		return stepByID(t, steps, "step-1").Status == domain.StepSuccess && task != nil && task.Status == domain.StatusSuccess
	}, "step and task success")

	// 关键语义钉扎：SQL 模板原样到端口——不经 BuildCommandArgv 的 shell 分词。
	if client.input.SQLTemplate != "SELECT * FROM alerts WHERE severity = {sev}" {
		t.Fatalf("sql template must pass verbatim, got %q", client.input.SQLTemplate)
	}
	if client.input.Arguments["sev"] != "critical" {
		t.Fatalf("arguments must pass verbatim: %v", client.input.Arguments)
	}
	// 凭据直传（端口内层处理），密码不出现在 vendor_execution。
	step := stepByID(t, steps, "step-1")
	ve, ok := step.Output["vendor_execution"].(map[string]any)
	if !ok {
		t.Fatal("vendor_execution missing")
	}
	if ve["dialect"] != "postgresql" || ve["host"] != "pg.internal" || ve["database"] != "aiops" {
		t.Fatalf("connection bookkeeping wrong: %v", ve)
	}
	for k, v := range ve {
		if s, ok := v.(string); ok && strings.Contains(s, "secret") {
			t.Fatalf("password leaked into vendor_execution key %q", k)
		}
	}
	if ve["rows"] != 3 {
		t.Fatalf("rows not recorded: %v", ve["rows"])
	}
	task, _ := tasks.GetByID(context.Background(), "task-db")
	if task.Status != domain.StatusSuccess {
		t.Fatalf("expected task success, got %s", task.Status)
	}
	// 行帧经 stdout 泵落库——三行全在。
	entries := logRepo.entries()
	stdoutCount := 0
	for _, e := range entries {
		if e.Stream == "stdout" {
			stdoutCount++
		}
		if e.LeaseID != "" || e.AgentID != "" {
			t.Fatalf("adapter path must not forge lease/agent identity")
		}
	}
	if stdoutCount != 3 {
		t.Fatalf("expected 3 stdout lines, got %d", stdoutCount)
	}
}

func TestDBExecReadOnlyViolationSurfaced(t *testing.T) {
	worker, tasks, steps, client, _ := dbexecFixture()
	seedDBTask(tasks, steps, "step-1")
	client.err = &DBExecError{Kind: DBExecErrReadOnlyViolation, Message: "read-only enforcement rejected write attempt: cannot execute INSERT in a read-only transaction"}
	client.outcome = nil

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return stepByID(t, steps, "step-1").Status == domain.StepFailed
	}, "step failed")

	step := stepByID(t, steps, "step-1")
	if !strings.Contains(step.ErrorMessage, "READ-ONLY ENFORCEMENT") {
		t.Fatalf("read-only violation must surface prominently: %q", step.ErrorMessage)
	}
	ve, _ := step.Output["vendor_execution"].(map[string]any)
	if ve["error_kind"] != string(DBExecErrReadOnlyViolation) {
		t.Fatalf("error kind must be recorded for audit: %v", ve["error_kind"])
	}
}

func TestDBExecCompileErrorFailsFast(t *testing.T) {
	worker, tasks, steps, client, _ := dbexecFixture()
	seedDBTask(tasks, steps, "step-1")
	client.err = &DBExecError{Kind: DBExecErrCompile, Message: "sql compile failed: argument \"sev\" is required by template but missing"}
	client.outcome = nil

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return stepByID(t, steps, "step-1").Status == domain.StepFailed
	}, "step failed")

	step := stepByID(t, steps, "step-1")
	if !strings.Contains(step.ErrorMessage, "compile") {
		t.Fatalf("compile error must be visible: %q", step.ErrorMessage)
	}
}

func TestDBExecCredentialFailureNoDispatch(t *testing.T) {
	worker, tasks, steps, client, _ := dbexecFixture()
	seedDBTask(tasks, steps, "step-1")
	worker.creds = fakeDBCredResolver{err: errors.New("integration account is disabled")}

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 凭据失败=永久失败直接判步骤，client 不应被调用。
	time.Sleep(50 * time.Millisecond)
	if client.execCalls != 0 {
		t.Fatalf("credential failure must not reach exec client")
	}
	step := stepByID(t, steps, "step-1")
	if step.Status != domain.StepFailed {
		t.Fatalf("expected step failed, got %s", step.Status)
	}
}

func TestDBExecSweepConvergesOrphanedStep(t *testing.T) {
	worker, tasks, steps, _, _ := dbexecFixture()
	seedDBTask(tasks, steps, "step-1")
	// 伪造孤儿：running 步骤 started_at 远超预算（60*2+300=420s）。
	step := stepByID(t, steps, "step-1")
	step.Status = domain.StepRunning
	old := worker.now().Add(-time.Hour)
	step.StartedAt = &old
	step.Output = map[string]any{"vendor_execution": map[string]any{"timeout_sec": 60}}
	_ = steps.Update(context.Background(), step)
	task, _ := tasks.GetByID(context.Background(), "task-db")
	task.Status = domain.StatusRunning
	_ = tasks.Update(context.Background(), task)

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	got := stepByID(t, steps, "step-1")
	if got.Status != domain.StepFailed {
		t.Fatalf("orphaned step must converge to failed, got %s", got.Status)
	}
	ve, _ := got.Output["vendor_execution"].(map[string]any)
	if ve["swept"] != true {
		t.Fatalf("sweep must be marked: %v", ve)
	}
}

func TestDBExecSkipsInFlightStep(t *testing.T) {
	worker, tasks, steps, client, _ := dbexecFixture()
	seedDBTask(tasks, steps, "step-1")
	// 同一轮二次 RunOnce 不应重复派单（inflight 或 running 状态去重）。
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return stepByID(t, steps, "step-1").Status == domain.StepSuccess
	}, "step success")
	if client.execCalls != 1 {
		t.Fatalf("step must execute exactly once, got %d calls", client.execCalls)
	}
}
