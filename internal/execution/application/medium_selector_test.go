package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeSpecRepo struct {
	byID map[string]*domain.CommandSpec
}

func (r *fakeSpecRepo) Create(_ context.Context, spec *domain.CommandSpec) error {
	cp := *spec
	r.byID[spec.CommandSpecID] = &cp
	return nil
}
func (r *fakeSpecRepo) Update(_ context.Context, spec *domain.CommandSpec) error {
	cp := *spec
	r.byID[spec.CommandSpecID] = &cp
	return nil
}
func (r *fakeSpecRepo) GetByID(_ context.Context, id string) (*domain.CommandSpec, error) {
	spec, ok := r.byID[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *spec
	return &cp, nil
}
func (r *fakeSpecRepo) List(_ context.Context, _ *bool, _, _ int) ([]domain.CommandSpec, error) {
	return nil, nil
}
func (r *fakeSpecRepo) Count(_ context.Context, _ *bool) (int64, error) { return 0, nil }

type fakeTaskStore struct{ created []*domain.Task }

func (s *fakeTaskStore) CreateWithSteps(_ context.Context, task *domain.Task, _ []domain.Step) error {
	cp := *task
	s.created = append(s.created, &cp)
	return nil
}
func (s *fakeTaskStore) Create(_ context.Context, task *domain.Task) error {
	cp := *task
	s.created = append(s.created, &cp)
	return nil
}
func (s *fakeTaskStore) GetByID(context.Context, string) (*domain.Task, error) {
	return nil, domain.ErrNotFound
}
func (s *fakeTaskStore) Update(context.Context, *domain.Task) error { return nil }
func (s *fakeTaskStore) UpdateStatusIf(_ context.Context, _ string, _, _ domain.TaskStatus, _ func(*domain.Task)) (*domain.Task, error) {
	return nil, domain.ErrNotFound
}
func (s *fakeTaskStore) List(context.Context, domain.TaskFilter) ([]domain.Task, error) {
	return nil, nil
}
func (s *fakeTaskStore) Count(context.Context, domain.TaskFilter) (int64, error) { return 0, nil }

func (s *fakeTaskStore) VisibleForUser(context.Context, string, string, []string) (bool, error) {
	return true, nil
}

func newSelectorFixture() (*TaskService, *fakeMediumRepo, *fakeAgentRepo, *fakeSpecRepo) {
	media := newFakeMediumRepo()
	agents := newFakeAgentRepo()
	specs := &fakeSpecRepo{byID: map[string]*domain.CommandSpec{}}
	svc := NewTaskService(nil, nil, nil, nil, nil, nil, nil, media, specs)
	svc.SetAgentRepository(agents)
	return svc, media, agents, specs
}

func seedSelectorFixture(media *fakeMediumRepo, agents *fakeAgentRepo, specs *fakeSpecRepo) {
	now := time.Now()
	specs.byID["spec-1"] = &domain.CommandSpec{
		CommandSpecID: "spec-1", Name: "disk check", MediumTypes: []string{"jumpbox"},
		RiskLevel: domain.RiskLow, Enabled: true,
		CommandTemplate: "df -h", ArgumentSchema: map[string]any{},
	}
	media.byID["med-older"] = &domain.ExecutionMedium{
		MediumID: "med-older", MediumType: domain.MediumJumpbox, Enabled: true,
		HealthStatus: domain.MediumHealthOnline, MaxRiskLevel: domain.RiskMedium, CreatedAt: now.Add(-time.Hour),
	}
	media.byID["med-newer"] = &domain.ExecutionMedium{
		MediumID: "med-newer", MediumType: domain.MediumJumpbox, Enabled: true,
		HealthStatus: domain.MediumHealthOnline, MaxRiskLevel: domain.RiskMedium, CreatedAt: now,
	}
	agents.byID["agent-1"] = &domain.ExecutionAgent{
		AgentID: "agent-1", MediumID: "med-older", Status: domain.AgentOnline, FreeSlots: 1,
	}
	agents.byID["agent-2"] = &domain.ExecutionAgent{
		AgentID: "agent-2", MediumID: "med-newer", Status: domain.AgentOnline, FreeSlots: 3,
	}
}

func TestSelectMediumPrefersMostFreeSlots(t *testing.T) {
	svc, media, agents, specs := newSelectorFixture()
	seedSelectorFixture(media, agents, specs)

	medium, risk, detail, err := svc.selectMediumForSpec(context.Background(), specs.byID["spec-1"], "staging", "")
	if err != nil {
		t.Fatalf("select medium: %v", err)
	}
	if medium.MediumID != "med-newer" {
		t.Fatalf("expected med-newer (3 free slots), got %s", medium.MediumID)
	}
	if risk != domain.RiskLow {
		t.Fatalf("expected low risk, got %s", risk)
	}
	if detail["selection"] != "auto" || detail["candidates"].(int) != 2 {
		t.Fatalf("unexpected audit detail: %+v", detail)
	}
}

func TestSelectMediumPrefersOnlineHealthOverSlots(t *testing.T) {
	svc, media, agents, specs := newSelectorFixture()
	seedSelectorFixture(media, agents, specs)
	// med-newer 槽位多但健康非 online；应选 med-older
	m := media.byID["med-newer"]
	m.HealthStatus = domain.MediumHealthUnknown

	medium, _, _, err := svc.selectMediumForSpec(context.Background(), specs.byID["spec-1"], "staging", "")
	if err != nil {
		t.Fatalf("select medium: %v", err)
	}
	if medium.MediumID != "med-older" {
		t.Fatalf("expected med-older (online health first), got %s", medium.MediumID)
	}
}

func TestSelectMediumNoMatchReturnsPreconditionWithReasons(t *testing.T) {
	svc, media, agents, specs := newSelectorFixture()
	seedSelectorFixture(media, agents, specs)
	// 全部 agent 离线 + 无空余槽位
	agents.byID["agent-1"].Status = domain.AgentOffline
	agents.byID["agent-2"].FreeSlots = 0

	_, _, _, err := svc.selectMediumForSpec(context.Background(), specs.byID["spec-1"], "staging", "")
	if err == nil {
		t.Fatal("expected precondition failure")
	}
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected FAILED_PRECONDITION, got %v", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "no online agent") && !strings.Contains(msg, "no free slots") {
		t.Fatalf("expected explicit rejection reasons, got %q", msg)
	}
}

func TestSelectMediumRejectsRiskOverMax(t *testing.T) {
	svc, media, agents, specs := newSelectorFixture()
	seedSelectorFixture(media, agents, specs)
	// target_host 类型提升风险到 high 超过 max_risk_level=medium → 全部排除
	specs.byID["spec-1"].MediumTypes = []string{"target_host"}
	for _, m := range media.byID {
		m.MediumType = domain.MediumTargetHost
	}

	_, _, _, err := svc.selectMediumForSpec(context.Background(), specs.byID["spec-1"], "prod", "")
	if err == nil || apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected FAILED_PRECONDITION, got %v", err)
	}
	if !strings.Contains(err.Error(), "max_risk_level") {
		t.Fatalf("expected max_risk_level reason, got %q", err.Error())
	}
}

func TestCreateAgentTaskAutoSelectsMediumWhenOmitted(t *testing.T) {
	media := newFakeMediumRepo()
	agents := newFakeAgentRepo()
	specs := &fakeSpecRepo{byID: map[string]*domain.CommandSpec{}}
	store := &fakeTaskStore{}
	audit := &recordingAudit{}
	svc := NewTaskService(store, &fakeStepRepo{}, store, nil, nil, audit, nil, media, specs)
	svc.SetAgentRepository(agents)
	seedSelectorFixture(media, agents, specs)

	out, err := svc.Create(context.Background(), Actor{UserID: "u-1"}, CreateTaskInput{
		Name: "auto medium task", SourceType: "manual", OperationType: "command",
		ExecutionMode: "agent", CommandSpecID: "spec-1", Environment: "staging",
	})
	if err != nil {
		t.Fatalf("create with auto selection: %v", err)
	}
	if len(store.created) != 1 {
		t.Fatalf("expected one created task, got %d", len(store.created))
	}
	task := store.created[0]
	if task.MediumID == "" {
		t.Fatal("expected medium_id filled by auto selection")
	}
	if out.TaskID == "" {
		t.Fatal("expected task id")
	}
	if !audit.hasAction("execution_medium/select") {
		t.Fatalf("expected execution_medium/select audit, got %+v", audit.actions)
	}
}

func TestCreateAgentTaskNoMatchFails412(t *testing.T) {
	media := newFakeMediumRepo()
	agents := newFakeAgentRepo()
	specs := &fakeSpecRepo{byID: map[string]*domain.CommandSpec{}}
	store := &fakeTaskStore{}
	svc := NewTaskService(store, &fakeStepRepo{}, store, nil, nil, nil, nil, media, specs)
	svc.SetAgentRepository(agents)
	seedSelectorFixture(media, agents, specs)
	delete(agents.byID, "agent-1")
	delete(agents.byID, "agent-2")

	_, err := svc.Create(context.Background(), Actor{UserID: "u-1"}, CreateTaskInput{
		Name: "auto medium task", SourceType: "manual", OperationType: "command",
		ExecutionMode: "agent", CommandSpecID: "spec-1", Environment: "staging",
	})
	if err == nil || apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected FAILED_PRECONDITION, got %v", err)
	}
}

type recordingAudit struct {
	actions  []string
	payloads []map[string]any
}

func (r *recordingAudit) Record(_ context.Context, rec AuditRecord) error {
	r.actions = append(r.actions, string(rec.Action))
	r.payloads = append(r.payloads, rec.Payload)
	return nil
}

func (r *recordingAudit) hasAction(action string) bool {
	for _, a := range r.actions {
		if a == action {
			return true
		}
	}
	return false
}

func TestCreateCloudRunMediumRequiresAccount(t *testing.T) {
	svc := NewMediumService(newFakeMediumRepo(), NoopAuditRecorder{})
	// 缺账号拒绝。
	if _, err := svc.Create(context.Background(), Actor{}, CreateMediumInput{
		Name: "coc", MediumType: "cloud_run_command", Region: "cn-north-4",
	}); err == nil {
		t.Fatal("cloud_run_command without integration_account_id must reject")
	}
	// 缺 region 拒绝。
	if _, err := svc.Create(context.Background(), Actor{}, CreateMediumInput{
		Name: "coc", MediumType: "cloud_run_command", IntegrationAccountID: "acc-1",
	}); err == nil {
		t.Fatal("cloud_run_command without region must reject")
	}
	// 主路径。
	out, err := svc.Create(context.Background(), Actor{}, CreateMediumInput{
		Name: "coc", MediumType: "cloud_run_command", Region: "cn-north-4", IntegrationAccountID: "acc-1",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if out.IntegrationAccountID != "acc-1" {
		t.Fatalf("dto account = %q", out.IntegrationAccountID)
	}
	// jumpbox 无账号不拒绝（非 cloud 类型语义不适用）。
	if _, err := svc.Create(context.Background(), Actor{}, CreateMediumInput{
		Name: "jb", MediumType: "jumpbox",
	}); err != nil {
		t.Fatalf("jumpbox create: %v", err)
	}
}
