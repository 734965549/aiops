package application

import (
	"context"
	"strings"
	"testing"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 L5d/L5e/L5f 模板编排控制声明：写入期校验、DTO 回显、依赖不丢失的回归钉扎。

func newOrchestrationTemplateService() *TemplateService {
	templates := newFakeRBTemplateRepo()
	steps := newFakeRBStepRepo(templates)
	return NewTemplateService(templates, steps, nil, NoopAuditRecorder{})
}

func step(order int, deps []int, cond map[string]any) CreateStepInput {
	return CreateStepInput{
		StepOrder: order, Name: "s", ActionType: "command", RiskLevel: "low",
		DependsOn: deps, Condition: cond,
	}
}

func eqStatus(order int, want string) map[string]any {
	return map[string]any{"path": "steps." + itoa(order) + ".status", "op": "eq", "value": want}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := []byte{}
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func TestTemplateDTOReturnsDependsOnContinueOnFailAndCondition(t *testing.T) {
	svc := newOrchestrationTemplateService()
	in := CreateTemplateInput{
		Name: "dag", OperationType: "runbook", RiskLevel: "medium", Enabled: true, MaxParallel: 4,
		Steps: []CreateStepInput{
			step(1, nil, nil),
			{StepOrder: 2, Name: "opt", ActionType: "command", RiskLevel: "low", DependsOn: []int{1}, ContinueOnFail: true},
			step(3, []int{1, 2}, eqStatus(2, "failed")),
		},
	}
	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, in)
	if err != nil {
		t.Fatal(err)
	}
	// 回归：此前 ToStepDTO 从不赋值 depends_on，详情永远不返回依赖，
	// 前端编辑回显为空，保存即清空整张依赖图。创建响应与详情响应都必须带依赖。
	for name, dto := range map[string]*TemplateDetailDTO{"create": created} {
		assertOrchestrationDTO(t, name, dto)
	}
	detail, err := svc.GetDetail(context.Background(), created.Template.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertOrchestrationDTO(t, "detail", detail)
}

func assertOrchestrationDTO(t *testing.T, name string, dto *TemplateDetailDTO) {
	t.Helper()
	if dto.Template.MaxParallel != 4 {
		t.Fatalf("%s: max_parallel lost: %d", name, dto.Template.MaxParallel)
	}
	byOrder := map[int]StepDTO{}
	for _, st := range dto.Steps {
		byOrder[st.StepOrder] = st
	}
	if len(byOrder[3].DependsOn) != 2 || byOrder[3].DependsOn[0] != 1 || byOrder[3].DependsOn[1] != 2 {
		t.Fatalf("%s: depends_on must be returned, got %v", name, byOrder[3].DependsOn)
	}
	if !byOrder[2].ContinueOnFail || byOrder[1].ContinueOnFail {
		t.Fatalf("%s: continue_on_fail must round trip per step: %+v", name, byOrder)
	}
	if byOrder[3].Condition["op"] != "eq" || byOrder[1].Condition != nil {
		t.Fatalf("%s: condition must round trip only on the declaring step: %+v", name, byOrder)
	}
}

func TestUpdatePreservesDependenciesWhenFormEchoesDetail(t *testing.T) {
	svc := newOrchestrationTemplateService()
	ctx := context.Background()
	created, err := svc.Create(ctx, Actor{UserID: "u1"}, CreateTemplateInput{
		Name: "dag", OperationType: "runbook", RiskLevel: "medium", Enabled: true,
		Steps: []CreateStepInput{step(1, nil, nil), step(2, nil, nil), step(3, []int{1, 2}, nil)},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 模拟前端"读详情→回传保存"：只有详情返回了 depends_on，回传才不会清空依赖图。
	detail, _ := svc.GetDetail(ctx, created.Template.ID)
	echo := UpdateTemplateInput{
		Name: detail.Template.Name, Enabled: true, OperationType: detail.Template.OperationType,
		RiskLevel: detail.Template.RiskLevel,
	}
	for _, st := range detail.Steps {
		echo.Steps = append(echo.Steps, CreateStepInput{
			StepOrder: st.StepOrder, Name: st.Name, ActionType: st.ActionType, RiskLevel: st.RiskLevel,
			DependsOn: st.DependsOn,
		})
	}
	updated, err := svc.Update(ctx, created.Template.ID, Actor{UserID: "u1"}, echo)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range updated.Steps {
		if st.StepOrder == 3 && len(st.DependsOn) != 2 {
			t.Fatalf("a read-then-save round trip must not wipe the dependency graph: %+v", st)
		}
	}
}

func TestConditionMayReferenceAncestorsOnly(t *testing.T) {
	svc := newOrchestrationTemplateService()
	create := func(steps ...CreateStepInput) error {
		_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTemplateInput{
			Name: "t", OperationType: "runbook", RiskLevel: "low", Steps: steps,
		})
		return err
	}
	// 显式 DAG：3 依赖 1,2 → 可引用 1/2；不可引用并行分支 4。
	if err := create(step(1, nil, nil), step(2, nil, nil), step(3, []int{1, 2}, eqStatus(2, "success"))); err != nil {
		t.Fatalf("ancestor reference must be accepted: %v", err)
	}
	if err := create(step(1, nil, nil), step(2, nil, nil), step(3, []int{1}, eqStatus(2, "success"))); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("referencing a non-ancestor (parallel branch) must be rejected, got %v", err)
	}
	// 传递祖先：3→2→1，3 可引用 1。
	if err := create(step(1, nil, nil), step(2, []int{1}, nil), step(3, []int{2}, eqStatus(1, "success"))); err != nil {
		t.Fatalf("transitive ancestor must be accepted: %v", err)
	}
	// 后继/自身引用：拒绝。
	if err := create(step(1, nil, eqStatus(2, "success")), step(2, []int{1}, nil)); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("referencing a successor must be rejected, got %v", err)
	}
	if err := create(step(1, nil, nil), step(2, []int{1}, eqStatus(2, "success"))); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("self reference must be rejected, got %v", err)
	}
}

func TestConditionAncestorsFollowLegacyLinearSynthesis(t *testing.T) {
	// 模板无任何 depends_on 声明：展开层合成线性链，祖先=全部更小序步骤。
	svc := newOrchestrationTemplateService()
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTemplateInput{
		Name: "legacy", OperationType: "runbook", RiskLevel: "low",
		Steps: []CreateStepInput{step(1, nil, nil), step(2, nil, nil), step(3, nil, eqStatus(1, "success"))},
	})
	if err != nil {
		t.Fatalf("legacy chain: step 3 may reference step 1: %v", err)
	}
	_, err = svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTemplateInput{
		Name: "legacy", OperationType: "runbook", RiskLevel: "low",
		Steps: []CreateStepInput{step(1, nil, eqStatus(2, "success")), step(2, nil, nil)},
	})
	if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("legacy chain: step 1 must not reference step 2, got %v", err)
	}
}

func TestConditionGrammarRejectedAtAuthoringTime(t *testing.T) {
	svc := newOrchestrationTemplateService()
	for name, cond := range map[string]map[string]any{
		"unknown op":    {"path": "steps.1.status", "op": "regex", "value": "x"},
		"free text":     {"eval": "1+1"},
		"bad status":    {"path": "steps.1.status", "op": "eq", "value": "running"},
		"param path":    {"path": "parameters.x", "op": "eq", "value": "y"},
		"oversized str": {"path": "steps.1.output.a", "op": "eq", "value": strings.Repeat("x", 300)},
	} {
		_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTemplateInput{
			Name: "t", OperationType: "runbook", RiskLevel: "low",
			Steps: []CreateStepInput{step(1, nil, nil), step(2, []int{1}, cond)},
		})
		if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
			t.Fatalf("%s must be rejected with INVALID_ARGUMENT, got %v", name, err)
		}
	}
}

func TestMaxParallelRange(t *testing.T) {
	svc := newOrchestrationTemplateService()
	for _, n := range []int{-1, MaxParallelLimit + 1, 1000} {
		_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTemplateInput{
			Name: "t", OperationType: "runbook", RiskLevel: "low", MaxParallel: n,
			Steps: []CreateStepInput{step(1, nil, nil)},
		})
		if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
			t.Fatalf("max_parallel %d must be rejected, got %v", n, err)
		}
	}
	for _, n := range []int{0, 1, MaxParallelLimit} {
		if _, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTemplateInput{
			Name: "t", OperationType: "runbook", RiskLevel: "low", MaxParallel: n,
			Steps: []CreateStepInput{step(1, nil, nil)},
		}); err != nil {
			t.Fatalf("max_parallel %d must be accepted: %v", n, err)
		}
	}
}

func TestGetForExecutionCarriesOrchestrationControls(t *testing.T) {
	svc := newOrchestrationTemplateService()
	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTemplateInput{
		Name: "dag", OperationType: "runbook", RiskLevel: "low", Enabled: true, MaxParallel: 2,
		Steps: []CreateStepInput{
			{StepOrder: 1, Name: "a", ActionType: "command", RiskLevel: "low", ContinueOnFail: true},
			step(2, []int{1}, eqStatus(1, "failed")),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	exec, err := svc.GetForExecution(context.Background(), created.Template.ID)
	if err != nil {
		t.Fatal(err)
	}
	if exec.Template.MaxParallel != 2 || !exec.Steps[0].ContinueOnFail || exec.Steps[1].Condition["op"] != "eq" {
		t.Fatalf("execution view must carry the declarations: %+v", exec)
	}
}
