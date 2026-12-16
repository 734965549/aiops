package application

import (
	"context"
	"fmt"
	"strings"

	approvalapp "github.com/734965549/aiops/internal/approval/application"
	approvaldomain "github.com/734965549/aiops/internal/approval/domain"
	"github.com/734965549/aiops/internal/execution/domain"
)

// 批次 L5c 高风险审批门禁（ops/execution-contract.md §3.1.2）。
// 语义分层：审批管授权放行（组织 sign-off），确认管操作意志（CONFIRM）——
// 审批通过只推进到 pending_confirm，不替代确认。

// ApprovalSubmitter 审批引擎提交端口（approval application service 适配，change 同先例）。
type ApprovalSubmitter interface {
	Submit(ctx context.Context, actor approvalapp.Actor, in approvalapp.SubmitInput) (*approvaldomain.Request, error)
}

// SetApprovalSubmitter 装配层注入审批引擎端口；同时调用方应把 s 注册为审批 listener。
// nil（未装配）时审批门禁整体不生效——high/critical 回落既有 pending_confirm 语义
// （与装配前行为一致；引擎在 main 恒装配，该路径只出现于单测零接线场景）。
func (s *TaskService) SetApprovalSubmitter(submitter ApprovalSubmitter) {
	if s == nil {
		return
	}
	s.approvals = submitter
}

// approvalRequired 判定创建是否触发审批门禁：最终风险 high/critical 且来源非 change
// （变更侧已审批——双审批不增加制衡只增加时延，决策登记 §3）且引擎已接线。
func (s *TaskService) approvalRequired(risk domain.RiskLevel, sourceType domain.SourceType) bool {
	if s == nil || s.approvals == nil {
		return false
	}
	if sourceType == domain.SourceChange {
		return false
	}
	return risk == domain.RiskHigh || risk == domain.RiskCritical
}

// initialStatusForSource 在风险初始状态之上叠加来源约束（批次 L5h，AI 开放 execution.tasks.propose）：
// ai_conversation 来源任务即使低风险也只能落 pending_confirm——模型创建的任务永远是"待人工确认"，
// 不得跳过 CONFIRM 直达 pending_execute；其它来源保持 InitialStatusForRisk 既有语义。
func initialStatusForSource(risk domain.RiskLevel, sourceType domain.SourceType) domain.TaskStatus {
	status := domain.InitialStatusForRisk(risk)
	if sourceType == domain.SourceAIConversation && status == domain.StatusPendingExecute {
		return domain.StatusPendingConfirm
	}
	return status
}

// prepareTaskAdmission 创建准入门：审批触发时先提交审批单（submit-first——
// 审批失败则创建整体失败什么都不留；反向顺序会产生无可推进的滞留任务）。
// 返回初始状态与审批单 ID（无审批为空串）。
func (s *TaskService) prepareTaskAdmission(
	ctx context.Context,
	actor Actor,
	taskID, name string,
	risk domain.RiskLevel,
	sourceType domain.SourceType,
) (domain.TaskStatus, string, error) {
	if !s.approvalRequired(risk, sourceType) {
		return initialStatusForSource(risk, sourceType), "", nil
	}
	req, err := s.approvals.Submit(ctx, approvalapp.Actor{
		UserID: strings.TrimSpace(actor.UserID), DisplayName: strings.TrimSpace(actor.DisplayName),
	}, approvalapp.SubmitInput{
		ObjectType: string(approvaldomain.ObjectExecution),
		ObjectID:   taskID,
		Title:      fmt.Sprintf("高风险执行任务：%s", name),
		Reason:     fmt.Sprintf("执行任务风险等级 %s，按审批门禁须批准后放行（execution-contract §3.1.2）", risk),
		RiskLevel:  string(risk),
		// ApproverIDs 空——开放审批：任何持 app:approvals:approve 者可批（四眼守卫
		// 在引擎 Decide 侧拒绝申请人自审 execution 对象，ops/approval-contract.md §1）。
	})
	if err != nil {
		return "", "", wrapExecError(err, "submit execution approval failed")
	}
	return domain.StatusPendingApproval, req.ApprovalID, nil
}

// OnApprovalDecided 实现审批引擎 DecisionListener：终态回推任务状态。
// approved → pending_confirm（仍须 CONFIRM）；rejected/cancelled → cancelled。
// 防护：仅回推当前仍处于 pending_approval 且审批单 ID 匹配的任务（防陈旧事件误推）。
func (s *TaskService) OnApprovalDecided(ctx context.Context, req *approvaldomain.Request) error {
	if s == nil || s.tasks == nil || req == nil {
		return nil
	}
	if req.ObjectType != approvaldomain.ObjectExecution {
		return nil
	}
	task, err := s.tasks.GetByID(ctx, strings.TrimSpace(req.ObjectID))
	if err != nil {
		return nil // 任务不存在（孤儿审批单/创建回滚）——no-op，契约已登记
	}
	if task.Status != domain.StatusPendingApproval || task.ApprovalID != req.ApprovalID {
		return nil
	}
	now := s.now()
	var to domain.TaskStatus
	var action AuditAction
	switch req.Status {
	case approvaldomain.StatusApproved:
		to = domain.StatusPendingConfirm
		action = AuditApprovalApproved
	case approvaldomain.StatusRejected, approvaldomain.StatusCancelled:
		to = domain.StatusCancelled
		action = AuditApprovalRejected
	default:
		return nil
	}
	updated, err := s.tasks.UpdateStatusIf(ctx, task.ID, domain.StatusPendingApproval, to, func(t *domain.Task) {
		t.UpdatedAt = now
		if to == domain.StatusCancelled {
			t.FinishedAt = &now
			if req.Status == approvaldomain.StatusCancelled {
				t.ErrorMessage = "approval withdrawn by applicant"
			} else {
				t.ErrorMessage = "approval rejected: " + strings.TrimSpace(req.DecisionComment)
			}
		}
	})
	if err != nil {
		return wrapExecError(err, "approval decision propagation failed")
	}
	s.recordAudit(ctx, updated.ID, req.DecidedBy, action, map[string]any{
		"approval_id": req.ApprovalID, "decision": string(req.Status),
		"comment": strings.TrimSpace(req.DecisionComment), "status": string(to), "result": "success",
	})
	return nil
}

// recordApprovalSubmitted 创建路径共用：审批提交成功后的审计留痕。
func (s *TaskService) recordApprovalSubmitted(ctx context.Context, taskID, userID, approvalID string, risk domain.RiskLevel) {
	s.recordAudit(ctx, taskID, userID, AuditApprovalSubmitted, map[string]any{
		"approval_id": approvalID, "risk_level": string(risk), "status": string(domain.StatusPendingApproval), "result": "success",
	})
}
