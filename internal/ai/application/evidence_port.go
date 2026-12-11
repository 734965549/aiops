package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/ai/evidence"
)

// 指标证据类型与状态枚举已迁至 internal/ai/evidence；别名保持迁移期兼容。
const (
	EvidenceStatusOK               = evidence.EvidenceStatusOK
	EvidenceStatusError            = evidence.EvidenceStatusError
	EvidenceStatusSkipped          = evidence.EvidenceStatusSkipped
	EvidenceStatusPermissionDenied = evidence.EvidenceStatusPermissionDenied
	EvidenceStatusUnsupported      = evidence.EvidenceStatusUnsupported
)

type (
	MetricEvidenceQuery        = evidence.MetricEvidenceQuery
	MetricEvidence             = evidence.MetricEvidence
	MetricEvidenceBreachWindow = evidence.MetricEvidenceBreachWindow
	MetricEvidenceSampling     = evidence.MetricEvidenceSampling
	MetricEvidenceResult       = evidence.MetricEvidenceResult
)

// MetricEvidencePort 只读观测取数端口，由 infrastructure/observability 适配。
// 实现方负责账号解析、数据权限、超时与降级：业务失败以 Result.Status 表达，
// 只有端口本身不可用或非法入参才返回 error。
type MetricEvidencePort interface {
	Collect(ctx context.Context, userID string, q MetricEvidenceQuery) (*MetricEvidenceResult, error)
}

// AccountRef 权限校验所需账号摘要（不含凭据）。
type AccountRef struct {
	AccountID string
	OwnerTeam string
	Regions   []string
}

// AccountAccessAuthorizer 校验用户对账号的数据范围。
// 不通过时返回 PERMISSION_DENIED。
type AccountAccessAuthorizer interface {
	Authorize(ctx context.Context, userID string, ref AccountRef) error
}

// EvidenceLinkPort 证据-主体关联写入端口（design §5.1），由 observability
// 模块的 EvidenceLinkService 结构化满足并在装配层注入。
// 关联是回放/导航元数据：实现必须幂等，调用方按 best-effort 使用，
// 失败不得阻断诊断主链路。
type EvidenceLinkPort interface {
	Link(ctx context.Context, evidenceID, subjectType, subjectID, relation string) error
}

// 关联主体/语义常量与 observability application 保持一致；
// 在 AI 侧重复声明以避免跨上下文 import 对面 application 内部细节。
const (
	EvidenceSubjectAlert         = "alert"
	EvidenceSubjectAISession     = "ai_session"
	EvidenceSubjectAIMessage     = "ai_message"
	EvidenceSubjectAnalysisRun   = "analysis_run"
	EvidenceSubjectAssetResource = "asset_resource"

	EvidenceRelationSupporting = "supporting" // 支撑事实/推断/根因
	EvidenceRelationMissing    = "missing"    // 已采集但不可用（error/denied/skipped），是本轮缺口
	EvidenceRelationContext    = "context"    // 为主体提供现场/归属上下文
)

// evidenceSubject 一个证据关联主体。
type evidenceSubject struct {
	Type string
	ID   string
}

// linkEvidenceBestEffort 把本轮证据关联到给定主体（告警/会话/消息/分析运行）。
// 语义规则（design §5.1）：
//   - status=ok 的证据以 supporting 关联——它实际支撑了回答；
//   - 非 ok 但已落库（有 evidence_id）的证据以 missing 关联——它本轮不可用，是覆盖缺口；
//   - 证据携带平台资源标识时，另以 context 关联 asset_resource 主体，供资源视角导航。
//
// 关联是回放/导航元数据：幂等、best-effort，失败不得阻断诊断主链路。
func linkEvidenceBestEffort(ctx context.Context, port EvidenceLinkPort, data *chatContextData, subjects ...evidenceSubject) {
	if port == nil || data == nil {
		return
	}
	supporting := map[string]struct{}{}
	missing := map[string]struct{}{}
	resourceByEvidence := map[string]string{}
	collect := func(id, status, resourceID string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if status == EvidenceStatusOK {
			supporting[id] = struct{}{}
		} else {
			missing[id] = struct{}{}
		}
		if resourceID = strings.TrimSpace(resourceID); resourceID != "" {
			resourceByEvidence[id] = resourceID
		}
	}
	// adr 决策 2：证据关联只认信封；subject 即资源业务 ID。
	for _, env := range data.EvidenceItems {
		collect(env.EvidenceID, env.Status, env.Subject)
	}
	if len(supporting)+len(missing) == 0 {
		return
	}
	link := func(id, subjectType, subjectID, relation string) {
		// best-effort：关联失败只影响回放/导航，不阻断回答。
		_ = port.Link(ctx, id, subjectType, subjectID, relation)
	}
	for id := range supporting {
		for _, sub := range subjects {
			if sub.ID != "" {
				link(id, sub.Type, sub.ID, EvidenceRelationSupporting)
			}
		}
	}
	for id := range missing {
		for _, sub := range subjects {
			if sub.ID != "" {
				link(id, sub.Type, sub.ID, EvidenceRelationMissing)
			}
		}
	}
	for id, resourceID := range resourceByEvidence {
		link(id, EvidenceSubjectAssetResource, resourceID, EvidenceRelationContext)
	}
}

// evidenceAuditEntries 提取本轮证据的审计锚点（id+status），供回放时
// 按 evidence_id 反查快照并校验 payload_hash（design §5.7：
// 审计记录证据 ID，hash 留存于证据行，回放时 join 校验）。
func evidenceAuditEntries(data *chatContextData) []map[string]string {
	if data == nil {
		return nil
	}
	seen := map[string]struct{}{}
	out := []map[string]string{}
	appendEntry := func(id, status string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, map[string]string{"evidence_id": id, "status": status})
	}
	// adr 决策 2：审计锚点只认证据信封。
	for _, env := range data.EvidenceItems {
		appendEntry(env.EvidenceID, env.Status)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
