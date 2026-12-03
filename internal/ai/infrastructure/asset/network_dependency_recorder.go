package asset

import (
	"context"

	aiapplication "github.com/734965549/aiops/internal/ai/application"
	assetapp "github.com/734965549/aiops/internal/asset/application"
)

// networkDependencyRecorderService 是适配器依赖的最小 asset 用例面。
type networkDependencyRecorderService interface {
	RecordObservedNetworkDependency(ctx context.Context, input assetapp.ObservedNetworkDependencyInput) (bool, error)
}

// NetworkDependencyRecorderAdapter 把 AI 侧网络依赖观测上报适配到 asset 用例。
type NetworkDependencyRecorderAdapter struct {
	svc networkDependencyRecorderService
}

func NewNetworkDependencyRecorderAdapter(svc networkDependencyRecorderService) *NetworkDependencyRecorderAdapter {
	return &NetworkDependencyRecorderAdapter{svc: svc}
}

var _ aiapplication.NetworkDependencyRecorder = (*NetworkDependencyRecorderAdapter)(nil)

func (a *NetworkDependencyRecorderAdapter) RecordObservedNetworkDependency(ctx context.Context, input aiapplication.ObservedNetworkDependencyInput) error {
	if a == nil || a.svc == nil {
		return nil
	}
	_, err := a.svc.RecordObservedNetworkDependency(ctx, assetapp.ObservedNetworkDependencyInput{
		SourceResourceID:      input.SourceResourceID,
		TargetCloudResourceID: input.TargetCloudResourceID,
		AccountID:             input.AccountID,
		Region:                input.Region,
		EvidenceID:            input.EvidenceID,
		ObservedAt:            input.ObservedAt,
		SessionCount:          input.SessionCount,
	})
	return err
}
