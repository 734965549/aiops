package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/ai/evidence"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 缺口整改一键转执行（批次 F5，验收 9.31，design §9 闭环 C 收尾）。
//
// 边界（契约 §10.30）：
//   - 仅 requires_execution=true 的缺口码可转执行——config/datasource 类的说明型整改
//     不属于执行对象，显式拒绝而非静默创建空壳任务；
//   - 平台当前无法自动执行 RDS 参数修改等云管理面写操作（无对应介体/adapter 能力），
//     创建的是 simulated 模式 custom 任务：跟踪人工变更的确认/审计闭环，
//     参数明文标注 manual_execution=true 与探测验证语义，不伪装成平台自动修复；
//   - 风险等级 medium 起步（创建即 pending_confirm），不跳过 Execution 状态机+人工确认；
//   - 幂等：同一 gap_code 存在未终态整改任务时拒绝重复创建（409），
//     已终态（成功/失败/取消）不阻断——缺口重现时允许再次发起整改。

// GapRemediationDedupeKey 返回缺口码的整改任务去重锚点（source_id）。
func GapRemediationDedupeKey(gapCode string) string {
	return "evidence_gap:" + strings.TrimSpace(gapCode)
}

// CreateRemediationExecutionInput 转执行入参。
type CreateRemediationExecutionInput struct {
	GapCode string
	// TargetKeys 是整改目标上下文（如 probe 样例目标 rds:{account}/{instance}），
	// 纯记录进任务参数供执行人参考，不参与去重（v1 去重粒度为 gap_code）。
	TargetKeys []string
}

// CreateRemediationExecutionResult 转执行结果。
type CreateRemediationExecutionResult struct {
	TaskID    string `json:"task_id"`
	Status    string `json:"status"`
	RiskLevel string `json:"risk_level"`
	Duplicate bool   `json:"duplicate"`
}

// GapRemediationExecutionPort 缺口整改的执行模块端口（跨上下文窄接口）。
type GapRemediationExecutionPort interface {
	// CreateRemediationTask 创建 simulated 模式 custom 整改任务（不直接执行）。
	CreateRemediationTask(ctx context.Context, actorUserID string, req GapRemediationTaskRequest) (*GapRemediationTaskResult, error)
	// FindOpenRemediationTask 按 source_id 查未终态整改任务（幂等去重）；存在时返回 task_id。
	FindOpenRemediationTask(ctx context.Context, sourceID string) (taskID string, err error)
}

// GapRemediationTaskRequest 整改任务创建请求。
type GapRemediationTaskRequest struct {
	Name       string
	SourceID   string
	TargetName string
	Parameters map[string]any
	RiskLevel  string
}

// GapRemediationTaskResult 整改任务创建结果。
type GapRemediationTaskResult struct {
	TaskID    string
	Status    string
	RiskLevel string
}

// GapRemediationExecutionService 缺口整改转执行服务。
type GapRemediationExecutionService struct {
	exec  GapRemediationExecutionPort
	audit AuditRecorder
}

func NewGapRemediationExecutionService(exec GapRemediationExecutionPort, audit AuditRecorder) *GapRemediationExecutionService {
	return &GapRemediationExecutionService{exec: exec, audit: audit}
}

func (s *GapRemediationExecutionService) CreateExecution(ctx context.Context, actorUserID string, in CreateRemediationExecutionInput) (*CreateRemediationExecutionResult, error) {
	if s == nil || s.exec == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "gap remediation execution service is not configured")
	}
	gapCode := strings.TrimSpace(in.GapCode)
	if gapCode == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "gap_code is required")
	}
	remediation, ok := evidence.RemediationForGap(gapCode)
	if !ok {
		return nil, apperr.New(apperr.CodeInvalidArgument, "unknown evidence gap code")
	}
	if !remediation.RequiresExecution {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "gap remediation does not require execution (config-type remediation is not an execution object)")
	}

	dedupeKey := GapRemediationDedupeKey(gapCode)
	existingID, err := s.exec.FindOpenRemediationTask(ctx, dedupeKey)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "check existing remediation task failed")
	}
	if existingID != "" {
		return nil, apperr.New(apperr.CodeAlreadyExists, "open remediation task already exists for this gap: "+existingID)
	}

	params := map[string]any{
		"gap_code":             gapCode,
		"remediation_action":   remediation.Action,
		"remediation_owner":    remediation.Owner,
		"remediation_priority": remediation.Priority,
		// 诚实边界：平台无云管理面写能力，任务跟踪人工变更；
		// 真实验证由周期探测独立完成（缺口关闭以探测为准，不以任务终态为准）。
		"manual_execution": true,
		"verification":     "gap_probe",
	}
	if len(in.TargetKeys) > 0 {
		params["target_keys"] = in.TargetKeys
	}

	result, err := s.exec.CreateRemediationTask(ctx, actorUserID, GapRemediationTaskRequest{
		Name:       "缺口整改 " + gapCode,
		SourceID:   dedupeKey,
		TargetName: firstTargetKey(in.TargetKeys),
		Parameters: params,
		RiskLevel:  "medium",
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, apperr.New(apperr.CodeInternal, "execution creator returned empty result")
	}

	if s.audit != nil {
		_ = s.audit.Record(ctx, AuditRecord{
			ResourceType: "ai_evidence_gap",
			ResourceID:   gapCode,
			Action:       AuditAction("create_remediation_execution"),
			UserID:       actorUserID,
			Payload: map[string]any{
				"gap_code":    gapCode,
				"task_id":     result.TaskID,
				"risk_level":  result.RiskLevel,
				"target_keys": in.TargetKeys,
			},
		})
	}
	return &CreateRemediationExecutionResult{
		TaskID: result.TaskID, Status: result.Status, RiskLevel: result.RiskLevel,
	}, nil
}

func firstTargetKey(keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	return strings.TrimSpace(keys[0])
}
