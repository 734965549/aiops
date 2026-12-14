package application

import (
	"strings"
	"testing"
)

func TestBuildAssetsGetQueryValidation(t *testing.T) {
	// asset_id 精确模式。
	q, status, _ := buildAssetsGetQuery(map[string]any{"asset_id": "res-1"})
	if status != "" || q.AssetID != "res-1" || q.Limit != 5 {
		t.Fatalf("asset_id mode: %+v status=%q", q, status)
	}
	// keyword 模式。
	q, status, _ = buildAssetsGetQuery(map[string]any{"keyword": "orders", "limit": 8})
	if status != "" || q.Keyword != "orders" || q.Limit != 8 {
		t.Fatalf("keyword mode: %+v status=%q", q, status)
	}
	// 两者同给/同缺均 invalid。
	if _, status, _ := buildAssetsGetQuery(map[string]any{}); status == "" {
		t.Fatal("empty params must be invalid")
	}
	if _, status, _ := buildAssetsGetQuery(map[string]any{"asset_id": "a", "keyword": "b"}); status == "" {
		t.Fatal("both params must be invalid")
	}
	// limit 越界。
	if _, status, reason := buildAssetsGetQuery(map[string]any{"keyword": "x", "limit": 11}); status == "" || !strings.Contains(reason, "at most 10") {
		t.Fatalf("limit overflow: status=%q reason=%q", status, reason)
	}
	// keyword 超长。
	longKeyword := strings.Repeat("x", 101)
	if _, status, _ := buildAssetsGetQuery(map[string]any{"keyword": longKeyword}); status == "" {
		t.Fatal("keyword overflow must be invalid")
	}
}
