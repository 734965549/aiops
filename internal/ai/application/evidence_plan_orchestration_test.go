package application

import (
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/elb"
	"github.com/734965549/aiops/internal/ai/scenario/rdsconn"
)

// 批次 3.7b：计划驱动伴随采集编排的分发语义。
func TestScenarioCompanionSpecsHostsatExcludesAlertMetric(t *testing.T) {
	alert := evidenceTestAlert() // ECS cpu_util 告警
	specs := scenarioCompanionSpecs(alert)
	if len(specs) != 7 {
		t.Fatalf("hostsat companions = %+v, want seven companion entries", specs)
	}
	got := map[string]bool{}
	for _, spec := range specs {
		got[spec.Metric] = true
		if len(spec.DimensionKeys) != 1 || spec.DimensionKeys[0] != "instance_id" {
			t.Fatalf("ecs companions must query instance scope only: %+v", spec)
		}
	}
	for _, metric := range []string{
		"mem_usedPercent", "cpu_usage_iowait", "disk_read_bytes_rate", "disk_write_bytes_rate",
		"network_vm_bandwidth_in", "network_vm_bandwidth_out", "network_vm_connections",
	} {
		if !got[metric] {
			t.Fatalf("companion metric %s missing: %+v", metric, specs)
		}
	}
	if got["cpu_util"] {
		t.Fatalf("cpu_util must be excluded as alert metric, got %+v", specs)
	}
}

func TestScenarioCompanionSpecsHostsatMemoryAlertRotatesCompanions(t *testing.T) {
	alert := evidenceTestAlert()
	alert.Labels["metric_name"] = "mem_util"
	specs := scenarioCompanionSpecs(alert)
	got := map[string]bool{}
	namespaces := map[string]string{}
	for _, spec := range specs {
		got[spec.Metric] = true
		namespaces[spec.Metric] = spec.Namespace
	}
	// SYS 风格 mem_util 告警不排斥 AGT mem_usedPercent：二者是跨层互证而非重复采集。
	if !got["cpu_util"] || !got["mem_usedPercent"] || got["mem_util"] {
		t.Fatalf("mem alert companions = %+v, want cpu + agent memory", specs)
	}
	if namespaces["cpu_util"] != "SYS.ECS" || namespaces["mem_usedPercent"] != "AGT.ECS" {
		t.Fatalf("companion namespaces must be explicit: %+v", specs)
	}
}

func TestScenarioCompanionSpecsHostsatUsesLegacyMetricLabelFallback(t *testing.T) {
	alert := evidenceTestAlert()
	delete(alert.Labels, "metric_name")
	alert.Labels["ces_metric_name"] = "cpu_util"
	specs := scenarioCompanionSpecs(alert)
	for _, spec := range specs {
		if spec.Metric == "cpu_util" {
			t.Fatalf("ces_metric_name fallback must exclude alert metric from companions: %+v", specs)
		}
	}
}

func TestScenarioCompanionSpecsHostsatAgentAliasDoesNotDuplicateMemory(t *testing.T) {
	alert := evidenceTestAlert()
	alert.Labels["ces_namespace"] = "AGT.ECS"
	alert.Labels["metric_name"] = "mem_util"
	specs := scenarioCompanionSpecs(alert)
	got := map[string]bool{}
	for _, spec := range specs {
		got[spec.Metric] = true
	}
	if got["mem_usedPercent"] {
		t.Fatalf("AGT mem_util normalizes to mem_usedPercent and must not be duplicated as companion: %+v", specs)
	}
	if !got["cpu_util"] || !got["cpu_usage_iowait"] {
		t.Fatalf("cross-layer cpu and io-wait companions must remain: %+v", specs)
	}
}

func TestScenarioCompanionSpecsPostgresLongTransaction(t *testing.T) {
	specs := scenarioCompanionSpecs(longTransactionTestAlert())
	if len(specs) != 4 {
		t.Fatalf("pg companions = %+v, want 4 RDS entries", specs)
	}
	if specs[0].Metric != "rds001_cpu_util" {
		t.Fatalf("pg companion order must stay deterministic: %+v", specs)
	}
}

func TestScenarioCompanionSpecsRDSConnectionUsage(t *testing.T) {
	specs := scenarioCompanionSpecs(rdsConnectionTestAlert())
	if len(specs) != 5 {
		t.Fatalf("rdsconn companions = %+v, want 5 RDS entries", specs)
	}
	got := map[string]bool{}
	for _, spec := range specs {
		got[spec.Metric] = true
	}
	for _, metric := range []string{"rds001_cpu_util", "rds002_mem_util", "disk_io_usage", "rds042_database_connections", "active_connections"} {
		if !got[metric] {
			t.Fatalf("companion metric %s missing: %+v", metric, specs)
		}
	}
	if got["rds083_conn_usage"] {
		t.Fatalf("alert metric must not be duplicated as companion: %+v", specs)
	}
}

func TestRDSConnEvidencePlanGapToolsAreRegistered(t *testing.T) {
	for _, req := range rdsconn.New().EvidencePlan(engine.DiagnosisSubject{}) {
		if req.GapTool == "" {
			continue
		}
		if _, ok := lookupChatTool(req.GapTool); !ok {
			t.Fatalf("%s declares unregistered gap tool %q", req.Type, req.GapTool)
		}
	}
}

func TestScenarioCompanionSpecsNonDiagnosticAlertNil(t *testing.T) {
	// 无指标标签/命名空间的告警不匹配任何专项场景——generic 无伴随规格。
	alert := &AlertContext{Name: "x", Labels: map[string]string{}}
	if specs := scenarioCompanionSpecs(alert); specs != nil {
		t.Fatalf("generic alert must not collect companions: %+v", specs)
	}
	if specs := scenarioCompanionSpecs(nil); specs != nil {
		t.Fatalf("nil alert must not collect companions")
	}
}

func TestScenarioCompanionSpecsELB(t *testing.T) {
	healthSpecs := scenarioCompanionSpecs(elbHealthAlert())
	if len(healthSpecs) != 7 {
		t.Fatalf("elb health companions = %+v, want seven entries", healthSpecs)
	}
	for _, spec := range healthSpecs {
		if spec.Namespace != "SYS.ELB" || spec.Period != 300 {
			t.Fatalf("elb companion namespace/period mismatch: %+v", spec)
		}
		if len(spec.DimensionKeys) != 1 || spec.DimensionKeys[0] != "lbaas_instance_id" {
			t.Fatalf("elb companions must query instance scope only: %+v", spec)
		}
	}
	abnormalSpecs := scenarioCompanionSpecs(elbTestAlert())
	if len(abnormalSpecs) != 6 {
		t.Fatalf("m9 alert companions = %+v, want six entries (m9 excluded)", abnormalSpecs)
	}
	for _, spec := range abnormalSpecs {
		if spec.Metric == "m9_abnormal_servers" {
			t.Fatalf("alert metric must not be duplicated as companion: %+v", abnormalSpecs)
		}
	}
}

func TestELBEvidencePlanGapToolsAreRegistered(t *testing.T) {
	for _, req := range elb.New().EvidencePlan(engine.DiagnosisSubject{}) {
		if req.GapTool == "" {
			continue
		}
		if _, ok := lookupChatTool(req.GapTool); !ok {
			t.Fatalf("%s declares unregistered gap tool %q", req.Type, req.GapTool)
		}
	}
}
