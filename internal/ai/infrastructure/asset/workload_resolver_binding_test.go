package asset

import (
	"context"
	"strings"
	"testing"
	"time"

	aiapplication "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

type fakeBindingLister struct {
	bindings []assetdomain.ServiceWorkloadBinding
	err      error
	calls    int
	since    time.Time
}

func (f *fakeBindingLister) ListByWorkload(_ context.Context, _, _, _ string, since time.Time) ([]assetdomain.ServiceWorkloadBinding, error) {
	f.calls++
	f.since = since
	return f.bindings, f.err
}

func bindingPodFinder() *fakeVersionFinder {
	at := time.Date(2026, 12, 9, 15, 46, 0, 0, time.UTC)
	return &fakeVersionFinder{hasLatest: true, latest: at, byIP: map[string][]assetdomain.PodIPVersion{
		"10.51.12.7": {{ClusterResourceID: "res-cce-a", Namespace: "prod", PodName: "usage-7d9f-abcde", NodeName: "node-1", WorkloadKind: "Deployment", WorkloadName: "usage"}},
	}}
}

func bindingResolver(bindings *fakeBindingLister) *WorkloadResolverAdapter {
	resolver := NewWorkloadResolverAdapter(&fakeClusterNetworks{clusters: resolverClusters()}, &fakeIPMatcher{}, bindingPodFinder())
	if bindings != nil {
		resolver.SetBindingLookup(bindings)
	}
	return resolver
}

func resolveBindingClient(t *testing.T, resolver *WorkloadResolverAdapter, appName string) aiapplication.WorkloadResolution {
	t.Helper()
	at := time.Date(2026, 12, 9, 15, 46, 0, 0, time.UTC)
	result, err := resolver.ResolveWorkloads(context.Background(), "u1", resolveQuery(
		aiapplication.WorkloadResolveClient{PID: 1636385, IP: "10.51.12.7", ClientNetwork: "10.51.12.0/24", AtUnix: at.Unix(), AppName: appName},
	))
	if err != nil || result.Status != evidence.EvidenceStatusOK {
		t.Fatalf("resolve: %+v err=%v", result, err)
	}
	got := findResolution(t, result, 1636385)
	if got.Granularity != evidence.WorkloadGranularityWorkload {
		t.Fatalf("precondition: workload-level resolution required: %+v", got)
	}
	return got
}

func TestServiceBindingConsistentWhenSelfReportMatches(t *testing.T) {
	lister := &fakeBindingLister{bindings: []assetdomain.ServiceWorkloadBinding{
		{ServiceName: "jgcloud-usage", ClusterName: "prod-a", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", LastSeenAt: time.Now()},
	}}
	got := resolveBindingClient(t, bindingResolver(lister), "jgcloud-usage")
	if got.ServiceBindingComparison != evidence.ServiceBindingConsistent {
		t.Fatalf("comparison: %+v", got)
	}
	if got.SelfReportedName != "jgcloud-usage" || len(got.BoundServices) != 1 || got.BoundServices[0] != "jgcloud-usage" {
		t.Fatalf("fields: %+v", got)
	}
	if containsString(got.Limitations, evidence.LimitationNoServiceBinding) {
		t.Fatalf("must not carry no-binding limitation: %+v", got.Limitations)
	}
	if lister.calls != 1 || time.Since(lister.since) < 6*24*time.Hour {
		t.Fatalf("lookup must use a bounded recency window: calls=%d since=%v", lister.calls, lister.since)
	}
}

func TestServiceBindingInconsistentIsAFinding(t *testing.T) {
	lister := &fakeBindingLister{bindings: []assetdomain.ServiceWorkloadBinding{
		{ServiceName: "other-service", ClusterName: "prod-a", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", LastSeenAt: time.Now()},
	}}
	got := resolveBindingClient(t, bindingResolver(lister), "jgcloud-usage")
	if got.ServiceBindingComparison != evidence.ServiceBindingInconsistent {
		t.Fatalf("comparison: %+v", got)
	}
	if len(got.BoundServices) != 1 || got.BoundServices[0] != "other-service" {
		t.Fatalf("bound services must still be listed: %+v", got)
	}
}

func TestServiceBindingUnverifiedWithoutBindings(t *testing.T) {
	for name, lister := range map[string]*fakeBindingLister{
		"empty bindings":   {bindings: nil},
		"lookup not wired": nil,
	} {
		t.Run(name, func(t *testing.T) {
			resolver := bindingResolver(lister)
			got := resolveBindingClient(t, resolver, "jgcloud-usage")
			if got.ServiceBindingComparison != evidence.ServiceBindingUnverified {
				t.Fatalf("comparison: %+v", got)
			}
			if !containsString(got.Limitations, evidence.LimitationNoServiceBinding) {
				t.Fatalf("limitation missing: %+v", got.Limitations)
			}
		})
	}
}

func TestServiceBindingNoSelfReportStillListsBoundServices(t *testing.T) {
	lister := &fakeBindingLister{bindings: []assetdomain.ServiceWorkloadBinding{
		{ServiceName: "usage-api", ClusterName: "prod-a", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", LastSeenAt: time.Now()},
	}}
	got := resolveBindingClient(t, bindingResolver(lister), "")
	if got.ServiceBindingComparison != evidence.ServiceBindingNoSelfReport {
		t.Fatalf("comparison: %+v", got)
	}
	if len(got.BoundServices) != 1 {
		t.Fatalf("bound services must still be listed without a self-report: %+v", got)
	}
}

func TestServiceBindingClusterMismatchExcluded(t *testing.T) {
	lister := &fakeBindingLister{bindings: []assetdomain.ServiceWorkloadBinding{
		// 同名同命名空间但属另一个集群的工作负载：必须排除，不能拿来比对。
		{ServiceName: "jgcloud-usage", ClusterName: "prod-b", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", LastSeenAt: time.Now()},
	}}
	got := resolveBindingClient(t, bindingResolver(lister), "jgcloud-usage")
	if got.ServiceBindingComparison != evidence.ServiceBindingUnverified || len(got.BoundServices) != 0 {
		t.Fatalf("cross-cluster binding must be excluded: %+v", got)
	}
}

func TestServiceBindingClusterUnverifiedLimitation(t *testing.T) {
	lister := &fakeBindingLister{bindings: []assetdomain.ServiceWorkloadBinding{
		// k8s.cluster.name 未配置时绑定侧集群名为空：比对可用但置信度降级。
		{ServiceName: "jgcloud-usage", ClusterName: "", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", LastSeenAt: time.Now()},
	}}
	got := resolveBindingClient(t, bindingResolver(lister), "jgcloud-usage")
	if got.ServiceBindingComparison != evidence.ServiceBindingConsistent {
		t.Fatalf("comparison: %+v", got)
	}
	if !containsString(got.Limitations, evidence.LimitationServiceBindingClusterUnverified) {
		t.Fatalf("cluster-unverified limitation missing: %+v", got.Limitations)
	}
}

func TestServiceBindingNotComparedForCoarseGranularity(t *testing.T) {
	lister := &fakeBindingLister{bindings: []assetdomain.ServiceWorkloadBinding{
		{ServiceName: "jgcloud-usage", ClusterName: "prod-a", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", LastSeenAt: time.Now()},
	}}
	// 无 Pod 版本命中、容器网段内只能判为 pod 缺口 → 非工作负载级，不比对的字段必须为空。
	finder := &fakeVersionFinder{hasLatest: true, latest: time.Now(), byIP: map[string][]assetdomain.PodIPVersion{}}
	resolver := NewWorkloadResolverAdapter(&fakeClusterNetworks{clusters: resolverClusters()}, &fakeIPMatcher{}, finder)
	resolver.SetBindingLookup(lister)
	at := time.Date(2026, 12, 9, 15, 46, 0, 0, time.UTC)
	result, err := resolver.ResolveWorkloads(context.Background(), "u1", resolveQuery(
		aiapplication.WorkloadResolveClient{PID: 7, IP: "10.51.12.99", ClientNetwork: "10.51.12.0/24", AtUnix: at.Unix(), AppName: "jgcloud-usage"},
	))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	got := findResolution(t, result, 7)
	if got.Granularity == evidence.WorkloadGranularityWorkload {
		t.Fatalf("precondition: must not resolve to workload: %+v", got)
	}
	if got.ServiceBindingComparison != "" || len(got.BoundServices) != 0 || strings.Contains(strings.Join(got.Limitations, ","), "service_binding") {
		t.Fatalf("comparison must only apply at workload granularity: %+v", got)
	}
	if lister.calls != 0 {
		t.Fatalf("binding lookup must not run for non-workload resolutions: %d", lister.calls)
	}
}
