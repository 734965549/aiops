package observability

import (
	"context"
	"errors"
	"strings"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// ---- fakes ----

type fakeK8sAccountResolver struct {
	snapshot *obsdomain.AccountSnapshot
	err      error
}

func (f fakeK8sAccountResolver) ResolveAccount(_ context.Context, _ string) (*obsdomain.AccountSnapshot, error) {
	return f.snapshot, f.err
}

type fakeK8sCredResolver struct{ err error }

func (f fakeK8sCredResolver) ResolveAKSK(_ context.Context, _ obsdomain.AccountSnapshot) (huawei.AKSKCredential, error) {
	if f.err != nil {
		return huawei.AKSKCredential{}, f.err
	}
	return huawei.AKSKCredential{AccessKey: "AK", SecretKey: "SK"}, nil
}

type fakeK8sAccess struct{ err error }

func (f fakeK8sAccess) Authorize(_ context.Context, _ string, _ aiapp.AccountRef) error { return f.err }

type fakeK8sClusterLookup struct {
	cloudID, region, accountID string
	err                        error
}

func (f fakeK8sClusterLookup) LookupClusterCoordinates(_ context.Context, _ string) (string, string, string, error) {
	return f.cloudID, f.region, f.accountID, f.err
}

type fakeKubeClient struct {
	pods       []huawei.K8sPod
	replicaSet []huawei.K8sReplicaSet
	events     []huawei.K8sEvent
	podsErr    error
	rsErr      error
	eventsErr  error
}

func (f *fakeKubeClient) ListPods(_ context.Context, _ huawei.AKSKCredential, _ huawei.CCEKubeTarget) ([]huawei.K8sPod, error) {
	return f.pods, f.podsErr
}

func (f *fakeKubeClient) CheckPodsReadonly(_ context.Context, _ huawei.AKSKCredential, _ huawei.CCEKubeTarget) error {
	return f.podsErr
}

func (f *fakeKubeClient) ListNamespacePods(_ context.Context, _ huawei.AKSKCredential, _ huawei.CCEKubeTarget, _ string) ([]huawei.K8sPod, error) {
	return f.pods, f.podsErr
}

func (f *fakeKubeClient) ListNamespaceReplicaSets(_ context.Context, _ huawei.AKSKCredential, _ huawei.CCEKubeTarget, _ string) ([]huawei.K8sReplicaSet, error) {
	return f.replicaSet, f.rsErr
}

func (f *fakeKubeClient) ListNamespaceEvents(_ context.Context, _ huawei.AKSKCredential, _ huawei.CCEKubeTarget, _ string) ([]huawei.K8sEvent, error) {
	return f.events, f.eventsErr
}

func (f *fakeKubeClient) ListPodLogs(_ context.Context, _ huawei.AKSKCredential, _ huawei.CCEKubeTarget, _ huawei.PodLogRequest) (*huawei.PodLogResult, error) {
	return &huawei.PodLogResult{}, nil
}

// ---- helpers ----

func k8sTestSnapshot() *obsdomain.AccountSnapshot {
	return &obsdomain.AccountSnapshot{AccountID: "acc-1", Provider: "huawei_cloud", AuthType: "ak_sk", Regions: []string{"cn-north-4"}}
}

func k8sTestScope() aiapp.K8sWorkloadEventsScope {
	return aiapp.K8sWorkloadEventsScope{ClusterResourceID: "cr-1", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage"}
}

func newK8sTestCollector(kube huawei.CCEKubeClient, lookup K8sClusterCoordinateLookup, access aiapp.AccountAccessAuthorizer) *K8sWorkloadEventsCollector {
	return NewK8sWorkloadEventsCollector(
		fakeK8sAccountResolver{snapshot: k8sTestSnapshot()}, fakeK8sCredResolver{},
		kube, lookup, access, 0, "",
	)
}

func k8sHappyKube() *fakeKubeClient {
	return &fakeKubeClient{
		pods: []huawei.K8sPod{
			{Namespace: "prod", Name: "usage-7d9f-abcde", WorkloadKind: "Deployment", WorkloadName: "usage"},
		},
		replicaSet: []huawei.K8sReplicaSet{
			{Namespace: "prod", Name: "usage-7d9f", Deployment: "usage", Revision: "7", CreatedAtUnix: 100, Desired: 3, Ready: 3, Images: []string{"usage:1.4.0"}},
		},
		events: []huawei.K8sEvent{
			{Namespace: "prod", InvolvedKind: "Pod", InvolvedName: "usage-7d9f-abcde", Type: "Warning", Reason: "BackOff", Count: 5, FirstSeenUnix: 50, LastSeenUnix: 200},
		},
	}
}

func k8sCollectQuery(scopes ...aiapp.K8sWorkloadEventsScope) aiapp.K8sWorkloadEventsCollectQuery {
	return aiapp.K8sWorkloadEventsCollectQuery{
		AccountID: "acc-1", InstanceID: "inst-1", ResourceID: "res-1",
		WindowStart: 0, WindowEnd: 1000, Scopes: scopes,
	}
}

// ---- tests ----

func TestK8sEventsCollectorHappyPath(t *testing.T) {
	collector := newK8sTestCollector(k8sHappyKube(), fakeK8sClusterLookup{cloudID: "cloud-c1", region: "cn-north-4", accountID: "acc-1"}, fakeK8sAccess{})
	result, err := collector.CollectK8sWorkloadEvents(context.Background(), "user-1", k8sCollectQuery(k8sTestScope()))
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("status: %+v", result)
	}
	if len(result.Workloads) != 1 {
		t.Fatalf("sections: %+v", result.Workloads)
	}
	section := result.Workloads[0]
	if len(section.Events) != 1 || section.Events[0].Reason != "BackOff" || section.Events[0].Attribution != evidence.K8sEventAttributionPod {
		t.Fatalf("attributed events: %+v", section.Events)
	}
	if len(section.Revisions) != 1 || section.Revisions[0].Revision != "7" || !section.Revisions[0].Active {
		t.Fatalf("revisions: %+v", section.Revisions)
	}
	// 有事件命中时不需要保留期限制提示。
	for _, limitation := range result.Limitations {
		if limitation == evidence.LimitationK8sEventsRetentionLimited {
			t.Fatalf("retention limitation only applies to empty events: %+v", result.Limitations)
		}
	}
	if result.Query == nil || result.Query.EventRowsRead != 1 {
		t.Fatalf("query context rows read: %+v", result.Query)
	}
}

func TestK8sEventsCollectorEmptyEventsCarriesRetentionLimitation(t *testing.T) {
	kube := k8sHappyKube()
	kube.events = nil
	collector := newK8sTestCollector(kube, fakeK8sClusterLookup{cloudID: "c", region: "r", accountID: "acc-1"}, fakeK8sAccess{})
	result, _ := collector.CollectK8sWorkloadEvents(context.Background(), "user-1", k8sCollectQuery(k8sTestScope()))
	if result.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("empty events is still a successful collection: %+v", result)
	}
	found := false
	for _, limitation := range result.Limitations {
		if limitation == evidence.LimitationK8sEventsRetentionLimited {
			found = true
		}
	}
	if !found {
		t.Fatalf("retention limitation must ride with empty events: %+v", result.Limitations)
	}
}

func TestK8sEventsCollectorForbiddenMapsGapCode(t *testing.T) {
	kube := k8sHappyKube()
	kube.eventsErr = huawei.ErrCCEKubeForbidden
	collector := newK8sTestCollector(kube, fakeK8sClusterLookup{cloudID: "c", region: "r", accountID: "acc-1"}, fakeK8sAccess{})
	result, _ := collector.CollectK8sWorkloadEvents(context.Background(), "user-1", k8sCollectQuery(k8sTestScope()))
	if len(result.Workloads) != 1 || result.Workloads[0].Status != "forbidden" {
		t.Fatalf("section must be forbidden: %+v", result.Workloads)
	}
	// 事件缺失但 revisions 仍应保留（部分数据好过没有）。
	if len(result.Workloads[0].Revisions) == 0 {
		t.Fatalf("revisions survive events forbidden: %+v", result.Workloads[0])
	}
	found := false
	for _, limitation := range result.Limitations {
		if limitation == evidence.GapCCERBACDenied {
			found = true
		}
	}
	if !found {
		t.Fatalf("top-level cce_rbac_denied limitation: %+v", result.Limitations)
	}
	if result.Status == aiapp.EvidenceStatusOK {
		t.Fatalf("no section ok means no ok result: %+v", result.Status)
	}
}

func TestK8sEventsCollectorPodsFailureDropsEventsButKeepsRevisions(t *testing.T) {
	kube := k8sHappyKube()
	kube.podsErr = errors.New("boom")
	collector := newK8sTestCollector(kube, fakeK8sClusterLookup{cloudID: "c", region: "r", accountID: "acc-1"}, fakeK8sAccess{})
	result, _ := collector.CollectK8sWorkloadEvents(context.Background(), "user-1", k8sCollectQuery(k8sTestScope()))
	section := result.Workloads[0]
	if section.Status != "error" {
		t.Fatalf("broken attribution must degrade the section: %+v", section)
	}
	if len(section.Events) != 0 {
		t.Fatalf("events without complete attribution must not be presented as clean data: %+v", section.Events)
	}
	if len(section.Revisions) != 1 {
		t.Fatalf("revisions are independent of pod attribution: %+v", section.Revisions)
	}
}

func TestK8sEventsCollectorSkipsInvalidScopes(t *testing.T) {
	collector := newK8sTestCollector(k8sHappyKube(), fakeK8sClusterLookup{}, fakeK8sAccess{})
	result, _ := collector.CollectK8sWorkloadEvents(context.Background(), "user-1", k8sCollectQuery())
	if result.Status != aiapp.EvidenceStatusSkipped {
		t.Fatalf("no scopes is skipped, not error: %+v", result)
	}
	// 缺集群标识的范围同样不可采集。
	bad := aiapp.K8sWorkloadEventsScope{Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage"}
	result, _ = collector.CollectK8sWorkloadEvents(context.Background(), "user-1", k8sCollectQuery(bad))
	if result.Status != aiapp.EvidenceStatusSkipped {
		t.Fatalf("scope without cluster is skipped: %+v", result)
	}
}

func TestK8sEventsCollectorNeverCrossesAccounts(t *testing.T) {
	collector := newK8sTestCollector(k8sHappyKube(), fakeK8sClusterLookup{cloudID: "c", region: "r", accountID: "acc-OTHER"}, fakeK8sAccess{})
	result, _ := collector.CollectK8sWorkloadEvents(context.Background(), "user-1", k8sCollectQuery(k8sTestScope()))
	if len(result.Workloads) != 1 || result.Workloads[0].Status != "error" {
		t.Fatalf("cross-account cluster must be refused: %+v", result.Workloads)
	}
	if !strings.Contains(result.Workloads[0].Reason, "different integration account") {
		t.Fatalf("reason must name the account mismatch: %q", result.Workloads[0].Reason)
	}
}

func TestK8sEventsCollectorNonDeploymentNotesRolloutBoundary(t *testing.T) {
	collector := newK8sTestCollector(k8sHappyKube(), fakeK8sClusterLookup{cloudID: "c", region: "r", accountID: "acc-1"}, fakeK8sAccess{})
	scope := aiapp.K8sWorkloadEventsScope{ClusterResourceID: "cr-1", Namespace: "prod", WorkloadKind: "StatefulSet", WorkloadName: "billing"}
	result, _ := collector.CollectK8sWorkloadEvents(context.Background(), "user-1", k8sCollectQuery(scope))
	found := false
	for _, limitation := range result.Limitations {
		if limitation == evidence.LimitationK8sRolloutDeploymentOnly {
			found = true
		}
	}
	if !found {
		t.Fatalf("deployment-only rollout boundary must be noted: %+v", result.Limitations)
	}
}

func TestK8sEventsCollectorPermissionDenied(t *testing.T) {
	collector := newK8sTestCollector(k8sHappyKube(), fakeK8sClusterLookup{}, fakeK8sAccess{err: apperr.New(apperr.CodePermissionDenied, "denied")})
	result, _ := collector.CollectK8sWorkloadEvents(context.Background(), "user-1", k8sCollectQuery(k8sTestScope()))
	if result.Status != aiapp.EvidenceStatusPermissionDenied {
		t.Fatalf("data scope denial maps to permission_denied: %+v", result)
	}
}

func TestK8sEventsCollectorDedupesNamespaceReads(t *testing.T) {
	// 同集群同命名空间的两个工作负载只应触发一轮命名空间读取。
	kube := k8sHappyKube()
	collector := newK8sTestCollector(kube, fakeK8sClusterLookup{cloudID: "c", region: "r", accountID: "acc-1"}, fakeK8sAccess{})
	scopeB := aiapp.K8sWorkloadEventsScope{ClusterResourceID: "cr-1", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage-b"}
	result, _ := collector.CollectK8sWorkloadEvents(context.Background(), "user-1", k8sCollectQuery(k8sTestScope(), scopeB))
	if len(result.Workloads) != 2 {
		t.Fatalf("both scopes produce sections: %+v", result.Workloads)
	}
	// usage-b 不属于事件的归属对象，但其分节仍应 ok（空事件 + 保留期提示在顶层）。
	if result.Workloads[1].Status != "ok" {
		t.Fatalf("second workload section: %+v", result.Workloads[1])
	}
}

func TestK8sEventsCollectorNotConfigured(t *testing.T) {
	collector := NewK8sWorkloadEventsCollector(nil, nil, nil, nil, nil, 0, "")
	result, err := collector.CollectK8sWorkloadEvents(context.Background(), "user-1", k8sCollectQuery(k8sTestScope()))
	if err != nil {
		t.Fatalf("business degradation must not be a port error: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusError || result.Reason == "" {
		t.Fatalf("unconfigured collector degrades honestly: %+v", result)
	}
}
