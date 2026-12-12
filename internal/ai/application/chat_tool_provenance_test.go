package application

import (
	"strings"
	"testing"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
)

// 参数溯源校验测试（验收 9.30.8）：证据外 pid/时间/工作负载、
// 非白名单关键字、伪造 evidence_id 全部拒绝；合法溯源参数通过。

// provenanceTestData 构造带完整证据链的会话上下文：
// postgres_activity（pid 1001/1002 生命周期）+ workload_resolution（payment-service）。
func provenanceTestData() *chatContextData {
	data := &chatContextData{Alert: longTransactionTestAlert()}
	postgres := &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg-1",
		SessionLifecycles: []PostgresSessionLifecycle{
			{
				SessionID: 1001, FirstSeen: "2026-12-09 14:00:00+08:00", LastSeen: "2026-12-09 14:30:00+08:00",
				TransactionStartTimes: []string{"2026-12-09 14:01:00+08:00"},
				StateChangeTimes:      []string{"2026-12-09 14:05:00+08:00"},
			},
			{
				SessionID: 1002, FirstSeen: "2026-12-09 14:02:00+08:00", LastSeen: "2026-12-09 14:20:00+08:00",
				TransactionStartTimes: []string{"2026-12-09 14:03:00+08:00"},
			},
		},
	}
	appendEvidenceEnvelope(data, EvidenceEnvelope{
		EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: EvidenceStatusOK,
		WindowStart: 1765200000, WindowEnd: 1765203600, Payload: postgres,
	})
	resolution := &WorkloadResolutionEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-wl-1",
		Resolutions: []WorkloadResolution{
			{
				PID: 1001, Granularity: aievidence.WorkloadGranularityWorkload,
				ClusterName: "cce-prod", Namespace: "payment", WorkloadName: "payment-service",
				WorkloadKind: "Deployment",
			},
		},
	}
	appendEvidenceEnvelope(data, EvidenceEnvelope{
		EvidenceID: "ev-wl-1", Type: "workload_resolution", Status: EvidenceStatusOK,
		Payload: resolution,
	})
	return data
}

func anchorNear(t *testing.T, textTime string) float64 {
	t.Helper()
	ts, ok := aievidence.ParsePostgresSampleTimeUnix(textTime)
	if !ok {
		t.Fatalf("test time %q unparsable", textTime)
	}
	return float64(ts)
}

func TestProvenanceSessionLifecycleAcceptsEvidencePids(t *testing.T) {
	data := provenanceTestData()
	reason := validateToolProvenance(chatToolSessionLifecycle, map[string]any{
		"evidence_id": "ev-pg-1", "pids": []any{float64(1001), float64(1002)},
	}, data)
	if reason != "" {
		t.Fatalf("in-evidence pids must pass: %s", reason)
	}
}

func TestProvenanceRejectsPidOutsideEvidence(t *testing.T) {
	data := provenanceTestData()
	reason := validateToolProvenance(chatToolSessionLifecycle, map[string]any{
		"evidence_id": "ev-pg-1", "pids": []any{float64(1001), float64(9999)},
	}, data)
	if !strings.Contains(reason, "9999") {
		t.Fatalf("out-of-evidence pid must be rejected with detail: %q", reason)
	}
}

func TestProvenanceRejectsFabricatedEvidenceID(t *testing.T) {
	data := provenanceTestData()
	for _, tool := range []string{chatToolSessionLifecycle, chatToolWorkloadResolve, chatToolDBLogQuery, chatToolTraceQuery, chatToolLogsQuery} {
		reason := validateToolProvenance(tool, map[string]any{
			"evidence_id": "ev-fabricated",
			"pids":        []any{float64(1001)},
			"anchor_time": anchorNear(t, "2026-12-09 14:01:00+08:00"),
			"workload":    map[string]any{"name": "payment-service"},
		}, data)
		if !strings.Contains(reason, "not found in this session") {
			t.Errorf("%s: fabricated evidence_id must be rejected: %q", tool, reason)
		}
	}
}

func TestProvenanceRejectsWrongEvidenceType(t *testing.T) {
	data := provenanceTestData()
	// pid 工具引用 workload_resolution 证据——类型不符拒绝。
	reason := validateToolProvenance(chatToolSessionLifecycle, map[string]any{
		"evidence_id": "ev-wl-1", "pids": []any{float64(1001)},
	}, data)
	if !strings.Contains(reason, "workload_resolution") {
		t.Fatalf("wrong evidence type must be rejected: %q", reason)
	}
}

func TestProvenanceRejectsAnchorOutsideEvidence(t *testing.T) {
	data := provenanceTestData()
	// 2020 年的时间远离全部证据时间字段。
	reason := validateToolProvenance(chatToolDBLogQuery, map[string]any{
		"evidence_id": "ev-pg-1", "anchor_time": float64(1577836800),
	}, data)
	if !strings.Contains(reason, "not near any evidence time field") {
		t.Fatalf("out-of-evidence anchor must be rejected: %q", reason)
	}
}

func TestProvenanceAcceptsAnchorNearTransactionStart(t *testing.T) {
	data := provenanceTestData()
	anchor := anchorNear(t, "2026-12-09 14:01:00+08:00")
	// 精确命中与 +60 秒（容差内）均通过。
	for _, delta := range []float64{0, 60, -60} {
		reason := validateToolProvenance(chatToolDBLogQuery, map[string]any{
			"evidence_id": "ev-pg-1", "anchor_time": anchor + delta, "window_seconds": float64(300),
		}, data)
		if reason != "" {
			t.Fatalf("anchor within tolerance must pass (delta %v): %s", delta, reason)
		}
	}
	// 45 分钟外的锚点远离全部证据时间字段——拒绝。
	reallyFar := anchor + 45*60
	reason := validateToolProvenance(chatToolDBLogQuery, map[string]any{
		"evidence_id": "ev-pg-1", "anchor_time": reallyFar, "window_seconds": float64(300),
	}, data)
	if !strings.Contains(reason, "not near any evidence time field") {
		t.Fatalf("anchor 45min away from all fields must be rejected: %q", reason)
	}
}

func TestProvenanceDBLogWindowLimit(t *testing.T) {
	data := provenanceTestData()
	reason := validateToolProvenance(chatToolDBLogQuery, map[string]any{
		"evidence_id": "ev-pg-1", "anchor_time": anchorNear(t, "2026-12-09 14:01:00+08:00"),
		"window_seconds": float64(900),
	}, data)
	if !strings.Contains(reason, "600s") {
		t.Fatalf("window >10min must be rejected: %q", reason)
	}
}

func TestProvenanceRejectsWorkloadOutsideResolution(t *testing.T) {
	data := provenanceTestData()
	reason := validateToolProvenance(chatToolTraceQuery, map[string]any{
		"evidence_id": "ev-wl-1",
		"workload":    map[string]any{"cluster": "cce-prod", "namespace": "payment", "name": "order-service"},
		"anchor_time": anchorNear(t, "2026-12-09 14:01:00+08:00"),
	}, data)
	if !strings.Contains(reason, "order-service") {
		t.Fatalf("workload outside resolution evidence must be rejected: %q", reason)
	}
}

func TestProvenanceAcceptsResolvedWorkload(t *testing.T) {
	data := provenanceTestData()
	for _, tool := range []string{chatToolTraceQuery, chatToolLogsQuery} {
		reason := validateToolProvenance(tool, map[string]any{
			"evidence_id": "ev-wl-1",
			"workload":    map[string]any{"cluster": "cce-prod", "namespace": "payment", "name": "payment-service"},
			"anchor_time": anchorNear(t, "2026-12-09 14:01:00+08:00"),
		}, data)
		if reason != "" {
			t.Errorf("%s: resolved workload must pass: %s", tool, reason)
		}
	}
}

func TestProvenanceRejectsNonWhitelistKeyword(t *testing.T) {
	data := provenanceTestData()
	reason := validateToolProvenance(chatToolLogsQuery, map[string]any{
		"evidence_id": "ev-wl-1",
		"workload":    map[string]any{"name": "payment-service"},
		"anchor_time": anchorNear(t, "2026-12-09 14:01:00+08:00"),
		"keywords":    []any{"transaction", "password"},
	}, data)
	if !strings.Contains(reason, "password") {
		t.Fatalf("non-whitelist keyword must be rejected: %q", reason)
	}
}

func TestProvenanceAcceptsWhitelistKeywords(t *testing.T) {
	data := provenanceTestData()
	reason := validateToolProvenance(chatToolLogsQuery, map[string]any{
		"evidence_id": "ev-wl-1",
		"workload":    map[string]any{"name": "payment-service"},
		"anchor_time": anchorNear(t, "2026-12-09 14:01:00+08:00"),
		"keywords":    []any{"transaction", "rollback", "连接"},
	}, data)
	if reason != "" {
		t.Fatalf("whitelist keywords must pass: %s", reason)
	}
}

func TestProvenanceChangesQueryValidation(t *testing.T) {
	data := provenanceTestData()
	// 合法锚点通过。
	reason := validateToolProvenance(chatToolChangesQuery, map[string]any{
		"anchor_time": anchorNear(t, "2026-12-09 14:01:00+08:00"),
	}, data)
	if reason != "" {
		t.Fatalf("valid changes query must pass: %s", reason)
	}
	// 伪造锚点拒绝。
	reason = validateToolProvenance(chatToolChangesQuery, map[string]any{
		"anchor_time": float64(1577836800),
	}, data)
	if reason == "" {
		t.Fatal("out-of-evidence anchor must be rejected for changes.query")
	}
	// 伪造 evidence_id 拒绝（可选但携带时必须真实）。
	reason = validateToolProvenance(chatToolChangesQuery, map[string]any{
		"evidence_id": "ev-fake", "anchor_time": anchorNear(t, "2026-12-09 14:01:00+08:00"),
	}, data)
	if !strings.Contains(reason, "not found in this session") {
		t.Fatalf("fabricated evidence_id must be rejected: %q", reason)
	}
}

func TestProvenanceUnconstrainedToolsPassThrough(t *testing.T) {
	// 既有 9 工具不受溯源约束——参数自由（如 metrics.query 的自由参数语义不变）。
	for _, tool := range []string{chatToolMetricsQuery, chatToolPostgresActivity, chatToolAlarmAnalyze} {
		if reason := validateToolProvenance(tool, map[string]any{"whatever": "free"}, nil); reason != "" {
			t.Errorf("%s must stay unconstrained: %s", tool, reason)
		}
	}
}

func TestProvenanceRejectsMissingRequiredParams(t *testing.T) {
	data := provenanceTestData()
	// 缺 evidence_id。
	if reason := validateToolProvenance(chatToolSessionLifecycle, map[string]any{"pids": []any{float64(1001)}}, data); !strings.Contains(reason, "evidence_id is required") {
		t.Fatalf("missing evidence_id: %q", reason)
	}
	// 缺 pids（pid 类工具必填）。
	if reason := validateToolProvenance(chatToolSessionLifecycle, map[string]any{"evidence_id": "ev-pg-1"}, data); !strings.Contains(reason, "pids is required") {
		t.Fatalf("missing pids: %q", reason)
	}
	// 缺 workload。
	if reason := validateToolProvenance(chatToolTraceQuery, map[string]any{
		"evidence_id": "ev-wl-1", "anchor_time": anchorNear(t, "2026-12-09 14:01:00+08:00"),
	}, data); !strings.Contains(reason, "workload is required") {
		t.Fatalf("missing workload: %q", reason)
	}
	// 缺 anchor_time。
	if reason := validateToolProvenance(chatToolDBLogQuery, map[string]any{"evidence_id": "ev-pg-1"}, data); !strings.Contains(reason, "anchor_time is required") {
		t.Fatalf("missing anchor_time: %q", reason)
	}
}
