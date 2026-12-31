package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	changeapp "github.com/734965549/aiops/internal/change/application"
	huaweiobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
)

type fakeCCESnapshotClient struct {
	mu       sync.Mutex
	calls    int
	snapshot *huaweiobs.CCEClusterSnapshot
	err      error
	block    chan struct{}
	started  chan struct{}
}

func (f *fakeCCESnapshotClient) ListClusterSnapshot(context.Context, huaweiobs.AKSKCredential, huaweiobs.CCEKubeTarget) (*huaweiobs.CCEClusterSnapshot, error) {
	f.mu.Lock()
	f.calls++
	block := f.block
	started := f.started
	snapshot := f.snapshot
	err := f.err
	f.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if block != nil {
		<-block
	}
	if err != nil {
		return nil, err
	}
	return snapshot, nil
}

func (f *fakeCCESnapshotClient) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type fakeCCEPodsClient struct {
	calls atomic.Int32
	pods  []huaweiobs.K8sPod
	err   error
}

func (f *fakeCCEPodsClient) ListPods(context.Context, huaweiobs.AKSKCredential, huaweiobs.CCEKubeTarget) ([]huaweiobs.K8sPod, error) {
	f.calls.Add(1)
	if f.err != nil {
		return nil, f.err
	}
	return f.pods, nil
}
func (f *fakeCCEPodsClient) CheckPodsReadonly(context.Context, huaweiobs.AKSKCredential, huaweiobs.CCEKubeTarget) error {
	return nil
}
func (f *fakeCCEPodsClient) ListNamespaceEvents(context.Context, huaweiobs.AKSKCredential, huaweiobs.CCEKubeTarget, string) ([]huaweiobs.K8sEvent, error) {
	return nil, nil
}
func (f *fakeCCEPodsClient) ListNamespaceReplicaSets(context.Context, huaweiobs.AKSKCredential, huaweiobs.CCEKubeTarget, string) ([]huaweiobs.K8sReplicaSet, error) {
	return nil, nil
}
func (f *fakeCCEPodsClient) ListNamespacePods(context.Context, huaweiobs.AKSKCredential, huaweiobs.CCEKubeTarget, string) ([]huaweiobs.K8sPod, error) {
	return nil, nil
}

func cceCacheTestTarget() huaweiobs.CCEKubeTarget {
	return huaweiobs.CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-southwest-2", EndpointTemplate: "https://example.invalid"}
}

func TestCCEClusterSnapshotCacheTTLAndForce(t *testing.T) {
	snapshotClient := &fakeCCESnapshotClient{snapshot: &huaweiobs.CCEClusterSnapshot{
		Pods: []huaweiobs.K8sPod{{Namespace: "prod", Name: "p1"}},
	}}
	cache := newCCEClusterSnapshotCache(&fakeCCEPodsClient{}, snapshotClient, time.Hour, true)
	cred := huaweiobs.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}
	for i := 0; i < 2; i++ {
		snap, err := cache.Get(context.Background(), cred, cceCacheTestTarget(), false)
		if err != nil || len(snap.Pods) != 1 {
			t.Fatalf("get %d: snap=%+v err=%v", i, snap, err)
		}
	}
	if snapshotClient.callCount() != 1 {
		t.Fatalf("TTL cache should reuse snapshot: calls=%d", snapshotClient.callCount())
	}
	if _, err := cache.Get(context.Background(), cred, cceCacheTestTarget(), true); err != nil {
		t.Fatalf("force get: %v", err)
	}
	if snapshotClient.callCount() != 2 {
		t.Fatalf("force get should refetch: calls=%d", snapshotClient.callCount())
	}
}

func TestCCEClusterSnapshotCacheSingleflight(t *testing.T) {
	block := make(chan struct{})
	started := make(chan struct{}, 1)
	snapshotClient := &fakeCCESnapshotClient{
		snapshot: &huaweiobs.CCEClusterSnapshot{Pods: []huaweiobs.K8sPod{{Name: "p1"}}},
		block:    block, started: started,
	}
	cache := newCCEClusterSnapshotCache(&fakeCCEPodsClient{}, snapshotClient, time.Hour, true)
	cred := huaweiobs.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, err := cache.Get(context.Background(), cred, cceCacheTestTarget(), true)
			results <- err
		}()
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("snapshot fetch did not start")
	}
	time.Sleep(20 * time.Millisecond)
	close(block)
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatalf("concurrent get err: %v", err)
		}
	}
	if snapshotClient.callCount() != 1 {
		t.Fatalf("concurrent gets should coalesce: calls=%d", snapshotClient.callCount())
	}
}

func TestCCEClusterSnapshotCacheFailureKeepsPreviousSnapshot(t *testing.T) {
	snapshotClient := &fakeCCESnapshotClient{snapshot: &huaweiobs.CCEClusterSnapshot{Pods: []huaweiobs.K8sPod{{Name: "p1"}}}}
	cache := newCCEClusterSnapshotCache(&fakeCCEPodsClient{}, snapshotClient, time.Hour, true)
	cred := huaweiobs.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}
	if _, err := cache.Get(context.Background(), cred, cceCacheTestTarget(), true); err != nil {
		t.Fatalf("initial get: %v", err)
	}
	snapshotClient.mu.Lock()
	snapshotClient.err = errors.New("429 rate limited")
	snapshotClient.mu.Unlock()
	if _, err := cache.Get(context.Background(), cred, cceCacheTestTarget(), true); err == nil {
		t.Fatal("expected error on failed fetch")
	}
	// 失败不覆盖旧快照：TTL 内后续非强制读取仍返回上一轮结果且不再请求。
	snap, err := cache.Get(context.Background(), cred, cceCacheTestTarget(), false)
	if err != nil || snap == nil || len(snap.Pods) != 1 {
		t.Fatalf("cached snapshot lost after failure: snap=%+v err=%v", snap, err)
	}
	if snapshotClient.callCount() != 2 {
		t.Fatalf("calls = %d, want 2", snapshotClient.callCount())
	}
}

func TestCCEClusterSnapshotCachePodsOnlyMode(t *testing.T) {
	podsClient := &fakeCCEPodsClient{pods: []huaweiobs.K8sPod{{Name: "p1"}}}
	snapshotClient := &fakeCCESnapshotClient{snapshot: &huaweiobs.CCEClusterSnapshot{}}
	cache := newCCEClusterSnapshotCache(podsClient, snapshotClient, time.Hour, false)
	snap, err := cache.Get(context.Background(), huaweiobs.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}, cceCacheTestTarget(), false)
	if err != nil || len(snap.Pods) != 1 {
		t.Fatalf("pods-only snapshot = %+v err=%v", snap, err)
	}
	if snapshotClient.callCount() != 0 || podsClient.calls.Load() != 1 {
		t.Fatalf("snapshot calls=%d pods calls=%d", snapshotClient.callCount(), podsClient.calls.Load())
	}
}

func TestChangeSnapshotFromKubeMapsFieldsAndDigests(t *testing.T) {
	snapshot := &huaweiobs.CCEClusterSnapshot{
		Pods: []huaweiobs.K8sPod{
			{Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "order", ImageDigests: []string{"sha256:bbb"}},
			{Namespace: "prod", WorkloadKind: "StatefulSet", WorkloadName: "mysql", ImageDigests: []string{"sha256:mmm"}},
		},
		ReplicaSets: []huaweiobs.K8sReplicaSet{
			{Namespace: "prod", Name: "order-rs-11", Deployment: "order", Revision: "11", CreatedAtUnix: 1796260000, Desired: 2, Ready: 1, Images: []string{"repo/app:v2"}, RestartedAt: "2026-12-02T08:00:00Z"},
		},
		Deployments:  []huaweiobs.K8sWorkload{{Kind: "Deployment", Namespace: "prod", Name: "order", Images: []string{"repo/app:v2"}, Desired: 2, Ready: 1, FailedReason: "ProgressDeadlineExceeded", CreatedAt: time.Unix(1796000000, 0).UTC()}},
		StatefulSets: []huaweiobs.K8sWorkload{{Kind: "StatefulSet", Namespace: "prod", Name: "mysql", Images: []string{"repo/mysql:8.0"}, Desired: 2, Ready: 2}},
		DaemonSets:   []huaweiobs.K8sWorkload{{Kind: "DaemonSet", Namespace: "kube-system", Name: "agent", Images: []string{"repo/agent:1"}, Desired: 3, Ready: 3}},
	}
	mapped := changeSnapshotFromKube(snapshot)
	if len(mapped.ReplicaSets) != 1 || mapped.ReplicaSets[0].CreatedAt.IsZero() || mapped.ReplicaSets[0].Revision != "11" {
		t.Fatalf("mapped replicasets = %+v", mapped.ReplicaSets)
	}
	if len(mapped.Workloads) != 3 {
		t.Fatalf("mapped workloads = %d, want 3", len(mapped.Workloads))
	}
	byKind := map[string]changeapp.ObservedWorkload{}
	for _, wl := range mapped.Workloads {
		byKind[wl.Kind] = wl
	}
	if dep := byKind["Deployment"]; len(dep.ImageDigests) != 1 || dep.ImageDigests[0] != "sha256:bbb" || dep.FailedReason != "ProgressDeadlineExceeded" {
		t.Fatalf("mapped deployment = %+v", dep)
	}
	if st := byKind["StatefulSet"]; len(st.ImageDigests) != 1 || st.ImageDigests[0] != "sha256:mmm" {
		t.Fatalf("mapped statefulset = %+v", st)
	}
	if ds := byKind["DaemonSet"]; ds.Desired != 3 || ds.Ready != 3 {
		t.Fatalf("mapped daemonset = %+v", ds)
	}
}
