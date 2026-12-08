package application

import (
	"context"
	"errors"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

type fakeLogsAccountPort struct {
	accounts []string
	err      error
}

func (f *fakeLogsAccountPort) ListLogsCapableAccounts(context.Context) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.accounts, nil
}

type fakeLogsQueryPort struct {
	entries   []ResourceLogEntry
	err       error
	failOnSvc string
	calls     int
	lastInput ResourceLogQueryInput
}

func (f *fakeLogsQueryPort) SearchResourceLogs(_ context.Context, _ string, q ResourceLogQueryInput) ([]ResourceLogEntry, error) {
	f.calls++
	f.lastInput = q
	if f.err != nil {
		return nil, f.err
	}
	if f.failOnSvc != "" && q.Service == f.failOnSvc {
		return nil, errors.New("backend timeout")
	}
	out := make([]ResourceLogEntry, 0, len(f.entries))
	for _, e := range f.entries {
		e.Service = q.Service
		out = append(out, e)
	}
	return out, nil
}

func logsTestSetup(serviceNames []string) (*fakeResRepo, *fakeAppRepo) {
	repo := &fakeResRepo{rows: []domain.Resource{metricsTestResource()}}
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"app-1": {ID: "app-1", Name: "订单服务", ObservabilityServiceNames: serviceNames},
	}}
	return repo, apps
}

func newLogsSvc(repo *fakeResRepo, apps *fakeAppRepo, query ResourceLogsQueryPort, accounts LogsAccountPort) *AssetService {
	svc := NewAssetService(apps, repo, nil, nil, nil, NoopAuditRecorder{}, nil)
	svc.SetLogsQueryPorts(query, accounts)
	return svc
}

func TestResourceLogsHappyPath(t *testing.T) {
	repo, apps := logsTestSetup([]string{"order-service"})
	query := &fakeLogsQueryPort{entries: []ResourceLogEntry{
		{Timestamp: 200, Level: "ERROR", Message: "db timeout"},
		{Timestamp: 100, Level: "INFO", Message: "started"},
	}}
	svc := newLogsSvc(repo, apps, query, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	out, err := svc.QueryResourceLogs(context.Background(), "u1", "res-1", "1h", "", 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Degraded {
		t.Fatalf("must not degrade, reason=%s", out.Reason)
	}
	if len(out.Entries) != 2 {
		t.Fatalf("want 2 entries got %d", len(out.Entries))
	}
	// 合并后须按时间倒序
	if out.Entries[0].Timestamp != 200 {
		t.Fatalf("entries must sort desc by timestamp, got first ts %d", out.Entries[0].Timestamp)
	}
	if query.lastInput.AccountID != "acc-obs" || query.lastInput.Service != "order-service" {
		t.Fatalf("query input wrong: %+v", query.lastInput)
	}
}

func TestResourceLogsNoServiceName(t *testing.T) {
	repo, apps := logsTestSetup(nil)
	query := &fakeLogsQueryPort{}
	svc := newLogsSvc(repo, apps, query, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	out, _ := svc.QueryResourceLogs(context.Background(), "u1", "res-1", "1h", "", 100)
	if !out.Degraded || out.Reason != "no_service_name" {
		t.Fatalf("want no_service_name, got %+v", out)
	}
	if query.calls != 0 {
		t.Fatalf("query must not run without service name")
	}
}

func TestResourceLogsNoCapableAccount(t *testing.T) {
	repo, apps := logsTestSetup([]string{"order-service"})
	query := &fakeLogsQueryPort{}
	svc := newLogsSvc(repo, apps, query, &fakeLogsAccountPort{accounts: nil})
	out, _ := svc.QueryResourceLogs(context.Background(), "u1", "res-1", "1h", "", 100)
	if !out.Degraded || out.Reason != "no_logs_capable_account" {
		t.Fatalf("want no_logs_capable_account, got %+v", out)
	}
}

func TestResourceLogsAmbiguousAccount(t *testing.T) {
	repo, apps := logsTestSetup([]string{"order-service"})
	query := &fakeLogsQueryPort{}
	svc := newLogsSvc(repo, apps, query, &fakeLogsAccountPort{accounts: []string{"acc-1", "acc-2"}})
	out, _ := svc.QueryResourceLogs(context.Background(), "u1", "res-1", "1h", "", 100)
	if !out.Degraded || out.Reason != "ambiguous_logs_account" {
		t.Fatalf("want ambiguous_logs_account, got %+v", out)
	}
	if query.calls != 0 {
		t.Fatalf("ambiguous account must not guess")
	}
}

func TestResourceLogsMultiServiceMerge(t *testing.T) {
	repo, apps := logsTestSetup([]string{"svc-a", "svc-b"})
	query := &fakeLogsQueryPort{entries: []ResourceLogEntry{{Timestamp: 100, Message: "m"}}}
	svc := newLogsSvc(repo, apps, query, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	out, _ := svc.QueryResourceLogs(context.Background(), "u1", "res-1", "1h", "", 100)
	if query.calls != 2 {
		t.Fatalf("must query both services, got %d calls", query.calls)
	}
	services := map[string]bool{}
	for _, e := range out.Entries {
		services[e.Service] = true
	}
	if !services["svc-a"] || !services["svc-b"] {
		t.Fatalf("entries must carry source service labels: %+v", out.Entries)
	}
}

func TestResourceLogsServiceCapAndTruncation(t *testing.T) {
	repo, apps := logsTestSetup([]string{"s1", "s2", "s3", "s4"})
	query := &fakeLogsQueryPort{entries: []ResourceLogEntry{}}
	svc := newLogsSvc(repo, apps, query, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	out, _ := svc.QueryResourceLogs(context.Background(), "u1", "res-1", "1h", "", 100)
	if query.calls != 3 {
		t.Fatalf("must cap at 3 services, got %d", query.calls)
	}
	if !out.TruncatedServices {
		t.Fatalf("truncated_services must be true")
	}
}

func TestResourceLogsPartialServiceFailure(t *testing.T) {
	repo, apps := logsTestSetup([]string{"svc-a", "svc-b"})
	query := &fakeLogsQueryPort{
		entries:   []ResourceLogEntry{{Timestamp: 100, Message: "ok"}},
		failOnSvc: "svc-b",
	}
	svc := newLogsSvc(repo, apps, query, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	out, err := svc.QueryResourceLogs(context.Background(), "u1", "res-1", "1h", "", 100)
	if err != nil {
		t.Fatalf("partial failure must not error: %v", err)
	}
	if len(out.ServiceErrors) != 1 || out.ServiceErrors[0].Service != "svc-b" {
		t.Fatalf("service errors wrong: %+v", out.ServiceErrors)
	}
	if len(out.Entries) != 1 {
		t.Fatalf("healthy service entries must survive: %+v", out.Entries)
	}
}

func TestResourceLogsInvalidWindow(t *testing.T) {
	repo, apps := logsTestSetup([]string{"order-service"})
	svc := newLogsSvc(repo, apps, &fakeLogsQueryPort{}, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	_, err := svc.QueryResourceLogs(context.Background(), "u1", "res-1", "30d", "", 100)
	if err == nil {
		t.Fatalf("invalid window must error")
	}
}

func TestResourceLogsLimitEnforced(t *testing.T) {
	repo, apps := logsTestSetup([]string{"svc-a"})
	entries := make([]ResourceLogEntry, 0, 150)
	for i := 0; i < 150; i++ {
		entries = append(entries, ResourceLogEntry{Timestamp: int64(i), Message: "m"})
	}
	query := &fakeLogsQueryPort{entries: entries}
	svc := newLogsSvc(repo, apps, query, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	out, _ := svc.QueryResourceLogs(context.Background(), "u1", "res-1", "1h", "", 50)
	if len(out.Entries) != 50 {
		t.Fatalf("must truncate to limit 50, got %d", len(out.Entries))
	}
	if out.Entries[0].Timestamp != 149 {
		t.Fatalf("desc ordering must keep newest, first ts %d", out.Entries[0].Timestamp)
	}
}
