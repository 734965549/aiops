package application

import (
	"strings"
	"testing"
)

func TestBuildChangeListQueryValidation(t *testing.T) {
	// 空参数合法（全局浏览缺省窗口）。
	q, status, _ := buildChangeListQuery(map[string]any{})
	if status != "" || q.Days != 7 || q.Limit != 10 {
		t.Fatalf("defaults: %+v status=%q", q, status)
	}
	// 全过滤参数。
	q, status, _ = buildChangeListQuery(map[string]any{
		"application_id": "app-1", "keyword": "支付", "status": "done",
		"risk_level": "high", "change_type": "emergency", "days": 14, "limit": 20,
	})
	if status != "" || q.ApplicationID != "app-1" || q.Days != 14 || q.Limit != 20 {
		t.Fatalf("full params: %+v status=%q", q, status)
	}
	// 枚举非法。
	if _, status, reason := buildChangeListQuery(map[string]any{"status": "bogus"}); status == "" || !strings.Contains(reason, "status must be one of") {
		t.Fatalf("bad status: %q %q", status, reason)
	}
	if _, status, _ := buildChangeListQuery(map[string]any{"risk_level": "bogus"}); status == "" {
		t.Fatal("bad risk_level must be invalid")
	}
	if _, status, _ := buildChangeListQuery(map[string]any{"change_type": "bogus"}); status == "" {
		t.Fatal("bad change_type must be invalid")
	}
	// days/limit 越界。
	if _, status, _ := buildChangeListQuery(map[string]any{"days": 31}); status == "" {
		t.Fatal("days overflow must be invalid")
	}
	if _, status, _ := buildChangeListQuery(map[string]any{"limit": 21}); status == "" {
		t.Fatal("limit overflow must be invalid")
	}
}
