package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// traceFixture 在候选 fixture 基础上给 RDS 资源配私网 IP（W9c 一等字段），
// trace 观测的目标解析完全依赖该字段精确命中。
func traceFixture() (*DependencyCandidateService, *fakeDependencyCandidateRepo, *fakeRelationRepo) {
	svc, candidates, relations := dependencyCandidateFixture()
	resources := svc.resources.(*fakeResRepo)
	for i := range resources.rows {
		if resources.rows[i].ID == "res-rds" {
			resources.rows[i].PrivateIP = "192.168.1.10"
		}
	}
	// 测试绝不走真实 DNS：注入确定性解析表（P1-7 RDS 域名解析通道）。
	svc.SetTraceHostResolver(func(_ context.Context, host string) ([]string, error) {
		switch host {
		case "pg.internal.example.com":
			return []string{"192.168.1.10"}, nil
		case "pg-dual.internal.example.com":
			return []string{"192.168.1.10", "192.168.1.10"}, nil
		case "pg-split.example.com":
			return []string{"192.168.1.10", "192.168.99.99"}, nil
		default:
			return nil, nil
		}
	})
	return svc, candidates, relations
}

func traceObservationInput() ObservedTraceDependencyInput {
	return ObservedTraceDependencyInput{
		AccountID: "acc-1", ServiceName: "svc-payment", DBSystem: "postgresql",
		ServerAddress: "192.168.1.10", ServerPort: "5432",
		EvidenceID: "ev-trace-1", ObservedAt: 1700000000,
	}
}

func TestRecordObservedTraceDependencyCreatesT3Candidate(t *testing.T) {
	svc, candidates, _ := traceFixture()
	created, err := svc.RecordObservedTraceDependency(context.Background(), traceObservationInput())
	if err != nil || !created {
		t.Fatalf("first observation must create candidate: created=%v err=%v", created, err)
	}
	if len(candidates.rows) != 1 {
		t.Fatalf("expect one candidate: %+v", candidates.rows)
	}
	row := candidates.rows[0]
	if row.SourceResourceID != "res-service" || row.TargetResourceID != "res-rds" {
		t.Fatalf("candidate pair wrong: %+v", row)
	}
	if len(row.SourceTypes) != 1 || row.SourceTypes[0] != domain.DependencySourceTraceServerAddress {
		t.Fatalf("source type must be trace_server_address: %+v", row.SourceTypes)
	}
	if !domain.IsDependencySourceT3(row.SourceTypes[0]) {
		t.Fatal("trace_server_address must classify as T3")
	}
	if row.Confidence != domain.DependencyConfidenceHigh || row.Status != domain.DependencyCandidateStatusProposed {
		t.Fatalf("T3 observation yields high-confidence proposed: %+v", row)
	}
	if len(row.EvidenceRefs) != 1 || row.EvidenceRefs[0].EvidenceID != "ev-trace-1" || row.EvidenceRefs[0].EvidenceType != "traces" {
		t.Fatalf("evidence ref wrong: %+v", row.EvidenceRefs)
	}
}

func TestRecordObservedTraceDependencyHostnameDNSResolved(t *testing.T) {
	// P1-7 RDS 域名解析：hostname 经扫描时 DNS 解析为 IP 后命中 CMDB 私网 IP，
	// 与 IP 字面量走同一精确匹配通道、产生同一 T3 候选。
	svc, candidates, _ := traceFixture()
	input := traceObservationInput()
	input.ServerAddress = "pg.internal.example.com"
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || !created || len(candidates.rows) != 1 {
		t.Fatalf("dns-resolved hostname must create candidate: created=%v err=%v", created, err)
	}
	if candidates.rows[0].TargetResourceID != "res-rds" {
		t.Fatalf("target must be the cmdb rds resource: %+v", candidates.rows[0])
	}
}

func TestRecordObservedTraceDependencyHostnameUnresolvableSkipped(t *testing.T) {
	// DNS 无结果/未命中 CMDB 的 hostname 保守跳过（不按猜测放大）。
	svc, candidates, _ := traceFixture()
	input := traceObservationInput()
	input.ServerAddress = "nowhere.example.com"
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("unresolvable hostname must skip: created=%v err=%v", created, err)
	}
}

func TestRecordObservedTraceDependencyHostnameSplitResolutionSkipped(t *testing.T) {
	// 多 IP 解析命中不同目标（或未全命中同一资源）保守跳过。
	svc, candidates, _ := traceFixture()
	input := traceObservationInput()
	input.ServerAddress = "pg-split.example.com"
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("split dns resolution must skip: created=%v err=%v", created, err)
	}
	// 同 IP 重复（主备同解析）仍收敛为同一目标。
	input.ServerAddress = "pg-dual.internal.example.com"
	created, err = svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || !created {
		t.Fatalf("duplicate-ip resolution converges: created=%v err=%v", created, err)
	}
}

func TestRecordObservedTraceDependencyUnknownServiceSkipped(t *testing.T) {
	svc, candidates, _ := traceFixture()
	input := traceObservationInput()
	input.ServiceName = "svc-unknown"
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("unverified service name must not resolve: created=%v err=%v", created, err)
	}
}

func TestRecordObservedTraceDependencyIPMismatchSkipped(t *testing.T) {
	svc, candidates, _ := traceFixture()
	input := traceObservationInput()
	input.ServerAddress = "10.0.0.99" // 无 CMDB 私网 IP 命中
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("unmatched IP must skip: created=%v err=%v", created, err)
	}
}

func TestRecordObservedTraceDependencyAmbiguousIPSkipped(t *testing.T) {
	svc, candidates, _ := traceFixture()
	resources := svc.resources.(*fakeResRepo)
	// 同 IP 第二资源——唯一性破坏必须跳过（不猜测）。
	resources.rows = append(resources.rows, domain.Resource{
		ID: "res-rds-shadow", ApplicationID: "cloud-1", Name: "shadow-pg", ResourceType: "rds", CloudResourceType: "rds",
		IntegrationAccountID: "acc-1", Region: "cn-test", Source: domain.ResourceSourceCloudSync,
		SyncStatus: domain.SyncStatusActive, PrivateIP: "192.168.1.10",
	})
	created, err := svc.RecordObservedTraceDependency(context.Background(), traceObservationInput())
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("ambiguous IP must skip: created=%v err=%v rows=%+v", created, err, candidates.rows)
	}
}

func TestRecordObservedTraceDependencyIdempotentMerge(t *testing.T) {
	svc, candidates, _ := traceFixture()
	input := traceObservationInput()
	if _, err := svc.RecordObservedTraceDependency(context.Background(), input); err != nil {
		t.Fatalf("first observation: %v", err)
	}
	input.EvidenceID = "ev-trace-2"
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil {
		t.Fatalf("second observation: %v", err)
	}
	if created || len(candidates.rows) != 1 {
		t.Fatalf("second observation must merge: %+v", candidates.rows)
	}
	if len(candidates.rows[0].EvidenceRefs) != 2 {
		t.Fatalf("evidence refs merge: %+v", candidates.rows[0].EvidenceRefs)
	}
}

func TestRecordObservedTraceDependencyStaleTargetSkipped(t *testing.T) {
	svc, candidates, _ := traceFixture()
	resources := svc.resources.(*fakeResRepo)
	for i := range resources.rows {
		if resources.rows[i].ID == "res-rds" {
			resources.rows[i].SyncStatus = domain.SyncStatusStale
		}
	}
	created, err := svc.RecordObservedTraceDependency(context.Background(), traceObservationInput())
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("stale target must skip: created=%v err=%v", created, err)
	}
}


// P1-7 源端 k8sattributes 锚定测试：机器观测绑定优先于别名解析。

type fakeTraceBindingRepo struct {
	rows []domain.ServiceWorkloadBinding
}

func (f *fakeTraceBindingRepo) RecordObservations(_ context.Context, _ []domain.ObservedServiceWorkload, _ time.Time) (int, error) {
	return 0, nil
}

func (f *fakeTraceBindingRepo) ListByWorkload(_ context.Context, _, _, _ string, _ time.Time) ([]domain.ServiceWorkloadBinding, error) {
	return nil, nil
}

func (f *fakeTraceBindingRepo) ListByServiceName(_ context.Context, serviceName string, since time.Time) ([]domain.ServiceWorkloadBinding, error) {
	out := []domain.ServiceWorkloadBinding{}
	for _, row := range f.rows {
		if row.ServiceName == serviceName && !row.LastSeenAt.Before(since) {
			out = append(out, row)
		}
	}
	return out, nil
}

func (f *fakeTraceBindingRepo) PurgeBefore(_ context.Context, _ time.Time) (int64, error) { return 0, nil }

func TestTraceSourceAnchoredByK8sAttributesBinding(t *testing.T) {
	svc, candidates, _ := traceFixture()
	resources := svc.resources.(*fakeResRepo)
	// 工作负载级 CMDB 资源（namespace 携带）——别名路径不可达（service name 不在别名表），
	// 只有绑定锚定能解析到它。
	resources.rows = append(resources.rows, domain.Resource{
		ID: "res-workload", ApplicationID: "app-pay", Name: "payment-worker", ResourceType: "service",
		Namespace: "payment", SyncStatus: domain.SyncStatusActive,
	})
	svc.SetServiceWorkloadBindings(&fakeTraceBindingRepo{rows: []domain.ServiceWorkloadBinding{
		{ServiceName: "svc-payment-worker", Namespace: "payment", WorkloadKind: "Deployment", WorkloadName: "payment-worker", LastSeenAt: time.Now()},
	}})
	input := traceObservationInput()
	input.ServiceName = "svc-payment-worker" // 无别名登记
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || !created || len(candidates.rows) != 1 {
		t.Fatalf("binding-anchored source must create candidate: created=%v err=%v", created, err)
	}
	if candidates.rows[0].SourceResourceID != "res-workload" {
		t.Fatalf("source must be the workload resource: %+v", candidates.rows[0])
	}
}

func TestTraceSourceBindingAmbiguousFallsBackToAlias(t *testing.T) {
	svc, candidates, _ := traceFixture()
	// 绑定指向不存在/不唯一的工作负载资源 → 退回别名路径（svc-payment 有别名）。
	svc.SetServiceWorkloadBindings(&fakeTraceBindingRepo{rows: []domain.ServiceWorkloadBinding{
		{ServiceName: "svc-payment", Namespace: "payment", WorkloadKind: "Deployment", WorkloadName: "no-such-workload", LastSeenAt: time.Now()},
	}})
	input := traceObservationInput()
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || !created {
		t.Fatalf("binding miss must fall back to alias resolution: created=%v err=%v", created, err)
	}
	if candidates.rows[0].SourceResourceID != "res-service" {
		t.Fatalf("alias fallback resolves the service resource: %+v", candidates.rows[0])
	}
}

func TestTraceSourceStaleBindingNotAnchored(t *testing.T) {
	svc, _, _ := traceFixture()
	resources := svc.resources.(*fakeResRepo)
	resources.rows = append(resources.rows, domain.Resource{
		ID: "res-workload", ApplicationID: "app-pay", Name: "payment-worker", ResourceType: "service",
		Namespace: "payment", SyncStatus: domain.SyncStatusActive,
	})
	// 绑定 last_seen 超过活跃窗口 → 不参与锚定；无别名 → 无候选。
	svc.SetServiceWorkloadBindings(&fakeTraceBindingRepo{rows: []domain.ServiceWorkloadBinding{
		{ServiceName: "svc-payment-worker", Namespace: "payment", WorkloadKind: "Deployment", WorkloadName: "payment-worker", LastSeenAt: time.Now().Add(-30 * 24 * time.Hour)},
	}})
	input := traceObservationInput()
	input.ServiceName = "svc-payment-worker"
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || created {
		t.Fatalf("stale binding must not anchor: created=%v err=%v", created, err)
	}
}
