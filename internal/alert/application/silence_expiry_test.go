package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
)

func TestExpireSilencesRestoresExpired(t *testing.T) {
	alerts := newFakeAlertRepo()
	svc := NewAlertService(alerts, &fakeEventRepo{}, nil, NoopAuditRecorder{})
	now := time.Now()
	past := now.Add(-time.Minute)
	future := now.Add(time.Hour)

	// 到期静默——应恢复
	expired := &domain.Alert{
		ID: "al-expired", Name: "到期", Severity: domain.SeverityP1, Status: domain.StatusSilenced,
		SilencedUntil: &past, CreatedAt: now, UpdatedAt: now,
	}
	// 未到期静默——不动
	active := &domain.Alert{
		ID: "al-active", Name: "未到期", Severity: domain.SeverityP1, Status: domain.StatusSilenced,
		SilencedUntil: &future, CreatedAt: now, UpdatedAt: now,
	}
	// 非静默状态——不动
	normal := &domain.Alert{
		ID: "al-normal", Name: "普通", Severity: domain.SeverityP1, Status: domain.StatusNew,
		CreatedAt: now, UpdatedAt: now,
	}
	for _, a := range []*domain.Alert{expired, active, normal} {
		alerts.byID[a.ID] = a
	}

	restored, err := svc.ExpireSilences(context.Background(), now)
	if err != nil {
		t.Fatalf("expire: %v", err)
	}
	if restored != 1 {
		t.Fatalf("restored = %d, want 1", restored)
	}
	if alerts.byID["al-expired"].Status != domain.StatusNew {
		t.Fatalf("expired status = %s", alerts.byID["al-expired"].Status)
	}
	if alerts.byID["al-expired"].SilencedUntil != nil {
		t.Fatal("expired silenced_until must be cleared")
	}
	if alerts.byID["al-active"].Status != domain.StatusSilenced {
		t.Fatalf("active silence must stay: %s", alerts.byID["al-active"].Status)
	}
	if alerts.byID["al-normal"].Status != domain.StatusNew {
		t.Fatalf("normal untouched: %s", alerts.byID["al-normal"].Status)
	}
}

func TestExpireSilencesSkipsNonSilencedTransition(t *testing.T) {
	alerts := newFakeAlertRepo()
	svc := NewAlertService(alerts, &fakeEventRepo{}, nil, NoopAuditRecorder{})
	now := time.Now()
	past := now.Add(-time.Minute)
	// 静默期内外部 resolved——状态已变，worker 不动
	recovered := &domain.Alert{
		ID: "al-rec", Name: "已恢复", Severity: domain.SeverityP1, Status: domain.StatusRecovered,
		SilencedUntil: &past, CreatedAt: now, UpdatedAt: now,
	}
	alerts.byID[recovered.ID] = recovered

	restored, err := svc.ExpireSilences(context.Background(), now)
	if err != nil {
		t.Fatalf("expire: %v", err)
	}
	// recovered 不是 silenced 状态不会被查询命中；即使命中 CanUnsilence 也拒绝。
	if restored != 0 {
		t.Fatalf("restored = %d, want 0", restored)
	}
	if alerts.byID["al-rec"].Status != domain.StatusRecovered {
		t.Fatalf("recovered untouched: %s", alerts.byID["al-rec"].Status)
	}
}

func TestSilenceExpiryWorkerTick(t *testing.T) {
	alerts := newFakeAlertRepo()
	svc := NewAlertService(alerts, &fakeEventRepo{}, nil, NoopAuditRecorder{})
	now := time.Now()
	past := now.Add(-time.Minute)
	alerts.byID["al-1"] = &domain.Alert{
		ID: "al-1", Name: "到期", Severity: domain.SeverityP1, Status: domain.StatusSilenced,
		SilencedUntil: &past, CreatedAt: now, UpdatedAt: now,
	}
	worker := NewSilenceExpiryWorker(svc, time.Hour) // 长间隔——只测 tick
	worker.tick(context.Background())
	if alerts.byID["al-1"].Status != domain.StatusNew {
		t.Fatalf("worker tick must restore: %s", alerts.byID["al-1"].Status)
	}
}
