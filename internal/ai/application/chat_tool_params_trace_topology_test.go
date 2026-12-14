package application

import "testing"

func TestBuildTraceSearchQueryValidation(t *testing.T) {
	// 无账号且无资源上下文 → skipped/no_account。
	if _, status, reason := buildTraceSearchQuery(nil, map[string]any{}); status != "skipped" || reason != "no_account" {
		t.Fatalf("no account: status=%q reason=%q", status, reason)
	}
	// 缺省值与回退。
	q, status, _ := buildTraceSearchQuery(&AssetContext{AccountID: "acc-ctx"}, map[string]any{})
	if status != "" || q.AccountID != "acc-ctx" || q.Minutes != 60 || q.Limit != 10 {
		t.Fatalf("defaults: %+v status=%q", q, status)
	}
	// 完整参数。
	q, status, _ = buildTraceSearchQuery(nil, map[string]any{
		"account_id": "a", "service": "payment", "operation": "charge", "trace_id": "t-1",
		"error_only": true, "min_latency_ms": 500, "minutes": 120, "limit": 20,
	})
	if status != "" || q.Service != "payment" || !q.ErrorOnly || q.MinLatencyMS != 500 {
		t.Fatalf("full params: %+v status=%q", q, status)
	}
	// 负时延非法。
	if _, status, _ := buildTraceSearchQuery(nil, map[string]any{"account_id": "a", "min_latency_ms": -1}); status == "" {
		t.Fatal("negative latency must be invalid")
	}
	// minutes/limit 越界。
	if _, status, _ := buildTraceSearchQuery(nil, map[string]any{"account_id": "a", "minutes": 1441}); status == "" {
		t.Fatal("minutes overflow must be invalid")
	}
	if _, status, _ := buildTraceSearchQuery(nil, map[string]any{"account_id": "a", "limit": 21}); status == "" {
		t.Fatal("limit overflow must be invalid")
	}
}

func TestBuildTopologyGetQueryValidation(t *testing.T) {
	if _, status, reason := buildTopologyGetQuery(nil, map[string]any{}); status != "skipped" || reason != "no_account" {
		t.Fatalf("no account: status=%q reason=%q", status, reason)
	}
	q, status, _ := buildTopologyGetQuery(nil, map[string]any{"account_id": "a", "application_id": "app-1", "minutes": 240})
	if status != "" || q.AccountID != "a" || q.ApplicationID != "app-1" || q.Minutes != 240 {
		t.Fatalf("full params: %+v status=%q", q, status)
	}
	if _, status, _ := buildTopologyGetQuery(nil, map[string]any{"account_id": "a", "minutes": 1441}); status == "" {
		t.Fatal("minutes overflow must be invalid")
	}
}
