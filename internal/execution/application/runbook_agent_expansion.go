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

// resolveMediumBySelector 按 selector 匹配启用介体：medium_type 精确、environment 精确（指定时）、
// capabilities 必须全覆盖；多命中时 online 优先、再按 medium_id 字典序，保证确定性（契约登记选择规则）。
func resolveMediumBySelector(ctx context.Context, media domain.MediumRepository, sel RunbookMediumSelector) (*domain.ExecutionMedium, error) {
	if media == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "medium repository is not configured")
	}
	enabled := true
	candidates, err := media.List(ctx, domain.MediumFilter{
		Enabled:     &enabled,
		MediumType:  strings.TrimSpace(sel.MediumType),
		Environment: strings.TrimSpace(sel.Environment),
		Limit:       200,
	})
	if err != nil {
		return nil, wrapExecError(err, "list execution mediums failed")
	}
	matched := make([]domain.ExecutionMedium, 0, len(candidates))
	for _, m := range candidates {
		if capabilitiesCover(m.Capabilities, sel.Capabilities) {
			matched = append(matched, m)
		}
	}
	if len(matched) == 0 {
		return nil, apperr.New(apperr.CodeFailedPrecondition, fmt.Sprintf(
			"no enabled medium matches selector type=%q environment=%q capabilities=%v",
			sel.MediumType, sel.Environment, sel.Capabilities))
	}
	sort.Slice(matched, func(i, j int) bool {
		oi, oj := matched[i].HealthStatus == domain.MediumHealthOnline, matched[j].HealthStatus == domain.MediumHealthOnline
		if oi != oj {
			return oi
		}
		return matched[i].MediumID < matched[j].MediumID
	})
	result := matched[0]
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
	type resolvedStep struct {
		step      ExecutableRunbookStep
		spec      *domain.CommandSpec
		arguments map[string]any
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
		resolved = append(resolved, resolvedStep{step: st, spec: spec, arguments: arguments})
		mediums[medium.MediumID] = medium
	}
	if len(mediums) > 1 {
		ids := make([]string, 0, len(mediums))
		for id := range mediums {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		return nil, apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf(
			"runbook steps resolve to different mediums %v; cross-medium orchestration is not supported in v1", ids))
	}
	var medium *domain.ExecutionMedium
	for _, m := range mediums {
		medium = m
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
	risk, err := ResolveAgentTaskRisk(medium, &domain.CommandSpec{RiskLevel: maxRisk}, environment, in.RiskLevel)
	if err != nil {
		return nil, wrapExecError(err, "invalid risk_level")
	}
	status := domain.InitialStatusForRisk(risk)
	dispatchStatus := domain.DispatchStatus("")
	if status == domain.StatusPendingExecute {
		dispatchStatus = domain.DispatchPending
	}

	runbookID := strings.TrimSpace(in.RunbookTemplateID)
	task := &domain.Task{
		ID: taskID, Name: name,
		SourceType:        domain.SourceType(strings.ToLower(strings.TrimSpace(in.SourceType))),
		SourceID:          strings.TrimSpace(in.SourceID),
		OperationType:     domain.OpCommand,
		TargetType:        strings.TrimSpace(in.TargetType),
		TargetID:          strings.TrimSpace(in.TargetID),
		TargetName:        strings.TrimSpace(in.TargetName),
		Environment:       environment,
		RiskLevel:         risk,
		Status:            status,
		ExecutionMode:     domain.ExecutionModeForMedium(medium.MediumType),
		MediumID:          medium.MediumID,
		DispatchStatus:    dispatchStatus,
		RunbookTemplateID: runbookID,
		RunbookSnapshot:   buildRunbookSnapshot(runbookTpl),
		Parameters:        cloneMap(params),
		RollbackPlan:      rollback,
		DryRun:            taskDryRun,
		CreatedBy:         strings.TrimSpace(actor.UserID),
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	steps := make([]domain.Step, 0, len(resolved))
	for _, r := range resolved {
		timeout := r.step.TimeoutSeconds
		if timeout <= 0 {
			timeout = r.spec.TimeoutSeconds
		}
		steps = append(steps, domain.Step{
			ID:              uuid.NewString(),
			TaskID:          taskID,
			StepOrder:       r.step.StepOrder,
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

	result := &CreateTaskResult{TaskID: taskID, Status: string(status), RiskLevel: string(risk)}
	if status == domain.StatusPendingConfirm {
		result.ConfirmURL = fmt.Sprintf("/executions?task_id=%s", taskID)
	}
	return result, nil
}
