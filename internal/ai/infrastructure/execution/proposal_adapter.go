package execution

import (
	"context"
	"fmt"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	execapp "github.com/734965549/aiops/internal/execution/application"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
	rbapp "github.com/734965549/aiops/internal/runbook/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

const (
	maxTaskNameRunes = 128
	proposalPageSize = 50
	// proposalMaxPages 会话任务扫描上限（250 条）；超过视为异常会话，保守按配额耗尽拒绝而非放行。
	proposalMaxPages = 5
)

// taskService 是适配器依赖的 Execution 应用层窄接口（*execapp.TaskService 满足）。
type taskService interface {
	Create(ctx context.Context, actor execapp.Actor, in execapp.CreateTaskInput) (*execapp.CreateTaskResult, error)
	List(ctx context.Context, q execapp.TaskListQuery) ([]execapp.TaskDTO, int64, error)
}

// templateReader 是适配器依赖的 Runbook 应用层窄接口（*rbapp.TemplateService 满足）。
type templateReader interface {
	GetDetail(ctx context.Context, templateID string) (*rbapp.TemplateDetailDTO, error)
}

// ProposalAdapter 实现 aiapp.ExecutionProposalPort（批次 L5h：Agent Loop 的 execution.tasks.propose）。
//
// 它不是"AI 通道"——任务经 Execution TaskService 以**当前用户身份**走与人工创建相同的创建链路
// （校验 → 风险派生 → 审批门禁 → 审计），差异只有三处固定约束：
//   - source_type 恒为 ai_conversation（准入门保证此来源永不低于 pending_confirm）；
//   - execution_mode 恒为 agent、仅 Runbook 模板——不接受模型指定的命令/风险/环境；
//   - 会话内去重与配额（同模板未终态提议复用、未终态提议总数上限）。
//
// 并发说明：同一会话的对话回合由会话级回合锁串行，去重检查与创建之间不会有同会话并发提议。
type ProposalAdapter struct {
	tasks     taskService
	templates templateReader
}

func NewProposalAdapter(tasks taskService, templates templateReader) *ProposalAdapter {
	return &ProposalAdapter{tasks: tasks, templates: templates}
}

func (a *ProposalAdapter) Propose(ctx context.Context, userID string, in aiapp.ExecutionProposalInput) (*aiapp.ExecutionProposalResult, error) {
	if a == nil || a.tasks == nil || a.templates == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "execution proposal is not configured")
	}
	userID = strings.TrimSpace(userID)
	sessionID := strings.TrimSpace(in.SessionID)
	if userID == "" || sessionID == "" {
		return nil, &aiapp.ProposalRejectedError{Status: "invalid_argument", Reason: "missing user or session identity"}
	}
	detail, err := a.templates.GetDetail(ctx, in.TemplateID)
	if err != nil {
		if apperr.CodeOf(err) == apperr.CodeNotFound {
			return nil, &aiapp.ProposalRejectedError{Status: "invalid_argument", Reason: "runbook template not found (take template_id from runbooks.list)"}
		}
		return nil, err
	}
	if detail == nil || !detail.Template.Enabled {
		return nil, &aiapp.ProposalRejectedError{Status: "rejected", Reason: "runbook template is disabled"}
	}
	if bad := unknownStepKey(detail, in.Parameters); bad != "" {
		return nil, &aiapp.ProposalRejectedError{Status: "invalid_argument", Reason: fmt.Sprintf("parameters key %q is not a step_id of the template", bad)}
	}

	open, err := a.openProposals(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	for _, task := range open {
		if task.RunbookTemplateID == in.TemplateID {
			return &aiapp.ExecutionProposalResult{
				TaskID: task.ID, Name: task.Name, Status: task.Status, RiskLevel: task.RiskLevel,
				ApprovalID: task.ApprovalID, Duplicate: true,
			}, nil
		}
	}
	if len(open) >= aiapp.ProposalMaxOpenPerSession {
		return nil, &aiapp.ProposalRejectedError{
			Status: "quota_exceeded",
			Reason: fmt.Sprintf("this session already has %d unfinished AI-proposed tasks; ask the user to confirm or cancel them first", len(open)),
		}
	}

	params := make(map[string]any, len(in.Parameters)+1)
	for stepID, overrides := range in.Parameters {
		params[stepID] = overrides
	}
	// 来源与理由随任务保留（确认页参数列可见）；保留键以下划线开头，模型参数无法写入（参数校验已拒绝）。
	params[aiapp.ProposalMetaKey] = map[string]any{"proposed_by": "ai", "session_id": sessionID, "reason": in.Reason}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = detail.Template.Name
	}
	created, err := a.tasks.Create(ctx, execapp.Actor{UserID: userID}, execapp.CreateTaskInput{
		Name:              clipRunes(aiapp.ProposalNamePrefix+name, maxTaskNameRunes),
		SourceType:        string(execdomain.SourceAIConversation),
		SourceID:          sessionID,
		RunbookTemplateID: in.TemplateID,
		Parameters:        params,
		DryRun:            in.DryRun,
		ExecutionMode:     string(execdomain.ModeAgent),
		MediumID:          in.MediumID,
	})
	if err != nil {
		return nil, mapCreateError(err)
	}
	return &aiapp.ExecutionProposalResult{
		TaskID: created.TaskID, Name: clipRunes(aiapp.ProposalNamePrefix+name, maxTaskNameRunes),
		Status: created.Status, RiskLevel: created.RiskLevel, ApprovalID: created.ApprovalID,
	}, nil
}

// openProposals 返回本会话来源为 ai_conversation 的未终态任务。
// ActorUserID 空串：平台内部去重查询（不套用户数据范围——ai_conversation 来源任务按 G3 全员可见）。
func (a *ProposalAdapter) openProposals(ctx context.Context, sessionID string) ([]execapp.TaskDTO, error) {
	var open []execapp.TaskDTO
	for page := 1; page <= proposalMaxPages; page++ {
		tasks, total, err := a.tasks.List(ctx, execapp.TaskListQuery{
			Page: page, PageSize: proposalPageSize,
			SourceType: string(execdomain.SourceAIConversation), SourceID: sessionID,
		})
		if err != nil {
			return nil, err
		}
		for _, task := range tasks {
			if !execdomain.TaskStatus(task.Status).IsTerminal() {
				open = append(open, task)
			}
		}
		if int64(page*proposalPageSize) >= total {
			return open, nil
		}
	}
	return nil, &aiapp.ProposalRejectedError{Status: "quota_exceeded", Reason: "this session has an abnormal number of AI-proposed tasks"}
}

func unknownStepKey(detail *rbapp.TemplateDetailDTO, parameters map[string]map[string]any) string {
	if len(parameters) == 0 {
		return ""
	}
	known := make(map[string]bool, len(detail.Steps))
	for _, st := range detail.Steps {
		known[st.StepID] = true
	}
	for key := range parameters {
		if !known[key] {
			return key
		}
	}
	return ""
}

// mapCreateError 把 Execution 创建期的业务拒绝（参数/前置条件/不存在）转为可回显给模型的拒绝文案；
// 其它（含系统错误）原样返回，由执行器统一降级为不含内部细节的通用错误。
func mapCreateError(err error) error {
	switch apperr.CodeOf(err) {
	case apperr.CodeInvalidArgument, apperr.CodeNotFound, apperr.CodeAlreadyExists:
		return &aiapp.ProposalRejectedError{Status: "invalid_argument", Reason: apperr.FromError(err).Message}
	case apperr.CodeFailedPrecondition:
		return &aiapp.ProposalRejectedError{Status: "rejected", Reason: apperr.FromError(err).Message}
	case apperr.CodePermissionDenied:
		return &aiapp.ProposalRejectedError{Status: "rejected", Reason: "permission denied"}
	default:
		return err
	}
}

func clipRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
