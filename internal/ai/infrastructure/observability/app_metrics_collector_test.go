package observability

import (
	"context"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeAppMetricsAccountLister struct {
	accounts []obsdomain.AccountSnapshot
	err      error
}

func (f *fakeAppMetricsAccountLister) ListMetricsAccounts(_ context.Context) ([]obsdomain.AccountSnapshot, error) {
	return f.accounts, f.err
}

type fakeAppMetricsSearcher struct {
	series  []obsdomain.MetricSeries
	err     error
	queries []obsdomain.MetricQuery
}

func (f *fakeAppMetricsSearcher) QueryMetrics(_ context.Context, _ obsapp.Actor, q obsdomain.MetricQuery) (*obsapp.MetricQueryResult, error) {
	f.queries = append(f.queries, q)
	if f.err != nil {
		return nil, f.err
	}
	return &obsapp.MetricQueryResult{Series: f.series}, nil
}

func appMetricsTestScope() aiapp.ApplicationLogWorkloadScope {
	return aiapp.ApplicationLogWorkloadScope{
		Namespace: "payment", WorkloadKind: "Deployment", WorkloadName: "payment-service",
	}
}

func TestApplicationMetricsCollectorSelectsSignozBackend(t *testing.T) {
	lister := &fakeAppMetricsAccountLister{accounts: []obsdomain.AccountSnapshot{
		{AccountID: "acc-huawei", Provider: "huawei_cloud", OwnerTeam: "sre"},
		{AccountID: "acc-signoz", Provider: "signoz", OwnerTeam: "sre"},
	}}
	searcher := &fakeAppMetricsSearcher{series: []obsdomain.MetricSeries{
		{Metric: "hikaricp_connections_active", Labels: map[string]string{"k8s.pod.name": "payment-1"},
			Points: []obsdomain.MetricPoint{{TS: 100, Value: 5}, {TS: 160, Value: 28}, {TS: 220, Value: 12}}},
	}}
	collector := NewApplicationMetricsCollector(lister, searcher, &fakeAccountAccess{}, time.Second)
	result, err := collector.CollectApplicationMetrics(context.Background(), "u-1", aiapp.ApplicationMetricsCollectQuery{
		Metric: "hikaricp_connections_active", WorkloadScope: appMetricsTestScope(), From: 1000, To: 4600,
	})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Series) != 1 {
		t.Fatalf("unexpected result: %+v", result)
	}
	// 云厂商后端不被查询——CES namespace 语义不含应用指标。
	if len(searcher.queries) != 1 || searcher.queries[0].AccountID != "acc-signoz" {
		t.Fatalf("must query signoz backend only: %+v", searcher.queries)
	}
	// k8s 资源属性作为 dimensions 过滤。
	q := searcher.queries[0]
	if q.Dimensions["k8s.namespace.name"] != "payment" || q.Dimensions["k8s.deployment.name"] != "payment-service" {
		t.Fatalf("workload attributes not pushed as filters: %+v", q.Dimensions)
	}
	stat := result.Series[0]
	if stat.Peak != 28 || stat.PeakAt != 160 || stat.First != 5 || stat.Last != 12 || stat.PointCount != 3 {
		t.Fatalf("series stats malformed: %+v", stat)
	}
}

func TestApplicationMetricsCollectorHonestEmptySeries(t *testing.T) {
	lister := &fakeAppMetricsAccountLister{accounts: []obsdomain.AccountSnapshot{
		{AccountID: "acc-signoz", Provider: "signoz"},
	}}
	searcher := &fakeAppMetricsSearcher{series: nil}
	collector := NewApplicationMetricsCollector(lister, searcher, &fakeAccountAccess{}, time.Second)
	result, err := collector.CollectApplicationMetrics(context.Background(), "u-1", aiapp.ApplicationMetricsCollectQuery{
		Metric: "jvm_threads_live_threads", WorkloadScope: appMetricsTestScope(), From: 1000, To: 4600,
	})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	// 查询成功但无序列：ok + limitation 如实呈现，不伪装成"连接池无压力"。
	if result.Status != aiapp.EvidenceStatusOK || len(result.Series) != 0 {
		t.Fatalf("empty result must be honest ok-empty: %+v", result)
	}
	foundLimitation := false
	for _, limitation := range result.Limitations {
		if limitation == limitationAppMetricsNoSeries {
			foundLimitation = true
		}
	}
	if !foundLimitation {
		t.Fatalf("no_series limitation missing: %+v", result.Limitations)
	}
}

func TestApplicationMetricsCollectorDegradesUnsupported(t *testing.T) {
	// 只有云厂商账号：unsupported 而非错误。
	lister := &fakeAppMetricsAccountLister{accounts: []obsdomain.AccountSnapshot{
		{AccountID: "acc-huawei", Provider: "huawei_cloud"},
	}}
	collector := NewApplicationMetricsCollector(lister, &fakeAppMetricsSearcher{}, &fakeAccountAccess{}, time.Second)
	result, _ := collector.CollectApplicationMetrics(context.Background(), "u-1", aiapp.ApplicationMetricsCollectQuery{
		Metric: "jvm_threads_live_threads", WorkloadScope: appMetricsTestScope(), From: 1000, To: 4600,
	})
	if result.Status != aiapp.EvidenceStatusUnsupported {
		t.Fatalf("cloud-only backends must be unsupported: %+v", result)
	}
	// 查询失败：error + collection_errors。
	searcher := &fakeAppMetricsSearcher{err: apperr.New(apperr.CodeUnavailable, "signoz unreachable")}
	lister = &fakeAppMetricsAccountLister{accounts: []obsdomain.AccountSnapshot{
		{AccountID: "acc-signoz", Provider: "signoz"},
	}}
	collector = NewApplicationMetricsCollector(lister, searcher, &fakeAccountAccess{}, time.Second)
	result, _ = collector.CollectApplicationMetrics(context.Background(), "u-1", aiapp.ApplicationMetricsCollectQuery{
		Metric: "jvm_threads_live_threads", WorkloadScope: appMetricsTestScope(), From: 1000, To: 4600,
	})
	if result.Status != aiapp.EvidenceStatusError || len(result.CollectionErrors) == 0 {
		t.Fatalf("query failure must surface: %+v", result)
	}
	// 无 k8s 资源属性的工作负载范围：skipped 不下发查询。
	result, _ = collector.CollectApplicationMetrics(context.Background(), "u-1", aiapp.ApplicationMetricsCollectQuery{
		Metric: "jvm_threads_live_threads", WorkloadScope: aiapp.ApplicationLogWorkloadScope{}, From: 1000, To: 4600,
	})
	if result.Status != aiapp.EvidenceStatusSkipped {
		t.Fatalf("empty scope must skip: %+v", result)
	}
}

// workload scope 属性键与应用日志同一约定（k8s namespace + workload kind key）。
func TestAppMetricsWorkloadScopeAttributeKeys(t *testing.T) {
	scope := evidence.ApplicationLogWorkloadScope{Namespace: "ns", WorkloadKind: "StatefulSet", WorkloadName: "db-proxy"}
	attrs := scope.ResourceAttributes()
	if attrs["k8s.namespace.name"] != "ns" || attrs["k8s.statefulset.name"] != "db-proxy" {
		t.Fatalf("statefulset scope attrs: %+v", attrs)
	}
}
