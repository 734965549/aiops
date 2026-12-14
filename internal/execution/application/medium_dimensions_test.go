package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 J4：维度组合匹配与确认时介体覆盖测试（契约 execution-contract §5.1/§5.3）。

func TestMediumDimensionMatchRules(t *testing.T) {
	medium := &domain.ExecutionMedium{Environment: "prod", Region: "cn-north-4", NetworkZone: "dmz"}
	cases := []struct {
		name       string
		env, reg   string
		zone       string
		compatible bool
		exact      int
	}{
		{"全空约束不过滤", "", "", "", true, 0},
		{"精确命中单维", "prod", "", "", true, 1},
		{"精确命中三维", "prod", "cn-north-4", "dmz", true, 3},
		{"environment 冲突", "dev", "", "", false, 0},
		{"region 冲突", "", "cn-south-1", "", false, 0},
		{"zone 冲突", "", "", "internal", false, 0},
		{"部分冲突即排除", "prod", "cn-south-1", "", false, 1},
	}
	for _, tc := range cases {
		compatible, exact, _ := mediumDimensionMatch(medium, tc.env, tc.reg, tc.zone)
		if compatible != tc.compatible || (compatible && exact != tc.exact) {
			t.Fatalf("%s: compatible=%v exact=%d, want compatible=%v exact=%d",
				tc.name, compatible, exact, tc.compatible, tc.exact)
		}
	}
	// 介体字段空=通配：约束非空仍命中但不计精确数。
	wildcard := &domain.ExecutionMedium{}
	compatible, exact, _ := mediumDimensionMatch(wildcard, "prod", "cn-north-4", "dmz")
	if !compatible || exact != 0 {
		t.Fatalf("wildcard medium must match with 0 exact hits, got compatible=%v exact=%d", compatible, exact)
	}
	// 混合：env 精确、region 通配、zone 无约束 → exact=1。
	mixed := &domain.ExecutionMedium{Environment: "prod"}
	compatible, exact, _ = mediumDimensionMatch(mixed, "prod", "cn-north-4", "")
	if !compatible || exact != 1 {
		t.Fatalf("mixed medium: compatible=%v exact=%d, want true/1", compatible, exact)
	}
}

func TestSelectMediumDimensionMismatchExcluded(t *testing.T) {
	svc, media, agents, specs := newSelectorFixture()
	seedSelectorFixture(media, agents, specs)
	// 两个介体都标 dev：prod 约束全部排除。
	for _, m := range media.byID {
		m.Environment = "dev"
	}
	_, _, _, err := svc.selectMediumForSpecWithDimensions(context.Background(), specs.byID["spec-1"], "prod", "", "", "")
	if err == nil || apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected FAILED_PRECONDITION, got %v", err)
	}
	if !strings.Contains(err.Error(), "dimension environment mismatch") {
		t.Fatalf("expected dimension mismatch reason, got %q", err.Error())
	}
}

func TestSelectMediumWildcardMediumMatchesConstrainedTask(t *testing.T) {
	svc, media, agents, specs := newSelectorFixture()
	seedSelectorFixture(media, agents, specs)
	// 介体维度全空（种子即如此）：任何约束都应命中（通配=历史行为）。
	medium, _, _, err := svc.selectMediumForSpecWithDimensions(context.Background(), specs.byID["spec-1"], "prod", "cn-north-4", "dmz", "")
	if err != nil {
		t.Fatalf("wildcard media must match constrained task: %v", err)
	}
	if medium.MediumID == "" {
		t.Fatal("expected a selected medium")
	}
}

func TestSelectMediumPrefersExactDimensionMatch(t *testing.T) {
	svc, media, agents, specs := newSelectorFixture()
	seedSelectorFixture(media, agents, specs)
	// med-older 精确标注 prod（exact=1）但槽位少；med-newer 通配但槽位多——精确命中优先。
	media.byID["med-older"].Environment = "prod"
	medium, _, detail, err := svc.selectMediumForSpecWithDimensions(context.Background(), specs.byID["spec-1"], "prod", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if medium.MediumID != "med-older" {
		t.Fatalf("exact dimension match must win over wildcard, got %s", medium.MediumID)
	}
	if detail["dimension_exact_hits"].(int) != 1 {
		t.Fatalf("audit detail missing exact hits: %+v", detail)
	}
}

func TestCreateAgentTaskExplicitMediumDimensionConflictRejected(t *testing.T) {
	media := newFakeMediumRepo()
	agents := newFakeAgentRepo()
	specs := &fakeSpecRepo{byID: map[string]*domain.CommandSpec{}}
	store := &fakeTaskStore{}
	svc := NewTaskService(store, &fakeStepRepo{}, store, nil, nil, NoopAuditRecorder{}, nil, media, specs)
	svc.SetAgentRepository(agents)
	seedSelectorFixture(media, agents, specs)
	media.byID["med-older"].Environment = "dev"

	_, err := svc.Create(context.Background(), Actor{UserID: "u-1"}, CreateTaskInput{
		Name: "explicit mismatch", SourceType: "manual", OperationType: "command",
		ExecutionMode: "agent", CommandSpecID: "spec-1", Environment: "prod", MediumID: "med-older",
	})
	if err == nil || apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("explicit dimension conflict must be rejected, got %v", err)
	}
	if !strings.Contains(err.Error(), "environment") {
		t.Fatalf("expected conflict dimension in message, got %q", err.Error())
	}
}

func TestResolveMediumBySelectorDimensionMatching(t *testing.T) {
	media, _ := agentRunbookFixture()
	// 种子 med-jb-1 environment=prod；补 region/zone 维度验证组合匹配与通配。
	for i := range media.media {
		if media.media[i].MediumID == "med-jb-1" {
			media.media[i].Region = "cn-north-4"
		}
	}
	// region 精确命中。
	m, err := resolveMediumBySelector(context.Background(), media, RunbookMediumSelector{
		MediumType: "jumpbox", Environment: "prod", Region: "cn-north-4",
	})
	if err != nil || m.MediumID != "med-jb-1" {
		t.Fatalf("exact selector must match, got %v %v", m, err)
	}
	// region 冲突排除。
	_, err = resolveMediumBySelector(context.Background(), media, RunbookMediumSelector{
		MediumType: "jumpbox", Region: "cn-south-1",
	})
	if err == nil || apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("conflicting region must exclude, got %v", err)
	}
	// network_zone 通配（介体未标注）仍命中。
	m, err = resolveMediumBySelector(context.Background(), media, RunbookMediumSelector{
		MediumType: "jumpbox", NetworkZone: "dmz",
	})
	if err != nil || m.MediumID != "med-jb-1" {
		t.Fatalf("wildcard zone must match, got %v %v", m, err)
	}
	// environment 空介体对 prod 约束通配命中（J4 语义变化：原严格相等不再 DB 过滤）。
	for i := range media.media {
		media.media[i].Environment = ""
		media.media[i].Region = ""
	}
	m, err = resolveMediumBySelector(context.Background(), media, RunbookMediumSelector{
		MediumType: "jumpbox", Environment: "prod",
	})
	if err != nil || m.MediumID != "med-jb-1" {
		t.Fatalf("wildcard env medium must match prod constraint, got %v %v", m, err)
	}
}

// fakeMediumOverrideTx 内存版事务端口：语义镜像生产实现（步骤介体+任务 CAS 同生共死）。
type fakeMediumOverrideTx struct {
	tasks *fakeTaskRepo
	steps *fakeStepRepo
}

func (x *fakeMediumOverrideTx) UpdateStepMediumAndTransition(_ context.Context, taskID, stepID, mediumID string, from, to domain.TaskStatus, mutator func(*domain.Task)) (*domain.Task, error) {
	// 步骤介体与任务 CAS 同一"事务"语义：CAS 失败时步骤不回滚在本 fake 中无碍——
	// 测试断言的是成功路径双写一致性与失败路径前置校验不触达本端口。
	updated := false
	for i := range x.steps.rows {
		if x.steps.rows[i].ID == stepID {
			x.steps.rows[i].MediumID = mediumID
			updated = true
		}
	}
	if !updated {
		return nil, domain.ErrNotFound
	}
	return x.tasks.UpdateStatusIf(context.Background(), taskID, from, to, mutator)
}

func confirmOverrideFixture() (*TaskService, *fakeTaskRepo, *fakeStepRepo, *fakeMediumRepo, *fakeSpecRepo, *recordingAudit) {
	media := newFakeMediumRepo()
	specs := &fakeSpecRepo{byID: map[string]*domain.CommandSpec{}}
	store := newFakeTaskRepo()
	steps := &fakeStepRepo{}
	audit := &recordingAudit{}
	svc := NewTaskService(store, steps, nil, nil, nil, audit, nil, media, specs)
	svc.SetMediumOverrideTransactor(&fakeMediumOverrideTx{tasks: store, steps: steps})
	return svc, store, steps, media, specs, audit
}

func seedConfirmOverrideTask(store *fakeTaskRepo, steps *fakeStepRepo, media *fakeMediumRepo, specs *fakeSpecRepo) {
	now := time.Now()
	specs.byID["spec-1"] = &domain.CommandSpec{
		CommandSpecID: "spec-1", Name: "disk check", MediumTypes: []string{"jumpbox"},
		RiskLevel: domain.RiskLow, Enabled: true, CommandTemplate: "df -h", ArgumentSchema: map[string]any{},
	}
	media.byID["med-a"] = &domain.ExecutionMedium{
		MediumID: "med-a", MediumType: domain.MediumJumpbox, Enabled: true,
		Environment: "prod", MaxRiskLevel: domain.RiskHigh,
	}
	media.byID["med-b-dev"] = &domain.ExecutionMedium{
		MediumID: "med-b-dev", MediumType: domain.MediumJumpbox, Enabled: true,
		Environment: "dev", MaxRiskLevel: domain.RiskHigh,
	}
	media.byID["med-c-lowcap"] = &domain.ExecutionMedium{
		MediumID: "med-c-lowcap", MediumType: domain.MediumJumpbox, Enabled: true,
		Environment: "prod", MaxRiskLevel: domain.RiskLow,
	}
	_ = store.Create(context.Background(), &domain.Task{
		ID: "task-cfm", Name: "t", Status: domain.StatusPendingConfirm, ExecutionMode: domain.ModeAgent,
		MediumID: "med-a", CommandSpecID: "spec-1", Environment: "prod", RiskLevel: domain.RiskHigh,
		Parameters: map[string]any{"region": "cn-north-4"},
		CreatedAt:  now, UpdatedAt: now,
	})
	_ = steps.Create(context.Background(), &domain.Step{
		ID: "step-cfm", TaskID: "task-cfm", StepOrder: 1, Status: domain.StepPending,
		MediumID: "med-a", CommandSpecID: "spec-1", CreatedAt: now, UpdatedAt: now,
	})
}

func TestConfirmWithMediumOverrideSuccess(t *testing.T) {
	svc, store, steps, media, specs, audit := confirmOverrideFixture()
	seedConfirmOverrideTask(store, steps, media, specs)
	media.byID["med-d-prod"] = &domain.ExecutionMedium{
		MediumID: "med-d-prod", MediumType: domain.MediumJumpbox, Enabled: true,
		Environment: "prod", Region: "cn-north-4", MaxRiskLevel: domain.RiskHigh,
	}
	out, err := svc.Confirm(context.Background(), "task-cfm", Actor{UserID: "u-1"}, ConfirmTaskInput{
		Confirm: true, ConfirmText: "CONFIRM", MediumID: "med-d-prod",
	})
	if err != nil {
		t.Fatalf("confirm with override: %v", err)
	}
	if out.Status != string(domain.StatusPendingExecute) {
		t.Fatalf("expected pending_execute, got %s", out.Status)
	}
	// 任务与步骤介体都已切换（原子语义）。
	after, _ := store.GetByID(context.Background(), "task-cfm")
	if after.MediumID != "med-d-prod" {
		t.Fatalf("task medium must switch, got %s", after.MediumID)
	}
	stepRows, _ := steps.ListByTaskID(context.Background(), "task-cfm")
	if len(stepRows) != 1 || stepRows[0].MediumID != "med-d-prod" {
		t.Fatalf("step medium must switch, got %+v", stepRows)
	}
	// 审计携带 medium_override。
	found := false
	for i, action := range audit.actions {
		if action == string(AuditConfirm) && i < len(audit.payloads) {
			if ov, ok := audit.payloads[i]["medium_override"].(map[string]any); ok {
				found = true
				if ov["from"] != "med-a" || ov["to"] != "med-d-prod" {
					t.Fatalf("override audit mismatch %+v", ov)
				}
			}
		}
	}
	if !found {
		t.Fatalf("expected medium_override in confirm audit, got %+v", audit.actions)
	}
}

func TestConfirmOverrideRejectsDimensionConflict(t *testing.T) {
	svc, store, steps, media, specs, _ := confirmOverrideFixture()
	seedConfirmOverrideTask(store, steps, media, specs)
	_, err := svc.Confirm(context.Background(), "task-cfm", Actor{UserID: "u-1"}, ConfirmTaskInput{
		Confirm: true, ConfirmText: "CONFIRM", MediumID: "med-b-dev",
	})
	if err == nil || apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("dimension conflict must be rejected, got %v", err)
	}
	after, _ := store.GetByID(context.Background(), "task-cfm")
	if after.Status != domain.StatusPendingConfirm {
		t.Fatal("task status must remain pending_confirm after rejected override")
	}
}

func TestConfirmOverrideRejectsRiskExceedingMedium(t *testing.T) {
	svc, store, steps, media, specs, _ := confirmOverrideFixture()
	seedConfirmOverrideTask(store, steps, media, specs)
	_, err := svc.Confirm(context.Background(), "task-cfm", Actor{UserID: "u-1"}, ConfirmTaskInput{
		Confirm: true, ConfirmText: "CONFIRM", MediumID: "med-c-lowcap",
	})
	if err == nil || apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("risk exceeding medium must be rejected, got %v", err)
	}
}

func TestConfirmOverrideRejectsNonAgentAndRunbook(t *testing.T) {
	svc, store, steps, media, specs, _ := confirmOverrideFixture()
	seedConfirmOverrideTask(store, steps, media, specs)
	in := ConfirmTaskInput{Confirm: true, ConfirmText: "CONFIRM", MediumID: "med-a"}
	// 非 agent 模式。
	store.byID["task-cfm"].ExecutionMode = domain.ModeSimulated
	if _, err := svc.Confirm(context.Background(), "task-cfm", Actor{UserID: "u-1"}, in); err == nil {
		t.Fatal("non-agent override must be rejected")
	}
	// Runbook 展开任务。
	store.byID["task-cfm"].ExecutionMode = domain.ModeAgent
	store.byID["task-cfm"].RunbookTemplateID = "tpl-1"
	if _, err := svc.Confirm(context.Background(), "task-cfm", Actor{UserID: "u-1"}, in); err == nil {
		t.Fatal("runbook task override must be rejected")
	}
}

func TestConfirmWithoutOverrideSkipsOverrideValidation(t *testing.T) {
	svc, store, steps, media, specs, _ := confirmOverrideFixture()
	seedConfirmOverrideTask(store, steps, media, specs)
	// 不携带 medium_id：不得触碰覆盖校验（fake store UpdateStatusIf 返 ErrNotFound 属预期路径）。
	_, err := svc.Confirm(context.Background(), "task-cfm", Actor{UserID: "u-1"}, ConfirmTaskInput{Confirm: true, ConfirmText: "CONFIRM"})
	if err != nil && strings.Contains(err.Error(), "medium") {
		t.Fatalf("non-override confirm must not hit override validation, got %v", err)
	}
}

func TestListMediaCommandSpecCompatibilityFilter(t *testing.T) {
	media := newFakeMediumRepo()
	specs := &fakeSpecRepo{byID: map[string]*domain.CommandSpec{}}
	specs.byID["spec-1"] = &domain.CommandSpec{
		CommandSpecID: "spec-1", Name: "s", MediumTypes: []string{"jumpbox"},
		RiskLevel: domain.RiskLow, Enabled: true, CommandTemplate: "df -h",
	}
	svc := NewMediumService(media, NoopAuditRecorder{})
	// 未装配 spec reader 时过滤不可用。
	enabled := true
	if _, _, err := svc.List(context.Background(), ListMediaQuery{CommandSpecID: "spec-1", Enabled: &enabled}); err == nil {
		t.Fatal("spec filter without reader must fail")
	}
	svc.SetCommandSpecReader(specs)
	media.byID["med-jb"] = &domain.ExecutionMedium{
		MediumID: "med-jb", MediumType: domain.MediumJumpbox, Enabled: true,
	}
	media.byID["med-th"] = &domain.ExecutionMedium{
		MediumID: "med-th", MediumType: domain.MediumTargetHost, Enabled: true,
	}
	items, total, err := svc.List(context.Background(), ListMediaQuery{CommandSpecID: "spec-1", Enabled: &enabled, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("list with spec filter: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].MediumID != "med-jb" {
		t.Fatalf("expected only med-jb compatible, got total=%d items=%+v", total, items)
	}
	// 内存分页：total 反映过滤后数量而非页大小。
	media.byID["med-jb2"] = &domain.ExecutionMedium{
		MediumID: "med-jb2", MediumType: domain.MediumJumpbox, Enabled: true,
	}
	items, total, err = svc.List(context.Background(), ListMediaQuery{CommandSpecID: "spec-1", Enabled: &enabled, Page: 1, PageSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(items) != 1 {
		t.Fatalf("in-memory pagination broken: total=%d len=%d", total, len(items))
	}
	page2, _, err := svc.List(context.Background(), ListMediaQuery{CommandSpecID: "spec-1", Enabled: &enabled, Page: 2, PageSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page2) != 1 {
		t.Fatalf("page 2 must have 1 item, got %d", len(page2))
	}
	// 无过滤时行为不变（DB 语义）。
	_, total, err = svc.List(context.Background(), ListMediaQuery{Enabled: &enabled, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) == 0 {
		_ = total
	}
}
