package application

import (
	"context"
	"testing"
)

// 进程级证据编排测试（批次 X6 W10b）——复用 resource_saturation_test 的 collector/store fake。

type processDiscoveryTestPort struct {
	evidence *ProcessDiscoveryEvidence
	err      error
	queries  []ProcessDiscoveryQuery
}

func (f *processDiscoveryTestPort) DiscoverProcesses(_ context.Context, userID string, q ProcessDiscoveryQuery) (*ProcessDiscoveryEvidence, error) {
	f.queries = append(f.queries, q)
	if f.err != nil {
		return nil, f.err
	}
	return f.evidence, nil
}

func ecsProcessTestAlert() *AlertContext {
	return &AlertContext{
		ID:           "alert-ecs-1",
		Name:         "ECS CPU 使用率过高",
		ResourceType: "ecs",
		ResourceName: "ecs-prod-1",
		Labels: map[string]string{
			"account_id":    "acc-1",
			"region":        "cn-test-1",
			"project_id":    "proj-1",
			"ces_namespace": "SYS.ECS",
			"metric_name":   "cpu_util",
			"instance_id":   "inst-ecs-1",
		},
	}
}

func TestDeriveProcessDiscoveryQuery(t *testing.T) {
	q, skip := deriveProcessDiscoveryQuery(ecsProcessTestAlert())
	if skip != "" {
		t.Fatalf("unexpected skip: %s", skip)
	}
	if q.InstanceID != "inst-ecs-1" || q.AccountID != "acc-1" || q.Region != "cn-test-1" {
		t.Fatalf("bad discovery query: %+v", q)
	}
	// 非 ECS 命名空间跳过
	rds := ecsProcessTestAlert()
	rds.Labels["ces_namespace"] = "SYS.RDS"
	rds.Labels["instance_id"] = ""
	if _, skip := deriveProcessDiscoveryQuery(rds); skip == "" {
		t.Fatal("RDS alert must skip process discovery")
	}
	// 缺 instance_id 跳过
	noInst := ecsProcessTestAlert()
	delete(noInst.Labels, "instance_id")
	if _, skip := deriveProcessDiscoveryQuery(noInst); skip != "no_instance_id" {
		t.Fatalf("expected no_instance_id skip, got %q", skip)
	}
}

func TestCollectProcessMetricsCollectsPerProcessSeries(t *testing.T) {
	discovery := &processDiscoveryTestPort{
		evidence: &ProcessDiscoveryEvidence{
			Status: EvidenceStatusOK,
			Processes: []ProcessEvidenceItem{
				{Hash: "2e84018fc8b4484b94e89aae212fe615", ProcessKey: "/usr/bin/mysqld 1234", Resolved: true, Aspects: []string{"cpu", "mem"}},
				{Hash: "a1b2c3d4e5f607182930a1b2c3d4e5f6", ProcessKey: "a1b2c3d4e5f607182930a1b2c3d4e5f6", Resolved: false, Aspects: []string{"cpu"}},
			},
		},
	}
	collector := &resourceSaturationTestCollector{}
	store := &resourceSaturationTestStore{}
	observations, aggregate := collectProcessMetrics(context.Background(), discovery, collector, store, "u-1", ecsProcessTestAlert(), evidenceSnapshotOptions{})
	if len(observations) != 3 {
		t.Fatalf("expected 3 series observations (2 cpu + 1 mem), got %d", len(observations))
	}
	if aggregate == nil || len(aggregate.Metrics) != 3 {
		t.Fatalf("expected aggregate with 3 metrics, got %+v", aggregate)
	}
	// 逐进程指标名按 hash 派生且命名空间切换为 AGT.ECS
	metrics := collector.collectedMetrics()
	for _, want := range []string{"proc_2e84018fc8b4484b94e89aae212fe615_cpu", "proc_2e84018fc8b4484b94e89aae212fe615_mem", "proc_a1b2c3d4e5f607182930a1b2c3d4e5f6_cpu"} {
		if !metrics[want] {
			t.Fatalf("metric %s not collected: %+v", want, metrics)
		}
	}
	// 每个序列独立快照（复用指标证据链持久化）
	if store.count() != 3 {
		t.Fatalf("expected 3 independent snapshots, got %d", store.count())
	}
	// 语义元数据：16 进程上限 + 进程标识 + resolved 标志
	for _, obs := range observations {
		if obs.Data["process_metrics"] != true || obs.Data["agent_process_cap"] != ProcessMetricsSemanticCap {
			t.Fatalf("missing process semantics in observation: %+v", obs.Data)
		}
		if obs.Data["optional_evidence"] != true {
			t.Fatalf("process evidence must be optional evidence: %+v", obs.Data)
		}
	}
}

func TestCollectProcessMetricsSkipsWhenDiscoveryEmpty(t *testing.T) {
	// agent 未配置进程监控/无 agent：空清单非错误，不产生证据
	discovery := &processDiscoveryTestPort{
		evidence: &ProcessDiscoveryEvidence{Status: EvidenceStatusOK, Processes: []ProcessEvidenceItem{}},
	}
	collector := &resourceSaturationTestCollector{}
	observations, aggregate := collectProcessMetrics(context.Background(), discovery, collector, &resourceSaturationTestStore{}, "u-1", ecsProcessTestAlert(), evidenceSnapshotOptions{})
	if len(observations) != 0 || aggregate != nil {
		t.Fatalf("empty discovery must produce no evidence, got obs=%d agg=%+v", len(observations), aggregate)
	}
	if len(collector.collectedMetrics()) != 0 {
		t.Fatal("no series collection must happen for empty discovery")
	}
}

func TestCollectProcessMetricsSkipsNonECS(t *testing.T) {
	discovery := &processDiscoveryTestPort{}
	rds := ecsProcessTestAlert()
	rds.Labels["ces_namespace"] = "SYS.RDS"
	delete(rds.Labels, "instance_id")
	observations, _ := collectProcessMetrics(context.Background(), discovery, &resourceSaturationTestCollector{}, &resourceSaturationTestStore{}, "u-1", rds, evidenceSnapshotOptions{})
	if len(observations) != 0 || len(discovery.queries) != 0 {
		t.Fatal("non-ECS alert must not trigger process discovery")
	}
}

func TestCollectProcessMetricsTopNTruncation(t *testing.T) {
	// 超过 topN 的进程被截断——上限语义保护模型输入预算
	processes := make([]ProcessEvidenceItem, 0, 8)
	for i := 0; i < 8; i++ {
		processes = append(processes, ProcessEvidenceItem{
			Hash:       "a1b2c3d4e5f607182930a1b2c3d4e5f" + string(rune('0'+i)),
			ProcessKey: "proc",
			Resolved:   true,
			Aspects:    []string{"cpu"},
		})
	}
	discovery := &processDiscoveryTestPort{evidence: &ProcessDiscoveryEvidence{Status: EvidenceStatusOK, Processes: processes}}
	collector := &resourceSaturationTestCollector{}
	observations, _ := collectProcessMetrics(context.Background(), discovery, collector, &resourceSaturationTestStore{}, "u-1", ecsProcessTestAlert(), evidenceSnapshotOptions{})
	if len(observations) != processMetricsTopN {
		t.Fatalf("expected topN=%d truncated observations, got %d", processMetricsTopN, len(observations))
	}
	for _, obs := range observations {
		if obs.Data["process_topn_truncated"] != true {
			t.Fatalf("truncated flag missing: %+v", obs.Data)
		}
	}
}
