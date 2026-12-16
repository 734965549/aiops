package application

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// resolveMediumBySelector 按 selector 匹配启用介体：medium_type 精确、capabilities 必须全覆盖、
// environment/region/network_zone 维度组合匹配（批次 J4 通配语义，medium_dimensions.go——
// 介体维度空为通配、非空必须精确相等；此前 environment 为 DB 层严格相等，J4 起对齐统一语义）。
// 多命中排序：维度精确命中数多者优先 → online 优先 → medium_id 字典序，保证确定性（契约登记选择规则）。
func resolveMediumBySelector(ctx context.Context, media domain.MediumRepository, sel RunbookMediumSelector) (*domain.ExecutionMedium, error) {
	if media == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "medium repository is not configured")
	}
	enabled := true
	candidates, err := media.List(ctx, domain.MediumFilter{
		Enabled:    &enabled,
		MediumType: strings.TrimSpace(sel.MediumType),
		Limit:      200,
	})
	if err != nil {
		return nil, wrapExecError(err, "list execution mediums failed")
	}
	type hit struct {
		medium domain.ExecutionMedium
		exact  int
	}
	matched := make([]hit, 0, len(candidates))
	for _, m := range candidates {
		if !capabilitiesCover(m.Capabilities, sel.Capabilities) {
			continue
		}
		compatible, exact, _ := mediumDimensionMatch(&m, sel.Environment, sel.Region, sel.NetworkZone)
		if !compatible {
			continue
		}
		matched = append(matched, hit{medium: m, exact: exact})
	}
	if len(matched) == 0 {
		return nil, apperr.New(apperr.CodeFailedPrecondition, fmt.Sprintf(
			"no enabled medium matches selector type=%q environment=%q region=%q network_zone=%q capabilities=%v",
			sel.MediumType, sel.Environment, sel.Region, sel.NetworkZone, sel.Capabilities))
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].exact != matched[j].exact {
			return matched[i].exact > matched[j].exact
		}
		oi, oj := matched[i].medium.HealthStatus == domain.MediumHealthOnline, matched[j].medium.HealthStatus == domain.MediumHealthOnline
		if oi != oj {
			return oi
		}
		return matched[i].medium.MediumID < matched[j].medium.MediumID
	})
	result := matched[0].medium
	return &result, nil
}

func capabilitiesCover(have, want []string) bool {
	if len(want) == 0 {
		return true
	}
	set := make(map[string]bool, len(have))
	for _, c := range have {
		set[strings.TrimSpace(c)] = true
	}
	for _, c := range want {
		if !set[strings.TrimSpace(c)] {
			return false
		}
	}
	return true
}

func selectorIsZero(sel RunbookMediumSelector) bool {
	return strings.TrimSpace(sel.MediumType) == "" && strings.TrimSpace(sel.Environment) == "" && len(sel.Capabilities) == 0
}

// createAgentRunbookTask 展开 Runbook 模板为 Agent 多步任务（批次 3.3，同介体约束 v1）。
// 诚实边界（契约登记）：
//   - 仅 action_type=command 步骤可展开，其余类型显式失败；
//   - 每步必须携带 command_spec_id；spec 须存在且 enabled；
//   - 介体解析：步骤 selector 非空按 selector 匹配，空 selector 回退任务级显式 medium_id；
//     v1 要求全部步骤命中同一 medium，跨介体显式失败并列出冲突；
//   - 创建时物化 command_template/arguments/redaction 快照进 exec_step，spec 后续更新不影响历史任务；
//   - 步骤参数 = default_parameters 合并用户 parameters[step_id]（对象层覆盖），再按 spec argument_schema 校验。
//
// resolvedStep 展开期单步解析结果（批次 13：逐步携带各自介体——跨介体 DAG）。
type resolvedStep struct {
	step      ExecutableRunbookStep
	spec      *domain.CommandSpec
	arguments map[string]any
	medium    *domain.ExecutionMedium
}

func (s *TaskService) createAgentRunbookTask(
	ctx context.Context,
	actor Actor,
	in CreateTaskInput,
	taskID string,
	now time.Time,
	params map[string]any,
	rollback map[string]any,
	taskDryRun bool,
	runbookTpl *ExecutableRunbook,
) (*CreateTaskResult, error) {
	if s.media == nil || s.specs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "execution agent dependencies are not configured")
	}
	if len(runbookTpl.Steps) == 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "runbook template has no steps")
	}
	explicitMediumID := strings.TrimSpace(in.MediumID)
	if explicitMediumID == "" {
		if v, ok := params["medium_id"].(string); ok {
			explicitMediumID = strings.TrimSpace(v)
		}
	}
	resolved := make([]resolvedStep, 0, len(runbookTpl.Steps))
	mediums := map[string]*domain.ExecutionMedium{}
	for _, st := range runbookTpl.Steps {
		if strings.ToLower(strings.TrimSpace(st.ActionType)) != "command" {
			return nil, apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf(
				"step %d action_type %q cannot expand to agent execution (only command)", st.StepOrder, st.ActionType))
		}
		specID := strings.TrimSpace(st.CommandSpecID)
		if specID == "" {
			return nil, apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("step %d has no command_spec_id", st.StepOrder))
		}
		spec, err := loadEnabledCommandSpec(ctx, s.specs, specID)
		if err != nil {
			return nil, wrapExecError(err, fmt.Sprintf("step %d load command spec failed", st.StepOrder))
		}
		var medium *domain.ExecutionMedium
		if !selectorIsZero(st.MediumSelector) {
			medium, err = resolveMediumBySelector(ctx, s.media, st.MediumSelector)
			if err != nil {
				return nil, err
			}
		} else if explicitMediumID != "" {
			medium, err = s.media.GetByID(ctx, explicitMediumID)
			if err != nil {
				return nil, wrapExecError(err, "load execution medium failed")
			}
		} else {
			return nil, apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf(
				"step %d has no medium_selector and task has no explicit medium_id", st.StepOrder))
		}
		if err := mediumSupportsSpec(medium, spec); err != nil {
			return nil, wrapExecError(err, fmt.Sprintf("step %d medium does not support command spec", st.StepOrder))
		}
		arguments := cloneMap(st.DefaultParameters)
		if stepParams, ok := params[st.StepID].(map[string]any); ok {
			for k, v := range stepParams {
				arguments[k] = v
			}
		}
		if err := ValidateCommandArguments(spec.ArgumentSchema, arguments); err != nil {
			return nil, wrapExecError(err, fmt.Sprintf("step %d arguments invalid", st.StepOrder))
		}
		if _, err := BuildCommandArgv(spec.CommandTemplate, arguments); err != nil {
			return nil, wrapExecError(err, fmt.Sprintf("step %d render command failed", st.StepOrder))
		}
		resolved = append(resolved, resolvedStep{step: st, spec: spec, arguments: arguments, medium: medium})
		mediums[medium.MediumID] = medium
	}
	// 批次 13：同介体约束解除——逐步携带介体，跨介体 DAG 合法。
	// 首步介体承担任务级展示/环境回退语义（任务级 MediumID 降为信息字段）；
	// 风险下限取全部步骤介体的最大值（安全下限就高不就低）。
	var medium *domain.ExecutionMedium
	for _, m := range mediums {
		medium = m
		break
	}
	if len(resolved) > 0 {
		medium = resolved[0].medium
	}

	environment := strings.TrimSpace(in.Environment)
	if environment == "" {
		environment = medium.Environment
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = runbookTpl.Name
	}
	// 风险：模板/步骤/spec 取最大，再叠加介质与环境规则。
	maxRisk := domain.RiskLevel(strings.ToLower(strings.TrimSpace(runbookTpl.RiskLevel)))
	if !maxRisk.IsValid() {
		maxRisk = domain.RiskLow
	}
	for _, r := range resolved {
		for _, candidate := range []domain.RiskLevel{
			domain.RiskLevel(strings.ToLower(strings.TrimSpace(r.step.RiskLevel))),
			r.spec.RiskLevel,
		} {
			if candidate.IsValid() && domain.RiskRank(candidate) > domain.RiskRank(maxRisk) {
				maxRisk = candidate
			}
		}
	}
	// 批次 13 多介体风险语义：逐介体应用类型下限取最高（就高不就低），
	// 任一介体上限拒绝即整体拒绝（最严约束生效）。
	risk := domain.RiskLevel("")
	for _, m := range mediums {
		r, rerr := ResolveAgentTaskRisk(m, &domain.CommandSpec{RiskLevel: maxRisk}, environment, in.RiskLevel)
		if rerr != nil {
			return nil, wrapExecError(rerr, "invalid risk_level")
		}
		if risk == "" || domain.RiskRank(r) > domain.RiskRank(risk) {
			risk = r
		}
	}
	// 批次 L5c 审批门禁：high/critical 先提交审批单（submit-first），失败整体失败。
	srcType := domain.SourceType(strings.ToLower(strings.TrimSpace(in.SourceType)))
	status, approvalID, admissionErr := s.prepareTaskAdmission(ctx, actor, taskID, name, risk, srcType)
	if admissionErr != nil {
		return nil, admissionErr
	}
	dispatchStatus := domain.DispatchStatus("")
	if status == domain.StatusPendingExecute {
		dispatchStatus = domain.DispatchPending
	}

	runbookID := strings.TrimSpace(in.RunbookTemplateID)
	task := &domain.Task{
		ID: taskID, Name: name,
		SourceType:        srcType,
		SourceID:          strings.TrimSpace(in.SourceID),
		OperationType:     domain.OpCommand,
		TargetType:        strings.TrimSpace(in.TargetType),
		TargetID:          strings.TrimSpace(in.TargetID),
		TargetName:        strings.TrimSpace(in.TargetName),
		Environment:       environment,
		RiskLevel:         risk,
		Status:            status,
		ExecutionMode:     taskExecutionModeForSteps(resolved),
		MediumID:          medium.MediumID, // 首步介体——信息字段，调度权威在步骤级（批次 13）
		DispatchStatus:    dispatchStatus,
		RunbookTemplateID: runbookID,
		RunbookSnapshot:   buildRunbookSnapshot(runbookTpl),
		Parameters:        cloneMap(params),
		RollbackPlan:      rollback,
		DryRun:            taskDryRun,
		ApprovalID:        approvalID,
		MaxParallel:       max(runbookTpl.MaxParallel, 0),
		CreatedBy:         strings.TrimSpace(actor.UserID),
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	// 批次 13 依赖物化：模板序引用 → 物化步骤 ID 重映射。
	// legacy 桥——模板内无任何 depends_on 声明时按 step_order 合成线性链
	// （现存模板行为零变化）；有声明时未声明步骤为根（并行入口）。
	depIDs := synthesizeStepDependencies(resolved)
	// 批次 L5e：条件表达式展开期复核（写入期已校验，此处防模板/快照损坏——fail-fast 不入库）。
	if err := validateStepConditions(resolved, depIDs); err != nil {
		return nil, err
	}
	steps := make([]domain.Step, 0, len(resolved))
	materializedIDs := make([]string, 0, len(resolved))
	for range resolved {
		materializedIDs = append(materializedIDs, uuid.NewString())
	}
	orderToID := map[int]string{}
	for i, r := range resolved {
		orderToID[r.step.StepOrder] = materializedIDs[i]
	}
	for i, r := range resolved {
		timeout := r.step.TimeoutSeconds
		if timeout <= 0 {
			timeout = r.spec.TimeoutSeconds
		}
		dependsOn := make([]string, 0, len(depIDs[r.step.StepOrder]))
		for _, depOrder := range depIDs[r.step.StepOrder] {
			dependsOn = append(dependsOn, orderToID[depOrder])
		}
		steps = append(steps, domain.Step{
			ID:              materializedIDs[i],
			TaskID:          taskID,
			StepOrder:       r.step.StepOrder,
			MediumID:        r.medium.MediumID,
			DependsOn:       dependsOn,
			ContinueOnFail:  r.step.ContinueOnFail,
			Attempt:         1,
			Condition:       cloneMapOrNil(r.step.Condition),
			Name:            r.step.Name,
			ActionType:      string(domain.OpCommand),
			Status:          domain.StepPending,
			RunbookStepID:   r.step.StepID,
			CommandSpecID:   r.spec.CommandSpecID,
			CommandTemplate: r.spec.CommandTemplate,
			Arguments:       cloneMap(r.arguments),
			OutputRedaction: cloneMap(r.spec.OutputRedaction),
			Parameters:      cloneMap(r.arguments),
			RiskLevel:       risk,
			DryRun:          taskDryRun && r.step.DryRunSupported,
			DryRunSupported: r.step.DryRunSupported,
			RollbackPlan:    cloneMap(r.step.RollbackPlan),
			TimeoutSeconds:  timeout,
			Output:          map[string]any{},
			CreatedAt:       now,
			UpdatedAt:       now,
		})
	}
	// 防御性校验：模板层已在序空间拒环/拒未知引用，此处对物化 ID 图复核——
	// 重映射逻辑任何缺陷在此 fail-fast，不放行残缺图入库。
	refs := make([]domain.DepRef, 0, len(steps))
	for _, st := range steps {
		refs = append(refs, domain.DepRef{ID: st.ID, DependsOn: st.DependsOn})
	}
	if err := domain.ValidateDAG(refs); err != nil {
		return nil, wrapExecError(err, "materialized step dependency graph invalid")
	}
	if err := s.creator.CreateWithSteps(ctx, task, steps); err != nil {
		return nil, wrapExecError(err, "create agent runbook execution task failed")
	}

	timelinePayload := map[string]any{
		"execution_id":        taskID,
		"operation_type":      string(domain.OpCommand),
		"risk_level":          string(risk),
		"target_name":         task.TargetName,
		"task_name":           name,
		"dry_run":             taskDryRun,
		"execution_mode":      "agent",
		"medium_id":           medium.MediumID,
		"runbook_template_id": runbookID,
		"runbook_name":        runbookTpl.Name,
		"step_count":          len(steps),
	}
	s.recordAudit(ctx, taskID, actor.UserID, AuditCreateFromRunbook, timelinePayload)
	sourceID := strings.TrimSpace(in.SourceID)
	if task.SourceType == domain.SourceAlert && s.timeline != nil {
		s.recordExecutionTimeline(ctx, "execution_created", sourceID, taskID, func() error {
			return s.timeline.RecordExecutionCreated(ctx, sourceID, actor, taskID, timelinePayload)
		})
		s.recordResourceAudit(ctx, "alert", sourceID, actor.UserID, AuditAlertCreate, map[string]any{
			"execution_id": taskID, "operation_type": string(domain.OpCommand), "runbook_template_id": runbookID,
		})
	}

	result := &CreateTaskResult{TaskID: taskID, Status: string(status), RiskLevel: string(risk), ApprovalID: approvalID}
	if status == domain.StatusPendingConfirm {
		result.ConfirmURL = fmt.Sprintf("/executions?task_id=%s", taskID)
	}
	return result, nil
}

// taskExecutionModeForSteps 任务级 execution_mode 推导（批次 13 降为展示值）：
// 全部步骤同一模式 → 该模式（兼容历史）；模式混合 → mixed。
// 调度权威不在此列——agent lease/adapter worker 按步骤介体实时派生路由。
func taskExecutionModeForSteps(resolved []resolvedStep) domain.ExecutionMode {
	if len(resolved) == 0 {
		return domain.ModeAgent
	}
	first := domain.ExecutionModeForMedium(resolved[0].medium.MediumType)
	for _, r := range resolved[1:] {
		if domain.ExecutionModeForMedium(r.medium.MediumType) != first {
			return domain.ModeMixed
		}
	}
	return first
}

// synthesizeStepDependencies 依赖序映射合成（模板 step_order → 依赖 step_order 集）。
// legacy 桥：模板内无任何声明 → step_order 升序线性链；有声明 → 未声明步骤为根。
func synthesizeStepDependencies(resolved []resolvedStep) map[int][]int {
	anyDeclared := false
	for _, r := range resolved {
		if len(r.step.DependsOn) > 0 {
			anyDeclared = true
			break
		}
	}
	out := map[int][]int{}
	if anyDeclared {
		for _, r := range resolved {
			out[r.step.StepOrder] = append([]int(nil), r.step.DependsOn...)
		}
		return out
	}
	orders := make([]int, 0, len(resolved))
	for _, r := range resolved {
		orders = append(orders, r.step.StepOrder)
	}
	sort.Ints(orders)
	for i, o := range orders {
		if i == 0 {
			out[o] = []int{}
		} else {
			out[o] = []int{orders[i-1]}
		}
	}
	return out
}
