package application

import (
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/rdsconn"
)

// 批次 3.7b：计划驱动伴随采集编排的分发语义。
func TestScenarioCompanionSpecsHostsatExcludesAlertMetric(t *testing.T) {
	alert := evidenceTestAlert() // ECS cpu_util 告警
	specs := scenarioCompanionSpecs(alert)
	if len(specs) != 2 {
		t.Fatalf("hostsat companions = %+v, want mem/disk two entries", specs)
	}
	got := map[string]bool{}
	for _, spec := range specs {
		got[spec.Metric] = true
	}
	if !got["mem_util"] || !got["disk_util"] || got["cpu_util"] {
		t.Fatalf("cpu_util must be excluded as alert metric, got %+v", specs)
	}
}

func TestScenarioCompanionSpecsHostsatMemoryAlertRotatesCompanions(t *testing.T) {
	alert := evidenceTestAlert()
	alert.Labels["metric_name"] = "mem_util"
	specs := scenarioCompanionSpecs(alert)
	got := map[string]bool{}
	for _, spec := range specs {
		got[spec.Metric] = true
	}
	// 告警主指标轮换为 mem_util 时，cpu_util 回到伴随集。
	if !got["cpu_util"] || !got["disk_util"] || got["mem_util"] {
		t.Fatalf("mem alert companions = %+v, want cpu/disk", specs)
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
