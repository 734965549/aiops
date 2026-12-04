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
	if mediumID == "" || commandSpecID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "medium_id and command_spec_id are required for agent execution")
	}
	medium, err := s.media.GetByID(ctx, mediumID)
	if err != nil {
		return nil, wrapExecError(err, "load execution medium failed")
	}
	spec, err := loadEnabledCommandSpec(ctx, s.specs, commandSpecID)
	if err != nil {
		return nil, wrapExecError(err, "load command spec failed")
	}
	if err := mediumSupportsSpec(medium, spec); err != nil {
		return nil, wrapExecError(err, "medium does not support command spec")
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
	status := domain.InitialStatusForRisk(risk)
	dispatchStatus := domain.DispatchStatus("")
	if status == domain.StatusPendingExecute {
		dispatchStatus = domain.DispatchPending
	}

	task := &domain.Task{
		ID: taskID, Name: name,
		SourceType:    domain.SourceType(strings.ToLower(strings.TrimSpace(in.SourceType))),
		SourceID:      strings.TrimSpace(in.SourceID),
		OperationType: domain.OpCommand, TargetType: targetType, TargetID: targetID,
		TargetName: targetName, Environment: environment, RiskLevel: risk, Status: status,
		ExecutionMode: domain.ModeAgent, MediumID: mediumID, CommandSpecID: commandSpecID,
		DispatchStatus: dispatchStatus,
		Parameters: map[string]any{
			"command_spec_id": commandSpecID,
			"arguments":       arguments,
			"medium_id":       mediumID,
		},
		RollbackPlan: rollback, DryRun: taskDryRun,
		CreatedBy: strings.TrimSpace(actor.UserID), CreatedAt: now, UpdatedAt: now,
	}
	step := domain.Step{
		ID: uuid.NewString(), TaskID: taskID, StepOrder: 1, Name: spec.Name,
		ActionType: string(domain.OpCommand), Status: domain.StepPending,
		CommandSpecID: commandSpecID, CommandTemplate: spec.CommandTemplate,
		Arguments: cloneMap(arguments), OutputRedaction: cloneMap(spec.OutputRedaction),
		TimeoutSeconds: spec.TimeoutSeconds, Parameters: cloneMap(arguments),
		RiskLevel: risk, Output: map[string]any{}, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.creator.CreateWithSteps(ctx, task, []domain.Step{step}); err != nil {
		return nil, wrapExecError(err, "create agent execution task failed")
	}
	s.recordAudit(ctx, taskID, actor.UserID, AuditCreate, map[string]any{
		"execution_mode": "agent", "medium_id": mediumID, "command_spec_id": commandSpecID,
		"risk_level": string(risk), "status": string(status),
	})
	result := &CreateTaskResult{TaskID: taskID, Status: string(status), RiskLevel: string(risk)}
	if status == domain.StatusPendingConfirm {
		result.ConfirmURL = fmt.Sprintf("/executions?task_id=%s", taskID)
	}
	return result, nil
}
