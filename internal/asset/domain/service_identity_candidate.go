package domain

import (
	"context"
	"time"
)

const (
	ServiceIdentityStatusProposed   = "proposed"
	ServiceIdentityStatusRegistered = "registered"
	ServiceIdentityStatusIgnored    = "ignored"
)

const maxServiceIdentityEvidenceRefs = 10

// ServiceIdentityEvidenceRef 是一次 postgres_activity 观测的脱敏摘要，target 坐标用于登记后回放生成依赖候选。
type ServiceIdentityEvidenceRef struct {
	EvidenceID         string   `json:"evidence_id"`
	EvidenceType       string   `json:"evidence_type"`
	ObservedAt         int64    `json:"observed_at"`
	TargetResourceID   string   `json:"target_resource_id"`
	TargetResourceName string   `json:"target_resource_name"`
	DatabaseNames      []string `json:"database_names"`
	SessionCount       int      `json:"session_count"`
	// ClientSubnets 是会话客户端的脱敏网段（如 10.51.12.0/24），帮助运维按网络位置定位服务。
	ClientSubnets []string `json:"client_subnets,omitempty"`
}

// ServiceIdentityVerificationSnapshot 是最近一次身份验证结果的可展示快照。
// 它只是登记/验证动作的产物记录，验证凭证本身以 SigNoz/CMDB 实时查询为准。
type ServiceIdentityVerificationSnapshot struct {
	Matched     bool     `json:"matched"`
	Source      string   `json:"source"`
	ServiceName string   `json:"service_name"`
	AllSources  []string `json:"all_sources,omitempty"`
	EntryCount  int      `json:"entry_count,omitempty"`
	Warning     string   `json:"warning,omitempty"`
	VerifiedAt  int64    `json:"verified_at"`
}

// ServiceIdentityCandidate 是未登记 application_name 的证据候选；只有人工登记后才物化为应用/资源。
type ServiceIdentityCandidate struct {
	ID                      string
	IdentityName            string
	Status                  string
	EvidenceRefs            []ServiceIdentityEvidenceRef
	FirstSeenAt             time.Time
	LastSeenAt              time.Time
	ObservationCount        int
	RegisteredApplicationID string
	RegisteredResourceID    string
	RegisteredBy            string
	RegisteredAt            *time.Time
	IgnoredBy               string
	IgnoredAt               *time.Time
	IgnoreReason            string
	// LastVerification 是最近一次验证结果快照（登记时或手动 re-verify 写入）。
	LastVerification *ServiceIdentityVerificationSnapshot
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func IsServiceIdentityStatus(value string) bool {
	switch value {
	case ServiceIdentityStatusProposed, ServiceIdentityStatusRegistered, ServiceIdentityStatusIgnored:
		return true
	default:
		return false
	}
}

// Observe 合并一次目标数据库上的身份观测。重复 evidence_id 不重复计数；
// 同一证据理论上覆盖多个目标时仍保留各目标坐标，供登记后逐个回放。
func (c *ServiceIdentityCandidate) Observe(ref ServiceIdentityEvidenceRef, observedAt time.Time) bool {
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
	for i := range c.EvidenceRefs {
		current := c.EvidenceRefs[i]
		if current.EvidenceID == ref.EvidenceID && current.TargetResourceID == ref.TargetResourceID {
			c.EvidenceRefs[i] = ref
			return false
		}
	}
	evidenceSeen := false
	for _, current := range c.EvidenceRefs {
		if current.EvidenceID == ref.EvidenceID {
			evidenceSeen = true
			break
		}
	}
	c.EvidenceRefs = append(c.EvidenceRefs, ref)
	if !evidenceSeen {
		c.ObservationCount++
	}
	if len(c.EvidenceRefs) > maxServiceIdentityEvidenceRefs {
		c.EvidenceRefs = append([]ServiceIdentityEvidenceRef(nil), c.EvidenceRefs[len(c.EvidenceRefs)-maxServiceIdentityEvidenceRefs:]...)
	}
	return true
}

// ServiceIdentityCandidateFilter 服务身份候选分页过滤。
type ServiceIdentityCandidateFilter struct {
	Status  string
	Keyword string
	Limit   int
	Offset  int
}

// ServiceIdentityCandidateRepository 服务身份候选持久化接口。
type ServiceIdentityCandidateRepository interface {
	Create(ctx context.Context, candidate *ServiceIdentityCandidate) error
	GetByID(ctx context.Context, id string) (*ServiceIdentityCandidate, error)
	GetByName(ctx context.Context, identityName string) (*ServiceIdentityCandidate, error)
	Update(ctx context.Context, candidate *ServiceIdentityCandidate) error
	List(ctx context.Context, filter ServiceIdentityCandidateFilter) ([]ServiceIdentityCandidate, int64, error)
}
