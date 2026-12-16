// 发布步骤编排（批次 W4c）：分批 + 暂停点建模；步骤激活时可选生成 Execution 任务。
// 安全语义：生成的执行任务 risk_level 继承变更风险（high/critical 必为 pending_confirm），
// 执行模块自身的确认/审计链路不变——编排只负责"何时创建哪一步"，不绕过执行闭环。
package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/change/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// StepRepository 发布步骤持久化端口。
type StepRepository interface {
	ReplaceSteps(ctx context.Context, changeID string, steps []domain.ReleaseStep) error
	ListSteps(ctx context.Context, changeID string) ([]domain.ReleaseStep, error)
	UpdateStep(ctx context.Context, step *domain.ReleaseStep) error
}

// ExecutionTaskCreator 执行任务创建端口（execution 模块适配）。
type ExecutionTaskCreator interface {
	CreateTask(ctx context.Context, actor Actor, req CreateExecTaskRequest) (*CreateExecTaskResult, error)
}

// CreateExecTaskRequest 执行任务创建请求。
type CreateExecTaskRequest struct {
	Name              string
	SourceType        string
	SourceID          string
	TargetType        string
	TargetID          string
	TargetName        string
	RunbookTemplateID string
	RiskLevel         string
}

// CreateExecTaskResult 执行任务创建结果。
type CreateExecTaskResult struct {
	TaskID string
	Status string
}

// StepInput 步骤定义输入。
type StepInput struct {
	Name              string `json:"name"`
	BatchLabel        string `json:"batch_label"`
	PauseBefore       bool   `json:"pause_before"`
	RunbookTemplateID string `json:"runbook_template_id"`
	TargetType        string `json:"target_type"`
	TargetID          string `json:"target_id"`
	TargetName        string `json:"target_name"`
}

func (s *Service) SetStepRepository(repo StepRepository) { s.stepRepo = repo }

func (s *Service) SetExecutionTaskCreator(creator ExecutionTaskCreator) { s.execCreator = creator }

// DefineSteps 定义发布步骤（整体替换；仅 release 开始前的状态可改）。
func (s *Service) DefineSteps(ctx context.Context, actor Actor, changeID string, inputs []StepInput) ([]domain.ReleaseStep, error) {
	if s.stepRepo == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "step repository is not configured")
	}
	c, err := s.repo.GetByID(ctx, strings.TrimSpace(changeID))
	if err != nil {
		return nil, mapError(err)
	}
	switch c.Status {
	case domain.StatusDraft, domain.StatusApproved, domain.StatusScheduled:
	default:
		return nil, apperr.New(apperr.CodeFailedPrecondition, "steps can only be defined before release starts")
	}
	if len(inputs) == 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "at least one step is required")
	}
	now := s.now().UTC()
	steps := make([]domain.ReleaseStep, 0, len(inputs))
	for i, in := range inputs {
		if strings.TrimSpace(in.Name) == "" {
			return nil, apperr.New(apperr.CodeInvalidArgument, "step name is required")
		}
		steps = append(steps, domain.ReleaseStep{
			ChangeID: c.ChangeID, StepNo: i + 1,
			Name: strings.TrimSpace(in.Name), BatchLabel: strings.TrimSpace(in.BatchLabel),
			PauseBefore: in.PauseBefore, Status: domain.StepPending,
			RunbookTemplateID: strings.TrimSpace(in.RunbookTemplateID),
			TargetType:        strings.TrimSpace(in.TargetType), TargetID: strings.TrimSpace(in.TargetID),
			TargetName: strings.TrimSpace(in.TargetName),
			CreatedAt:  now, UpdatedAt: now,
		})
	}
	if err := s.stepRepo.ReplaceSteps(ctx, c.ChangeID, steps); err != nil {
		return nil, mapError(err)
	}
	s.addEvent(ctx, c.ChangeID, domain.EventStepDefined, actor, "")
	s.recordAudit(ctx, "define_steps", c.ChangeID, actor, map[string]any{"step_count": len(steps)})
	return steps, nil
}

// Steps 查询发布步骤。
func (s *Service) Steps(ctx context.Context, changeID string) ([]domain.ReleaseStep, error) {
	if s.stepRepo == nil {
		return []domain.ReleaseStep{}, nil
	}
	steps, err := s.stepRepo.ListSteps(ctx, strings.TrimSpace(changeID))
	if err != nil {
		return nil, mapError(err)
	}
	return steps, nil
}

// activateInitialStep 进入 releasing 时激活第一个步骤（若首步 pause_before 则不激活，待人工 resume）。
func (s *Service) activateInitialStep(ctx context.Context, actor Actor, changeID string) {
	steps, err := s.Steps(ctx, changeID)
	if err != nil || len(steps) == 0 {
		return
	}
	if steps[0].Status == domain.StepPending && !steps[0].PauseBefore {
		s.activateStep(ctx, actor, &steps[0])
	}
}

func (s *Service) activateStep(ctx context.Context, actor Actor, step *domain.ReleaseStep) {
	now := s.now().UTC()
	step.Status = domain.StepActive
	step.UpdatedAt = now
	// 携带 runbook 的步骤激活即生成执行任务（risk 继承变更——high/critical 在执行侧强制 pending_confirm）。
	if s.execCreator != nil && step.RunbookTemplateID != "" {
		c, err := s.repo.GetByID(ctx, step.ChangeID)
		if err == nil {
			out, cerr := s.execCreator.CreateTask(ctx, actor, CreateExecTaskRequest{
				Name: "变更发布步骤：" + step.Name, SourceType: "change", SourceID: step.ChangeID,
				TargetType: step.TargetType, TargetID: step.TargetID, TargetName: step.TargetName,
				RunbookTemplateID: step.RunbookTemplateID, RiskLevel: c.RiskLevel,
			})
			// 批次 L5c：创建失败由静默吞没改为 Warn 可见——激活语义仍为尽力创建
			// （步骤推进不因执行任务创建失败而阻塞），但失败必须可观测。
			if cerr != nil {
				logger.From(ctx).Warn("change release step execution task creation failed",
					logger.String("change_id", step.ChangeID), logger.Int64("step_no", int64(step.StepNo)),
					logger.Error(cerr))
			} else if out != nil {
				step.ExecTaskID = out.TaskID
			}
		}
	}
	if err := s.stepRepo.UpdateStep(ctx, step); err != nil {
		return
	}
	s.addEvent(ctx, step.ChangeID, domain.EventStepActivated, actor, step.Name)
}

// CompleteStep 完成当前 active 步骤并推进下一步（遵守 pause_before）。
func (s *Service) CompleteStep(ctx context.Context, actor Actor, changeID string, stepNo int) ([]domain.ReleaseStep, error) {
	steps, c, err := s.loadReleasingSteps(ctx, changeID)
	if err != nil {
		return nil, mapError(err)
	}
	var current *domain.ReleaseStep
	for i := range steps {
		if steps[i].StepNo == stepNo {
			current = &steps[i]
			break
		}
	}
	if current == nil {
		return nil, apperr.New(apperr.CodeNotFound, "step not found")
	}
	if current.Status != domain.StepActive {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "only active step can be completed")
	}
	now := s.now().UTC()
	current.Status = domain.StepDone
	current.CompletedAt = &now
	current.UpdatedAt = now
	if err := s.stepRepo.UpdateStep(ctx, current); err != nil {
		return nil, mapError(err)
	}
	s.addEvent(ctx, c.ChangeID, domain.EventStepCompleted, actor, current.Name)
	// 激活下一步（pause_before 步不自动激活）。
	for i := range steps {
		if steps[i].StepNo == stepNo+1 && steps[i].Status == domain.StepPending && !steps[i].PauseBefore {
			s.activateStep(ctx, actor, &steps[i])
			break
		}
	}
	s.recordAudit(ctx, "complete_step", c.ChangeID, actor, map[string]any{"step_no": stepNo})
	return s.Steps(ctx, changeID)
}

// ResumeStep 人工恢复 pause_before 暂停的步骤（灰度观察后继续语义）。
func (s *Service) ResumeStep(ctx context.Context, actor Actor, changeID string, stepNo int) ([]domain.ReleaseStep, error) {
	steps, c, err := s.loadReleasingSteps(ctx, changeID)
	if err != nil {
		return nil, mapError(err)
	}
	// 前置步骤必须全部完成——不允许跳步。
	for i := range steps {
		if steps[i].StepNo < stepNo && steps[i].Status != domain.StepDone && steps[i].Status != domain.StepSkipped {
			return nil, apperr.New(apperr.CodeFailedPrecondition, "previous steps must be completed first")
		}
	}
	for i := range steps {
		if steps[i].StepNo == stepNo {
			if steps[i].Status != domain.StepPending {
				return nil, apperr.New(apperr.CodeFailedPrecondition, "only pending step can be resumed")
			}
			s.activateStep(ctx, actor, &steps[i])
			s.addEvent(ctx, c.ChangeID, domain.EventStepResumed, actor, steps[i].Name)
			s.recordAudit(ctx, "resume_step", c.ChangeID, actor, map[string]any{"step_no": stepNo})
			return s.Steps(ctx, changeID)
		}
	}
	return nil, apperr.New(apperr.CodeNotFound, "step not found")
}

func (s *Service) loadReleasingSteps(ctx context.Context, changeID string) ([]domain.ReleaseStep, *domain.Change, error) {
	if s.stepRepo == nil {
		return nil, nil, apperr.New(apperr.CodeUnavailable, "step repository is not configured")
	}
	c, err := s.repo.GetByID(ctx, strings.TrimSpace(changeID))
	if err != nil {
		return nil, nil, mapError(err)
	}
	if c.Status != domain.StatusReleasing {
		return nil, nil, apperr.New(apperr.CodeFailedPrecondition, "change is not in releasing status")
	}
	steps, err := s.stepRepo.ListSteps(ctx, c.ChangeID)
	if err != nil {
		return nil, nil, mapError(err)
	}
	return steps, c, nil
}

// verifyStepCompletion verifying 前置校验：存在步骤时须全部 done/skipped。
func (s *Service) verifyStepsCompleted(ctx context.Context, changeID string) error {
	if s.stepRepo == nil {
		return nil
	}
	steps, err := s.stepRepo.ListSteps(ctx, strings.TrimSpace(changeID))
	if err != nil || len(steps) == 0 {
		return nil
	}
	for _, step := range steps {
		if step.Status != domain.StepDone && step.Status != domain.StepSkipped {
			return apperr.New(apperr.CodeFailedPrecondition, "all release steps must be completed before verifying")
		}
	}
	return nil
}
