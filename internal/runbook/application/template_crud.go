package application

import (
	"context"
	"strings"
	"time"

	rbdomain "github.com/734965549/aiops/internal/runbook/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// Create 创建模板与步骤。
func (s *TemplateService) Create(ctx context.Context, actor Actor, in CreateTemplateInput) (*TemplateDetailDTO, error) {
	if s == nil || s.templates == nil || s.steps == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "runbook service is not enabled")
	}
	op, err := validateOperationType(in.OperationType)
	if err != nil {
		return nil, err
	}
	risk, err := validateRiskLevel(in.RiskLevel)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "name is required")
	}
	if len(in.Steps) == 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "at least one step is required")
	}
	if err := validateMaxParallel(in.MaxParallel); err != nil {
		return nil, err
	}
	now := s.now()
	templateID := uuid.NewString()
	tpl := &rbdomain.Template{
		ID:                templateID,
		Name:              name,
		Description:       strings.TrimSpace(in.Description),
		Enabled:           in.Enabled,
		OperationType:     op,
		RiskLevel:         risk,
		MatchAlertName:    strings.TrimSpace(in.MatchAlertName),
		MatchResourceType: strings.TrimSpace(in.MatchResourceType),
		MatchEnvironment:  strings.TrimSpace(in.MatchEnvironment),
		ParameterSchema:   cloneAnyMap(in.ParameterSchema),
		RollbackPlan:      cloneAnyMap(in.RollbackPlan),
		MaxParallel:       in.MaxParallel,
		CreatedBy:         strings.TrimSpace(actor.UserID),
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	steps, err := s.buildSteps(templateID, in.Steps, now)
	if err != nil {
		return nil, err
	}
	if err := s.templates.CreateWithSteps(ctx, tpl, steps); err != nil {
		return nil, wrapRBError(err, "create runbook template failed")
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "runbook",
		ResourceID:   templateID,
		Action:       AuditCreate,
		UserID:       actor.UserID,
		Payload:      map[string]any{"name": name},
	})
	return s.toDetailDTO(*tpl, steps), nil
}

// Update 更新模板（步骤全量替换）。
func (s *TemplateService) Update(ctx context.Context, templateID string, actor Actor, in UpdateTemplateInput) (*TemplateDetailDTO, error) {
	if s == nil || s.templates == nil || s.steps == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "runbook service is not enabled")
	}
	templateID = strings.TrimSpace(templateID)
	existing, err := s.templates.GetByID(ctx, templateID)
	if err != nil {
		return nil, wrapRBError(err, "load runbook template failed")
	}
	op, err := validateOperationType(in.OperationType)
	if err != nil {
		return nil, err
	}
	risk, err := validateRiskLevel(in.RiskLevel)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "name is required")
	}
	if len(in.Steps) == 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "at least one step is required")
	}
	if err := validateMaxParallel(in.MaxParallel); err != nil {
		return nil, err
	}
	now := s.now()
	enabledBefore := existing.Enabled
	existing.Name = name
	existing.Description = strings.TrimSpace(in.Description)
	existing.Enabled = in.Enabled
	existing.OperationType = op
	existing.RiskLevel = risk
	existing.MatchAlertName = strings.TrimSpace(in.MatchAlertName)
	existing.MatchResourceType = strings.TrimSpace(in.MatchResourceType)
	existing.MatchEnvironment = strings.TrimSpace(in.MatchEnvironment)
	existing.ParameterSchema = cloneAnyMap(in.ParameterSchema)
	existing.RollbackPlan = cloneAnyMap(in.RollbackPlan)
	existing.MaxParallel = in.MaxParallel
	existing.UpdatedAt = now
	steps, err := s.buildSteps(templateID, in.Steps, now)
	if err != nil {
		return nil, err
	}
	if err := s.templates.ReplaceWithSteps(ctx, existing, steps); err != nil {
		return nil, wrapRBError(err, "update runbook template failed")
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "runbook",
		ResourceID:   templateID,
		Action:       AuditUpdate,
		UserID:       actor.UserID,
		Payload:      map[string]any{"name": name},
	})
	if enabledBefore != existing.Enabled {
		action := AuditDisable
		if existing.Enabled {
			action = AuditEnable
		}
		_ = s.audit.Record(ctx, AuditRecord{
			ResourceType: "runbook",
			ResourceID:   templateID,
			Action:       action,
			UserID:       actor.UserID,
			Payload:      map[string]any{"enabled": existing.Enabled},
		})
	}
	return s.toDetailDTO(*existing, steps), nil
}

// Delete 删除模板。
func (s *TemplateService) Delete(ctx context.Context, templateID string, actor Actor) error {
	if s == nil || s.templates == nil || s.steps == nil {
		return apperr.New(apperr.CodeUnavailable, "runbook service is not enabled")
	}
	templateID = strings.TrimSpace(templateID)
	existing, err := s.templates.GetByID(ctx, templateID)
	if err != nil {
		return wrapRBError(err, "load runbook template failed")
	}
	existing.Enabled = false
	existing.UpdatedAt = s.now()
	if err := s.templates.Update(ctx, existing); err != nil {
		return wrapRBError(err, "disable runbook template failed")
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "runbook",
		ResourceID:   templateID,
		Action:       AuditDelete,
		UserID:       actor.UserID,
		Payload:      map[string]any{},
	})
	return nil
}

func (s *TemplateService) buildSteps(templateID string, inputs []CreateStepInput, now time.Time) ([]rbdomain.Step, error) {
	steps := make([]rbdomain.Step, 0, len(inputs))
	for _, in := range inputs {
		action := rbdomain.ActionType(strings.ToLower(strings.TrimSpace(in.ActionType)))
		if !action.IsValid() {
			return nil, apperr.New(apperr.CodeInvalidArgument, "invalid action_type")
		}
		stepRisk, err := validateRiskLevel(in.RiskLevel)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return nil, apperr.New(apperr.CodeInvalidArgument, "step name is required")
		}
		if in.StepOrder < 1 {
			return nil, apperr.New(apperr.CodeInvalidArgument, "step_order must be >= 1")
		}
		timeout := in.TimeoutSeconds
		if timeout <= 0 {
			timeout = 300
		}
		if err := validateMediumSelector(in.MediumSelector); err != nil {
			return nil, err
		}
		specID := strings.TrimSpace(in.CommandSpecID)
		if specID == "" && !in.MediumSelector.IsZero() {
			return nil, apperr.New(apperr.CodeInvalidArgument, "medium_selector requires command_spec_id on the same step")
		}
		step := rbdomain.Step{
			ID:                uuid.NewString(),
			TemplateID:        templateID,
			StepOrder:         in.StepOrder,
			Name:              name,
			ActionType:        action,
			RiskLevel:         stepRisk,
			DryRunSupported:   in.DryRunSupported,
			DefaultDryRun:     in.DefaultDryRun,
			ParameterSchema:   cloneAnyMap(in.ParameterSchema),
			DefaultParameters: cloneAnyMap(in.DefaultParameters),
			RollbackPlan:      cloneAnyMap(in.RollbackPlan),
			TimeoutSeconds:    timeout,
			CommandSpecID:     specID,
			MediumSelector:    in.MediumSelector,
			DependsOn:         append([]int(nil), in.DependsOn...),
			ContinueOnFail:    in.ContinueOnFail,
			Condition:         cloneAnyMap(in.Condition),
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		steps = append(steps, step)
	}
	if err := validateStepDependencies(inputs); err != nil {
		return nil, err
	}
	if err := validateStepConditions(inputs); err != nil {
		return nil, err
	}
	return steps, nil
}

func (s *TemplateService) toDetailDTO(tpl rbdomain.Template, steps []rbdomain.Step) *TemplateDetailDTO {
	stepDTOs := make([]StepDTO, 0, len(steps))
	for _, st := range steps {
		stepDTOs = append(stepDTOs, ToStepDTO(st))
	}
	return &TemplateDetailDTO{Template: ToTemplateDTO(tpl), Steps: stepDTOs}
}

// validSelectorMediumTypes 镜像 execution-agent 契约的介体类型枚举（ops/execution-agent-contract.md §2）。
// runbook 不 import execution domain（跨上下文依赖方向），枚举值按契约同步维护。
var validSelectorMediumTypes = map[string]bool{
	"jumpbox": true, "target_host": true, "kubernetes_pod": true,
	"cloud_run_command": true, "database_readonly": true,
}

// validateMediumSelector 结构校验：medium_type 非空时必须是契约枚举；空 selector 合法。
func validateMediumSelector(sel rbdomain.MediumSelector) error {
	mediumType := strings.TrimSpace(sel.MediumType)
	if mediumType == "" {
		if len(sel.Capabilities) > 0 {
			return apperr.New(apperr.CodeInvalidArgument, "medium_selector capabilities require medium_type")
		}
		return nil
	}
	if !validSelectorMediumTypes[mediumType] {
		return apperr.New(apperr.CodeInvalidArgument, "medium_selector medium_type is invalid")
	}
	return nil
}

// validateStepDependencies 模板级依赖图校验（批次 13）——
// 镜像 execution/domain ValidateDAG 语义（跨上下文依赖方向纪律，与 validSelectorMediumTypes
// 同先例：runbook 不 import execution domain，语义按契约同步维护）。
// 引用键为 step_order；未知序/自依赖/重复/环全部拒绝。
func validateStepDependencies(inputs []CreateStepInput) error {
	orders := map[int]bool{}
	for _, in := range inputs {
		if orders[in.StepOrder] {
			return apperr.New(apperr.CodeInvalidArgument, "duplicate step_order in template")
		}
		orders[in.StepOrder] = true
	}
	depsOf := map[int][]int{}
	for _, in := range inputs {
		seen := map[int]bool{}
		for _, dep := range in.DependsOn {
			if dep == in.StepOrder {
				return apperr.New(apperr.CodeInvalidArgument, "step depends on itself")
			}
			if !orders[dep] {
				return apperr.New(apperr.CodeInvalidArgument, "step depends on unknown step_order")
			}
			if seen[dep] {
				return apperr.New(apperr.CodeInvalidArgument, "step declares duplicate dependency")
			}
			seen[dep] = true
		}
		depsOf[in.StepOrder] = in.DependsOn
	}
	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := map[int]int{}
	var visit func(o int) error
	visit = func(o int) error {
		switch color[o] {
		case gray:
			return apperr.New(apperr.CodeInvalidArgument, "step dependency cycle detected")
		case black:
			return nil
		}
		color[o] = gray
		for _, dep := range depsOf[o] {
			if err := visit(dep); err != nil {
				return err
			}
		}
		color[o] = black
		return nil
	}
	for _, in := range inputs {
		if err := visit(in.StepOrder); err != nil {
			return err
		}
	}
	return nil
}
