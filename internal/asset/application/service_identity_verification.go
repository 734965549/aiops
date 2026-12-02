package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// ServiceIdentityVerificationInput 是一次身份验证的输入快照。
type ServiceIdentityVerificationInput struct {
	IdentityName string
}

// CompositeServiceIdentityVerifier 按强度顺序合并多个验证器的结果：
// 主证据取第一个命中源，AllSources 记录全部命中源，任何一个命中即 Matched。
type CompositeServiceIdentityVerifier struct {
	verifiers []ServiceIdentityEvidenceVerifier
}

func NewCompositeServiceIdentityVerifier(verifiers ...ServiceIdentityEvidenceVerifier) *CompositeServiceIdentityVerifier {
	usable := make([]ServiceIdentityEvidenceVerifier, 0, len(verifiers))
	for _, verifier := range verifiers {
		if verifier != nil {
			usable = append(usable, verifier)
		}
	}
	return &CompositeServiceIdentityVerifier{verifiers: usable}
}

func (v *CompositeServiceIdentityVerifier) VerifyServiceName(ctx context.Context, identityName string) (*ServiceIdentityIndependentEvidence, error) {
	out := &ServiceIdentityIndependentEvidence{Source: "composite", ServiceName: strings.TrimSpace(identityName)}
	if v == nil || len(v.verifiers) == 0 {
		out.Warning = "verifier_not_configured"
		return out, nil
	}
	warnings := make([]string, 0)
	matched := make([]ServiceIdentityIndependentEvidence, 0, len(v.verifiers))
	for _, verifier := range v.verifiers {
		evidence, err := verifier.VerifyServiceName(ctx, identityName)
		if err != nil {
			warnings = append(warnings, "verify_error")
			continue
		}
		if evidence == nil {
			continue
		}
		if evidence.Matched {
			matched = append(matched, *evidence)
			continue
		}
		if warning := strings.TrimSpace(evidence.Warning); warning != "" {
			warnings = append(warnings, evidence.Source+":"+warning)
		}
	}
	sources := make([]string, 0, len(matched))
	for _, evidence := range matched {
		sources = append(sources, evidence.Source)
	}
	out.AllSources = sources
	if len(matched) > 0 {
		primary := matched[0]
		out.Matched = true
		out.Source = primary.Source
		out.AccountID = primary.AccountID
		out.EvidenceID = primary.EvidenceID
		out.EntryCount = primary.EntryCount
		out.ReferenceIDs = append([]string(nil), primary.ReferenceIDs...)
		return out, nil
	}
	if len(warnings) > 0 {
		out.Warning = strings.Join(warnings, ",")
	} else {
		out.Warning = "service_name_not_found"
	}
	return out, nil
}

// ServiceIdentityCMDBVerifier 用云同步资源名作为第二独立证据：
// identity_name 与云资源（ECS/CCE 等）名称精确或归一化相等时视为 corroborate。
// 只匹配 source=cloud_sync 资源；手工/登记产物属于自证，不构成独立证据。
type ServiceIdentityCMDBVerifier struct {
	resources domain.ResourceRepository
}

func NewServiceIdentityCMDBVerifier(resources domain.ResourceRepository) *ServiceIdentityCMDBVerifier {
	return &ServiceIdentityCMDBVerifier{resources: resources}
}

func (v *ServiceIdentityCMDBVerifier) VerifyServiceName(ctx context.Context, identityName string) (*ServiceIdentityIndependentEvidence, error) {
	out := &ServiceIdentityIndependentEvidence{Source: domain.VerificationSourceCMDBCloudResource, ServiceName: strings.TrimSpace(identityName)}
	if v == nil || v.resources == nil || out.ServiceName == "" {
		out.Warning = "verifier_not_configured"
		return out, nil
	}
	rows, err := v.resources.ListAll(ctx)
	if err != nil {
		out.Warning = "cmdb_lookup_failed"
		return out, err
	}
	wantNormalized := normalizeServiceIdentityName(out.ServiceName)
	matchedIDs := make([]string, 0, 4)
	for _, row := range rows {
		if row.Source != domain.ResourceSourceCloudSync || row.SyncStatus == domain.SyncStatusStale {
			continue
		}
		name := strings.TrimSpace(row.Name)
		if name == "" {
			continue
		}
		if name == out.ServiceName || normalizeServiceIdentityName(name) == wantNormalized {
			matchedIDs = append(matchedIDs, row.ID)
			if len(matchedIDs) >= 4 {
				break
			}
		}
	}
	if len(matchedIDs) == 0 {
		out.Warning = "cmdb_resource_not_found"
		return out, nil
	}
	out.Matched = true
	out.EntryCount = len(matchedIDs)
	out.ReferenceIDs = matchedIDs
	return out, nil
}

// normalizeServiceIdentityName 只做保守归一：小写 + 下划线/中划线等价。
// 不做去分隔符或子串匹配，避免 order-service 与 orderservice 之类错误归并。
func normalizeServiceIdentityName(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	return strings.ReplaceAll(value, "_", "-")
}

// verificationSnapshotFromEvidence 把验证结果转成可持久化的展示快照。
func verificationSnapshotFromEvidence(evidence *ServiceIdentityIndependentEvidence, verifiedAt time.Time) *domain.ServiceIdentityVerificationSnapshot {
	if evidence == nil {
		return nil
	}
	return &domain.ServiceIdentityVerificationSnapshot{
		Matched:     evidence.Matched,
		Source:      evidence.Source,
		ServiceName: evidence.ServiceName,
		AllSources:  append([]string(nil), evidence.AllSources...),
		EntryCount:  evidence.EntryCount,
		Warning:     evidence.Warning,
		VerifiedAt:  verifiedAt.UTC().Unix(),
	}
}
