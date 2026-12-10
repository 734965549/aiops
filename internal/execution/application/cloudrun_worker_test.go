package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

func stepByID(t *testing.T, steps *fakeStepRepo, id string) *domain.Step {
	t.Helper()
	for i := range steps.rows {
		if steps.rows[i].ID == id {
			return &steps.rows[i]
		}
	}
	t.Fatalf("step %s not found", id)
	return nil
}

// fakeAdapterTaskRepo 在 agent fake 之上实现 AdapterDispatchRepository。
type fakeAdapterTaskRepo struct {
	*fakeAgentTaskRepo
}

func (r *fakeAdapterTaskRepo) FindDispatchableAdapterTask(_ context.Context, mediumID string) (*domain.Task, error) {
	for _, t := range r.byID {
		if t.ExecutionMode == domain.ModeAdapter && t.MediumID == mediumID &&
			t.DispatchStatus == domain.DispatchPending &&
			(t.Status == domain.StatusPendingExecute || t.Status == domain.StatusRunning ||
				t.Status == domain.StatusRollbackRunning) {
			cp := *t
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeAdapterTaskRepo) ListRunningAdapterTasks(_ context.Context, mediumID string, _ int) ([]domain.Task, error) {
	out := []domain.Task{}
	for _, t := range r.byID {
		if t.ExecutionMode == domain.ModeAdapter && t.MediumID == mediumID &&
			(t.Status == domain.StatusRunning || t.Status == domain.StatusRollbackRunning) {
			out = append(out, *t)
		}
	}
	return out, nil
}

type fakeCloudRunClient struct {
	scripts    map[string]string // name -> uuid
	orders     map[string]string // executeUUID -> order status
	instances  map[string]CloudRunInstanceResult
	execCount  int
	ensureErr  error
	executeErr error
	lastScript struct {
		name, content, risk string
	}
	lastExecute struct {
		instanceID string
		timeoutSec int
	}
}

func newFakeCloudRunClient() *fakeCloudRunClient {
	return &fakeCloudRunClient{
		scripts:   map[string]string{},
		orders:    map[string]string{},
		instances: map[string]CloudRunInstanceResult{},
	}
}

func (c *fakeCloudRunClient) EnsureScript(_ context.Context, _ HuaweiCloudCredential, _, name, content, riskLevel string) (string, error) {
	if c.ensureErr != nil {
		return "", c.ensureErr
	}
	c.lastScript.name = name
	c.lastScript.content = content
	c.lastScript.risk = riskLevel
	if uuid, ok := c.scripts[name]; ok {
		return uuid, nil
	}
	uuid := "script-uuid-" + name
	c.scripts[name] = uuid
	return uuid, nil
}

func (c *fakeCloudRunClient) ExecuteScript(_ context.Context, _ HuaweiCloudCredential, _, scriptUUID, instanceID string, timeoutSec int) (string, error) {
	if c.executeErr != nil {
		return "", c.executeErr
	}
	c.execCount++
	c.lastExecute.instanceID = instanceID
	c.lastExecute.timeoutSec = timeoutSec
	uuid := "exec-uuid-1"
	if c.execCount > 1 {
		uuid = "exec-uuid-" + strings.Repeat("x", c.execCount)
	}
	if _, ok := c.orders[uuid]; !ok {
		c.orders[uuid] = CloudRunStatusProcessing
	}
	return uuid, nil
}

func (c *fakeCloudRunClient) GetScriptOrder(_ context.Context, _ HuaweiCloudCredential, _, executeUUID string) (CloudRunScriptOrder, error) {
	status, ok := c.orders[executeUUID]
	if !ok {
		status = CloudRunStatusProcessing
	}
	return CloudRunScriptOrder{Status: status, ExecuteCosts: 5}, nil
}

func (c *fakeCloudRunClient) GetInstanceResult(_ context.Context, _ HuaweiCloudCredential, _, executeUUID string) (CloudRunInstanceResult, error) {
	if inst, ok := c.instances[executeUUID]; ok {
		return inst, nil
	}
	return CloudRunInstanceResult{Status: CloudRunStatusFinished, Message: "ok output", ExecuteCosts: 5}, nil
}

type fakeCloudCredResolver struct {
	cred HuaweiCloudCredential
	err  error
}

func (r fakeCloudCredResolver) ResolveHuaweiCloud(_ context.Context, _ string) (HuaweiCloudCredential, error) {
	if r.err != nil {
		return HuaweiCloudCredential{}, r.err
	}
	return r.cred, nil
}

func cloudrunFixture() (*CloudRunWorker, *DispatchService, *fakeAdapterTaskRepo, *fakeStepRepo, *fakeCloudRunClient) {
	agentRepo := &fakeAgentTaskRepo{fakeTaskRepo: newFakeTaskRepo()}
	tasks := &fakeAdapterTaskRepo{fakeAgentTaskRepo: agentRepo}
	steps := newFakeStepRepo()
	media := &fakeMediumLister{media: []domain.ExecutionMedium{
		{
			MediumID: "med-cloud", MediumType: domain.MediumCloudRunCmd, Enabled: true,
			Region: "cn-north-4", IntegrationAccountID: "acc-1", MaxRiskLevel: domain.RiskHigh,
		},
	}}
	specs := &fakeSpecReader{specs: map[string]*domain.CommandSpec{
		"spec-c": {
			CommandSpecID: "spec-c", Name: "云步骤", MediumTypes: []string{"cloud_run_command"},
			Enabled: true, TimeoutSeconds: 60, CommandTemplate: "echo {msg}",
			RiskLevel: domain.RiskLow,
		},
	}}
	svc := NewDispatchService(tasks, steps, newFakeLeaseRepo(), fakeLogRepo{}, specs, media, NoopAuditRecorder{}, 300)
	coc := newFakeCloudRunClient()
	worker := NewCloudRunWorker(svc, media, coc,
		fakeCloudCredResolver{cred: HuaweiCloudCredential{AccessKey: "ak", SecretKey: "sk", ProjectID: "p"}}, NoopAuditRecorder{}, 15*time.Second)
	worker.SetAdapterTasks(tasks)
	worker.now = func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) }
	return worker, svc, tasks, steps, coc
}

func seedCloudRunTask(tasks *fakeAdapterTaskRepo, steps *fakeStepRepo, stepIDs ...string) {
	now := time.Now()
	task := &domain.Task{
		ID: "task-cloud", Name: "云任务", Status: domain.StatusPendingExecute,
		ExecutionMode: domain.ModeAdapter, MediumID: "med-cloud", DispatchStatus: domain.DispatchPending,
		OperationType: domain.OpCommand, RiskLevel: domain.RiskLow,
		Parameters: map[string]any{"instance_id": "i-abc123"},
		CreatedAt:  now, UpdatedAt: now,
	}
	_ = tasks.Create(context.Background(), task)
	for i, id := range stepIDs {
		_ = steps.Create(context.Background(), &domain.Step{
			ID: id, TaskID: "task-cloud", StepOrder: i + 1, Name: id,
			ActionType: "command", Status: domain.StepPending, CommandSpecID: "spec-c",
			CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "hi"},
			TimeoutSeconds: 60,
			CreatedAt:      now, UpdatedAt: now,
		})
	}
}

func TestCloudRunSubmitHappyPath(t *testing.T) {
	worker, _, tasks, steps, coc := cloudrunFixture()
	seedCloudRunTask(tasks, steps, "step-1")

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	step := stepByID(t, steps, "step-1")
	if step.Status != domain.StepRunning {
		t.Fatalf("expected step running, got %s", step.Status)
	}
	ve, ok := step.Output["vendor_execution"].(map[string]any)
	if !ok {
		t.Fatal("vendor_execution missing from step output")
	}
	if ve["execute_uuid"] == "" || ve["instance_id"] != "i-abc123" {
		t.Fatalf("unexpected vendor execution: %v", ve)
	}
	task := tasks.byID["task-cloud"]
	if task.Status != domain.StatusRunning {
		t.Fatalf("expected task running, got %s", task.Status)
	}
	if coc.lastExecute.instanceID != "i-abc123" {
		t.Fatalf("expected instance targeting, got %q", coc.lastExecute.instanceID)
	}
	if !strings.HasPrefix(coc.lastScript.name, "aiops_") || len(coc.lastScript.name) != 22 {
		t.Fatalf("unexpected script name %q", coc.lastScript.name)
	}
	if !strings.Contains(coc.lastScript.content, "#!/bin/sh") || !strings.Contains(coc.lastScript.content, "'echo' 'hi'") {
		t.Fatalf("unexpected script content %q", coc.lastScript.content)
	}
}

func TestCloudRunSubmitSkipsWhenStepInFlight(t *testing.T) {
	worker, _, tasks, steps, coc := cloudrunFixture()
	seedCloudRunTask(tasks, steps, "step-1")
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 第二轮：step-1 在途 running——不得重复提交。
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if coc.execCount != 1 {
		t.Fatalf("expected exactly 1 execution, got %d", coc.execCount)
	}
}

func TestCloudRunSubmitMissingInstanceIDFailsFast(t *testing.T) {
	worker, _, tasks, steps, coc := cloudrunFixture()
	seedCloudRunTask(tasks, steps, "step-1")
	task := tasks.byID["task-cloud"]
	delete(task.Parameters, "instance_id")

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	step := stepByID(t, steps, "step-1")
	if step.Status != domain.StepFailed {
		t.Fatalf("expected step failed, got %s", step.Status)
	}
	if !strings.Contains(step.ErrorMessage, "instance_id") {
		t.Fatalf("expected instance_id error, got %q", step.ErrorMessage)
	}
	if task := tasks.byID["task-cloud"]; task.Status != domain.StatusFailed {
		t.Fatalf("expected task failed (fail-fast), got %s", task.Status)
	}
	if coc.execCount != 0 {
		t.Fatal("must not submit without instance id")
	}
}

func TestCloudRunSubmitRetriesThenFails(t *testing.T) {
	worker, _, tasks, steps, coc := cloudrunFixture()
	seedCloudRunTask(tasks, steps, "step-1")
	coc.executeErr = apperr.New(apperr.CodeUnavailable, "coc down")

	for i := 0; i < 3; i++ {
		if err := worker.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if coc.execCount != 0 {
		t.Fatal("execute never succeeds in this fixture")
	}
	step := stepByID(t, steps, "step-1")
	if step.Status != domain.StepFailed {
		t.Fatalf("expected step failed after retry budget, got %s", step.Status)
	}
	if !strings.Contains(step.ErrorMessage, "submit attempts") {
		t.Fatalf("expected retry exhaustion message, got %q", step.ErrorMessage)
	}
}

func TestCloudRunPollSettlesSuccess(t *testing.T) {
	worker, _, tasks, steps, coc := cloudrunFixture()
	seedCloudRunTask(tasks, steps, "step-1")
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 厂商工单完成，实例成功。
	coc.orders["exec-uuid-1"] = CloudRunStatusFinished

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	step := stepByID(t, steps, "step-1")
	if step.Status != domain.StepSuccess {
		t.Fatalf("expected step success, got %s", step.Status)
	}
	task := tasks.byID["task-cloud"]
	if task.Status != domain.StatusSuccess {
		t.Fatalf("expected task success, got %s", task.Status)
	}
	ve := step.Output["vendor_execution"].(map[string]any)
	if ve["instance_status"] != CloudRunStatusFinished || ve["message"] != "ok output" {
		t.Fatalf("expected instance result merged, got %v", ve)
	}
}

func TestCloudRunPollOrchestratesMultiStep(t *testing.T) {
	worker, _, tasks, steps, coc := cloudrunFixture()
	seedCloudRunTask(tasks, steps, "step-1", "step-2")
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	coc.orders["exec-uuid-1"] = CloudRunStatusFinished
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	task := tasks.byID["task-cloud"]
	if task.Status != domain.StatusRunning {
		t.Fatalf("expected task running mid-orchestration, got %s", task.Status)
	}
	if stepByID(t, steps, "step-1").Status != domain.StepSuccess {
		t.Fatalf("expected step-1 success, got %s", stepByID(t, steps, "step-1").Status)
	}
	if stepByID(t, steps, "step-2").Status != domain.StepPending {
		t.Fatalf("expected step-2 pending before next submit, got %s", stepByID(t, steps, "step-2").Status)
	}
	// 第三轮：提交 step-2 并完成。
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if stepByID(t, steps, "step-2").Status != domain.StepRunning {
		t.Fatalf("expected step-2 running, got %s", stepByID(t, steps, "step-2").Status)
	}
	for uuid := range coc.orders {
		if uuid != "exec-uuid-1" {
			coc.orders[uuid] = CloudRunStatusFinished
		}
	}
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tasks.byID["task-cloud"].Status != domain.StatusSuccess {
		t.Fatalf("expected final success, got %s", tasks.byID["task-cloud"].Status)
	}
}

func TestCloudRunPollAbnormalFails(t *testing.T) {
	worker, _, tasks, steps, coc := cloudrunFixture()
	seedCloudRunTask(tasks, steps, "step-1")
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	coc.orders["exec-uuid-1"] = CloudRunStatusAbnormal
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if stepByID(t, steps, "step-1").Status != domain.StepFailed {
		t.Fatalf("expected step failed, got %s", stepByID(t, steps, "step-1").Status)
	}
	if tasks.byID["task-cloud"].Status != domain.StatusFailed {
		t.Fatalf("expected task failed, got %s", tasks.byID["task-cloud"].Status)
	}
}

func TestCloudRunPollStuckOrderTimesOut(t *testing.T) {
	worker, _, tasks, steps, _ := cloudrunFixture()
	seedCloudRunTask(tasks, steps, "step-1")
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 工单停在 PROCESSING；拨快时钟超兜底预算（60*2+300=420s）。
	worker.now = func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC).Add(500 * time.Second) }
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if stepByID(t, steps, "step-1").Status != domain.StepFailed {
		t.Fatalf("expected timeout failure, got %s", stepByID(t, steps, "step-1").Status)
	}
	if !strings.Contains(stepByID(t, steps, "step-1").ErrorMessage, "timeout budget") {
		t.Fatalf("expected timeout message, got %q", stepByID(t, steps, "step-1").ErrorMessage)
	}
}

func TestCloudRunPollWithinBudgetKeepsRunning(t *testing.T) {
	worker, _, tasks, steps, _ := cloudrunFixture()
	seedCloudRunTask(tasks, steps, "step-1")
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if stepByID(t, steps, "step-1").Status != domain.StepRunning {
		t.Fatalf("expected still running within budget, got %s", stepByID(t, steps, "step-1").Status)
	}
}

func TestCloudRunRollbackPhasePicksRollbackStep(t *testing.T) {
	worker, _, tasks, steps, coc := cloudrunFixture()
	seedCloudRunTask(tasks, steps, "step-1")
	// 构造回滚相位：forward 步骤成功+失败各一，rollback pending 一个。
	now := time.Now()
	task := tasks.byID["task-cloud"]
	task.Status = domain.StatusRollbackRunning
	stepByID(t, steps, "step-1").Status = domain.StepFailed
	_ = steps.Create(context.Background(), &domain.Step{
		ID: "rb-1", TaskID: "task-cloud", StepOrder: 2, Name: "回滚",
		ActionType: "command", Status: domain.StepPending, CommandSpecID: "spec-c",
		CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "undo"},
		Phase: domain.StepPhaseRollback, TimeoutSeconds: 60,
		CreatedAt: now, UpdatedAt: now,
	})
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if stepByID(t, steps, "rb-1").Status != domain.StepRunning {
		t.Fatalf("expected rollback step running, got %s", stepByID(t, steps, "rb-1").Status)
	}
	if coc.execCount != 1 {
		t.Fatalf("expected exactly one submit, got %d", coc.execCount)
	}
	_ = now
}
