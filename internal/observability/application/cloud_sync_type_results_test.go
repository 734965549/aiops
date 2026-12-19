package application

import (
	"encoding/json"
	"strings"
	"testing"
)

// native 模式批次摘要形状（ADR N2 验收）：type_results 全量登记含 not_scanned，
// JSON 字段名稳定供前端/排障消费。
func TestCloudSyncSummaryTypeResultsJSONShape(t *testing.T) {
	summary := CloudSyncSummary{
		Region:   "cn-south-1",
		SyncMode: SyncModeNative,
		TypeResults: []CloudSyncTypeResult{
			{Type: "ecs", Status: TypeStatusComplete, Discovered: 15},
			{Type: "evs", Status: TypeStatusTruncated, Discovered: 2000},
			{Type: "dms", Status: TypeStatusPartial, Discovered: 3},
			{Type: "elb", Status: TypeStatusQueryFailed, Discovered: 0},
			{Type: "cbr", Status: TypeStatusNotScanned, Discovered: 0},
		},
	}
	raw, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	out := string(raw)
	for _, want := range []string{
		`"type_results"`,
		`"type":"ecs","status":"complete","discovered":15`,
		`"type":"evs","status":"truncated","discovered":2000`,
		`"type":"dms","status":"partial"`,
		`"type":"elb","status":"query_failed"`,
		`"type":"cbr","status":"not_scanned"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("summary json missing %q: %s", want, out)
		}
	}
	// CES 路径不填充 type_results——omitempty 保证字段不出现，CES 摘要形状零变化。
	cesRaw, _ := json.Marshal(CloudSyncSummary{Region: "cn-south-1", SyncMode: SyncModeCES})
	if strings.Contains(string(cesRaw), "type_results") {
		t.Fatalf("CES summary must not carry type_results: %s", cesRaw)
	}
}
