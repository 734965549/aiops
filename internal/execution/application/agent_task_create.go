package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

func (s *TaskService) createAgentTask(
	ctx context.Context,
	actor Actor,
	in CreateTaskInput,
	taskID string,
	now time.Time,
	params map[string]any,
	rollback map[string]any,
	taskDryRun bool,
) (*CreateTaskResult, error) {
	if s.media == nil || s.specs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "execution agent dependencies are not configured")
	}
	mediumID := strings.TrimSpace(in.MediumID)
	commandSpecID := strings.TrimSpace(in.CommandSpecID)
	arguments := cloneMap(in.Arguments)
	if mediumID == "" {
		if v, ok := params["medium_id"].(string); ok {
			mediumID = strings.TrimSpace(v)
		}
	}
	if commandSpecID == "" {
		if v, ok := params["command_spec_id"].(string); ok {
			commandSpecID = strings.TrimSpace(v)
		}
	}
	if len(arguments) == 0 {
		if raw, ok := params["arguments"].(map[string]any); ok {
			arguments = cloneMap(raw)
		}
	}
	if commandSpecID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "command_spec_id is required for agent execution")
	}
	spec, err := loadEnabledCommandSpec(ctx, s.specs, commandSpecID)
	if err != nil {
		return nil, wrapExecError(err, "load command spec failed")
	}
	// 批次 N2：medium_id 缺省时自动选择介体（启用/规格匹配/风险上限/在线 agent/空余槽位，
	// 无匹配 412 显式失败）；指定 medium_id 时维持原有显式校验路径。
	autoSelected := false
	var selectDetail map[string]any
	var medium *domain.ExecutionMedium
	if mediumID == "" {
		// 风险在 selectMediumForSpec 内已按同一输入解析校验；下方主流程重复解析结果一致（确定性）。
		// 批次 J4：environment/region/network_zone 三维约束一并参与组合匹配。
		selected, _, detail, selErr := s.selectMediumForSpecWithDimensions(ctx, spec, strings.TrimSpace(in.Environment), strings.TrimSpace(in.Region), strings.TrimSpace(in.NetworkZone), strings.TrimSpace(in.RiskLevel))
		if selErr != nil {
			return nil, selErr
		}
		medium = selected
		autoSelected = true
		selectDetail = detail
		mediumID = medium.MediumID
	} else {
		var err error
		medium, err = s.media.GetByID(ctx, mediumID)
		if err != nil {
			return nil, wrapExecError(err, "load execution medium failed")
		}
		if err := mediumSupportsSpec(medium, spec); err != nil {
			return nil, wrapExecError(err, "medium does not support command spec")
		}
		// 批次 J4：显式指定不豁免维度相干性——双方非空且不等的冲突维度如实拒绝，
		// 防止 prod 任务落 dev 介体的 incoherent 组合（契约 §5.1）。
		if compatible, _, conflictDim := mediumDimensionMatch(medium, in.Environment, in.Region, in.NetworkZone); !compatible {
			return nil, apperr.New(apperr.CodeFailedPrecondition,
				fmt.Sprintf("medium %s dimension %s conflicts with task constraint", mediumID, conflictDim))
		}
	}
	if err := ValidateCommandArguments(spec.ArgumentSchema, arguments); err != nil {
		return nil, err
	}
	if _, err := BuildCommandArgv(spec.CommandTemplate, arguments); err != nil {
		return nil, err
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = spec.Name
	}
	environment := strings.TrimSpace(in.Environment)
	if environment == "" {
		environment = medium.Environment
	}
	targetType := strings.TrimSpace(in.TargetType)
	targetID := strings.TrimSpace(in.TargetID)
	targetName := strings.TrimSpace(in.TargetName)

	risk, err := ResolveAgentTaskRisk(medium, spec, environment, in.RiskLevel)
	if err != nil {
		return nil, wrapExecError(err, "invalid risk_level")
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

	task := &domain.Task{
		ID: taskID, Name: name,
		SourceType:    srcType,
		SourceID:      strings.TrimSpace(in.SourceID),
		OperationType: domain.OpCommand, TargetType: targetType, TargetID: targetID,
		TargetName: targetName, Environment: environment, RiskLevel: risk, Status: status,
		ExecutionMode: domain.ExecutionModeForMedium(medium.MediumType), MediumID: mediumID, CommandSpecID: commandSpecID,
		DispatchStatus: dispatchStatus,
		Parameters: map[string]any{
			"command_spec_id": commandSpecID,
			"arguments":       arguments,
			"medium_id":       mediumID,
			"region":          strings.TrimSpace(in.Region),
			"network_zone":    strings.TrimSpace(in.NetworkZone),
		},
		RollbackPlan: rollback, DryRun: taskDryRun, ApprovalID: approvalID,
		CreatedBy: strings.TrimSpace(actor.UserID), CreatedAt: now, UpdatedAt: now,
	}
	step := domain.Step{
		ID: uuid.NewString(), TaskID: taskID, StepOrder: 1, Name: spec.Name,
		ActionType: string(domain.OpCommand), Status: domain.StepPending,
		// 批次 13：步骤级介体物化是调度路由事实——缺省则步骤对步骤驱动发现隐形。
		MediumID:      mediumID,
		CommandSpecID: commandSpecID, CommandTemplate: spec.CommandTemplate,
		Arguments: cloneMap(arguments), OutputRedaction: cloneMap(spec.OutputRedaction),
		TimeoutSeconds: spec.TimeoutSeconds, Parameters: cloneMap(arguments),
		RiskLevel: risk, Output: map[string]any{}, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.creator.CreateWithSteps(ctx, task, []domain.Step{step}); err != nil {
		return nil, wrapExecError(err, "create agent execution task failed")
	}
	auditDetail := map[string]any{
		"execution_mode": "agent", "medium_id": mediumID, "command_spec_id": commandSpecID,
		"risk_level": string(risk), "status": string(status),
	}
	if autoSelected {
		auditDetail["medium_selection"] = selectDetail
	}
	s.recordAudit(ctx, taskID, actor.UserID, AuditCreate, auditDetail)
	if approvalID != "" {
		s.recordApprovalSubmitted(ctx, taskID, actor.UserID, approvalID, risk)
	}
	if autoSelected {
		// 预留审计动作 execution_medium/select：自动选择决策独立留痕（含排除原因）。
		s.recordAudit(ctx, taskID, actor.UserID, "execution_medium/select", selectDetail)
	}
	result := &CreateTaskResult{TaskID: taskID, Status: string(status), RiskLevel: string(risk), ApprovalID: approvalID}
	if status == domain.StatusPendingConfirm {
		result.ConfirmURL = fmt.Sprintf("/executions?task_id=%s", taskID)
	}
	return result, nil
}
