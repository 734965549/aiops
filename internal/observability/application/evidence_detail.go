package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// AuditEvidenceGet 证据详情查阅审计动作。
const AuditEvidenceGet AuditAction = "evidence_get"

// EvidenceDetail 证据详情 API 响应。payload 为原始 JSON 快照；
// 历史 summary-only 证据（P0-1 之前）payload 为 null，前端需区分展示。
type EvidenceDetail struct {
	EvidenceID         string          `json:"evidence_id"`
	TraceID            string          `json:"trace_id,omitempty"`
	AccountID          string          `json:"account_id,omitempty"`
	EvidenceType       string          `json:"evidence_type,omitempty"`
	Provider           string          `json:"provider,omitempty"`
	Collector          string          `json:"collector,omitempty"`
	QueryType          string          `json:"query_type"`
	QueryHash          string          `json:"query_hash,omitempty"`
	QueryParams        map[string]any  `json:"query_params,omitempty"`
	ResourceID         string          `json:"resource_id,omitempty"`
	CloudResourceID    string          `json:"cloud_resource_id,omitempty"`
	WindowStart        int64           `json:"window_start,omitempty"`
	WindowEnd          int64           `json:"window_end,omitempty"`
	CollectedAt        int64           `json:"collected_at,omitempty"`
	Status             string          `json:"status"`
	Reason             string          `json:"reason,omitempty"`
	Summary            map[string]any  `json:"summary,omitempty"`
	Payload            json.RawMessage `json:"payload"`
	PayloadHash        string          `json:"payload_hash,omitempty"`
	SchemaVersion      string          `json:"schema_version,omitempty"`
	Truncated          bool            `json:"truncated"`
	OriginalCount      *int            `json:"original_count,omitempty"`
	PayloadPurgedAt    int64           `json:"payload_purged_at,omitempty"`
	PayloadPurgeReason string          `json:"payload_purge_reason,omitempty"`
}

// AccountScopeSnapshot 证据查看数据范围校验所需的账号归属摘要（不含凭据）。
type AccountScopeSnapshot struct {
	AccountID string
	OwnerTeam string
	Regions   []string
}

// IntegrationAccountScopePort 解析账号归属（含停用与软删除账号），
// 供证据查看的数据范围校验；与查询用的启用账号解析分离，避免把已停用账号的
// 历史证据变成无归属数据。
type IntegrationAccountScopePort interface {
	ResolveAccountScope(ctx context.Context, accountID string) (*AccountScopeSnapshot, error)
}

// EvidenceAccessAuthorizer 校验用户对证据所属账号的数据范围；不通过返回 PERMISSION_DENIED。
type EvidenceAccessAuthorizer interface {
	AuthorizeEvidenceAccess(ctx context.Context, userID string, scope *AccountScopeSnapshot) error
}

// EvidenceDetailService 证据详情查询：加载 -> 账号数据范围校验 -> 审计。
//
// 权限模型（契约 ops/cloud-observability-contract.md §5.5）：
//   - 路由层静态 RBAC `app:observability:read`；
//   - 服务层对可解析归属的账号做对象级数据范围校验（owner_team/region）；
//   - 账号行已不存在（硬删除或从未入库）时无法确定归属，回退为仅 RBAC，
//     该边界已在契约登记；软删除账号行仍保留 owner_team，继续参与校验。
type EvidenceDetailService struct {
	evidence domain.EvidenceRepository
	scopes   IntegrationAccountScopePort
	access   EvidenceAccessAuthorizer
	audit    AuditRecorder
	links    domain.EvidenceLinkRepository
}

func NewEvidenceDetailService(
	evidence domain.EvidenceRepository,
	scopes IntegrationAccountScopePort,
	access EvidenceAccessAuthorizer,
	audit AuditRecorder,
) *EvidenceDetailService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &EvidenceDetailService{evidence: evidence, scopes: scopes, access: access, audit: audit}
}

func (s *EvidenceDetailService) GetEvidenceDetail(ctx context.Context, actor Actor, evidenceID string) (*EvidenceDetail, error) {
	ref, err := s.loadAuthorizedEvidence(ctx, actor, evidenceID)
	if err != nil {
		return nil, err
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_evidence",
		ResourceID:   ref.EvidenceID,
		Action:       AuditEvidenceGet,
		UserID:       actor.UserID,
		Payload: map[string]any{
			"evidence_id":   ref.EvidenceID,
			"account_id":    ref.AccountID,
			"evidence_type": ref.EvidenceType,
			"query_type":    ref.QueryType,
			"status":        ref.Status,
		},
	})
	return toEvidenceDetail(ref), nil
}

// LoadEvidenceForInternalReuse 供平台内部读回历史证据（如 AI 会话级复用）：
// 执行与证据详情一致的加载和账号数据范围校验，但不写 evidence_get 用户查阅审计。
// 调用方必须在自己的业务审计中记录复用计数/证据引用。
func (s *EvidenceDetailService) LoadEvidenceForInternalReuse(ctx context.Context, actor Actor, evidenceID string) (*EvidenceDetail, error) {
	ref, err := s.loadAuthorizedEvidence(ctx, actor, evidenceID)
	if err != nil {
		return nil, err
	}
	return toEvidenceDetail(ref), nil
}

func (s *EvidenceDetailService) loadAuthorizedEvidence(ctx context.Context, actor Actor, evidenceID string) (*domain.EvidenceRef, error) {
	if s == nil || s.evidence == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "observability evidence service is not enabled")
	}
	evidenceID = strings.TrimSpace(evidenceID)
	if evidenceID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "evidence_id is required")
	}
	ref, err := s.evidence.GetByID(ctx, evidenceID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, apperr.New(apperr.CodeNotFound, "evidence not found")
		}
		return nil, apperr.Wrap(err, apperr.CodeInternal, "load evidence failed")
	}
	if ref == nil {
		return nil, apperr.New(apperr.CodeNotFound, "evidence not found")
	}
	if err := s.authorizeAccountScope(ctx, actor, ref); err != nil {
		return nil, err
	}
	return ref, nil
}

// authorizeAccountScope 对证据所属账号做对象级数据范围校验。
// 账号行完全不存在时无法确定归属，回退路由层 RBAC（契约登记的边界）；
// 归属解析本身失败（非 not found）按错误传播，不放松为 RBAC-only。
func (s *EvidenceDetailService) authorizeAccountScope(ctx context.Context, actor Actor, ref *domain.EvidenceRef) error {
	accountID := strings.TrimSpace(ref.AccountID)
	if accountID == "" || s.scopes == nil || s.access == nil {
		return nil
	}
	scope, err := s.scopes.ResolveAccountScope(ctx, accountID)
	if err != nil {
		if errors.Is(err, integdomain.ErrNotFound) {
			logger.From(ctx).Warn("evidence account scope row missing, fallback to RBAC only",
				logger.String("evidence_id", ref.EvidenceID), logger.String("account_id", accountID))
			return nil
		}
		return apperr.Wrap(err, apperr.CodeInternal, "resolve evidence account scope failed")
	}
	if scope == nil {
		return nil
	}
	return s.access.AuthorizeEvidenceAccess(ctx, actor.UserID, scope)
}

func toEvidenceDetail(ref *domain.EvidenceRef) *EvidenceDetail {
	out := &EvidenceDetail{
		EvidenceID:      ref.EvidenceID,
		TraceID:         ref.TraceID,
		AccountID:       ref.AccountID,
		EvidenceType:    ref.EvidenceType,
		Provider:        ref.Provider,
		Collector:       ref.Collector,
		QueryType:       ref.QueryType,
		QueryHash:       ref.QueryHash,
		QueryParams:     ref.QueryParams,
		ResourceID:      ref.ResourceID,
		CloudResourceID: ref.CloudResourceID,
		Status:          ref.Status,
		Reason:          ref.Reason,
		Summary:         ref.Summary,
		PayloadHash:     ref.PayloadHash,
		SchemaVersion:   ref.SchemaVersion,
		Truncated:       ref.Truncated,
		OriginalCount:   ref.OriginalCount,
	}
	if ref.WindowStart != nil {
		out.WindowStart = ref.WindowStart.Unix()
	}
	if ref.WindowEnd != nil {
		out.WindowEnd = ref.WindowEnd.Unix()
	}
	if ref.CollectedAt != nil {
		out.CollectedAt = ref.CollectedAt.Unix()
	}
	if len(ref.Payload) > 0 {
		out.Payload = append(json.RawMessage(nil), ref.Payload...)
	}
	out.PayloadPurgedAt = evidenceUnixSeconds(ref.PayloadPurgedAt)
	out.PayloadPurgeReason = ref.PayloadPurgeReason
	return out
}

// evidenceUnixSeconds 把可空时间戳转 Unix 秒；nil 为 0（JSON 省略）。
func evidenceUnixSeconds(value *time.Time) int64 {
	if value == nil {
		return 0
	}
	return value.Unix()
}
