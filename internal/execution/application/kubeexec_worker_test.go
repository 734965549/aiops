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

// recordingLogRepo 记录型日志仓储（fakeLogRepo 是 no-op，不满足流式日志断言）。
type recordingLogRepo struct {
	mu   sync.Mutex
	rows []domain.LogStreamEntry
}

func (r *recordingLogRepo) Create(_ context.Context, entry *domain.LogStreamEntry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, *entry)
	return nil
}

func (r *recordingLogRepo) ListByTaskStep(_ context.Context, taskID, stepID string) ([]domain.LogStreamEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []domain.LogStreamEntry{}
	for _, row := range r.rows {
		if row.TaskID == taskID && row.StepID == stepID {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *recordingLogRepo) entries() []domain.LogStreamEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.LogStreamEntry, len(r.rows))
	copy(out, r.rows)
	return out
}

// fakeKubeExecClient 脚本化 exec 客户端——记录目标，按脚本回放帧/结果。
type fakeKubeExecClient struct {
	mu        sync.Mutex
	target    KubeExecTarget
	result    *KubeExecResult
	err       error
	stdout    []string
	stderr    []string
	execCalls int
}

func (c *fakeKubeExecClient) ExecInPod(_ context.Context, _ *KubeClusterCredentials, target KubeExecTarget, onOutput KubeOutputHandler) (*KubeExecResult, error) {
	c.mu.Lock()
	c.target = target
	c.execCalls++
	c.mu.Unlock()
	for _, line := range c.stdout {
		if onOutput != nil {
			onOutput("stdout", []byte(line))
		}
	}
	for _, line := range c.stderr {
		if onOutput != nil {
			onOutput("stderr", []byte(line))
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.result, c.err
}

func (c *fakeKubeExecClient) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.execCalls
}

type fakeKubeCredResolver struct {
	cred *KubeClusterCredentials
	err  error
}

func (r fakeKubeCredResolver) ResolveKubeconfig(_ context.Context, _ string) (*KubeClusterCredentials, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.cred, nil
}

func kubeexecFixture() (*KubeExecWorker, *DispatchService, *fakeAdapterTaskRepo, *fakeStepRepo, *fakeKubeExecClient, *recordingLogRepo) {
	steps := newFakeStepRepo()
	agentRepo := &fakeAgentTaskRepo{fakeTaskRepo: newFakeTaskRepo(), stepsOf: steps}
	tasks := &fakeAdapterTaskRepo{fakeAgentTaskRepo: agentRepo}
	media := &fakeMediumLister{media: []domain.ExecutionMedium{
		{
			MediumID: "med-k8s", MediumType: domain.MediumK8sPod, Enabled: true,
			IntegrationAccountID: "acc-k8s", MaxRiskLevel: domain.RiskHigh,
		},
	}}
	specs := &fakeSpecReader{specs: map[string]*domain.CommandSpec{
		"spec-k": {
			CommandSpecID: "spec-k", Name: "k8s步骤", MediumTypes: []string{"kubernetes_pod"},
			Enabled: true, TimeoutSeconds: 60, CommandTemplate: "echo {msg}",
			RiskLevel: domain.RiskLow,
		},
	}}
	logRepo := &recordingLogRepo{}
	svc := NewDispatchService(tasks, steps, newFakeLeaseRepo(), logRepo, specs, media, NoopAuditRecorder{}, 300)
	client := &fakeKubeExecClient{result: &KubeExecResult{ExitCode: 0}}
	worker := NewKubeExecWorker(svc, media, client,
		fakeKubeCredResolver{cred: &KubeClusterCredentials{Server: "https://k8s.test", DefaultNamespace: "ops"}}, NoopAuditRecorder{}, 15*time.Second)
	worker.SetAdapterTasks(tasks)
	worker.rootCtx = context.Background()
	worker.now = func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) }
	return worker, svc, tasks, steps, client, logRepo
}

func seedKubeTask(tasks *fakeAdapterTaskRepo, steps *fakeStepRepo, params map[string]any, stepIDs ...string) {
	now := time.Now()
	if params == nil {
		params = map[string]any{"pod_name": "pod-1", "namespace": "ops", "container": "app"}
	}
	task := &domain.Task{
		ID: "task-k8s", Name: "k8s任务", Status: domain.StatusPendingExecute,
		ExecutionMode: domain.ModeAdapter, MediumID: "med-k8s", DispatchStatus: domain.DispatchPending,
		OperationType: domain.OpCommand, RiskLevel: domain.RiskLow,
		Parameters: params, CreatedAt: now, UpdatedAt: now,
	}
	_ = tasks.Create(context.Background(), task)
	// 批次 13 物化现实：步骤恒携 medium_id，多步按线性链合成依赖。
	for i, id := range stepIDs {
		deps := []string{}
		if i > 0 {
			deps = []string{stepIDs[i-1]}
		}
		_ = steps.Create(context.Background(), &domain.Step{
			ID: id, TaskID: "task-k8s", StepOrder: i + 1, Name: id,
			ActionType: "command", Status: domain.StepPending, CommandSpecID: "spec-k",
			MediumID: "med-k8s", DependsOn: deps,
			CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "hi"},
			TimeoutSeconds: 60,
			CreatedAt:      now, UpdatedAt: now,
		})
	}
}

// waitFor 轮询断言——执行 goroutine 异步，测试按条件等待而非固定 sleep。
func waitFor(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for: %s", desc)
}

func TestKubeExecHappyPathStreamsLogsAndSettles(t *testing.T) {
	worker, _, tasks, steps, client, logRepo := kubeexecFixture()
	seedKubeTask(tasks, steps, nil, "step-1")
	client.stdout = []string{"hello\n", "world\n"}
	client.stderr = []string{"warn\n"}

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return stepByID(t, steps, "step-1").Status == domain.StepSuccess
	}, "step success")

	step := stepByID(t, steps, "step-1")
	ve, ok := step.Output["vendor_execution"].(map[string]any)
	if !ok {
		t.Fatal("vendor_execution missing")
	}
	if ve["namespace"] != "ops" || ve["pod_name"] != "pod-1" || ve["container"] != "app" {
		t.Fatalf("target bookkeeping wrong: %v", ve)
	}
	if ve["exit_code"] != 0 {
		t.Fatalf("exit code not recorded: %v", ve["exit_code"])
	}
	// 任务终态同步成功。
	task, _ := tasks.GetByID(context.Background(), "task-k8s")
	if task.Status != domain.StatusSuccess {
		t.Fatalf("expected task success, got %s", task.Status)
	}
	// argv 语义：不经 shell 的逐元素 target。
	if len(client.target.Argv) != 2 || client.target.Argv[0] != "echo" || client.target.Argv[1] != "hi" {
		t.Fatalf("argv mapping wrong: %v", client.target.Argv)
	}
	// 日志行：stdout 两行+stderr 一行，lease/agent 空值如实。
	entries := logRepo.entries()
	stdoutCount, stderrCount := 0, 0
	for _, e := range entries {
		if e.Stream == "stdout" {
			stdoutCount++
		}
		if e.Stream == "stderr" {
			stderrCount++
		}
		if e.LeaseID != "" || e.AgentID != "" {
			t.Fatal("adapter path must not fabricate lease/agent ids")
		}
	}
	if stdoutCount != 2 || stderrCount != 1 {
		t.Fatalf("log lines mismatch: stdout=%d stderr=%d", stdoutCount, stderrCount)
	}
}

func TestKubeExecMissingPodNameFailsFast(t *testing.T) {
	worker, _, tasks, steps, client, _ := kubeexecFixture()
	seedKubeTask(tasks, steps, map[string]any{"namespace": "ops"}, "step-1")

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	step := stepByID(t, steps, "step-1")
	if step.Status != domain.StepFailed {
		t.Fatalf("expected failed, got %s", step.Status)
	}
	if !strings.Contains(step.ErrorMessage, "pod_name") {
		t.Fatalf("error should name missing param: %s", step.ErrorMessage)
	}
	if client.calls() != 0 {
		t.Fatal("exec must not be attempted without pod_name")
	}
}

func TestKubeExecNonZeroExitMapped(t *testing.T) {
	worker, _, tasks, steps, client, _ := kubeexecFixture()
	seedKubeTask(tasks, steps, nil, "step-1")
	client.result = &KubeExecResult{ExitCode: 3, ServerMessage: "command terminated with non-zero exit code"}

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return stepByID(t, steps, "step-1").Status == domain.StepFailed
	}, "step failed")
	step := stepByID(t, steps, "step-1")
	// 共享落账语义（批次 9 既有）：失败步骤不持久化 output——
	// 退出码经错误文案承载，与 cloudrun 失败路径同语义。
	if !strings.Contains(step.ErrorMessage, "exit code 3") && !strings.Contains(step.ErrorMessage, "exit 3") {
		t.Fatalf("exit code must surface in error message: %q", step.ErrorMessage)
	}
}

func TestKubeExecHandshakeFailureClassified(t *testing.T) {
	worker, _, tasks, steps, client, _ := kubeexecFixture()
	seedKubeTask(tasks, steps, nil, "step-1")
	client.err = &KubeExecError{Kind: KubeExecErrHandshake, StatusCode: 403, Message: "forbidden: pods/exec create denied"}
	client.result = nil

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return stepByID(t, steps, "step-1").Status == domain.StepFailed
	}, "step failed")
	step := stepByID(t, steps, "step-1")
	if !strings.Contains(step.ErrorMessage, "403") {
		t.Fatalf("RBAC diagnosis must carry status code: %s", step.ErrorMessage)
	}
}

func TestKubeExecCredentialFailureNoDispatch(t *testing.T) {
	worker, _, tasks, steps, _, _ := kubeexecFixture()
	seedKubeTask(tasks, steps, nil, "step-1")
	worker.creds = fakeKubeCredResolver{err: errors.New("vault broken")}

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	step := stepByID(t, steps, "step-1")
	if step.Status != domain.StepFailed {
		t.Fatalf("credential failure must fail fast, got %s", step.Status)
	}
	if !strings.Contains(step.ErrorMessage, "kubeconfig") {
		t.Fatalf("error should name credential chain: %s", step.ErrorMessage)
	}
}

func TestKubeExecSweepConvergesOrphanedStep(t *testing.T) {
	worker, _, tasks, steps, client, _ := kubeexecFixture()
	seedKubeTask(tasks, steps, nil, "step-1")
	// 手工布置滞留 running 步骤（模拟 API 崩溃前派单）：
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	startedAt := now.Add(-2 * time.Hour) // 远超 60*2+300=420s 预算
	step := stepByID(t, steps, "step-1")
	step.Status = domain.StepRunning
	step.StartedAt = &startedAt
	step.Output = map[string]any{"vendor_execution": map[string]any{"timeout_sec": 60}}
	_ = steps.Update(context.Background(), step)
	taskRow, _ := tasks.GetByID(context.Background(), "task-k8s")
	taskRow.Status = domain.StatusRunning
	_ = tasks.Update(context.Background(), taskRow)

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	swept := stepByID(t, steps, "step-1")
	if swept.Status != domain.StepFailed {
		t.Fatalf("orphaned step must converge to failed, got %s", swept.Status)
	}
	if !strings.Contains(swept.ErrorMessage, "orphan") {
		t.Fatalf("orphan semantics must be named: %s", swept.ErrorMessage)
	}
	if client.calls() != 0 {
		t.Fatal("sweep path must not spawn new exec")
	}
}

func TestKubeExecNamespaceResolutionOrder(t *testing.T) {
	worker, _, tasks, steps, client, _ := kubeexecFixture()
	// 无 namespace 参数——回落 kubeconfig context 默认 "ops"。
	seedKubeTask(tasks, steps, map[string]any{"pod_name": "pod-1"}, "step-1")

	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return stepByID(t, steps, "step-1").Status == domain.StepSuccess
	}, "step success")
	if client.target.Namespace != "ops" {
		t.Fatalf("namespace must fall back to kubeconfig context default, got %q", client.target.Namespace)
	}
}
