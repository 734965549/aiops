package hostsat

import (
	"reflect"
	"testing"
)

func TestMissingEvidenceEmptyInputReportsAllPlanTypes(t *testing.T) {
	got := MissingEvidence(nil)
	want := []string{"metrics", "resource_saturation", "process_metrics", "metric_periodicity", "recent_changes", "cmdb_topology"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("missing = %v, want %v", got, want)
	}
}

func TestMissingEvidenceFullCoverageEmpty(t *testing.T) {
	items := []Evidence{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
		{Type: "metrics", Purpose: "process_metrics", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
		{Type: "recent_changes", Status: "ok"},
		{Type: "cmdb_topology", Status: "ok"},
	}
	if got := MissingEvidence(items); len(got) != 0 {
		t.Fatalf("missing = %v, want empty", got)
	}
}

func TestMissingEvidenceSaturationCannotSubstituteAlertMetric(t *testing.T) {
	// 只有伴随饱和度证据时，告警主指标仍是缺失——不能拿伴随证据冒充核心证据。
	items := []Evidence{{Type: "metrics", Purpose: "resource_saturation", Status: "ok"}}
	got := MissingEvidence(items)
	if !containsString(got, "metrics") {
		t.Fatalf("missing = %v, want metrics present", got)
	}
	if containsString(got, "resource_saturation") {
		t.Fatalf("missing = %v, resource_saturation should be covered", got)
	}
}

func TestMissingEvidenceNonOkStatusNotCovered(t *testing.T) {
	items := []Evidence{
		{Type: "metrics", Purpose: "alert_metric", Status: "permission_denied"},
		{Type: "process_metrics", Status: "error"},
	}
	got := MissingEvidence(items)
	if !containsString(got, "metrics") || !containsString(got, "process_metrics") {
		t.Fatalf("missing = %v, want metrics+process_metrics present", got)
	}
}

func TestMissingEvidenceEmptyPurposeCountsAsAlertMetric(t *testing.T) {
	// 兼容未标注用途的生产点：type=metrics 且 status=ok 视为告警主指标覆盖。
	items := []Evidence{{Type: "metrics", Status: "ok"}}
	got := MissingEvidence(items)
	if containsString(got, "metrics") {
		t.Fatalf("missing = %v, metrics should be covered", got)
	}
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
