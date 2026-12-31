package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// 步骤 14.2：观测型 T3 自动确认（≥2 轮且间隔 >1h、两端唯一 → T3 ai_auto）。
func TestAutoConfirmObservedDependenciesConfirmsAfterTwoRoundsOneHourApart(t *testing.T) {
	svc, candidates, relations := traceFixture()
	base := int64(1700000000)
	for i, evidenceID := range []string{"ev-round-1", "ev-round-2"} {
		input := traceObservationInput()
		input.EvidenceID = evidenceID
		input.ObservedAt = base + int64(i)*4000 // 第二轮与第一轮间隔 >1h
		if _, err := svc.RecordObservedTraceDependency(context.Background(), input); err != nil {
			t.Fatalf("observe %s: %v", evidenceID, err)
		}
	}
	summary := svc.AutoConfirmObservedDependencies(context.Background(), Actor{UserID: "system-trace-scan"}, time.Hour)
	if summary.Confirmed != 1 || summary.RelationsCreated != 1 {
		t.Fatalf("expected one auto-confirmed relation, got %+v", summary)
	}
	if len(candidates.rows) != 1 || candidates.rows[0].Status != domain.DependencyCandidateStatusConfirmed {
		t.Fatalf("candidate must be confirmed: %+v", candidates.rows)
	}
	if len(relations.rows) != 1 {
		t.Fatalf("relation must be created: %+v", relations.rows)
	}
	rel := relations.rows[0]
	if rel.Origin != domain.RelationOriginAIAuto || rel.TrustLevel != domain.TrustT3 {
		t.Fatalf("relation origin/trust wrong: %+v", rel)
	}
	if len(rel.EvidenceRefs) != 2 || rel.EvidenceRefs[0] != "ev-round-1" || rel.EvidenceRefs[1] != "ev-round-2" {
		t.Fatalf("relation must carry evidence refs: %+v", rel.EvidenceRefs)
	}
}

func TestAutoConfirmObservedDependenciesRequiresIntervalAndTwoRounds(t *testing.T) {
	svc, candidates, relations := traceFixture()
	base := int64(1700000000)
	// 两轮间隔仅 30 分钟：不满足“间隔超过 1 小时”。
	for i, evidenceID := range []string{"ev-round-1", "ev-round-2"} {
		input := traceObservationInput()
		input.EvidenceID = evidenceID
		input.ObservedAt = base + int64(i)*1800
		if _, err := svc.RecordObservedTraceDependency(context.Background(), input); err != nil {
			t.Fatalf("observe %s: %v", evidenceID, err)
		}
	}
	if summary := svc.AutoConfirmObservedDependencies(context.Background(), Actor{UserID: "system-trace-scan"}, time.Hour); summary.Confirmed != 0 {
		t.Fatalf("30-minute interval must not auto-confirm: %+v", summary)
	}
	// 单轮：不满足“至少 2 轮”。
	svc2, candidates2, relations2 := traceFixture()
	if _, err := svc2.RecordObservedTraceDependency(context.Background(), traceObservationInput()); err != nil {
		t.Fatalf("observe single: %v", err)
	}
	if summary := svc2.AutoConfirmObservedDependencies(context.Background(), Actor{UserID: "system-trace-scan"}, time.Hour); summary.Confirmed != 0 {
		t.Fatalf("single round must not auto-confirm: %+v", summary)
	}
	if len(candidates2.rows) != 1 || candidates2.rows[0].Status != domain.DependencyCandidateStatusProposed || len(relations2.rows) != 0 {
		t.Fatalf("single round candidate remains proposed: %+v", candidates2.rows)
	}
	// 原有候选仍为 proposed。
	if candidates.rows[0].Status != domain.DependencyCandidateStatusProposed || len(relations.rows) != 0 {
		t.Fatalf("short-interval candidate remains proposed: %+v", candidates.rows)
	}
}

func TestAutoConfirmObservedDependenciesNeverRevivesRejected(t *testing.T) {
	svc, candidates, relations := traceFixture()
	base := int64(1700000000)
	for i, evidenceID := range []string{"ev-round-1", "ev-round-2"} {
		input := traceObservationInput()
		input.EvidenceID = evidenceID
		input.ObservedAt = base + int64(i)*4000
		if _, err := svc.RecordObservedTraceDependency(context.Background(), input); err != nil {
			t.Fatalf("observe %s: %v", evidenceID, err)
		}
	}
	if _, err := svc.RejectCandidate(context.Background(), candidates.rows[0].ID, Actor{UserID: "u-1"}, "人工拒绝"); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if summary := svc.AutoConfirmObservedDependencies(context.Background(), Actor{UserID: "system-trace-scan"}, time.Hour); summary.Confirmed != 0 {
		t.Fatalf("rejected candidate must never auto-confirm: %+v", summary)
	}
	if candidates.rows[0].Status != domain.DependencyCandidateStatusRejected || len(relations.rows) != 0 {
		t.Fatalf("rejected candidate status/relations changed: %+v", candidates.rows)
	}
}

func TestAutoConfirmObservedDependenciesIgnoresNameOnlyEvidence(t *testing.T) {
	svc, candidates, relations := dependencyCandidateFixture()
	for i, evidenceID := range []string{"ev-1", "ev-2"} {
		input := dependencyInput(evidenceID, "payment-api")
		input.CollectedAt = int64(1700000000) + int64(i)*4000
		if _, err := svc.RecordPostgresEvidence(context.Background(), input); err != nil {
			t.Fatalf("observe %s: %v", evidenceID, err)
		}
	}
	if len(candidates.rows) != 1 {
		t.Fatalf("candidate expected: %+v", candidates.rows)
	}
	if summary := svc.AutoConfirmObservedDependencies(context.Background(), Actor{UserID: "system-trace-scan"}, time.Hour); summary.Confirmed != 0 {
		t.Fatalf("name-only evidence must not auto-confirm: %+v", summary)
	}
	if len(relations.rows) != 0 || candidates.rows[0].Status != domain.DependencyCandidateStatusProposed {
		t.Fatalf("name-only candidate must stay proposed: %+v", candidates.rows)
	}
}

// 步骤 14.2：源端名称回退（12.2 自动登记的 CCE 工作负载）+ 命名空间/集群消歧。
func TestTraceSourceNameFallbackDisambiguatesByNamespaceAndCluster(t *testing.T) {
	svc, candidates, _ := traceFixture()
	resources := svc.resources.(*fakeResRepo)
	resources.rows = append(resources.rows,
		domain.Resource{ID: "res-wl-a", Name: "payment-worker", ResourceType: "service", Source: "cce_observation",
			Namespace: "payment", SyncStatus: domain.SyncStatusActive, Labels: map[string]string{"namespace": "payment", "cluster_id": "cluster-cloud-a"}},
		domain.Resource{ID: "res-wl-b", Name: "payment-worker", ResourceType: "service", Source: "cce_observation",
			Namespace: "payment", SyncStatus: domain.SyncStatusActive, Labels: map[string]string{"namespace": "payment", "cluster_id": "cluster-cloud-b"}},
		domain.Resource{ID: "res-cce-a", Name: "cluster-a", CloudResourceType: "cce", CloudResourceID: "cluster-cloud-a",
			IntegrationAccountID: "acc-1", Region: "cn-test", Source: domain.ResourceSourceCloudSync, SyncStatus: domain.SyncStatusActive},
		domain.Resource{ID: "res-cce-b", Name: "cluster-b", CloudResourceType: "cce", CloudResourceID: "cluster-cloud-b",
			IntegrationAccountID: "acc-1", Region: "cn-test", Source: domain.ResourceSourceCloudSync, SyncStatus: domain.SyncStatusActive},
	)
	input := traceObservationInput()
	input.ServiceName = "payment-worker"
	input.Namespace = "payment"
	input.ClusterName = "cluster-a"
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || !created || len(candidates.rows) != 1 {
		t.Fatalf("name fallback with cluster hint must create candidate: created=%v err=%v rows=%+v", created, err, candidates.rows)
	}
	if candidates.rows[0].SourceResourceID != "res-wl-a" {
		t.Fatalf("source must be cluster-a workload: %+v", candidates.rows[0])
	}

	// 无 namespace/cluster 提示且同名多工作负载：不猜测，跳过。
	svc2, candidates2, _ := traceFixture()
	resources2 := svc2.resources.(*fakeResRepo)
	resources2.rows = append(resources2.rows,
		domain.Resource{ID: "res-wl-a", Name: "payment-worker", ResourceType: "service", Source: "cce_observation",
			Namespace: "payment", SyncStatus: domain.SyncStatusActive, Labels: map[string]string{"namespace": "payment"}},
		domain.Resource{ID: "res-wl-c", Name: "payment-worker", ResourceType: "service", Source: "cce_observation",
			Namespace: "payment", SyncStatus: domain.SyncStatusActive, Labels: map[string]string{"namespace": "payment"}},
	)
	ambiguous := traceObservationInput()
	ambiguous.ServiceName = "payment-worker"
	created, err = svc2.RecordObservedTraceDependency(context.Background(), ambiguous)
	if err != nil || created || len(candidates2.rows) != 0 {
		t.Fatalf("ambiguous same-name workloads must skip: created=%v err=%v rows=%+v", created, err, candidates2.rows)
	}
}

// 步骤 14.2 断点 2：SigNoz 账号映射云账号后只在映射内匹配；未映射时全部云账号唯一命中才采用。
func TestTraceTargetCloudAccountMapping(t *testing.T) {
	svc, candidates, _ := traceFixture()
	input := traceObservationInput()
	input.CloudAccountIDs = []string{"acc-other"}
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("mapped account mismatch must skip: created=%v err=%v", created, err)
	}
	input.CloudAccountIDs = []string{"acc-other", "acc-1"}
	created, err = svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || !created || len(candidates.rows) != 1 {
		t.Fatalf("mapped account match must create candidate: created=%v err=%v", created, err)
	}
	// 未配置映射：全部云账号中唯一命中采用（fake ListByPrivateIPAnyAccount）。
	svc2, candidates2, _ := traceFixture()
	created, err = svc2.RecordObservedTraceDependency(context.Background(), traceObservationInput())
	if err != nil || !created || len(candidates2.rows) != 1 {
		t.Fatalf("unmapped all-account unique match must create candidate: created=%v err=%v", created, err)
	}
}

// 步骤 14.2 断点 7：RDS 内网域名/代理地址标签匹配（域名大小写不敏感、逗号列表 token 匹配）；
// server.address 的 host:port 形式先拆端口再匹配。
func TestTraceTargetDomainLabelsAndHostPort(t *testing.T) {
	svc, candidates, _ := traceFixture()
	resources := svc.resources.(*fakeResRepo)
	for i := range resources.rows {
		if resources.rows[i].ID == "res-rds" {
			resources.rows[i].Labels = map[string]string{
				"private_dns_names": "shared-postgres.internal.example.com, other.internal.example.com",
				"proxy_addresses":   "10.10.10.10",
			}
			resources.rows[i].PrivateIP = "192.168.1.10"
		}
	}
	// 域名标签命中（大写 + 不带端口）。
	input := traceObservationInput()
	input.ServerAddress = "SHARED-POSTGRES.INTERNAL.EXAMPLE.COM"
	if created, err := svc.RecordObservedTraceDependency(context.Background(), input); err != nil || !created {
		t.Fatalf("domain label match must create candidate: created=%v err=%v", created, err)
	}
	// IP 带端口：拆端口后按私网 IP 命中。
	input2 := traceObservationInput()
	input2.EvidenceID = "ev-trace-2"
	input2.ServerAddress = "192.168.1.10:3306"
	if _, err := svc.RecordObservedTraceDependency(context.Background(), input2); err != nil {
		t.Fatalf("host:port IP observation must merge: err=%v", err)
	}
	if len(candidates.rows) != 1 || candidates.rows[0].ObservationCount != 2 {
		t.Fatalf("both observations must merge into one candidate: %+v", candidates.rows)
	}
}
