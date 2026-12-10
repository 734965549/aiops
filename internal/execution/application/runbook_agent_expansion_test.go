package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
)

type fakeMediumLister struct {
	media []domain.ExecutionMedium
}

func (r *fakeMediumLister) Create(context.Context, *domain.ExecutionMedium) error { return nil }
func (r *fakeMediumLister) Update(context.Context, *domain.ExecutionMedium) error { return nil }
func (r *fakeMediumLister) GetByID(_ context.Context, id string) (*domain.ExecutionMedium, error) {
	for i := range r.media {
		if r.media[i].MediumID == id {
			m := r.media[i]
			return &m, nil
		}
	}
	return nil, domain.ErrNotFound
}
func (r *fakeMediumLister) List(_ context.Context, filter domain.MediumFilter) ([]domain.ExecutionMedium, error) {
	out := make([]domain.ExecutionMedium, 0, len(r.media))
	for _, m := range r.media {
		if filter.Enabled != nil && m.Enabled != *filter.Enabled {
			continue
		}
		if filter.MediumType != "" && string(m.MediumType) != filter.MediumType {
			continue
		}
		if filter.Environment != "" && m.Environment != filter.Environment {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}
func (r *fakeMediumLister) Count(context.Context, domain.MediumFilter) (int64, error) { return 0, nil }

type fakeSpecReader struct {
	specs map[string]*domain.CommandSpec
}

func (r *fakeSpecReader) Create(context.Context, *domain.CommandSpec) error { return nil }
func (r *fakeSpecReader) Update(context.Context, *domain.CommandSpec) error { return nil }
func (r *fakeSpecReader) GetByID(_ context.Context, id string) (*domain.CommandSpec, error) {
	if s, ok := r.specs[id]; ok {
		return s, nil
	}
	return nil, domain.ErrNotFound
}
func (r *fakeSpecReader) List(context.Context, *bool, int, int) ([]domain.CommandSpec, error) {
	return nil, nil
}
func (r *fakeSpecReader) Count(context.Context, *bool) (int64, error) { return 0, nil }

func agentRunbookFixture() (*fakeMediumLister, *fakeSpecReader) {
	media := &fakeMediumLister{media: []domain.ExecutionMedium{
		{
			MediumID: "med-jb-1", MediumType: "jumpbox", Environment: "prod",
			Capabilities: []string{"shell", "systemd"}, Enabled: true,
			HealthStatus: domain.MediumHealthOnline, MaxRiskLevel: domain.RiskHigh,
		},
	}}
	specs := &fakeSpecReader{specs: map[string]*domain.CommandSpec{
		"spec-restart": {
			CommandSpecID: "spec-restart", Name: "重启服务", MediumTypes: []string{"jumpbox"},
			RiskLevel: domain.RiskMedium, Enabled: true, TimeoutSeconds: 120,
			CommandTemplate: "systemctl restart {service}",
			ArgumentSchema:  map[string]any{"required": []any{"service"}},
		},
		"spec-check": {
			CommandSpecID: "spec-check", Name: "检查状态", MediumTypes: []string{"jumpbox"},
			RiskLevel: domain.RiskLow, Enabled: true, TimeoutSeconds: 30,
			CommandTemplate: "systemctl status {service}",
			ArgumentSchema:  map[string]any{"required": []any{"service"}},
		},
	}}
	return media, specs
}

func agentRunbookTemplate() *ExecutableRunbook {
	return &ExecutableRunbook{
		TemplateID: "tpl-agent", Name: "Agent 重启演练", OperationType: "runbook", RiskLevel: "low",
		Steps: []ExecutableRunbookStep{
			{
				StepID: "s1", StepOrder: 1, Name: "预检", ActionType: "command", RiskLevel: "low",
				CommandSpecID:     "spec-check",
				DefaultParameters: map[string]any{"service": "nginx"},
				MediumSelector:    RunbookMediumSelector{MediumType: "jumpbox", Environment: "prod"},
			},
			{
				StepID: "s2", StepOrder: 2, Name: "重启", ActionType: "command", RiskLevel: "medium",
				CommandSpecID:     "spec-restart",
				DefaultParameters: map[string]any{"service": "nginx"},
				MediumSelector:    RunbookMediumSelector{MediumType: "jumpbox", Environment: "prod"},
			},
		},
	}
}

func newAgentRunbookService(media *fakeMediumLister, specs *fakeSpecReader, tpl *ExecutableRunbook) (*TaskService, *fakeTaskRepo, *fakeStepRepo) {
	taskRepo := newFakeTaskRepo()
	stepRepo := newFakeStepRepo()
	svc := NewTaskService(
		taskRepo, stepRepo, &fakeTaskCreator{tasks: taskRepo, steps: stepRepo},
		&fakeAlertReader{ctx: &AlertContext{ID: "a1", Name: "HighCPU", Status: "processing", Environment: "prod"}},
		&fakeTimeline{}, NoopAuditRecorder{}, &fakeRunbookLoader{tpl: tpl}, media, specs,
	)
	svc.now = func() time.Time { return time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC) }
	return svc, taskRepo, stepRepo
}

func TestCreateAgentRunbookTaskExpandsSteps(t *testing.T) {
	media, specs := agentRunbookFixture()
	svc, taskRepo, stepRepo := newAgentRunbookService(media, specs, agentRunbookTemplate())

	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTaskInput{
		SourceType: "alert", SourceID: "a1", RunbookTemplateID: "tpl-agent", ExecutionMode: "agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	task := taskRepo.byID[created.TaskID]
	if task == nil {
		t.Fatal("task not persisted")
	}
	if task.ExecutionMode != domain.ModeAgent {
		t.Fatalf("expected agent mode, got %s", task.ExecutionMode)
	}
	if task.MediumID != "med-jb-1" {
		t.Fatalf("expected medium med-jb-1, got %q", task.MediumID)
	}
	if task.RiskLevel != domain.RiskMedium {
		t.Fatalf("expected medium risk (max of steps), got %s", task.RiskLevel)
	}
	steps, _ := stepRepo.ListByTaskID(context.Background(), created.TaskID)
	if len(steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(steps))
	}
	first := steps[0]
	if first.CommandSpecID != "spec-check" || first.CommandTemplate != "systemctl status {service}" {
		t.Fatalf("step1 spec materialization wrong: %+v", first)
	}
	if first.Arguments["service"] != "nginx" {
		t.Fatalf("step1 arguments missing default merge: %+v", first.Arguments)
	}
	if first.RunbookStepID != "s1" {
		t.Fatalf("step1 runbook_step_id missing: %q", first.RunbookStepID)
	}
	if task.RunbookSnapshot == nil {
		t.Fatal("runbook snapshot missing")
	}
}

func TestCreateAgentRunbookTaskRejectsNonCommandStep(t *testing.T) {
	media, specs := agentRunbookFixture()
	tpl := agentRunbookTemplate()
	tpl.Steps[1].ActionType = "restart"
	svc, _, _ := newAgentRunbookService(media, specs, tpl)
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTaskInput{
		SourceType:        "manual",
		RunbookTemplateID: "tpl-agent", ExecutionMode: "agent",
	})
	if err == nil || !strings.Contains(err.Error(), "cannot expand to agent execution") {
		t.Fatalf("expected action type rejection, got %v", err)
	}
}

func TestCreateAgentRunbookTaskAllowsCrossMedium(t *testing.T) {
	// 批次 13 语义钉扎：同介体约束解除——跨介体 DAG 合法物化，
	// 步骤级 medium_id 各自绑定，任务级 execution_mode 按步骤模式混合推导。
	media, specs := agentRunbookFixture()
	media.media = append(media.media, domain.ExecutionMedium{
		MediumID: "med-jb-2", MediumType: "jumpbox", Environment: "staging",
		Enabled: true, HealthStatus: domain.MediumHealthOnline, MaxRiskLevel: domain.RiskHigh,
	})
	tpl := agentRunbookTemplate()
	tpl.Steps[1].MediumSelector = RunbookMediumSelector{MediumType: "jumpbox", Environment: "staging"}
	svc, taskRepo, stepRepo := newAgentRunbookService(media, specs, tpl)
	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTaskInput{
		SourceType:        "manual",
		RunbookTemplateID: "tpl-agent", ExecutionMode: "agent",
	})
	if err != nil {
		t.Fatalf("cross-medium dag must be accepted in batch 13: %v", err)
	}
	steps, _ := stepRepo.ListByTaskID(context.Background(), created.TaskID)
	if len(steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(steps))
	}
	if steps[0].MediumID != "med-jb-1" || steps[1].MediumID != "med-jb-2" {
		t.Fatalf("per-step medium binding wrong: %q / %q", steps[0].MediumID, steps[1].MediumID)
	}
	// 双 jumpbox 同为 agent 模式——任务级仍 agent（mixed 只在模式真正混合时）。
	if taskRepo.byID[created.TaskID].ExecutionMode != domain.ModeAgent {
		t.Fatalf("same-mode cross-medium must stay agent mode, got %s", taskRepo.byID[created.TaskID].ExecutionMode)
	}
}

func TestCreateAgentRunbookTaskLegacySynthesizesLinearDeps(t *testing.T) {
	// legacy 桥钉扎：模板无 depends_on 声明 → 物化线性链，行为与批次 13 前等价。
	media, specs := agentRunbookFixture()
	svc, _, stepRepo := newAgentRunbookService(media, specs, agentRunbookTemplate())
	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTaskInput{
		SourceType:        "manual",
		RunbookTemplateID: "tpl-agent", ExecutionMode: "agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	steps, _ := stepRepo.ListByTaskID(context.Background(), created.TaskID)
	if len(steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(steps))
	}
	byOrder := map[int]domain.Step{}
	for _, st := range steps {
		byOrder[st.StepOrder] = st
	}
	if len(byOrder[1].DependsOn) != 0 {
		t.Fatalf("first step must be root, got deps %v", byOrder[1].DependsOn)
	}
	if len(byOrder[2].DependsOn) != 1 || byOrder[2].DependsOn[0] != byOrder[1].ID {
		t.Fatalf("second step must depend on materialized first step id: %+v", byOrder[2].DependsOn)
	}
}

func TestCreateAgentRunbookTaskMaterializesDeclaredDAG(t *testing.T) {
	// 显式 DAG 钉扎：钻石 1→{2,3}→4 模板序引用重映射为物化步骤 ID；
	// 根步骤空依赖；扇入步骤携带两个依赖。
	media, specs := agentRunbookFixture()
	tpl := &ExecutableRunbook{
		TemplateID: "tpl-dag", Name: "DAG 演练", OperationType: "runbook", RiskLevel: "low",
		Steps: []ExecutableRunbookStep{
			{StepID: "s1", StepOrder: 1, Name: "诊断", ActionType: "command", RiskLevel: "low",
				CommandSpecID: "spec-check", DefaultParameters: map[string]any{"service": "nginx"},
				MediumSelector: RunbookMediumSelector{MediumType: "jumpbox", Environment: "prod"}},
			{StepID: "s2", StepOrder: 2, Name: "分支A", ActionType: "command", RiskLevel: "low",
				CommandSpecID: "spec-check", DefaultParameters: map[string]any{"service": "nginx"},
				MediumSelector: RunbookMediumSelector{MediumType: "jumpbox", Environment: "prod"},
				DependsOn:      []int{1}},
			{StepID: "s3", StepOrder: 3, Name: "分支B", ActionType: "command", RiskLevel: "low",
				CommandSpecID: "spec-check", DefaultParameters: map[string]any{"service": "nginx"},
				MediumSelector: RunbookMediumSelector{MediumType: "jumpbox", Environment: "prod"},
				DependsOn:      []int{1}},
			{StepID: "s4", StepOrder: 4, Name: "核验", ActionType: "command", RiskLevel: "low",
				CommandSpecID: "spec-check", DefaultParameters: map[string]any{"service": "nginx"},
				MediumSelector: RunbookMediumSelector{MediumType: "jumpbox", Environment: "prod"},
				DependsOn:      []int{2, 3}},
		},
	}
	svc, _, stepRepo := newAgentRunbookService(media, specs, tpl)
	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTaskInput{
		SourceType:        "manual",
		RunbookTemplateID: "tpl-dag", ExecutionMode: "agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	steps, _ := stepRepo.ListByTaskID(context.Background(), created.TaskID)
	if len(steps) != 4 {
		t.Fatalf("expected 4 steps, got %d", len(steps))
	}
	byOrder := map[int]domain.Step{}
	for _, st := range steps {
		byOrder[st.StepOrder] = st
	}
	if len(byOrder[1].DependsOn) != 0 {
		t.Fatalf("root step must have empty deps, got %v", byOrder[1].DependsOn)
	}
	for _, order := range []int{2, 3} {
		deps := byOrder[order].DependsOn
		if len(deps) != 1 || deps[0] != byOrder[1].ID {
			t.Fatalf("step %d must depend on materialized root id: %v", order, deps)
		}
	}
	fanIn := map[string]bool{}
	for _, d := range byOrder[4].DependsOn {
		fanIn[d] = true
	}
	if len(byOrder[4].DependsOn) != 2 || !fanIn[byOrder[2].ID] || !fanIn[byOrder[3].ID] {
		t.Fatalf("fan-in step must depend on both branches: %v", byOrder[4].DependsOn)
	}
	// 模板 step_id 绝不可泄漏进物化依赖——依赖键恒为物化 ID。
	for _, st := range steps {
		for _, d := range st.DependsOn {
			if d == "s1" || d == "s2" || d == "s3" {
				t.Fatalf("template step_id %q leaked into materialized deps", d)
			}
		}
	}
}

func TestCreateAgentRunbookTaskRejectsMissingSpec(t *testing.T) {
	media, specs := agentRunbookFixture()
	tpl := agentRunbookTemplate()
	tpl.Steps[0].CommandSpecID = ""
	svc, _, _ := newAgentRunbookService(media, specs, tpl)
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTaskInput{
		SourceType:        "manual",
		RunbookTemplateID: "tpl-agent", ExecutionMode: "agent",
	})
	if err == nil || !strings.Contains(err.Error(), "no command_spec_id") {
		t.Fatalf("expected missing spec rejection, got %v", err)
	}
}

func TestCreateAgentRunbookTaskSelectorNoMatch(t *testing.T) {
	media, specs := agentRunbookFixture()
	tpl := agentRunbookTemplate()
	tpl.Steps[0].MediumSelector = RunbookMediumSelector{MediumType: "kubernetes_pod"}
	svc, _, _ := newAgentRunbookService(media, specs, tpl)
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTaskInput{
		SourceType:        "manual",
		RunbookTemplateID: "tpl-agent", ExecutionMode: "agent",
	})
	if err == nil || !strings.Contains(err.Error(), "no enabled medium matches selector") {
		t.Fatalf("expected selector no-match, got %v", err)
	}
}

func TestCreateAgentRunbookTaskExplicitMediumFallback(t *testing.T) {
	media, specs := agentRunbookFixture()
	tpl := agentRunbookTemplate()
	tpl.Steps[0].MediumSelector = RunbookMediumSelector{}
	tpl.Steps[1].MediumSelector = RunbookMediumSelector{}
	svc, taskRepo, _ := newAgentRunbookService(media, specs, tpl)
	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTaskInput{
		SourceType:        "manual",
		RunbookTemplateID: "tpl-agent", ExecutionMode: "agent", MediumID: "med-jb-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if taskRepo.byID[created.TaskID].MediumID != "med-jb-1" {
		t.Fatal("explicit medium fallback failed")
	}
}

func TestResolveMediumBySelectorDeterministicOrdering(t *testing.T) {
	media := &fakeMediumLister{media: []domain.ExecutionMedium{
		{MediumID: "med-b", MediumType: "jumpbox", Enabled: true, HealthStatus: domain.MediumHealthOffline},
		{MediumID: "med-a", MediumType: "jumpbox", Enabled: true, HealthStatus: domain.MediumHealthOnline},
		{MediumID: "med-c", MediumType: "jumpbox", Enabled: false, HealthStatus: domain.MediumHealthOnline},
	}}
	got, err := resolveMediumBySelector(context.Background(), media, RunbookMediumSelector{MediumType: "jumpbox"})
	if err != nil {
		t.Fatal(err)
	}
	if got.MediumID != "med-a" {
		t.Fatalf("expected online medium med-a, got %s", got.MediumID)
	}
}

func TestCapabilitiesCover(t *testing.T) {
	if !capabilitiesCover([]string{"shell", "systemd"}, []string{"shell"}) {
		t.Fatal("expected cover")
	}
	if capabilitiesCover([]string{"shell"}, []string{"shell", "kubectl"}) {
		t.Fatal("expected no cover")
	}
	if !capabilitiesCover(nil, nil) {
		t.Fatal("empty want should always cover")
	}
}
