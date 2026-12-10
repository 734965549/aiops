package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
)

type fakeMediumWriteRepo struct {
	byID map[string]*domain.ExecutionMedium
}

func newFakeMediumWriteRepo() *fakeMediumWriteRepo {
	return &fakeMediumWriteRepo{byID: map[string]*domain.ExecutionMedium{}}
}
func (r *fakeMediumWriteRepo) Create(_ context.Context, m *domain.ExecutionMedium) error {
	cp := *m
	r.byID[m.MediumID] = &cp
	return nil
}
func (r *fakeMediumWriteRepo) Update(_ context.Context, m *domain.ExecutionMedium) error {
	cp := *m
	r.byID[m.MediumID] = &cp
	return nil
}
func (r *fakeMediumWriteRepo) GetByID(_ context.Context, id string) (*domain.ExecutionMedium, error) {
	if m, ok := r.byID[id]; ok {
		cp := *m
		return &cp, nil
	}
	return nil, domain.ErrNotFound
}
func (r *fakeMediumWriteRepo) List(context.Context, domain.MediumFilter) ([]domain.ExecutionMedium, error) {
	return nil, nil
}
func (r *fakeMediumWriteRepo) Count(context.Context, domain.MediumFilter) (int64, error) {
	return 0, nil
}

func TestMediumUpdatePartialFields(t *testing.T) {
	repo := newFakeMediumWriteRepo()
	repo.byID["med-1"] = &domain.ExecutionMedium{
		MediumID: "med-1", Name: "旧名", MediumType: "jumpbox", Environment: "prod",
		Enabled: true, MaxRiskLevel: domain.RiskMedium,
	}
	audit := &captureAuditRecorder{}
	svc := NewMediumService(repo, audit)
	svc.now = func() time.Time { return time.Date(2026, 12, 5, 16, 0, 0, 0, time.UTC) }

	newName := "新跳板机"
	newRisk := "high"
	caps := []string{"shell", "kubectl"}
	out, err := svc.Update(context.Background(), Actor{UserID: "u1"}, "med-1", UpdateMediumInput{
		Name: &newName, MaxRiskLevel: &newRisk, Capabilities: &caps,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Name != "新跳板机" || out.MaxRiskLevel != "high" {
		t.Fatalf("update not applied: %+v", out)
	}
	if len(out.Capabilities) != 2 {
		t.Fatalf("capabilities not applied: %+v", out.Capabilities)
	}
	// 未指定字段不变
	if repo.byID["med-1"].Environment != "prod" {
		t.Fatal("untouched field must not change")
	}
	// 审计留痕
	found := false
	for _, rec := range audit.records {
		if rec.Action == AuditMediumUpdate && rec.ResourceID == "med-1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected media update audit, got %+v", audit.records)
	}
}

func TestMediumUpdateRejectsInvalidRisk(t *testing.T) {
	repo := newFakeMediumWriteRepo()
	repo.byID["med-1"] = &domain.ExecutionMedium{MediumID: "med-1", Name: "x", Enabled: true}
	svc := NewMediumService(repo, NoopAuditRecorder{})
	bad := "extreme"
	_, err := svc.Update(context.Background(), Actor{UserID: "u1"}, "med-1", UpdateMediumInput{MaxRiskLevel: &bad})
	if err == nil {
		t.Fatal("expected invalid risk rejection")
	}
}

func TestMediumSetEnabledToggle(t *testing.T) {
	repo := newFakeMediumWriteRepo()
	repo.byID["med-1"] = &domain.ExecutionMedium{MediumID: "med-1", Name: "x", Enabled: true}
	audit := &captureAuditRecorder{}
	svc := NewMediumService(repo, audit)

	out, err := svc.SetEnabled(context.Background(), Actor{UserID: "u1"}, "med-1", false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Enabled {
		t.Fatal("medium must be disabled")
	}
	hasDisable := false
	for _, rec := range audit.records {
		if rec.Action == AuditMediumDisable {
			hasDisable = true
		}
	}
	if !hasDisable {
		t.Fatal("expected disable audit action")
	}
	// 幂等：重复禁用不重复审计
	before := len(audit.records)
	if _, err := svc.SetEnabled(context.Background(), Actor{UserID: "u1"}, "med-1", false); err != nil {
		t.Fatal(err)
	}
	if len(audit.records) != before {
		t.Fatal("idempotent toggle must not write extra audit")
	}
}

func TestAgentSetDisabledToggle(t *testing.T) {
	agents := newFakeAgentRepo()
	agents.byID["agent-1"] = &domain.ExecutionAgent{
		AgentID: "agent-1", MediumID: "med-1", Status: domain.AgentOnline,
	}
	audit := &captureAuditRecorder{}
	svc := NewAgentService(agents, nil, nil, audit)

	out, err := svc.SetDisabled(context.Background(), Actor{UserID: "u1"}, "agent-1", true)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Disabled {
		t.Fatal("agent must be disabled")
	}
	if !agents.byID["agent-1"].Disabled {
		t.Fatal("repo state must persist disabled")
	}
	found := false
	for _, rec := range audit.records {
		if rec.Action == "agent_disabled" && rec.ResourceType == "execution_agent" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected agent_disabled audit, got %+v", audit.records)
	}
	// 重新启用
	out2, err := svc.SetDisabled(context.Background(), Actor{UserID: "u1"}, "agent-1", false)
	if err != nil {
		t.Fatal(err)
	}
	if out2.Disabled {
		t.Fatal("agent must be re-enabled")
	}
}

func TestAgentListFiltering(t *testing.T) {
	agents := newFakeAgentRepo()
	agents.byID["agent-1"] = &domain.ExecutionAgent{AgentID: "agent-1", MediumID: "med-1", Status: domain.AgentOnline}
	agents.byID["agent-2"] = &domain.ExecutionAgent{AgentID: "agent-2", MediumID: "med-2", Status: domain.AgentOffline}
	svc := NewAgentService(agents, nil, nil, NoopAuditRecorder{})

	out, total, err := svc.List(context.Background(), ListAgentsQuery{Page: 1, PageSize: 20, MediumID: "med-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].AgentID != "agent-1" {
		t.Fatalf("medium filter wrong: %+v", out)
	}
	_ = total
	out2, _, err := svc.List(context.Background(), ListAgentsQuery{Page: 1, PageSize: 20, Status: "offline"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out2) != 1 || out2[0].AgentID != "agent-2" {
		t.Fatalf("status filter wrong: %+v", out2)
	}
}
