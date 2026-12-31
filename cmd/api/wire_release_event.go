package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/toolgateway"
	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	approvalapp "github.com/734965549/aiops/internal/approval/application"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetpg "github.com/734965549/aiops/internal/asset/infrastructure/persistence"
	auditapp "github.com/734965549/aiops/internal/audit/application"
	"github.com/734965549/aiops/internal/bootstrap"
	changeapp "github.com/734965549/aiops/internal/change/application"
	changedomain "github.com/734965549/aiops/internal/change/domain"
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
	observationRepo := changepg.NewReleaseObservationRepository(app.DB)
	collector := changeapp.NewReleaseObservationCollector(repo, observationRepo)
	svc.SetObservationCollector(collector)
	svc.SetObservationRepository(observationRepo)
	if podInventory != nil && podInventory.source != nil {
		source := &kubeReleaseEventSource{podSource: podInventory.source}
		svc.SetSource(source)
		collector.SetDiagnostics(source)
		collector.SetImageMetadataSource(source)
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

// FetchNamespaceEvents 读取命名空间 K8s 事件（发版观测补采，只读）。
func (s *kubeReleaseEventSource) FetchNamespaceEvents(ctx context.Context, target changeapp.ReleaseEventTarget, namespace string) ([]changeapp.ObservedK8sEvent, error) {
	if s == nil || s.podSource == nil {
		return nil, errors.New("release event source is not configured")
	}
	cred, kubeTarget, err := s.podSource.resolveKubeTarget(ctx, assetapp.PodInventoryTarget{
		AccountID: target.AccountID, Region: target.Region,
		ClusterResourceID: target.ClusterResourceID, CloudClusterID: target.CloudClusterID,
	})
	if err != nil {
		return nil, err
	}
	events, err := s.podSource.kube.ListNamespaceEvents(ctx, cred, kubeTarget, namespace)
	if err != nil {
		return nil, err
	}
	out := make([]changeapp.ObservedK8sEvent, 0, len(events))
	for _, event := range events {
		out = append(out, changeapp.ObservedK8sEvent{
			Namespace: event.Namespace, InvolvedKind: event.InvolvedKind, InvolvedName: event.InvolvedName,
			Type: event.Type, Reason: event.Reason, Message: event.Message, Count: event.Count,
			FirstSeenUnix: event.FirstSeenUnix, LastSeenUnix: event.LastSeenUnix,
		})
	}
	return out, nil
}

// FetchPodLogs 读取单个 Pod 容器日志（当前/previous）；容器暂无日志映射为 Available=false 而非错误。
func (s *kubeReleaseEventSource) FetchPodLogs(ctx context.Context, target changeapp.ReleaseEventTarget, namespace, pod, container string, previous bool) (*changeapp.ObservedPodLog, error) {
	if s == nil || s.podSource == nil {
		return nil, errors.New("release event source is not configured")
	}
	cred, kubeTarget, err := s.podSource.resolveKubeTarget(ctx, assetapp.PodInventoryTarget{
		AccountID: target.AccountID, Region: target.Region,
		ClusterResourceID: target.ClusterResourceID, CloudClusterID: target.CloudClusterID,
	})
	if err != nil {
		return nil, err
	}
	result, err := s.podSource.kube.ListPodLogs(ctx, cred, kubeTarget, huaweiobs.PodLogRequest{
		Namespace: namespace, Pod: pod, Container: container, Previous: previous,
	})
	if errors.Is(err, huaweiobs.ErrPodLogsUnavailable) {
		return &changeapp.ObservedPodLog{Available: false}, nil
	}
	if err != nil {
		return nil, err
	}
	return &changeapp.ObservedPodLog{Content: result.Content, Truncated: result.Truncated, Available: true}, nil
}

// LookupImageTags 查询发版镜像的 SWR tag 元数据（只读）。
func (s *kubeReleaseEventSource) LookupImageTags(ctx context.Context, target changeapp.ReleaseEventTarget, images []string) ([]changedomain.ReleaseImageMetadata, error) {
	if s == nil || s.podSource == nil {
		return nil, errors.New("release event source is not configured")
	}
	cred, _, err := s.podSource.resolveKubeTarget(ctx, assetapp.PodInventoryTarget{
		AccountID: target.AccountID, Region: target.Region,
		ClusterResourceID: target.ClusterResourceID, CloudClusterID: target.CloudClusterID,
	})
	if err != nil {
		return nil, err
	}
	lookup := swrTagLookupAdapter{
		client: huaweiobs.NewSWRClient(), cred: cred,
		projectID: s.podSource.accountProjectID(target.AccountID), fallbackRegion: target.Region,
	}
	return changeapp.LookupReleaseImageMetadata(ctx, lookup, images, time.Now().UTC()), nil
}

type swrTagLookupAdapter struct {
	client         huaweiobs.SWRClient
	cred           huaweiobs.AKSKCredential
	projectID      string
	fallbackRegion string
}

func (a swrTagLookupAdapter) LookupSWRTag(ctx context.Context, ref changeapp.ImageReference) (*changeapp.SWRTagInfo, error) {
	region := ref.Region
	if region == "" {
		region = a.fallbackRegion
	}
	tags, err := a.client.ListRepositoryTags(ctx, a.cred, a.projectID, region, ref.Namespace, ref.Repository, ref.Tag)
	if err != nil {
		logger.From(ctx).Warn("swr tag lookup failed",
			logger.String("namespace", ref.Namespace), logger.String("repository", ref.Repository),
			logger.String("tag", ref.Tag), logger.Bool("has_project_id", strings.TrimSpace(a.projectID) != ""),
			logger.Error(err))
		return nil, err
	}
	for _, tag := range tags {
		if tag.Tag != ref.Tag {
			continue
		}
		return &changeapp.SWRTagInfo{
			Found: true, Digest: tag.Digest, SizeBytes: tag.SizeBytes,
			CreatedAt: tag.CreatedAt, UpdatedAt: tag.UpdatedAt,
		}, nil
	}
	return &changeapp.SWRTagInfo{Found: false, Reason: "not_found"}, nil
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
		out.Pods = append(out.Pods, observedPodStatusFromKube(pod))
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
				Desired: wl.Desired, Ready: wl.Ready, Updated: wl.Updated, Unavailable: wl.Unavailable,
				FailedReason: wl.FailedReason, RestartedAt: wl.RestartedAt, CreatedAt: wl.CreatedAt,
				Conditions:      observedConditionsFromKube(wl.Conditions),
				CurrentRevision: wl.CurrentRevision, UpdateRevision: wl.UpdateRevision,
			})
		}
	}
	addWorkloads(snapshot.Deployments)
	addWorkloads(snapshot.StatefulSets)
	addWorkloads(snapshot.DaemonSets)
	return out
}

func observedConditionsFromKube(conditions []huaweiobs.K8sCondition) []changeapp.ObservedCondition {
	if len(conditions) == 0 {
		return nil
	}
	out := make([]changeapp.ObservedCondition, 0, len(conditions))
	for _, cond := range conditions {
		out = append(out, changeapp.ObservedCondition{
			Type: cond.Type, Status: cond.Status, Reason: cond.Reason, Message: cond.Message,
		})
	}
	return out
}

func observedPodStatusFromKube(pod huaweiobs.K8sPod) changeapp.ObservedPodStatus {
	out := changeapp.ObservedPodStatus{
		Namespace: pod.Namespace, Name: pod.Name, NodeName: pod.NodeName,
		Phase: pod.Phase, Ready: pod.Ready, RestartCount: pod.RestartCount,
		WorkloadKind: pod.WorkloadKind, WorkloadName: pod.WorkloadName,
	}
	for _, container := range pod.Containers {
		item := changeapp.ObservedContainerStatus{
			Name: container.Name, Ready: container.Ready, RestartCount: container.RestartCount,
			WaitingReason: container.WaitingReason, WaitingMessage: container.WaitingMessage,
			Terminated:     observedTerminationFromKube(container.Terminated),
			LastTerminated: observedTerminationFromKube(container.LastTerminated),
		}
		out.Containers = append(out.Containers, item)
	}
	return out
}

func observedTerminationFromKube(in *huaweiobs.K8sTerminatedState) *changeapp.ObservedTermination {
	if in == nil {
		return nil
	}
	var finishedAt *time.Time
	if !in.FinishedAt.IsZero() {
		t := in.FinishedAt.UTC()
		finishedAt = &t
	}
	return &changeapp.ObservedTermination{
		ExitCode: in.ExitCode, Reason: in.Reason, Message: in.Message, FinishedAt: finishedAt,
	}
}
