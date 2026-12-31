package main

import (
	"context"
	"errors"
	"time"

	"github.com/734965549/aiops/internal/ai/toolgateway"
	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	approvalapp "github.com/734965549/aiops/internal/approval/application"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetpg "github.com/734965549/aiops/internal/asset/infrastructure/persistence"
	auditapp "github.com/734965549/aiops/internal/audit/application"
	"github.com/734965549/aiops/internal/bootstrap"
	changeapp "github.com/734965549/aiops/internal/change/application"
	changeasset "github.com/734965549/aiops/internal/change/infrastructure/assetadapter"
	changeaudit "github.com/734965549/aiops/internal/change/infrastructure/audit"
	changepg "github.com/734965549/aiops/internal/change/infrastructure/persistence"
	changehttp "github.com/734965549/aiops/internal/change/interfaces/http"
	execapp "github.com/734965549/aiops/internal/execution/application"
	huaweiobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	"github.com/734965549/aiops/pkg/logger"
)

// wireChangeWithReleaseEvents 在既有变更模块装配之上挂接发版事件（步骤 12.2，装配独立文件守 main.go 行数预算）。
// 发版事件查询/手工补录始终可用；CCE 周期采集 worker 由 change.release_events_enabled 门控（默认关闭）。
func wireChangeWithReleaseEvents(
	app *bootstrap.App,
	auditSvc *auditapp.OperationAuditService,
	approvalSvc *approvalapp.Service,
	execSvc *execapp.TaskService,
	alertRepo alertdomain.AlertRepository,
	providerRegistry *toolgateway.ProviderRegistry,
	assetSvc *assetapp.AssetService,
	podInventory *podInventoryWiring,
	rootCtx context.Context,
) (*changehttp.Handler, *changeapp.Service, *changeapp.ReleaseEventService) {
	handler, changeSvc := wireChange(app, auditSvc, approvalSvc, execSvc, alertRepo, providerRegistry, assetSvc)
	releaseSvc := wireReleaseEventService(app, auditSvc, podInventory)
	handler.SetReleaseEventService(releaseSvc)
	if app.Cfg.Change.ReleaseEventsEnabled && rootCtx != nil {
		worker := changeapp.NewReleaseEventWorker(releaseSvc)
		worker.Start(rootCtx, app.Cfg.Change.ReleaseEventsInterval())
		logger.L().Info("release event worker started",
			logger.String("owner_id", alertSyncInstanceID()),
			logger.Int("interval_seconds", int(app.Cfg.Change.ReleaseEventsInterval().Seconds())))
	}
	return handler, changeSvc, releaseSvc
}

func wireReleaseEventService(app *bootstrap.App, auditSvc *auditapp.OperationAuditService, podInventory *podInventoryWiring) *changeapp.ReleaseEventService {
	repo := changepg.NewReleaseEventRepository(app.DB)
	svc := changeapp.NewReleaseEventService(repo)
	svc.SetStateRepository(changepg.NewReleaseWorkloadStateRepository(app.DB))
	svc.SetLeaseStore(changepg.NewReleaseSyncLeaseRepository(app.DB))
	if podInventory != nil && podInventory.source != nil {
		svc.SetSource(&kubeReleaseEventSource{podSource: podInventory.source})
	}
	registration := assetapp.NewCCEWorkloadRegistrationService(assetpg.NewApplicationRepository(app.DB), assetpg.NewResourceRepository(app.DB))
	svc.SetWorkloadServiceRegistrar(changeasset.NewWorkloadServiceRegistrar(registration))
	svc.SetAuditRecorder(changeaudit.NewRecorder(auditSvc))
	svc.SetOwnerID(alertSyncInstanceID())
	return svc
}

// kubeReleaseEventSource 把 change 上下文的发版事件端口适配到 Pod 清单的账号/集群发现与共享 CCE 快照缓存。
type kubeReleaseEventSource struct {
	podSource *kubePodInventorySource
}

func (s *kubeReleaseEventSource) ListTargets(ctx context.Context) ([]changeapp.ReleaseEventTarget, error) {
	if s == nil || s.podSource == nil {
		return nil, errors.New("release event source is not configured")
	}
	targets, err := s.podSource.ListTargets(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]changeapp.ReleaseEventTarget, 0, len(targets))
	for _, target := range targets {
		out = append(out, changeapp.ReleaseEventTarget{
			AccountID: target.AccountID, Provider: s.podSource.accountProvider(target.AccountID),
			Region: target.Region, ClusterResourceID: target.ClusterResourceID, CloudClusterID: target.CloudClusterID,
		})
	}
	return out, nil
}

func (s *kubeReleaseEventSource) FetchSnapshot(ctx context.Context, target changeapp.ReleaseEventTarget) (*changeapp.ReleaseClusterSnapshot, error) {
	if s == nil || s.podSource == nil || s.podSource.snapshotCache == nil {
		return nil, errors.New("release event source is not configured")
	}
	cred, kubeTarget, err := s.podSource.resolveKubeTarget(ctx, assetapp.PodInventoryTarget{
		AccountID: target.AccountID, Region: target.Region,
		ClusterResourceID: target.ClusterResourceID, CloudClusterID: target.CloudClusterID,
	})
	if err != nil {
		return nil, err
	}
	snapshot, err := s.podSource.snapshotCache.Get(ctx, cred, kubeTarget, false)
	if err != nil {
		if errors.Is(err, huaweiobs.ErrCCEKubeForbidden) {
			return nil, err
		}
		return nil, err
	}
	return changeSnapshotFromKube(snapshot), nil
}

func changeSnapshotFromKube(snapshot *huaweiobs.CCEClusterSnapshot) *changeapp.ReleaseClusterSnapshot {
	out := &changeapp.ReleaseClusterSnapshot{}
	if snapshot == nil {
		return out
	}
	digestsByWorkload := map[string][]string{}
	for _, pod := range snapshot.Pods {
		if pod.WorkloadKind == "" || pod.WorkloadName == "" {
			continue
		}
		key := pod.Namespace + "|" + pod.WorkloadKind + "|" + pod.WorkloadName
		digestsByWorkload[key] = append(digestsByWorkload[key], pod.ImageDigests...)
	}
	out.ReplicaSets = make([]changeapp.ObservedReplicaSet, 0, len(snapshot.ReplicaSets))
	for _, rs := range snapshot.ReplicaSets {
		var createdAt time.Time
		if rs.CreatedAtUnix > 0 {
			createdAt = time.Unix(rs.CreatedAtUnix, 0).UTC()
		}
		out.ReplicaSets = append(out.ReplicaSets, changeapp.ObservedReplicaSet{
			Namespace: rs.Namespace, Name: rs.Name, Deployment: rs.Deployment, Revision: rs.Revision,
			CreatedAt: createdAt, Desired: rs.Desired, Ready: rs.Ready, Images: rs.Images, RestartedAt: rs.RestartedAt,
		})
	}
	addWorkloads := func(rows []huaweiobs.K8sWorkload) {
		for _, wl := range rows {
			kind := wl.Kind
			if kind == "" {
				continue
			}
			key := wl.Namespace + "|" + kind + "|" + wl.Name
			out.Workloads = append(out.Workloads, changeapp.ObservedWorkload{
				Kind: kind, Namespace: wl.Namespace, Name: wl.Name,
				Images: wl.Images, ImageDigests: digestsByWorkload[key],
				Desired: wl.Desired, Ready: wl.Ready, FailedReason: wl.FailedReason,
				RestartedAt: wl.RestartedAt, CreatedAt: wl.CreatedAt,
			})
		}
	}
	addWorkloads(snapshot.Deployments)
	addWorkloads(snapshot.StatefulSets)
	addWorkloads(snapshot.DaemonSets)
	return out
}
