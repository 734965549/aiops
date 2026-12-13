package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// 数据库账号归属用例测试（P1-7）：确认/拒绝/人工登记工作流与审计。

type fakeAttributionRepo struct {
	cooccurrenceObs  []domain.ObservedDBAccountWorkload
	updatedStatus    string
	updatedOperator  string
	updatedID        string
	updatedRows      bool
	manualInput      domain.DBAccountAttribution
	recordedCount    int
	listItems        []domain.DBAccountAttribution
	listTotal        int64
}

func (f *fakeAttributionRepo) RecordCooccurrence(_ context.Context, observations []domain.ObservedDBAccountWorkload, _ time.Time) (int, error) {
	f.cooccurrenceObs = append(f.cooccurrenceObs, observations...)
	f.recordedCount += len(observations)
	return len(observations), nil
}

func (f *fakeAttributionRepo) UpsertManual(_ context.Context, attribution domain.DBAccountAttribution, _ time.Time) error {
	f.manualInput = attribution
	return nil
}

func (f *fakeAttributionRepo) UpdateStatus(_ context.Context, attributionID, status, operatorID, _ string, _ time.Time) (bool, error) {
	f.updatedID, f.updatedStatus, f.updatedOperator = attributionID, status, operatorID
	return f.updatedRows, nil
}

func (f *fakeAttributionRepo) GetByID(_ context.Context, _ string) (*domain.DBAccountAttribution, error) {
	return nil, nil
}

func (f *fakeAttributionRepo) List(_ context.Context, _ domain.DBAccountAttributionFilter) ([]domain.DBAccountAttribution, int64, error) {
	return f.listItems, f.listTotal, nil
}

type captureAttributionAudit struct {
	records []AuditRecord
}

func (c *captureAttributionAudit) Record(_ context.Context, rec AuditRecord) error {
	c.records = append(c.records, rec)
	return nil
}

func TestConfirmAttributionWritesAudit(t *testing.T) {
	repo := &fakeAttributionRepo{updatedRows: true}
	audit := &captureAttributionAudit{}
	svc := NewDBAccountAttributionService(repo, audit)
	if err := svc.ConfirmAttribution(context.Background(), "attr-1", "user-9", "核实为支付服务专用账号"); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if repo.updatedStatus != domain.DBAccountAttributionStatusConfirmed || repo.updatedOperator != "user-9" {
		t.Fatalf("status transition: %+v", repo)
	}
	if len(audit.records) != 1 || audit.records[0].ResourceType != "db_account_attribution" {
		t.Fatalf("confirm must audit: %+v", audit.records)
	}
	if audit.records[0].Action != AuditConfirmDBAccountAttribution {
		t.Fatalf("audit action: %+v", audit.records[0])
	}
}

func TestRejectAttributionNotFound(t *testing.T) {
	repo := &fakeAttributionRepo{updatedRows: false}
	svc := NewDBAccountAttributionService(repo, &captureAttributionAudit{})
	err := svc.RejectAttribution(context.Background(), "missing", "user-9", "")
	if err == nil {
		t.Fatalf("missing attribution must error")
	}
}

func TestRegisterManualAttributionIsConfirmedImmediately(t *testing.T) {
	repo := &fakeAttributionRepo{}
	audit := &captureAttributionAudit{}
	svc := NewDBAccountAttributionService(repo, audit)
	err := svc.RegisterManualAttribution(context.Background(), domain.DBAccountAttribution{
		IntegrationAccountID: "acc-1", InstanceID: "inst-1", AccountName: "payment_app",
		Namespace: "payment", WorkloadKind: "Deployment", WorkloadName: "payment-service",
	}, "dba-1")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if repo.manualInput.Status != domain.DBAccountAttributionStatusConfirmed {
		t.Fatalf("manual registration must be confirmed immediately: %+v", repo.manualInput)
	}
	if repo.manualInput.ConfirmedBy != "dba-1" || repo.manualInput.ConfirmedAt == nil {
		t.Fatalf("registrar is the verifier: %+v", repo.manualInput)
	}
	// 必填校验。
	err = svc.RegisterManualAttribution(context.Background(), domain.DBAccountAttribution{AccountName: "x"}, "dba-1")
	if err == nil {
		t.Fatalf("missing instance/account coordinates must error")
	}
}

func TestCooccurrenceRecordingBestEffort(t *testing.T) {
	repo := &fakeAttributionRepo{}
	svc := NewDBAccountAttributionService(repo, &captureAttributionAudit{})
	svc.RecordCooccurrence(context.Background(), []domain.ObservedDBAccountWorkload{
		{IntegrationAccountID: "acc-1", InstanceID: "inst-1", AccountName: "payment_app", Namespace: "payment", WorkloadName: "payment-service"},
	}, time.Time{})
	if repo.recordedCount != 1 {
		t.Fatalf("cooccurrence must reach repository: %d", repo.recordedCount)
	}
	// nil service / empty observations 不 panic。
	var nilSvc *DBAccountAttributionService
	nilSvc.RecordCooccurrence(context.Background(), []domain.ObservedDBAccountWorkload{{}}, time.Time{})
	svc.RecordCooccurrence(context.Background(), nil, time.Time{})
}
