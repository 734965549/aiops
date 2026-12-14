package application

import "testing"

func TestBuildLogSearchQueryValidation(t *testing.T) {
	// 无账号且无资源上下文 → skipped/no_account。
	if _, status, reason := buildLogSearchQuery(nil, map[string]any{}); status != "skipped" || reason != "no_account" {
		t.Fatalf("no account: status=%q reason=%q", status, reason)
	}
	// 资源上下文回退。
	q, status, _ := buildLogSearchQuery(&AssetContext{AccountID: "acc-ctx"}, map[string]any{})
	if status != "" || q.AccountID != "acc-ctx" || q.Minutes != 60 || q.Limit != 10 {
		t.Fatalf("fallback: %+v status=%q", q, status)
	}
	// 显式 account_id 优先于上下文。
	q, _, _ = buildLogSearchQuery(&AssetContext{AccountID: "acc-ctx"}, map[string]any{"account_id": "acc-1"})
	if q.AccountID != "acc-1" {
		t.Fatalf("explicit account must win: %+v", q)
	}
	// severity 大小写归一 + 非法值。
	q, status, _ = buildLogSearchQuery(nil, map[string]any{"account_id": "a", "min_severity": "error"})
	if status != "" || q.MinSeverity != "ERROR" {
		t.Fatalf("severity normalize: %+v status=%q", q, status)
	}
	if _, status, _ := buildLogSearchQuery(nil, map[string]any{"account_id": "a", "min_severity": "bogus"}); status == "" {
		t.Fatal("bad severity must be invalid")
	}
	// minutes/limit 越界。
	if _, status, _ := buildLogSearchQuery(nil, map[string]any{"account_id": "a", "minutes": 1441}); status == "" {
		t.Fatal("minutes overflow must be invalid")
	}
	if _, status, _ := buildLogSearchQuery(nil, map[string]any{"account_id": "a", "limit": 21}); status == "" {
		t.Fatal("limit overflow must be invalid")
	}
}
