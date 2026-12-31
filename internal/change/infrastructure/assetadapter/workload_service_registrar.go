package assetadapter

import (
	"context"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	changeapp "github.com/734965549/aiops/internal/change/application"
)

type cceWorkloadServiceEnsurer interface {
	EnsureCCEWorkloadServices(ctx context.Context, workloads []assetapp.CCEWorkloadServiceInput) error
}

// WorkloadServiceRegistrar 把 change 上下文的工作负载登记端口适配到 asset 应用服务。
type WorkloadServiceRegistrar struct {
	svc cceWorkloadServiceEnsurer
}

func NewWorkloadServiceRegistrar(svc cceWorkloadServiceEnsurer) *WorkloadServiceRegistrar {
	return &WorkloadServiceRegistrar{svc: svc}
}

var _ changeapp.WorkloadServiceRegistrar = (*WorkloadServiceRegistrar)(nil)

func (r *WorkloadServiceRegistrar) EnsureWorkloadServices(ctx context.Context, workloads []changeapp.ObservedWorkloadService) error {
	if r == nil || r.svc == nil || len(workloads) == 0 {
		return nil
	}
	inputs := make([]assetapp.CCEWorkloadServiceInput, 0, len(workloads))
	for _, wl := range workloads {
		inputs = append(inputs, assetapp.CCEWorkloadServiceInput{
			AccountID: wl.AccountID, Provider: wl.Provider, Region: wl.Region,
			ClusterResourceID: wl.ClusterResourceID, CloudClusterID: wl.CloudClusterID,
			Namespace: wl.Namespace, WorkloadKind: wl.WorkloadKind, WorkloadName: wl.WorkloadName,
		})
	}
	return r.svc.EnsureCCEWorkloadServices(ctx, inputs)
}
