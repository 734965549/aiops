package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/inspection/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type RecommendationService struct {
	artifacts domain.ArtifactUnitOfWork
	recs      domain.RecommendationRepository
	execTasks ExecutionCreatorPort
	audit     AuditRecorder
	notifier  NotificationSender
	runs      domain.RunRepository
	policies  domain.PolicyRepository
	// references 校验建议关联的 Runbook/知识库文档；nil 时仅允许清空关联。
	references RecommendationReferencePort
	// knowledgeFeedback 回写知识文档有效性计数；nil 时跳过（best-effort）。
	knowledgeFeedback KnowledgeEffectFeedbackPort
}

func NewRecommendationService(recs domain.RecommendationRepository, execTasks ExecutionCreatorPort, audit AuditRecorder) *RecommendationService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &RecommendationService{recs: recs, execTasks: execTasks, audit: audit}
}

type CreateExecutionFromRecommendationInput struct {
	ExecutionMode string
	MediumID      string
	CommandSpecID string
	Arguments     map[string]any
	ConfirmIntent string
	TargetType    string
	TargetID      string
	TargetName    string
	Environment   string
}

type CreateExecutionFromRecommendationResult struct {
	TaskID    string `json:"task_id"`
	Status    string `json:"status"`
	RiskLevel string `json:"risk_level"`
}

func (s *RecommendationService) CreateExecution(
	ctx context.Context,
	actor Actor,
	recommendationID string,
	in CreateExecutionFromRecommendationInput,
) (*CreateExecutionFromRecommendationResult, error) {
	if s == nil || s.recs == nil || s.execTasks == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "recommendation execution service is not enabled")
	}
	rec, err := s.recs.GetByID(ctx, recommendationID)
	if err != nil {
		return nil, mapInspectionDomainErr(err)
	}
	if !rec.CanCreateExecution {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "recommendation cannot create execution task")
	}
	if rec.Status == domain.RecommendationExecutionCreated {
		return nil, apperr.New(apperr.CodeAlreadyExists, "execution task already created for recommendation")
	}
	mode := strings.ToLower(strings.TrimSpace(in.ExecutionMode))
	if mode == "" {
		mode = "agent"
	}
	if mode != "agent" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "only execution_mode=agent is supported in this phase")
	}
	if strings.TrimSpace(in.ConfirmIntent) != "" && strings.TrimSpace(in.ConfirmIntent) != "create_task_only" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "confirm_intent must be create_task_only")
	}
	commandSpecID := strings.TrimSpace(in.CommandSpecID)
	if commandSpecID == "" {
		commandSpecID = defaultCommandSpecForRecommendation(rec)
	}
	arguments := cloneRecMap(in.Arguments)
	if commandSpecID == "cmd_linux_disk_usage" && len(arguments) == 0 {
		arguments = map[string]any{"mount_point": "/"}
	}
	var taskResult *CreateAgentTaskResult
	// W1c 事务合并：任务创建（execution 模块，经 ctx 事务传播加入）与建议
	// 状态更新同事务提交——任一失败整体回滚，不再产生孤儿任务/状态漂移。
	// 未装配 UoW 时退化顺序写（0075 的 task_id 重试核对兜底仍有效）。
	writeTx := func(ctx context.Context, recRepo domain.RecommendationRepository) error {
		result, err := s.execTasks.CreateAgentTask(ctx, actor, CreateAgentTaskRequest{
			Name: rec.Title, SourceID: rec.RecommendationID, MediumID: strings.TrimSpace(in.MediumID),
			CommandSpecID: commandSpecID, Arguments: arguments, RiskLevel: string(rec.RiskLevel),
			Environment: strings.TrimSpace(in.Environment), TargetType: strings.TrimSpace(in.TargetType),
			TargetID: strings.TrimSpace(in.TargetID), TargetName: strings.TrimSpace(in.TargetName),
		})
		if err != nil {
			return err
		}
		taskResult = result
		rec.Status = domain.RecommendationExecutionCreated
		// task_id 持久化在建议行上：闭环可读，重试核对不再依赖审计关联。
		rec.TaskID = result.TaskID
		return recRepo.Update(ctx, rec)
	}
	if s.artifacts != nil {
		err = s.artifacts.WithinArtifactsTransaction(ctx, func(txCtx context.Context, repos domain.ArtifactRepositories) error {
			return writeTx(txCtx, repos.Recommendations)
		})
	} else {
		err = writeTx(ctx, s.recs)
	}
	if err != nil {
		return nil, mapInspectionDomainErr(err)
	}
	result := taskResult
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "inspection_recommendation", ResourceID: rec.RecommendationID,
		Action: "create_execution", UserID: actor.UserID,
		Payload: map[string]any{
			"task_id": result.TaskID, "medium_id": in.MediumID, "command_spec_id": commandSpecID,
			"execution_mode": mode, "risk_level": string(rec.RiskLevel),
		},
	})
	return &CreateExecutionFromRecommendationResult{
		TaskID: result.TaskID, Status: result.Status, RiskLevel: result.RiskLevel,
	}, nil
}

// SetArtifactUnitOfWork 装配事务边界（W1c）：转执行的任务创建与建议状态
// 更新合并为单事务。未装配时退化为顺序写（重试核对 task_id 兜底）。
func (s *RecommendationService) SetArtifactUnitOfWork(uow domain.ArtifactUnitOfWork) {
	s.artifacts = uow
}

// SetTransitionNotifier 装配 accept/dismiss 事件通知依赖（批次 W1b 契约缺口收口）。
// notifier 为 nil 表示未装配，事件通知跳过——通知是 best-effort 增强而非主链路。
func (s *RecommendationService) SetTransitionNotifier(notifier NotificationSender, runs domain.RunRepository, policies domain.PolicyRepository) {
	s.notifier = notifier
	s.runs = runs
	s.policies = policies
}

// TransitionRecommendationStatus 接受/忽略建议（W1b）。状态机严格：
// 仅 open 可流转到 accepted/dismissed；execution_created 是转执行事实态，
// 不接受事后接受/忽略（执行闭环已接管语义）。重复同态请求按幂等成功
// 返回当前状态——UI 重试安全；冲突态返回 412。
func (s *RecommendationService) TransitionRecommendationStatus(
	ctx context.Context,
	actor Actor,
	recommendationID string,
	targetRaw string,
) (*domain.Recommendation, error) {
	if s == nil || s.recs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "recommendation service is not enabled")
	}
	target := domain.RecommendationStatus(strings.TrimSpace(targetRaw))
	if target != domain.RecommendationAccepted && target != domain.RecommendationDismissed {
		return nil, apperr.New(apperr.CodeInvalidArgument, "target status must be accepted or dismissed")
	}
	rec, err := s.recs.GetByID(ctx, recommendationID)
	if err != nil {
		return nil, mapInspectionDomainErr(err)
	}
	if rec.Status == target {
		return rec, nil // 幂等：同态重复请求返回当前状态
	}
	if rec.Status != domain.RecommendationOpen {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "only open recommendations can be accepted or dismissed")
	}
	rec.Status = target
	if err := s.recs.Update(ctx, rec); err != nil {
		return nil, mapInspectionDomainErr(err)
	}
	action := AuditRecAccept
	if target == domain.RecommendationDismissed {
		action = AuditRecDismiss
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "inspection_recommendation", ResourceID: rec.RecommendationID,
		Action: action, UserID: actor.UserID,
		Payload: map[string]any{"finding_id": rec.FindingID, "run_id": rec.RunID},
	})
	// 批次 W1b：accept/dismiss 事件通知（best-effort，幂等重复请求在上面已提前返回不会重复通知）。
	s.notifyRecommendationTransition(ctx, actor, rec, target)
	return rec, nil
}

func defaultCommandSpecForRecommendation(rec *domain.Recommendation) string {
	title := strings.ToLower(rec.Title)
	if strings.Contains(title, "磁盘") || strings.Contains(title, "disk") {
		return "cmd_linux_disk_usage"
	}
	if strings.Contains(title, "内存") || strings.Contains(title, "memory") {
		return "cmd_linux_memory_snapshot"
	}
	if strings.Contains(title, "cpu") {
		return "cmd_linux_cpu_snapshot"
	}
	return "cmd_linux_disk_usage"
}

func cloneRecMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func mapInspectionDomainErr(err error) error {
	if err == nil {
		return nil
	}
	return apperr.MapSentinels(err, "inspection recommendation",
		apperr.Sentinel{Err: domain.ErrNotFound, Code: apperr.CodeNotFound},
		apperr.Sentinel{Err: domain.ErrInvalidArgument, Code: apperr.CodeInvalidArgument},
	)
}

// RecordExecutionFinished 实现 execution 的 InspectionResultWriter 端口：
// Execution Task 终态回写到建议行（execution_status/execution_finished_at）。
// 幂等：相同终态重复回写直接成功；task_id 不匹配说明非本建议任务，返回错误不写行。
func (s *RecommendationService) RecordExecutionFinished(ctx context.Context, recommendationID, taskID, status string, finishedAt time.Time) error {
	if s == nil || s.recs == nil {
		return apperr.New(apperr.CodeUnavailable, "recommendation service is not enabled")
	}
	recommendationID = strings.TrimSpace(recommendationID)
	taskID = strings.TrimSpace(taskID)
	status = strings.TrimSpace(status)
	if recommendationID == "" || taskID == "" || status == "" {
		return apperr.New(apperr.CodeInvalidArgument, "recommendation_id, task_id and status are required")
	}
	rec, err := s.recs.GetByID(ctx, recommendationID)
	if err != nil {
		return mapInspectionDomainErr(err)
	}
	if rec.TaskID == "" || rec.TaskID != taskID {
		return apperr.Newf(apperr.CodeFailedPrecondition, "recommendation task mismatch: expected %q got %q", rec.TaskID, taskID)
	}
	finished := finishedAt.UTC()
	if rec.ExecutionStatus == status && rec.ExecutionFinishedAt != nil {
		return nil // 幂等：相同终态重复回写
	}
	rec.ExecutionStatus = status
	rec.ExecutionFinishedAt = &finished
	if err := s.recs.Update(ctx, rec); err != nil {
		return mapInspectionDomainErr(err)
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "inspection_recommendation", ResourceID: rec.RecommendationID,
		Action: "execution_finished", UserID: "",
		Payload: map[string]any{"task_id": taskID, "execution_status": status},
	})
	return nil
}
