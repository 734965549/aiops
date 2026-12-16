package application

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 批次 L5h：runbooks.list（只读目录）与 execution.tasks.propose（受控提议）执行器。
// 契约 ops/ai-contract.md §10.12.3。

// AuditExecutionPropose 覆盖模型经 execution.tasks.propose 创建待确认任务（resource=ai 会话；
// payload 含 task_id/template_id/risk_level/status/reason，不含参数值）。
const AuditExecutionPropose AuditAction = "execution_propose"

// SetRunbookCatalog 注入 Runbook 目录只读端口；nil 表示关闭 runbooks.list 工具。
func (s *ChatService) SetRunbookCatalog(port RunbookCatalogPort) {
	if s != nil {
		s.runbookCatalog = port
	}
}

// SetExecutionProposer 注入执行计划提议端口；nil 表示 execution.tasks.propose 对模型不可见（默认安全姿态）。
func (s *ChatService) SetExecutionProposer(port ExecutionProposalPort) {
	if s != nil {
		s.executionProposer = port
	}
}

// executionProposeEnabled 提议工具对模型可见的唯一条件：端口已装配（配置开关关闭时装配层不注入）。
func (s *ChatService) executionProposeEnabled() bool {
	return s != nil && s.executionProposer != nil
}

// refreshRunbooksListObservation 列出可提议的 Runbook 模板（只读，需 app:runbooks:read）。
func (s *ChatService) refreshRunbooksListObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	obs := s.checkToolWithPermission(ctx, userID, chatToolRunbooksList, chatPermissionRunbooksRead)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.runbookCatalog == nil {
		obs.Status = "skipped"
		obs.Reason = "runbook catalog is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	alertID := ""
	if !data.AlertDenied {
		alertID = session.Context.AlertID
	}
	query, status, reason := buildRunbooksListQuery(params, alertID)
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result, err := s.runbookCatalog.List(ctx, userID, query)
	if err != nil || result == nil {
		if err != nil {
			logger.From(ctx).Warn("ai chat runbook catalog query failed", logger.Error(err))
		}
		obs.Status = EvidenceStatusError
		obs.Reason = "runbook catalog query failed"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	obs.Status = result.Status
	if obs.Status == "" {
		obs.Status = EvidenceStatusOK
	}
	obs.Reason = result.Reason
	if obs.Status != EvidenceStatusOK {
		obs.Summary = "Runbook 目录查询 " + obs.Status
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	obs.Summary = fmt.Sprintf("可提议的 Runbook 模板 %d 个", len(result.Templates))
	obs.Data = map[string]any{
		"templates":                result.Templates,
		"count":                    len(result.Templates),
		"excluded_not_agent_ready": result.ExcludedNotAgentReady,
		"truncated":                result.Truncated,
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	return true
}

// checkProposePermissions 提议工具的双重授权：工具权限（含对话 RBAC）+ 业务写权限 app:executions:create。
// 工具继承当前用户身份——用户本无创建执行任务的权限，则模型同样没有。
func (s *ChatService) checkProposePermissions(ctx context.Context, userID string) ChatObservation {
	obs := s.checkTool(ctx, userID, chatToolExecutionPropose)
	if !obs.Allowed {
		return obs
	}
	if create := s.checkToolWithPermission(ctx, userID, chatToolExecutionPropose, chatPermissionExecutionCreate); !create.Allowed {
		create.Reason = "missing permission " + chatPermissionExecutionCreate + " to propose execution tasks"
		return create
	}
	return obs
}

// proposalsCreatedThisTurn 本回合已成功新建的提议数（复用既有任务的 duplicate 不计入）。
func proposalsCreatedThisTurn(data *chatContextData) int {
	count := 0
	for _, obs := range data.Observations {
		if obs.ToolCode != chatToolExecutionPropose || obs.Status != EvidenceStatusOK {
			continue
		}
		if dup, _ := obs.Data["duplicate"].(bool); !dup {
			count++
		}
	}
	return count
}

// refreshExecutionProposeObservation 以当前用户身份提议一个待确认执行任务。
// 失败/拒绝一律以观测落账并回填模型（allowed=false 是业务拒绝，不是异常）。
func (s *ChatService) refreshExecutionProposeObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	fail := func(obs ChatObservation, status, reason string) bool {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	obs := s.checkProposePermissions(ctx, userID)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if !s.executionProposeEnabled() {
		return fail(obs, "skipped", "execution proposal is not configured")
	}
	if data.ConversationMode == chatConversationModeCasual {
		return fail(obs, proposalStatusRejected, "execution plans cannot be proposed in casual conversation")
	}
	in, status, reason := buildExecutionProposal(params)
	if status != "" {
		return fail(obs, status, reason)
	}
	if proposalsCreatedThisTurn(data) >= chatProposeMaxPerTurn {
		return fail(obs, proposalStatusQuotaExceeded, fmt.Sprintf("at most %d execution proposals per turn", chatProposeMaxPerTurn))
	}
	in.SessionID = session.SessionID
	result, err := s.executionProposer.Propose(ctx, userID, in)
	if err != nil {
		var rejected *ProposalRejectedError
		if errors.As(err, &rejected) {
			return fail(obs, rejected.Status, rejected.Reason)
		}
		logger.From(ctx).Warn("ai chat execution proposal failed", logger.Error(err))
		return fail(obs, EvidenceStatusError, "execution proposal failed")
	}
	if result == nil || strings.TrimSpace(result.TaskID) == "" {
		return fail(obs, EvidenceStatusError, "empty execution proposal result")
	}
	obs.Status = EvidenceStatusOK
	obs.Summary = fmt.Sprintf("已创建待人工确认的执行任务（状态 %s，风险 %s），尚未执行", result.Status, result.RiskLevel)
	if result.Duplicate {
		obs.Summary = "本会话已有同模板未终态的待确认任务，未重复创建"
	}
	obs.Data = map[string]any{
		"task_id":           result.TaskID,
		"name":              result.Name,
		"task_status":       result.Status,
		"risk_level":        result.RiskLevel,
		"requires_approval": result.ApprovalID != "",
		"duplicate":         result.Duplicate,
		"executed":          false,
		"next_step":         "任务不会自动执行：须在执行页由人工确认（输入 CONFIRM）；高风险任务需先通过审批",
	}
	if result.ApprovalID != "" {
		obs.Data["approval_id"] = result.ApprovalID
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	s.recordAudit(ctx, userID, "ai", session.SessionID, AuditExecutionPropose, map[string]any{
		"session_id":  session.SessionID,
		"task_id":     result.TaskID,
		"template_id": in.TemplateID,
		"risk_level":  result.RiskLevel,
		"status":      result.Status,
		"approval_id": result.ApprovalID,
		"duplicate":   result.Duplicate,
		"dry_run":     in.DryRun,
		"reason":      in.Reason,
	})
	return true
}

// proposalActions 为本回合成功提议（含复用）生成跳转动作，供前端直达确认页。
func proposalActions(data *chatContextData) []ChatAction {
	var actions []ChatAction
	seen := map[string]bool{}
	for _, obs := range data.Observations {
		if obs.ToolCode != chatToolExecutionPropose || obs.Status != EvidenceStatusOK {
			continue
		}
		taskID, _ := obs.Data["task_id"].(string)
		if taskID == "" || seen[taskID] {
			continue
		}
		seen[taskID] = true
		actions = append(actions, ChatAction{
			Code: "view.execution", Label: "查看待确认的执行任务", Allowed: true,
			Target: "/executions?task_id=" + url.QueryEscape(taskID),
		})
	}
	return actions
}
