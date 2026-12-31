package change

import (
	"context"
	"errors"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	changeapp "github.com/734965549/aiops/internal/change/application"
	changedomain "github.com/734965549/aiops/internal/change/domain"
)

type fakeChangeLister struct {
	rows []changedomain.Change
	err  error
	last changeapp.Filter
}

func (f *fakeChangeLister) List(_ context.Context, filter changeapp.Filter) ([]changedomain.Change, int64, error) {
	f.last = filter
	return f.rows, int64(len(f.rows)), f.err
}

func ts(v int64) *time.Time { t := time.Unix(v, 0).UTC(); return &t }

func query() aiapp.RecentChangesQuery {
	return aiapp.RecentChangesQuery{ApplicationID: "app-1", WindowStart: 1000, WindowEnd: 2000, Limit: 20}
}

func TestCollectRecentChangesSkipsWhenNotConfigured(t *testing.T) {
	a := NewRecentChangesAdapter(nil)
	got, err := a.CollectRecentChanges(context.Background(), "u", query())
	if err != nil || got.Status != aiapp.EvidenceStatusSkipped || got.Reason == "" {
		t.Fatalf("expected skipped with reason, got %+v err %v", got, err)
	}
}

func TestCollectRecentChangesSkipsWithoutApplication(t *testing.T) {
	a := NewRecentChangesAdapter(&fakeChangeLister{})
	q := query()
	q.ApplicationID = ""
	got, _ := a.CollectRecentChanges(context.Background(), "u", q)
	if got.Status != aiapp.EvidenceStatusSkipped {
		t.Fatalf("expected skipped, got %+v", got)
	}
}

func TestCollectRecentChangesErrorDegrades(t *testing.T) {
	a := NewRecentChangesAdapter(&fakeChangeLister{err: errors.New("db down")})
	got, _ := a.CollectRecentChanges(context.Background(), "u", query())
	if got.Status != aiapp.EvidenceStatusError || got.Reason == "" {
		t.Fatalf("expected error status, got %+v", got)
	}
}

func TestCollectRecentChangesWindowAndStatusFiltering(t *testing.T) {
	fake := &fakeChangeLister{rows: []changedomain.Change{
		// 窗口内完成——应命中
		{ChangeID: "c1", ApplicationID: "app-1", Title: "命中", Status: changedomain.StatusDone, FinishedAt: ts(1500), CreatedAt: time.Unix(1400, 0)},
		// 窗口外完成——不命中
		{ChangeID: "c2", ApplicationID: "app-1", Title: "过早", Status: changedomain.StatusDone, FinishedAt: ts(500), CreatedAt: time.Unix(400, 0)},
		// draft 恒排除——即便时间在窗口内
		{ChangeID: "c3", ApplicationID: "app-1", Title: "草稿", Status: changedomain.StatusDraft, CreatedAt: time.Unix(1500, 0)},
		// cancelled 恒排除
		{ChangeID: "c4", ApplicationID: "app-1", Title: "取消", Status: changedomain.StatusCancelled, FinishedAt: ts(1500), CreatedAt: time.Unix(1500, 0)},
		// 窗口前创建但告警时仍 releasing——进行中强嫌疑，应命中
		{ChangeID: "c5", ApplicationID: "app-1", Title: "进行中", Status: changedomain.StatusReleasing, CreatedAt: time.Unix(600, 0)},
		// 窗口后创建——不命中
		{ChangeID: "c6", ApplicationID: "app-1", Title: "未来", Status: changedomain.StatusDone, FinishedAt: ts(3000), CreatedAt: time.Unix(2900, 0)},
	}}
	a := NewRecentChangesAdapter(fake)
	got, _ := a.CollectRecentChanges(context.Background(), "u", query())
	if got.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("expected ok, got %+v", got)
	}
	ids := map[string]bool{}
	for _, item := range got.Items {
		ids[item.ChangeID] = true
	}
	for _, want := range []string{"c1", "c5"} {
		if !ids[want] {
			t.Fatalf("expected %s in items, got %v", want, ids)
		}
	}
	for _, unwanted := range []string{"c2", "c3", "c4", "c6"} {
		if ids[unwanted] {
			t.Fatalf("unexpected %s in items", unwanted)
		}
	}
}

func TestCollectRecentChangesLimitTruncation(t *testing.T) {
	rows := make([]changedomain.Change, 0, 5)
	for i := 0; i < 5; i++ {
		rows = append(rows, changedomain.Change{
			ChangeID: "cx", ApplicationID: "app-1", Status: changedomain.StatusDone, FinishedAt: ts(1500), CreatedAt: time.Unix(1400, 0),
		})
	}
	a := NewRecentChangesAdapter(&fakeChangeLister{rows: rows})
	q := query()
	q.Limit = 3
	got, _ := a.CollectRecentChanges(context.Background(), "u", q)
	if len(got.Items) != 3 || !got.Truncated {
		t.Fatalf("expected 3 items truncated, got %d truncated %v", len(got.Items), got.Truncated)
	}
}

func TestCollectRecentChangesBroadQueryUsesApplicationFilter(t *testing.T) {
	fake := &fakeChangeLister{}
	a := NewRecentChangesAdapter(fake)
	_, _ = a.CollectRecentChanges(context.Background(), "u", query())
	if fake.last.Limit != recentChangesBroadLimit || fake.last.ActiveTo.Unix() != query().WindowEnd {
		t.Fatalf("expected broad window query for classification, got %+v", fake.last)
	}
}
