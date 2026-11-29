package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
)

type recordingFiringHook struct {
	alerts []*domain.Alert
}

func (h *recordingFiringHook) OnAlertFiring(_ context.Context, alert *domain.Alert) {
	h.alerts = append(h.alerts, alert)
}

type panicFiringHook struct{}

func (h *panicFiringHook) OnAlertFiring(_ context.Context, alert *domain.Alert) {
	panic("hook exploded")
}

func firingHookTestSetup(t *testing.T) (*IngestService, IngestContext, AlertmanagerWebhook) {
	secret := "test-webhook-secret-value"
	src := &domain.AlertSource{
		ID: "prod-am", Name: "Prod AM", Type: domain.SourcePrometheusAlertmanager,
		Enabled: true, SecretHash: domain.HashWebhookSecret(secret), Environment: "prod",
	}
	sources := &fakeSourceRepo{byID: map[string]*domain.AlertSource{src.ID: src}}
	svc := newTestIngestService(newFakeAlertRepo(), &fakeEventRepo{}, sources)
	payload := AlertmanagerWebhook{
		Status: "firing",
		Alerts: []AlertmanagerAlert{{
			Status: "firing", Fingerprint: "fp-hook",
			Labels:      map[string]string{"alertname": "LongTx", "severity": "critical"},
			Annotations: map[string]string{"summary": "long tx"},
			StartsAt:    time.Now().Format(time.RFC3339),
		}},
	}
	return svc, IngestContext{SourceID: src.ID, Token: secret}, payload
}

func TestIngestFiringHookCalledOnCreateAndUpdate(t *testing.T) {
	svc, ctx, payload := firingHookTestSetup(t)
	hook := &recordingFiringHook{}
	svc.AddFiringHook(hook)

	if _, err := svc.IngestAlertmanager(context.Background(), ctx, payload); err != nil {
		t.Fatalf("first ingest: %v", err)
	}
	if len(hook.alerts) != 1 {
		t.Fatalf("hook must fire on create, got %d", len(hook.alerts))
	}
	// 重复 firing（occurrence 递增）同样触发。
	if _, err := svc.IngestAlertmanager(context.Background(), ctx, payload); err != nil {
		t.Fatalf("second ingest: %v", err)
	}
	if len(hook.alerts) != 2 {
		t.Fatalf("hook must fire on repeat firing, got %d", len(hook.alerts))
	}
	// resolved 不触发。
	payload.Alerts[0].Status = "resolved"
	payload.Status = "resolved"
	if _, err := svc.IngestAlertmanager(context.Background(), ctx, payload); err != nil {
		t.Fatalf("resolved ingest: %v", err)
	}
	if len(hook.alerts) != 2 {
		t.Fatalf("recovery must not fire hook, got %d", len(hook.alerts))
	}
}

func TestIngestFiringHookPanicDoesNotBreakIngest(t *testing.T) {
	svc, ctx, payload := firingHookTestSetup(t)
	svc.AddFiringHook(&panicFiringHook{})
	res, err := svc.IngestAlertmanager(context.Background(), ctx, payload)
	if err != nil {
		t.Fatalf("hook panic must not break ingest: %v", err)
	}
	if res.Created != 1 {
		t.Fatalf("ingest must succeed despite panic hook: %+v", res)
	}
}
