package domain

import (
	"context"
	"strings"
	"time"
)

const (
	DependencyCandidateStatusProposed  = "proposed"
	DependencyCandidateStatusConfirmed = "confirmed"
	DependencyCandidateStatusRejected  = "rejected"
	DependencyCandidateStatusExpired   = "expired"

	DependencyConfidenceHigh   = "high"
	DependencyConfidenceMedium = "medium"
	DependencyConfidenceLow    = "low"

	DependencySourcePostgresResourceName    = "postgres_session_resource_name"
	DependencySourcePostgresServiceAlias    = "postgres_session_service_alias"
	DependencySourcePostgresApplicationName = "postgres_session_application_name"
	// DependencySourceClientIPExactMatch 是采集时完整客户端 IP 精确命中 CMDB 同账号同 VPC
	// 实例私网 IP 的边级证据（adr-cmdb-trust-provenance 决策 4），属 T3 基础设施观测。
	DependencySourceClientIPExactMatch = "client_ip_exact_match"
	// DependencySourceTraceServerAddress 是 trace 数据库 span 的 server.address 观测，属 T3。
	DependencySourceTraceServerAddress = "trace_server_address"
)

const maxDependencyEvidenceRefs = 10

// DependencyEvidenceRef 是候选边上一次可回放观测的脱敏摘要；完整事实仍在 obs_evidence_ref。
type DependencyEvidenceRef struct {
	EvidenceID      string   `json:"evidence_id"`
	EvidenceType    string   `json:"evidence_type"`
	ObservedAt      int64    `json:"observed_at"`
	ApplicationName string   `json:"application_name"`
	DatabaseNames   []string `json:"database_names"`
	SessionCount    int      `json:"session_count"`
}

// DependencyCandidate 是一条证据驱动的候选资源关系。它不是权威拓扑事实。
type DependencyCandidate struct {
	ID                  string
	SourceResourceID    string
	TargetResourceID    string
	RelationType        string
	Status              string
	Confidence          string
	EvidenceRefs        []DependencyEvidenceRef
	FirstSeenAt         time.Time
	LastSeenAt          time.Time
	ObservationCount    int
	SourceTypes         []string
	ConflictReason      string
	ConfirmedRelationID string
	ConfirmedBy         string
	ConfirmedAt         *time.Time
	RejectedBy          string
	RejectedAt          *time.Time
	RejectReason        string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

func IsDependencyCandidateStatus(value string) bool {
	switch value {
	case DependencyCandidateStatusProposed, DependencyCandidateStatusConfirmed, DependencyCandidateStatusRejected, DependencyCandidateStatusExpired:
		return true
	default:
		return false
	}
}

func IsDependencyConfidence(value string) bool {
	switch value {
	case DependencyConfidenceHigh, DependencyConfidenceMedium, DependencyConfidenceLow:
		return true
	default:
		return false
	}
}

func IsDependencySourceType(value string) bool {
	switch value {
	case DependencySourcePostgresResourceName, DependencySourcePostgresServiceAlias, DependencySourcePostgresApplicationName,
		DependencySourceClientIPExactMatch, DependencySourceTraceServerAddress:
		return true
	default:
		return false
	}
}

// IsDependencySourceT3 判定证据源是否构成边级 T3 基础设施观测（adr-cmdb-trust-provenance
// 决策 1/6）：名称类证据（postgres_session_*）永远不能证明网络依赖，不属于 T3。
func IsDependencySourceT3(value string) bool {
	switch value {
	case DependencySourceClientIPExactMatch, DependencySourceTraceServerAddress:
		return true
	default:
		return false
	}
}

// DependencyEdgeTrustLevel 按候选边证据源推导该边的可信度（adr-cmdb-trust-provenance 决策 1）。
// 任一 T3 证据源存在即 T3。postgres_session_* 类型都派生自同一客户端自报
// application_name，属同一声明渠道，互相之间不构成 T2 互证，故纯名称类证据保守定为 T1；
// 跨渠道名称互证（T2）在可区分渠道的证据类型落地后再升级。
func DependencyEdgeTrustLevel(sourceTypes []string) string {
	for _, st := range sourceTypes {
		if IsDependencySourceT3(st) {
			return TrustT3
		}
	}
	return TrustT1
}

func NormalizeDependencySourceTypes(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if !IsDependencySourceType(value) || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// Observe 合并一次证据快照级观测。evidence_id 已存在时不重复计数，保证同一份
// 快照重试/重放不会虚增置信度。返回是否加入了新的证据快照。
func (c *DependencyCandidate) Observe(ref DependencyEvidenceRef, sourceType, baseConfidence string, observedAt time.Time) bool {
	if c == nil {
		return false
	}
	if observedAt.IsZero() {
		observedAt = time.Now().UTC()
	}
	if c.FirstSeenAt.IsZero() || observedAt.Before(c.FirstSeenAt) {
		c.FirstSeenAt = observedAt
	}
	if observedAt.After(c.LastSeenAt) {
		c.LastSeenAt = observedAt
	}
	c.SourceTypes = NormalizeDependencySourceTypes(append(append([]string(nil), c.SourceTypes...), sourceType))
	if baseConfidence == DependencyConfidenceHigh {
		c.Confidence = DependencyConfidenceHigh
	} else if c.Confidence == "" {
		c.Confidence = baseConfidence
	}
	newEvidence := true
	for i := range c.EvidenceRefs {
		if c.EvidenceRefs[i].EvidenceID == ref.EvidenceID {
			c.EvidenceRefs[i] = ref
			newEvidence = false
			break
		}
	}
	if newEvidence {
		c.EvidenceRefs = append(c.EvidenceRefs, ref)
		c.ObservationCount++
	}
	if len(c.EvidenceRefs) > maxDependencyEvidenceRefs {
		c.EvidenceRefs = append([]DependencyEvidenceRef(nil), c.EvidenceRefs[len(c.EvidenceRefs)-maxDependencyEvidenceRefs:]...)
	}
	if c.Confidence == DependencyConfidenceMedium && c.ObservationCount >= 3 && c.distinctEvidenceCount() >= 2 {
		c.Confidence = DependencyConfidenceHigh
	}
	return newEvidence
}

func (c *DependencyCandidate) distinctEvidenceCount() int {
	seen := map[string]bool{}
	for _, ref := range c.EvidenceRefs {
		if ref.EvidenceID != "" {
			seen[ref.EvidenceID] = true
		}
	}
	return len(seen)
}

// DependencyCandidateFilter 候选分页过滤。
type DependencyCandidateFilter struct {
	ApplicationID    string
	Status           string
	TargetResourceID string
	// LastSeenBefore 过滤 last_seen_at 早于该时间的候选（批次 W9b decay worker）。
	// nil 不过滤；与 Status=proposed 组合即"长期未观测的待决候选"。
	LastSeenBefore *time.Time
	Limit          int
	Offset         int
}

// DependencyCandidateRepository 候选持久化接口。
type DependencyCandidateRepository interface {
	Create(ctx context.Context, candidate *DependencyCandidate) error
	GetByID(ctx context.Context, id string) (*DependencyCandidate, error)
	GetByPair(ctx context.Context, sourceResourceID, targetResourceID, relationType string) (*DependencyCandidate, error)
	Update(ctx context.Context, candidate *DependencyCandidate) error
	List(ctx context.Context, filter DependencyCandidateFilter) ([]DependencyCandidate, int64, error)
}
