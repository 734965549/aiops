package change

import (
	"context"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	changedomain "github.com/734965549/aiops/internal/change/domain"
)

func TestListAdapterWindowAndFilterPassthrough(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	lister := &fakeChangeLister{rows: []changedomain.Change{
		{ChangeID: "chg-1", Title: "支付服务升级", ChangeType: changedomain.TypeNormal,
			RiskLevel: "high", Status: changedomain.StatusDone,
			ApplicationID: "app-pay", ApplicationName: "payment-service", Version: "v2.1",
			OwnerName: "张三", CreatedAt: now.Add(-48 * time.Hour)},
	}}
	adapter := NewListAdapter(lister, 0)
	adapter.now = func() time.Time { return now }

	out, err := adapter.List(context.Background(), "u-1", aiapp.ChangeListQuery{
		ApplicationID: "app-pay", Status: "done", Days: 7, Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusOK || len(out.Changes) != 1 {
		t.Fatalf("out = %+v", out)
	}
	item := out.Changes[0]
	if item.ChangeID != "chg-1" || item.ApplicationName != "payment-service" || item.OwnerName != "张三" {
		t.Fatalf("item = %+v", item)
	}
	// 窗口重叠参数必须传递到仓储层（7 天窗口）。
	wantFrom := now.Add(-7 * 24 * time.Hour)
	if !lister.last.ActiveFrom.Equal(wantFrom) || !lister.last.ActiveTo.Equal(now) {
		t.Fatalf("window passthrough: %+v", lister.last)
	}
	if lister.last.ApplicationID != "app-pay" || lister.last.Status != "done" || lister.last.Limit != 10 {
		t.Fatalf("filter passthrough: %+v", lister.last)
	}
}

func TestListAdapterDefaultsAndError(t *testing.T) {
	lister := &fakeChangeLister{}
	adapter := NewListAdapter(lister, 0)
	out, err := adapter.List(context.Background(), "u-1", aiapp.ChangeListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusOK || len(out.Changes) != 0 {
		t.Fatalf("empty result must be ok: %+v", out)
	}
	// 错误降级为 error 观测而非 Go error。
	lister.err = context.DeadlineExceeded
	out, err = adapter.List(context.Background(), "u-1", aiapp.ChangeListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusError {
		t.Fatalf("error mapping: %+v", out)
	}
}

func TestListAdapterUnavailable(t *testing.T) {
	adapter := NewListAdapter(nil, 0)
	if _, err := adapter.List(context.Background(), "u-1", aiapp.ChangeListQuery{}); err == nil {
		t.Fatal("nil lister must be unavailable error")
	}
}
