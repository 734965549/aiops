package main

import (
	"sync"
	"testing"

	aiengine "github.com/734965549/aiops/internal/ai/engine"
)

// 活跃告警 × 场景包覆盖矩阵回归测试。
// 矩阵依据 203 实际活跃/历史告警类型（ecs/rds/evs/elb/dms/dcs/vpc/dws/drs/sfs/es/
// cfw/er/obs/cdm/dlm/vpn/availability_monitor/pod）与 29 类云资源保护：
// 新增场景包或告警资源类型时，必须同步更新生产注册与矩阵，避免静默落入 generic。

var registerScenarioMatrixOnce sync.Once

func ensureScenarioMatrixRegistered() {
	registerScenarioMatrixOnce.Do(registerAIScenarios)
}

func TestActiveAlertTypesMapToExpectedScenario(t *testing.T) {
	ensureScenarioMatrixRegistered()
	cases := []struct {
		name    string
		subject aiengine.DiagnosisSubject
		want    string
	}{
		{"ecs sys cpu", aiengine.DiagnosisSubject{ResourceType: "ecs", Labels: map[string]string{"ces_namespace": "SYS.ECS", "metric_name": "cpu_util"}}, "hostsat"},
		{"ecs agt mem", aiengine.DiagnosisSubject{ResourceType: "ecs", Labels: map[string]string{"ces_namespace": "AGT.ECS", "ces_metric_name": "mem_usedPercent"}}, "hostsat"},
		{"ecs proc zombie", aiengine.DiagnosisSubject{ResourceType: "ecs", MetricCode: "AGT.ECS/proc_zombie_count"}, "ecsproc"},
		{"rds long transaction", aiengine.DiagnosisSubject{ResourceType: "rds", MetricCode: "SYS.RDS/oldest_transaction_duration"}, "pglongtx"},
		{"rds conn usage", aiengine.DiagnosisSubject{ResourceType: "rds", MetricCode: "SYS.RDS/rds083_conn_usage"}, "rdsconn"},
		{"rds disk util", aiengine.DiagnosisSubject{ResourceType: "rds", MetricCode: "SYS.RDS/rds039_disk_util"}, "rdsinst"},
		{"rds replication delay", aiengine.DiagnosisSubject{ResourceType: "rds", Labels: map[string]string{"ces_namespace": "SYS.RDS", "metric_name": "rds073_replication_delay"}}, "rdsinst"},
		{"elb health check", aiengine.DiagnosisSubject{ResourceType: "elb", MetricCode: "SYS.ELB/healthCheckUnhealthy"}, "elb"},
		{"evs delete event", aiengine.DiagnosisSubject{ResourceType: "evs", MetricCode: "SYS.EVS/deleteVolume"}, "evs"},
		{"evs write await", aiengine.DiagnosisSubject{ResourceType: "evs", MetricCode: "SYS.EVS/disk_device_write_await"}, "evs"},
		{"dms group msgs", aiengine.DiagnosisSubject{ResourceType: "dms", MetricCode: "SYS.DMS/group_msgs"}, "dms"},
		{"dcs memory usage", aiengine.DiagnosisSubject{ResourceType: "dcs", MetricCode: "SYS.DCS/memory_usage"}, "dcs"},
		{"obs event", aiengine.DiagnosisSubject{ResourceType: "obs", MetricCode: "SYS.OBS/setBucketPolicy"}, "obs"},
		{"vpc", aiengine.DiagnosisSubject{ResourceType: "vpc", Labels: map[string]string{"ces_namespace": "SYS.VPC"}}, "network"},
		{"availability monitor", aiengine.DiagnosisSubject{ResourceType: "availability_monitor", MetricCode: "AGT.AVAILABILITY_MONITOR/round_trip_time"}, "network"},
		{"vpn", aiengine.DiagnosisSubject{ResourceType: "vpn", Labels: map[string]string{"ces_namespace": "SYS.VPN"}}, "network"},
		{"cfw", aiengine.DiagnosisSubject{ResourceType: "cfw", Labels: map[string]string{"ces_namespace": "SYS.CFW"}}, "network"},
		{"er", aiengine.DiagnosisSubject{ResourceType: "er", Labels: map[string]string{"ces_namespace": "SYS.ER"}}, "network"},
		{"dws", aiengine.DiagnosisSubject{ResourceType: "dws", MetricCode: "SYS.DWS/dws015_disk_usage"}, "storage"},
		{"drs", aiengine.DiagnosisSubject{ResourceType: "drs", MetricCode: "SYS.DRS/mem_util"}, "storage"},
		{"sfs", aiengine.DiagnosisSubject{ResourceType: "sfs", MetricCode: "SYS.SFS/write_bytes_intranet"}, "storage"},
		{"es", aiengine.DiagnosisSubject{ResourceType: "es", Labels: map[string]string{"ces_namespace": "SYS.ES"}}, "storage"},
		{"cdm", aiengine.DiagnosisSubject{ResourceType: "cdm", Labels: map[string]string{"ces_namespace": "SYS.CDM"}}, "storage"},
		{"dlm", aiengine.DiagnosisSubject{ResourceType: "dlm", Labels: map[string]string{"ces_namespace": "SYS.DLM"}}, "storage"},
		{"pod workload", aiengine.DiagnosisSubject{ResourceType: "pod", AlertName: "PodOOM"}, "k8s"},
		{"unknown fallback", aiengine.DiagnosisSubject{ResourceType: "unknown"}, "generic"},
	}
	seen := map[string]bool{}
	for _, tc := range cases {
		scenario := aiengine.SelectScenario(tc.subject)
		if scenario == nil {
			t.Fatalf("%s: no scenario selected", tc.name)
		}
		if scenario.Code() != tc.want {
			t.Fatalf("%s: scenario = %q, want %q", tc.name, scenario.Code(), tc.want)
		}
		if plan := scenario.EvidencePlan(tc.subject); len(plan) == 0 {
			t.Fatalf("%s: scenario %q returned empty evidence plan", tc.name, scenario.Code())
		}
		seen[scenario.Code()] = true
	}
	// 每个已注册场景包都必须至少被矩阵覆盖一次，防止新增场景漏入生产注册或测试矩阵。
	all := []string{
		"generic", "pglongtx", "hostsat", "rdsconn", "elb", "evs", "dms", "dcs",
		"rdsinst", "ecsproc", "obs", "network", "storage", "k8s",
	}
	for _, code := range all {
		if !seen[code] {
			t.Fatalf("scenario %q is not covered by the active-alert matrix", code)
		}
	}
}
