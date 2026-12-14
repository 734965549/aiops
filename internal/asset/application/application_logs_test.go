package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

func newAppLogsSvc(apps *fakeAppRepo, repo *fakeResRepo, query ResourceLogsQueryPort, accounts LogsAccountPort) *AssetService {
	svc := NewAssetService(apps, repo, nil, nil, nil, NoopAuditRecorder{}, nil)
	svc.SetLogsQueryPorts(query, accounts)
	return svc
}

func appLogsTestApps(serviceNames []string) *fakeAppRepo {
	return &fakeAppRepo{apps: map[string]domain.Application{
		"app-1": {ID: "app-1", Name: "订单服务", ObservabilityServiceNames: serviceNames},
	}}
}

func TestApplicationLogsHappyPath(t *testing.T) {
	apps := appLogsTestApps([]string{"order-service", "order-worker"})
	query := &fakeLogsQueryPort{entries: []ResourceLogEntry{
		{Timestamp: 100, Level: "INFO", Message: "started"},
		{Timestamp: 200, Level: "ERROR", Message: "db timeout"},
	}}
	svc := newAppLogsSvc(apps, &fakeResRepo{}, query, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	out, err := svc.QueryApplicationLogs(context.Background(), "u1", "app-1", "6h", "timeout", 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Degraded {
		t.Fatalf("must not degrade, reason=%s", out.Reason)
	}
	if out.ApplicationID != "app-1" || out.Window != "6h" {
		t.Fatalf("subject/window wrong: %+v", out)
	}
	// 两服务各返回 2 条合并 4 条，按时间倒序
	if len(out.Entries) != 4 {
		t.Fatalf("want 4 merged entries got %d", len(out.Entries))
	}
	if out.Entries[0].Timestamp != 200 {
		t.Fatalf("entries must sort desc, got first ts %d", out.Entries[0].Timestamp)
	}
	if query.lastInput.AccountID != "acc-obs" || query.lastInput.Keyword != "timeout" {
		t.Fatalf("query input wrong: %+v", query.lastInput)
	}
}

func TestApplicationLogsNoServiceName(t *testing.T) {
	apps := appLogsTestApps(nil)
	svc := newAppLogsSvc(apps, &fakeResRepo{}, &fakeLogsQueryPort{}, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	out, err := svc.QueryApplicationLogs(context.Background(), "u1", "app-1", "", "", 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.Degraded || out.Reason != "no_service_name" {
		t.Fatalf("want no_service_name degradation, got %+v", out)
	}
	if out.Window != "1h" {
		t.Fatalf("default window must be 1h, got %s", out.Window)
	}
}

func TestApplicationLogsNoLogsCapableAccount(t *testing.T) {
	apps := appLogsTestApps([]string{"order-service"})
	svc := newAppLogsSvc(apps, &fakeResRepo{}, &fakeLogsQueryPort{}, &fakeLogsAccountPort{accounts: nil})
	out, err := svc.QueryApplicationLogs(context.Background(), "u1", "app-1", "1h", "", 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.Degraded || out.Reason != "no_logs_capable_account" {
		t.Fatalf("want no_logs_capable_account, got %+v", out)
	}
}

func TestApplicationLogsAmbiguousAccount(t *testing.T) {
	apps := appLogsTestApps([]string{"order-service"})
	svc := newAppLogsSvc(apps, &fakeResRepo{}, &fakeLogsQueryPort{}, &fakeLogsAccountPort{accounts: []string{"a1", "a2"}})
	out, err := svc.QueryApplicationLogs(context.Background(), "u1", "app-1", "1h", "", 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.Degraded || out.Reason != "ambiguous_logs_account" {
		t.Fatalf("want ambiguous_logs_account, got %+v", out)
	}
}

func TestApplicationLogsAppMissingIsError(t *testing.T) {
	svc := newAppLogsSvc(&fakeAppRepo{apps: map[string]domain.Application{}}, &fakeResRepo{}, &fakeLogsQueryPort{}, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	_, err := svc.QueryApplicationLogs(context.Background(), "u1", "app-missing", "1h", "", 100)
	if err == nil {
		t.Fatal("missing application must be an error, not degradation")
	}
	if apperr.FromError(err).Code != apperr.CodeNotFound {
		t.Fatalf("want 404 not_found, got %v", apperr.FromError(err).Code)
	}
}

func TestApplicationLogsTruncatedServices(t *testing.T) {
	apps := appLogsTestApps([]string{"svc-1", "svc-2", "svc-3", "svc-4"})
	query := &fakeLogsQueryPort{}
	svc := newAppLogsSvc(apps, &fakeResRepo{}, query, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	out, err := svc.QueryApplicationLogs(context.Background(), "u1", "app-1", "1h", "", 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.TruncatedServices {
		t.Fatal("4 service names must truncate to 3 with flag")
	}
	if query.calls != 3 {
		t.Fatalf("want exactly 3 service queries got %d", query.calls)
	}
}

func TestApplicationLogsServiceFailureNotBlocking(t *testing.T) {
	apps := appLogsTestApps([]string{"svc-good", "svc-bad"})
	query := &fakeLogsQueryPort{
		failOnSvc: "svc-bad",
		entries:   []ResourceLogEntry{{Timestamp: 100, Level: "INFO", Message: "ok"}},
	}
	svc := newAppLogsSvc(apps, &fakeResRepo{}, query, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	out, err := svc.QueryApplicationLogs(context.Background(), "u1", "app-1", "1h", "", 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Degraded {
		t.Fatal("single service failure must not degrade whole result")
	}
	if len(out.ServiceErrors) != 1 || out.ServiceErrors[0].Service != "svc-bad" {
		t.Fatalf("service errors wrong: %+v", out.ServiceErrors)
	}
	if len(out.Entries) != 1 {
		t.Fatalf("good service entries must survive, got %d", len(out.Entries))
	}
}

func TestApplicationLogsInvalidWindow(t *testing.T) {
	apps := appLogsTestApps([]string{"order-service"})
	svc := newAppLogsSvc(apps, &fakeResRepo{}, &fakeLogsQueryPort{}, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	_, err := svc.QueryApplicationLogs(context.Background(), "u1", "app-1", "7d", "", 100)
	if err == nil || apperr.FromError(err).Code != apperr.CodeInvalidArgument {
		t.Fatalf("invalid window must be invalid_argument, got %v", err)
	}
}

func TestApplicationLogsLimitCapped(t *testing.T) {
	apps := appLogsTestApps([]string{"order-service"})
	query := &fakeLogsQueryPort{}
	svc := newAppLogsSvc(apps, &fakeResRepo{}, query, &fakeLogsAccountPort{accounts: []string{"acc-obs"}})
	if _, err := svc.QueryApplicationLogs(context.Background(), "u1", "app-1", "1h", "", 999); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if query.lastInput.Limit != maxResourceLogLimit {
		t.Fatalf("limit must cap at %d, got %d", maxResourceLogLimit, query.lastInput.Limit)
	}
}

func TestApplicationLogsNilPortsUnavailable(t *testing.T) {
	svc := NewAssetService(appLogsTestApps([]string{"svc"}), &fakeResRepo{}, nil, nil, nil, NoopAuditRecorder{}, nil)
	if _, err := svc.QueryApplicationLogs(context.Background(), "u1", "app-1", "1h", "", 100); err == nil {
		t.Fatal("nil ports must be unavailable error")
	}
}
