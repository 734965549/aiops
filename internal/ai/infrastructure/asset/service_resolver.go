package asset

import (
	"context"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	assetapp "github.com/734965549/aiops/internal/asset/application"
)

// ObservabilityServiceResolver 是 AI 适配器依赖的最小 asset 用例面。
type ObservabilityServiceResolver interface {
	ResolveObservabilityServiceCandidates(ctx context.Context, userID string, q assetapp.ObservabilityServiceResolutionQuery) (*assetapp.ObservabilityServiceResolution, error)
}

// ServiceResolverAdapter 把 CMDB 依赖+别名解析适配为 AI 应用日志候选端口。
type ServiceResolverAdapter struct {
	resolver ObservabilityServiceResolver
}

func NewServiceResolverAdapter(resolver ObservabilityServiceResolver) *ServiceResolverAdapter {
	return &ServiceResolverAdapter{resolver: resolver}
}

var _ aiapp.ApplicationLogServiceResolver = (*ServiceResolverAdapter)(nil)

func (a *ServiceResolverAdapter) ResolveServiceCandidates(ctx context.Context, userID string, q aiapp.ApplicationLogServiceResolveQuery) (*aiapp.ApplicationLogServiceResolution, error) {
	if a == nil || a.resolver == nil {
		return nil, nil
	}
	resolved, err := a.resolver.ResolveObservabilityServiceCandidates(ctx, userID, assetapp.ObservabilityServiceResolutionQuery{
		CloudResourceID: q.CloudResourceID, AccountID: q.AccountID,
		Region: q.Region, CloudResourceType: q.CloudResourceType,
		ApplicationID: q.ApplicationID,
	})
	if err != nil || resolved == nil {
		return nil, err
	}
	out := &aiapp.ApplicationLogServiceResolution{
		CandidateSources: map[string]string{},
		Limitations:      append([]string(nil), resolved.Limitations...),
	}
	for _, candidate := range resolved.Candidates {
		if candidate.Name == "" {
			continue
		}
		out.ServiceCandidates = append(out.ServiceCandidates, candidate.Name)
		if _, exists := out.CandidateSources[candidate.Name]; !exists {
			out.CandidateSources[candidate.Name] = candidate.Source
		}
		if candidate.EdgeTrustLevel != "" {
			if out.CandidateTrustLevels == nil {
				out.CandidateTrustLevels = map[string]string{}
			}
			if _, exists := out.CandidateTrustLevels[candidate.Name]; !exists {
				out.CandidateTrustLevels[candidate.Name] = candidate.EdgeTrustLevel
			}
		}
	}
	if len(out.CandidateSources) == 0 {
		out.CandidateSources = nil
	}
	return out, nil
}
