package evidence

import "testing"

// 闭集一致性：每个已登记缺口码必须有一条整改映射，映射的 GapCode 必须自洽。
func TestEveryKnownGapCodeHasRemediation(t *testing.T) {
	for _, code := range KnownGapCodes() {
		r, ok := RemediationForGap(code)
		if !ok {
			t.Fatalf("gap code %s has no remediation mapping", code)
		}
		if r.GapCode != code {
			t.Fatalf("remediation gap code mismatch: %s vs %s", r.GapCode, code)
		}
		if r.Action == "" || r.Category == "" || r.Priority == "" || r.Owner == "" {
			t.Fatalf("remediation for %s has empty required field: %+v", code, r)
		}
	}
}

// 反向一致性：映射表不允许登记闭集外的码（否则聚合视图会出现从未产出的码）。
func TestNoRemediationOutsideClosedSet(t *testing.T) {
	for code := range gapRemediations {
		if !IsKnownGapCode(code) {
			t.Fatalf("remediation registered for unknown gap code %s", code)
		}
	}
}

func TestRemediationCategories(t *testing.T) {
	valid := map[string]bool{"config": true, "datasource": true, "topology": true, "platform": true}
	for _, r := range GapRemediations() {
		if !valid[r.Category] {
			t.Fatalf("gap %s invalid category %s", r.GapCode, r.Category)
		}
	}
	// RDS 参数调整类必须 RequiresExecution（design §9：变更类动作走 Execution 人工确认）。
	for _, code := range []string{GapRDSLogDisconnectionsOff, GapErrorLogPIDUnparsed, GapSessionEndLogAbsent} {
		r, _ := RemediationForGap(code)
		if !r.RequiresExecution {
			t.Fatalf("gap %s is a change-class action and must require execution", code)
		}
	}
}
