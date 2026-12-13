package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

type fakeServiceWorkloadScanner struct {
	observations []domain.ObservedServiceWorkload
	err          error
	window       time.Duration
}

func (f *fakeServiceWorkloadScanner) ScanServiceWorkloads(_ context.Context, window time.Duration) ([]domain.ObservedServiceWorkload, error) {
	f.window = window
	return f.observations, f.err
}

type fakeBindingRepo struct {
	recorded  []domain.ObservedServiceWorkload
	at        time.Time
	purgeAt   time.Time
	recordErr error
}

func (f *fakeBindingRepo) RecordObservations(_ context.Context, observations []domain.ObservedServiceWorkload, at time.Time) (int, error) {
	f.recorded, f.at = observations, at
	return len(domain.AggregateBindableObservations(observations)), f.recordErr
}

func (f *fakeBindingRepo) ListByWorkload(context.Context, string, string, string, time.Time) ([]domain.ServiceWorkloadBinding, error) {
	return nil, nil
}

func (f *fakeBindingRepo) ListByServiceName(context.Context, string, time.Time) ([]domain.ServiceWorkloadBinding, error) {
	return nil, nil
}

func (f *fakeBindingRepo) PurgeBefore(_ context.Context, cutoff time.Time) (int64, error) {
	f.purgeAt = cutoff
	return 2, nil
}

func TestServiceBindingScanOnceSummarisesBindableAndMissing(t *testing.T) {
	scanner := &fakeServiceWorkloadScanner{observations: []domain.ObservedServiceWorkload{
		{AccountID: "a", ServiceName: "usage", Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "usage-collector", Count: 5},
		{AccountID: "a", ServiceName: "vm-service", Count: 3},
		{AccountID: "a", ServiceName: "orphan", Namespace: "x", Count: 1},
	}}
	repo := &fakeBindingRepo{}
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	service := NewServiceBindingService(scanner, repo, 0, 0)
	service.now = func() time.Time { return now }
	summary, err := service.ScanOnce(context.Background())
	if err != nil || summary.Observed != 3 || summary.Bindable != 1 || summary.Missing != 2 || summary.Recorded != 1 {
		t.Fatalf("summary: %+v err=%v", summary, err)
	}
	if scanner.window != time.Hour || !repo.at.Equal(now) {
		t.Fatalf("default window and observation time: window=%v at=%v", scanner.window, repo.at)
	}
}

func TestServiceBindingScanFailureWritesNothing(t *testing.T) {
	repo := &fakeBindingRepo{}
	service := NewServiceBindingService(&fakeServiceWorkloadScanner{err: errors.New("signoz down")}, repo, 0, 0)
	if _, err := service.ScanOnce(context.Background()); err == nil || repo.recorded != nil {
		t.Fatalf("a failed scan must not record anything: err=%v recorded=%+v", err, repo.recorded)
	}
}

func TestServiceBindingPurgeAndNilSafety(t *testing.T) {
	repo := &fakeBindingRepo{}
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	service := NewServiceBindingService(nil, repo, time.Hour, 48*time.Hour)
	service.now = func() time.Time { return now }
	if purged, err := service.Purge(context.Background()); err != nil || purged != 2 || !repo.purgeAt.Equal(now.Add(-48*time.Hour)) {
		t.Fatalf("purge cutoff: %v purged=%d err=%v", repo.purgeAt, purged, err)
	}
	if NewServiceBindingService(nil, nil, 0, 0).retention != 14*24*time.Hour {
		t.Fatalf("default retention")
	}
	var nilService *ServiceBindingService
	if summary, err := nilService.ScanOnce(context.Background()); err != nil || summary.Observed != 0 {
		t.Fatalf("nil service: %+v %v", summary, err)
	}
	var nilWorker *ServiceBindingWorker
	nilWorker.Start(context.Background(), time.Second)
}
