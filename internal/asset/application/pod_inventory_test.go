package application

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

type fakePodInventorySource struct {
	targets   []PodInventoryTarget
	pods      map[string][]domain.ObservedPod
	errs      map[string]error
	listedFor []string
}

func (f *fakePodInventorySource) ListTargets(_ context.Context, accountID string) ([]PodInventoryTarget, error) {
	f.listedFor = append(f.listedFor, accountID)
	return f.targets, nil
}

func (f *fakePodInventorySource) FetchPods(_ context.Context, target PodInventoryTarget) ([]domain.ObservedPod, error) {
	if err := f.errs[target.ClusterResourceID]; err != nil {
		return nil, err
	}
	return f.pods[target.ClusterResourceID], nil
}

type fakePodVersionRepo struct {
	reconciled []domain.PodIPVersion
	observed   [][]domain.ObservedPod
	latest     time.Time
	hasLatest  bool
	purgeAt    time.Time
	reconErr   error
}

func (f *fakePodVersionRepo) ReconcileCluster(_ context.Context, base domain.PodIPVersion, observed []domain.ObservedPod, _ time.Time) (domain.PodVersionReconcileResult, error) {
	if f.reconErr != nil {
		return domain.PodVersionReconcileResult{}, f.reconErr
	}
	f.reconciled = append(f.reconciled, base)
	f.observed = append(f.observed, observed)
	return domain.PodVersionReconcileResult{Inserted: len(observed), Closed: 1}, nil
}

func (f *fakePodVersionRepo) FindByIPAt(context.Context, string, string, time.Time, time.Duration) ([]domain.PodIPVersion, error) {
	return nil, nil
}

func (f *fakePodVersionRepo) LatestObservedAt(context.Context, string) (time.Time, bool, error) {
	return f.latest, f.hasLatest, nil
}

func (f *fakePodVersionRepo) PurgeBefore(_ context.Context, cutoff time.Time) (int64, error) {
	f.purgeAt = cutoff
	return 3, nil
}

func podInventoryTarget(n int) PodInventoryTarget {
	return PodInventoryTarget{AccountID: "acc-1", Region: "cn-north-4", ClusterResourceID: fmt.Sprintf("res-%d", n), CloudClusterID: fmt.Sprintf("cluster-%d", n)}
}

func TestPodInventoryRefreshAllIsolatesClusterFailures(t *testing.T) {
	source := &fakePodInventorySource{
		targets: []PodInventoryTarget{podInventoryTarget(1), podInventoryTarget(2), podInventoryTarget(3)},
		pods: map[string][]domain.ObservedPod{
			"res-1": {{UID: "u1", IP: "10.0.0.1", Phase: "Running"}, {UID: "u2", IP: "10.0.0.2", Phase: "Running"}},
		},
		errs: map[string]error{"res-2": fmt.Errorf("wrap: %w", ErrPodInventoryForbidden), "res-3": errors.New("timeout")},
	}
	repo := &fakePodVersionRepo{}
	summary := NewPodInventoryService(source, repo, 0).RefreshAll(context.Background())
	if summary.Clusters != 3 || summary.Succeeded != 1 || summary.Forbidden != 1 || summary.Failed != 1 || summary.Inserted != 2 || summary.Closed != 1 {
		t.Fatalf("summary: %+v", summary)
	}
	if len(repo.reconciled) != 1 || repo.reconciled[0].ClusterResourceID != "res-1" || repo.reconciled[0].IntegrationAccountID != "acc-1" || repo.reconciled[0].CloudClusterID != "cluster-1" {
		t.Fatalf("a failed fetch must never reconcile (it would close every open version): %+v", repo.reconciled)
	}
}

func TestPodInventoryReconcileFailureIsCountedNotFatal(t *testing.T) {
	source := &fakePodInventorySource{targets: []PodInventoryTarget{podInventoryTarget(1)}}
	repo := &fakePodVersionRepo{reconErr: errors.New("db down")}
	summary := NewPodInventoryService(source, repo, 0).RefreshAll(context.Background())
	if summary.Failed != 1 || summary.Succeeded != 0 {
		t.Fatalf("summary: %+v", summary)
	}
}

func TestPodInventoryRefreshIfStale(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	source := &fakePodInventorySource{targets: []PodInventoryTarget{podInventoryTarget(1)}}
	repo := &fakePodVersionRepo{latest: now.Add(-30 * time.Second), hasLatest: true}
	service := NewPodInventoryService(source, repo, 0)
	service.now = func() time.Time { return now }

	if refreshed, _ := service.RefreshIfStale(context.Background(), "acc-1", time.Minute); refreshed || len(source.listedFor) != 0 {
		t.Fatalf("a fresh inventory must not be refreshed: %v %v", refreshed, source.listedFor)
	}
	repo.latest = now.Add(-5 * time.Minute)
	if refreshed, summary := service.RefreshIfStale(context.Background(), "acc-1", time.Minute); !refreshed || summary.Clusters != 1 || len(source.listedFor) != 1 || source.listedFor[0] != "acc-1" {
		t.Fatalf("a stale inventory is refreshed for that account only: %v %+v %v", refreshed, summary, source.listedFor)
	}
	repo.hasLatest = false
	if refreshed, _ := service.RefreshIfStale(context.Background(), "acc-1", time.Minute); !refreshed {
		t.Fatalf("never observed => refresh")
	}
	if refreshed, _ := service.RefreshIfStale(context.Background(), " ", time.Minute); refreshed {
		t.Fatalf("blank account must not trigger a refresh")
	}
}

func TestPodInventoryPurgeUsesRetention(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	repo := &fakePodVersionRepo{}
	service := NewPodInventoryService(&fakePodInventorySource{}, repo, 72*time.Hour)
	service.now = func() time.Time { return now }
	purged, err := service.Purge(context.Background())
	if err != nil || purged != 3 || !repo.purgeAt.Equal(now.Add(-72*time.Hour)) {
		t.Fatalf("purge cutoff: %v purged=%d err=%v", repo.purgeAt, purged, err)
	}
	if got := NewPodInventoryService(nil, nil, 0).retention; got != 7*24*time.Hour {
		t.Fatalf("default retention: %v", got)
	}
}

func TestPodInventoryNilSafety(t *testing.T) {
	var service *PodInventoryService
	if summary := service.RefreshAll(context.Background()); summary.Clusters != 0 {
		t.Fatalf("nil service: %+v", summary)
	}
	if refreshed, _ := service.RefreshIfStale(context.Background(), "a", time.Minute); refreshed {
		t.Fatalf("nil service must not refresh")
	}
	var worker *PodInventoryWorker
	worker.Start(context.Background(), time.Second)
}
