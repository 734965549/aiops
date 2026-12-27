package alert

import (
	"context"
	"errors"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type historyAlertRepo struct {
	*fakeAlertRepo
	rows       []alertdomain.Alert
	listErr    error
	lastFilter alertdomain.AlertFilter
	calls      int
}

func (f *historyAlertRepo) List(_ context.Context, filter alertdomain.AlertFilter) ([]alertdomain.Alert, error) {
	f.calls++
	f.lastFilter = filter
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.rows, nil
}

type historyScope struct {
	denied map[string]bool
	calls  []string
	err    error
}

func (f *historyScope) AuthorizeAlert(_ context.Context, _ string, alert *aiapp.AlertContext) error {
	if f.err != nil {
		return f.err
	}
	if alert != nil {
		f.calls = append(f.calls, alert.ID)
		if f.denied[alert.ID] {
			return apperr.New(apperr.CodePermissionDenied, "data scope denied")
		}
	}
	return nil
}

func historyAlertRow(id, resourceID string, first, last int64, labels map[string]string) alertdomain.Alert {
	recovered := time.Unix(last+10, 0).UTC()
	return alertdomain.Alert{
		ID: id, Name: "HighCPU", RuleName: "cpu-rule", Severity: alertdomain.SeverityP1,
		Status: alertdomain.StatusRecovered, ResourceID: resourceID, ResourceName: "orders-rds",
		Labels: labels, FirstSeenAt: time.Unix(first, 0).UTC(), LastSeenAt: time.Unix(last, 0).UTC(),
		RecoveredAt: &recovered,
	}
}

func TestListForResourceWindowFiltersWindowScopeAndSorts(t *testing.T) {
	repo := &historyAlertRepo{rows: []alertdomain.Alert{
		historyAlertRow("a-late", "res-1", 300, 400, nil),
		historyAlertRow("a-early", "res-1", 100, 200, nil),
		historyAlertRow("a-outside", "res-1", 10, 20, nil),
		historyAlertRow("a-cloud", "", 150, 160, map[string]string{"cloud_resource_id": "cloud-1"}),
		historyAlertRow("a-denied", "res-1", 120, 130, nil),
	}}
	scope := &historyScope{denied: map[string]bool{"a-denied": true}}
	adapter := NewReaderAdapter(repo, scope)

	alerts, err := adapter.ListForResourceWindow(context.Background(), "u-1", aiapp.AlertResourceHistoryQuery{
		ResourceID: "res-1", CloudResourceID: "cloud-1", WindowStart: 100, WindowEnd: 350, Limit: 10,
	})
	if err != nil {
		t.Fatalf("list history: %v", err)
	}
	if repo.calls != 1 {
		t.Fatalf("expected one query, got %d", repo.calls)
	}
	if refs := repo.lastFilter.ResourceRefs; len(refs) != 2 || refs[0] != "res-1" || refs[1] != "cloud-1" {
		t.Fatalf("resource refs = %+v", refs)
	}
	if len(alerts) != 3 {
		t.Fatalf("expected 3 authorized overlapping alerts, got %d: %+v", len(alerts), alerts)
	}
	if alerts[0].ID != "a-early" || alerts[1].ID != "a-cloud" || alerts[2].ID != "a-late" {
		t.Fatalf("alerts must be chronological: %+v", alerts)
	}
	for _, alert := range alerts {
		if alert.ID == "a-denied" || alert.ID == "a-outside" {
			t.Fatalf("denied/outside alert must not leak: %+v", alert)
		}
	}
}

func TestListForResourceWindowEmptyRefsAndErrors(t *testing.T) {
	repo := &historyAlertRepo{}
	adapter := NewReaderAdapter(repo, &historyScope{})
	alerts, err := adapter.ListForResourceWindow(context.Background(), "u-1", aiapp.AlertResourceHistoryQuery{WindowStart: 1, WindowEnd: 2})
	if err != nil || len(alerts) != 0 || repo.calls != 0 {
		t.Fatalf("empty refs must return empty without query: alerts=%v err=%v calls=%d", alerts, err, repo.calls)
	}
	repo.listErr = errors.New("db down")
	if _, err := adapter.ListForResourceWindow(context.Background(), "u-1", aiapp.AlertResourceHistoryQuery{ResourceID: "res-1"}); err == nil {
		t.Fatal("expected list error")
	}
	repo.listErr = nil
	repo.rows = []alertdomain.Alert{historyAlertRow("a1", "res-1", 100, 200, nil)}
	scopeErr := &historyScope{err: errors.New("scope down")}
	adapter = NewReaderAdapter(repo, scopeErr)
	if _, err := adapter.ListForResourceWindow(context.Background(), "u-1", aiapp.AlertResourceHistoryQuery{ResourceID: "res-1"}); err == nil {
		t.Fatal("non-permission scope error must fail closed")
	}
}
