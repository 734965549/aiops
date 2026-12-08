package application

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeSource struct {
	count int64
	items []Item
	err   error
}

func (f *fakeSource) Count(context.Context, string) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	return f.count, nil
}

func (f *fakeSource) List(_ context.Context, _ string, limit int) ([]Item, error) {
	if f.err != nil {
		return nil, f.err
	}
	if len(f.items) > limit {
		return f.items[:limit], nil
	}
	return f.items, nil
}

func TestSummaryAggregates(t *testing.T) {
	svc := NewService()
	svc.RegisterSource(CategoryApproval, &fakeSource{count: 3})
	svc.RegisterSource(CategoryExecution, &fakeSource{count: 2})
	svc.RegisterSource(CategoryAlert, &fakeSource{count: 5})
	svc.RegisterSource(CategoryTicket, &fakeSource{count: 1})
	svc.RegisterSource(CategoryMine, &fakeSource{count: 4})
	out := svc.Summary(context.Background(), "u-1")
	if out.PendingApprovals != 3 || out.PendingExecutions != 2 || out.ActiveAlerts != 5 || out.MyTickets != 1 {
		t.Fatalf("summary counts wrong: %+v", out)
	}
	// total 不含 mine（informational）。
	if out.Total != 11 {
		t.Fatalf("total must exclude mine, got %d", out.Total)
	}
	if out.MyApprovals != 4 {
		t.Fatalf("mine count wrong: %d", out.MyApprovals)
	}
}

func TestSummaryDegradesOnSourceFailure(t *testing.T) {
	svc := NewService()
	svc.RegisterSource(CategoryApproval, &fakeSource{err: errors.New("db down")})
	svc.RegisterSource(CategoryAlert, &fakeSource{count: 2})
	out := svc.Summary(context.Background(), "u-1")
	if out.PendingApprovals != 0 {
		t.Fatal("failed source must degrade to 0")
	}
	if out.ActiveAlerts != 2 {
		t.Fatal("healthy source must still count")
	}
}

func TestListUnknownCategoryEmpty(t *testing.T) {
	svc := NewService()
	items, err := svc.List(context.Background(), "u-1", "nonexist", 20)
	if err != nil || len(items) != 0 {
		t.Fatalf("unknown category must return empty: %v %v", items, err)
	}
}

func TestListLimitCap(t *testing.T) {
	svc := NewService()
	var gotLimit int
	src := &capSource{limit: &gotLimit}
	svc.RegisterSource(CategoryApproval, src)
	_, _ = svc.List(context.Background(), "u-1", "approval", 999)
	if gotLimit != 20 {
		t.Fatalf("limit must cap to 20, got %d", gotLimit)
	}
}

type capSource struct{ limit *int }

func (c *capSource) Count(context.Context, string) (int64, error) { return 0, nil }
func (c *capSource) List(_ context.Context, _ string, limit int) ([]Item, error) {
	*c.limit = limit
	return []Item{{Category: CategoryApproval, ObjectID: "x", Title: "t", CreatedAt: time.Now()}}, nil
}
