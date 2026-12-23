package huawei

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseLTSRDSLogRowSlowLabelsAndJSONFallback(t *testing.T) {
	entry, ok := parseLTSRDSLogRow(LTSLogRow{
		Content: "ignored raw content",
		Labels: map[string]string{
			"log_type": "slow_log", "instance_id": "inst-01", "start_time": "2023-11-14 22:00:00",
			"query_time": "1.25", "lock_time": "0.01", "rows_sent": "10", "rows_examined": "200",
			"database": "orders", "user": "svc_order", "host": "10.1.2.3", "operate_type": "SELECT",
			"command_text": "select * from orders where id=42",
		},
	})
	if !ok || entry.LogType != "slow_log" || entry.InstanceID != "inst-01" || entry.Time != "2023-11-14 22:00:00" {
		t.Fatalf("slow label row parse wrong: %+v ok=%v", entry, ok)
	}
	if entry.QueryTime != "1.25" || entry.LockTime != "0.01" || entry.RowsSent != "10" || entry.RowsExamined != "200" {
		t.Fatalf("slow metrics wrong: %+v", entry)
	}
	if entry.Database != "orders" || entry.User != "svc_order" || entry.ClientIP != "10.1.2.3" || entry.Operation != "SELECT" {
		t.Fatalf("slow identity fields wrong: %+v", entry)
	}
	if entry.QuerySample != "select * from orders where id=42" {
		t.Fatalf("query sample wrong: %+v", entry)
	}

	jsonRow, ok := parseLTSRDSLogRow(LTSLogRow{
		Content: `{"log_type":"error_log","instance_id":"inst-02","severity":"ERROR","raw_message":"deadlock detected","time":"2023-11-14 22:01:00"}`,
		Labels:  map[string]string{"instance_id": "inst-02"},
	})
	if !ok || jsonRow.LogType != "error_log" || jsonRow.Level != "ERROR" || jsonRow.Time != "2023-11-14 22:01:00" {
		t.Fatalf("error JSON row parse wrong: %+v ok=%v", jsonRow, ok)
	}
	if jsonRow.Content != "deadlock detected" || jsonRow.StartTime != "2023-11-14 22:01:00" {
		t.Fatalf("error message/time wrong: %+v", jsonRow)
	}
	if _, ok := parseLTSRDSLogRow(LTSLogRow{}); ok {
		t.Fatal("empty row must be rejected")
	}
}

func TestParseLTSRDSLogRowPlainTextFallback(t *testing.T) {
	slow, ok := parseLTSRDSLogRow(LTSLogRow{
		Content: "select * from orders",
		Labels:  map[string]string{"log_type": "slow_log", "instance_id": "inst-03"},
	})
	if !ok || slow.Content != "select * from orders" || slow.QuerySample != "select * from orders" {
		t.Fatalf("plain slow content must become sample: %+v", slow)
	}
	errRow, ok := parseLTSRDSLogRow(LTSLogRow{
		Content: "connection reset by peer",
		Labels:  map[string]string{"instance_id": "inst-03", "log_type": "error_log", "severity": "FATAL"},
	})
	if !ok || errRow.Content != "connection reset by peer" || errRow.Level != "FATAL" {
		t.Fatalf("plain error content must be retained: %+v", errRow)
	}
	if errRow.QuerySample != "" {
		t.Fatalf("error rows must not populate slow query sample: %+v", errRow)
	}
}

func TestSelectRDSLTSStreamsFiltersAndRanks(t *testing.T) {
	streams := []LTSStreamInfo{
		{LogGroupID: "g1", LogGroupName: "jg-prod-log", LogStreamID: "s-redis", LogStreamName: "jg-prod-redis-slow"},
		{LogGroupID: "g2", LogGroupName: "pvoms-prod-log", LogStreamID: "s-generic", LogStreamName: "slow-query"},
		{LogGroupID: "g3", LogGroupName: "jg-prod-log", LogStreamID: "s-mysql", LogStreamName: "jg-prod-rds-mysql-slowlog"},
		{LogGroupID: "g4", LogGroupName: "cce-prod", LogStreamID: "s-k8s", LogStreamName: "k8s-slow-app"},
		{LogGroupID: "g5", LogGroupName: "jg-prod-log", LogStreamID: "s-err", LogStreamName: "jg-prod-rds-mysql-errorlog"},
		{LogGroupID: "g6", LogGroupName: "adc-log", LogStreamID: "s-pg-err", LogStreamName: "pg-error"},
	}
	slow := selectRDSLTSStreams(streams, LTSRDSLogTypeSlow)
	if len(slow) != 3 {
		t.Fatalf("expected 3 slow candidates, got %+v", slow)
	}
	if slow[0].LogStreamID != "s-mysql" || slow[1].LogStreamID != "s-redis" || slow[2].LogStreamID != "s-generic" {
		t.Fatalf("slow ranking wrong: %+v", slow)
	}
	for _, item := range slow {
		if item.LogStreamID == "s-k8s" || item.LogStreamID == "s-err" || item.LogStreamID == "s-pg-err" {
			t.Fatalf("unrelated stream must be excluded: %+v", slow)
		}
	}
	errCandidates := selectRDSLTSStreams(streams, LTSRDSLogTypeError)
	if len(errCandidates) != 2 || errCandidates[0].LogStreamID != "s-pg-err" || errCandidates[1].LogStreamID != "s-err" {
		t.Fatalf("error candidate ranking wrong: %+v", errCandidates)
	}
}

func TestSelectRDSLTSStreamsCapsCandidates(t *testing.T) {
	streams := make([]LTSStreamInfo, 0, ltsRDSMaxStreams+5)
	for i := 0; i < ltsRDSMaxStreams+5; i++ {
		streams = append(streams, LTSStreamInfo{
			LogGroupID: fmt.Sprintf("g-%02d", i), LogGroupName: "prod-log",
			LogStreamID: fmt.Sprintf("s-%02d", i), LogStreamName: fmt.Sprintf("rds-mysql-slow-%02d", i),
		})
	}
	if got := selectRDSLTSStreams(streams, LTSRDSLogTypeSlow); len(got) != ltsRDSMaxStreams {
		t.Fatalf("candidate cap expected %d, got %d", ltsRDSMaxStreams, len(got))
	}
}

func TestDecodeLTSContentMapSkipsUnsupportedValues(t *testing.T) {
	got := decodeLTSContentMap(`{"text":"v","num":12,"flag":true,"obj":{"nested":1},"arr":[1,2]}`)
	if got["text"] != "v" || got["num"] != "12" || got["flag"] != "true" {
		t.Fatalf("scalar content decode wrong: %+v", got)
	}
	if _, ok := got["obj"]; ok {
		t.Fatalf("nested object must not be flattened: %+v", got)
	}
	if _, ok := got["arr"]; ok {
		t.Fatalf("array must not be flattened: %+v", got)
	}
	if len(decodeLTSContentMap("not json")) != 0 {
		t.Fatal("non-JSON content must decode to empty map")
	}
}

func TestSortRDSLTSLogEntriesNewestFirst(t *testing.T) {
	entries := []LTSRDSLogEntry{
		{StartTime: "2023-11-14 22:00:00", LogType: "slow_log", QuerySample: "b"},
		{StartTime: "2023-11-14 22:02:00", LogType: "error_log", Content: "x"},
		{StartTime: "2023-11-14 22:00:00", LogType: "slow_log", QuerySample: "a"},
	}
	sortRDSLTSLogEntries(entries)
	if entries[0].StartTime != "2023-11-14 22:02:00" || entries[1].QuerySample != "a" || entries[2].QuerySample != "b" {
		t.Fatalf("sort order wrong: %+v", entries)
	}
	if !strings.Contains(entries[0].Content, "x") {
		t.Fatal("error entry must be preserved")
	}
}
