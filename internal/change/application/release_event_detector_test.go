package application

import (
	"testing"
	"time"

	"github.com/734965549/aiops/internal/change/domain"
)

func dsTestTarget() ReleaseEventTarget {
	return ReleaseEventTarget{
		AccountID: "acc-1", Region: "cn-southwest-2",
		ClusterResourceID: "res-cluster-1", CloudClusterID: "cluster-1",
	}
}

func dsDeployment(images []string, digests []string, desired, ready int32, failed string) ObservedWorkload {
	return ObservedWorkload{
		Kind: workloadKindDeployment, Namespace: "prod", Name: "order",
		Images: images, ImageDigests: digests, Desired: desired, Ready: ready, FailedReason: failed,
		CreatedAt: time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC),
	}
}

func dsReplicaSet(name, rev string, images []string, created time.Time, desired, ready int32, restartedAt string) ObservedReplicaSet {
	return ObservedReplicaSet{
		Namespace: "prod", Name: name, Deployment: "order", Revision: rev, Images: images,
		CreatedAt: created, Desired: desired, Ready: ready, RestartedAt: restartedAt,
	}
}

func dsPrev(rev string, images []string, digests []string) domain.ReleaseWorkloadState {
	return domain.ReleaseWorkloadState{
		IntegrationAccountID: "acc-1", Region: "cn-southwest-2", CloudClusterID: "cluster-1",
		Namespace: "prod", WorkloadKind: workloadKindDeployment, WorkloadName: "order",
		ActiveRevision: rev, ActiveReplicaSet: "order-rs-" + rev, Images: images, ImageDigests: digests,
		ObservedAt: time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC),
	}
}

func dsDetect(prev []domain.ReleaseWorkloadState, snap *ReleaseClusterSnapshot, at time.Time) ReleaseDetection {
	return DetectReleaseEvents(ReleaseDetectInput{
		Target: dsTestTarget(), ObservedAt: at, Previous: prev, Snapshot: snap,
	})
}

func TestDetectDeploymentImageChangeIsRelease(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	newCreated := time.Date(2026, 12, 2, 9, 58, 0, 0, time.UTC)
	snap := &ReleaseClusterSnapshot{
		Workloads: []ObservedWorkload{dsDeployment([]string{"repo/app:v2"}, []string{"docker-pullable://repo/app@sha256:bbb"}, 3, 3, "")},
		ReplicaSets: []ObservedReplicaSet{
			dsReplicaSet("order-rs-11", "11", []string{"repo/app:v2"}, newCreated, 3, 3, ""),
			dsReplicaSet("order-rs-10", "10", []string{"repo/app:v1"}, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), 0, 0, ""),
		},
	}
	det := dsDetect([]domain.ReleaseWorkloadState{dsPrev("10", []string{"repo/app:v1"}, []string{"sha256:aaa"})}, snap, now)
	if len(det.Events) != 1 {
		t.Fatalf("events = %d, want 1", len(det.Events))
	}
	ev := det.Events[0]
	if ev.Kind != domain.ReleaseKindRelease || ev.Status != domain.ReleaseStatusSuccess {
		t.Fatalf("event kind/status = %s/%s, want release/success", ev.Kind, ev.Status)
	}
	if !ev.StartedAt.Equal(newCreated) {
		t.Fatalf("started_at = %v, want new rs created %v", ev.StartedAt, newCreated)
	}
	if len(ev.ImagesBefore) != 1 || ev.ImagesBefore[0] != "repo/app:v1" || ev.ImagesAfter[0] != "repo/app:v2" {
		t.Fatalf("images = %v -> %v", ev.ImagesBefore, ev.ImagesAfter)
	}
	if ev.FinishedAt == nil || !ev.FinishedAt.Equal(now) {
		t.Fatalf("finished_at = %v, want observedAt %v", ev.FinishedAt, now)
	}
	if ev.ExternalID != "cce:cluster-1:prod:Deployment:order:rev:11" {
		t.Fatalf("external_id = %q", ev.ExternalID)
	}
	if len(det.States) != 1 || det.States[0].ActiveRevision != "11" || det.States[0].ActiveReplicaSet != "order-rs-11" {
		t.Fatalf("state = %+v", det.States)
	}
}

func TestDetectDeploymentRollbackUsesSwitchTime(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	oldCreated := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	snap := &ReleaseClusterSnapshot{
		Workloads: []ObservedWorkload{dsDeployment([]string{"repo/app:v1"}, nil, 2, 1, "")},
		ReplicaSets: []ObservedReplicaSet{
			dsReplicaSet("order-rs-10", "10", []string{"repo/app:v1"}, oldCreated, 2, 1, ""),
			dsReplicaSet("order-rs-11", "11", []string{"repo/app:v2"}, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), 0, 0, ""),
		},
	}
	det := dsDetect([]domain.ReleaseWorkloadState{dsPrev("11", []string{"repo/app:v2"}, nil)}, snap, now)
	if len(det.Events) != 1 {
		t.Fatalf("events = %d, want 1", len(det.Events))
	}
	ev := det.Events[0]
	if ev.Kind != domain.ReleaseKindRollback {
		t.Fatalf("kind = %s, want rollback", ev.Kind)
	}
	if !ev.StartedAt.Equal(now) {
		t.Fatalf("rollback started_at = %v, want observedAt %v (not old RS creation)", ev.StartedAt, now)
	}
	if ev.Status != domain.ReleaseStatusRunning {
		t.Fatalf("status = %s, want running while not all ready", ev.Status)
	}
	if ev.ImagesBefore[0] != "repo/app:v2" || ev.ImagesAfter[0] != "repo/app:v1" {
		t.Fatalf("images = %v -> %v", ev.ImagesBefore, ev.ImagesAfter)
	}
}

func TestDetectDeploymentRestartVsConfig(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	newCreated := time.Date(2026, 12, 2, 9, 55, 0, 0, time.UTC)
	rsList := func(restartedAt string) []ObservedReplicaSet {
		return []ObservedReplicaSet{
			dsReplicaSet("order-rs-11", "11", []string{"repo/app:v1"}, newCreated, 1, 1, restartedAt),
			dsReplicaSet("order-rs-10", "10", []string{"repo/app:v1"}, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), 0, 0, ""),
		}
	}
	prev := []domain.ReleaseWorkloadState{dsPrev("10", []string{"repo/app:v1"}, nil)}

	restart := dsDetect(prev, &ReleaseClusterSnapshot{
		Workloads:   []ObservedWorkload{dsDeployment([]string{"repo/app:v1"}, nil, 1, 1, "")},
		ReplicaSets: rsList("2026-12-02T09:55:00Z"),
	}, now)
	if len(restart.Events) != 1 || restart.Events[0].Kind != domain.ReleaseKindRestart {
		t.Fatalf("restart events = %+v, want 1 restart", restart.Events)
	}
	config := dsDetect(prev, &ReleaseClusterSnapshot{
		Workloads:   []ObservedWorkload{dsDeployment([]string{"repo/app:v1"}, nil, 1, 1, "")},
		ReplicaSets: rsList(""),
	}, now)
	if len(config.Events) != 1 || config.Events[0].Kind != domain.ReleaseKindConfig {
		t.Fatalf("config events = %+v, want 1 config", config.Events)
	}
}

func TestDetectDeploymentScalingOnlyProducesNoEvent(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	snap := &ReleaseClusterSnapshot{
		Workloads: []ObservedWorkload{dsDeployment([]string{"repo/app:v1"}, []string{"sha256:aaa"}, 5, 5, "")},
		ReplicaSets: []ObservedReplicaSet{
			dsReplicaSet("order-rs-10", "10", []string{"repo/app:v1"}, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), 5, 5, ""),
		},
	}
	prev := []domain.ReleaseWorkloadState{dsPrev("10", []string{"repo/app:v1"}, []string{"sha256:aaa"})}
	det := dsDetect(prev, snap, now)
	if len(det.Events) != 0 {
		t.Fatalf("scaling events = %+v, want none", det.Events)
	}
}

func TestDetectDeploymentFixedTagDigestChangeIsRelease(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	snap := &ReleaseClusterSnapshot{
		Workloads: []ObservedWorkload{dsDeployment([]string{"repo/app:latest"}, []string{"docker://repo/app@sha256:bbb"}, 2, 2, "")},
		ReplicaSets: []ObservedReplicaSet{
			dsReplicaSet("order-rs-10", "10", []string{"repo/app:latest"}, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), 2, 2, ""),
		},
	}
	prev := []domain.ReleaseWorkloadState{dsPrev("10", []string{"repo/app:latest"}, []string{"sha256:aaa"})}
	det := dsDetect(prev, snap, now)
	if len(det.Events) != 1 {
		t.Fatalf("events = %+v, want 1 digest change release", det.Events)
	}
	if det.Events[0].Kind != domain.ReleaseKindRelease {
		t.Fatalf("kind = %s, want release", det.Events[0].Kind)
	}
}

func TestDetectDeploymentDigestRolloutTransientIsNotRelease(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	snap := &ReleaseClusterSnapshot{
		Workloads: []ObservedWorkload{dsDeployment([]string{"repo/app:v2"}, []string{"sha256:bbb"}, 2, 2, "")},
		ReplicaSets: []ObservedReplicaSet{
			dsReplicaSet("order-rs-11", "11", []string{"repo/app:v2"}, time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC), 2, 2, ""),
		},
	}
	// 上一轮滚动中同时存在旧/新 Pod 摘要 {aaa,bbb}，本轮收敛为 {bbb}：有交集，不是固定标签换版本。
	prev := []domain.ReleaseWorkloadState{dsPrev("11", []string{"repo/app:v2"}, []string{"sha256:aaa", "sha256:bbb"})}
	det := dsDetect(prev, snap, now)
	if len(det.Events) != 0 {
		t.Fatalf("rollout transient digest events = %+v, want none", det.Events)
	}
}

func TestDetectDeploymentFirstObservationBackfillsHistory(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	c1 := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	c2 := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	c3 := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	snap := &ReleaseClusterSnapshot{
		Workloads: []ObservedWorkload{dsDeployment([]string{"repo/app:v3"}, nil, 1, 1, "")},
		ReplicaSets: []ObservedReplicaSet{
			dsReplicaSet("order-rs-9", "9", []string{"repo/app:v1"}, c1, 0, 0, ""),
			dsReplicaSet("order-rs-10", "10", []string{"repo/app:v2"}, c2, 0, 0, ""),
			dsReplicaSet("order-rs-11", "11", []string{"repo/app:v3"}, c3, 1, 1, ""),
		},
	}
	det := dsDetect(nil, snap, now)
	if len(det.Events) != 2 {
		t.Fatalf("backfill events = %d, want 2", len(det.Events))
	}
	if det.Events[0].ExternalID != "cce:cluster-1:prod:Deployment:order:rev:10" || !det.Events[0].StartedAt.Equal(c2) {
		t.Fatalf("first backfill = %+v", det.Events[0])
	}
	if det.Events[1].ExternalID != "cce:cluster-1:prod:Deployment:order:rev:11" || !det.Events[1].StartedAt.Equal(c3) {
		t.Fatalf("second backfill = %+v", det.Events[1])
	}
	if det.Events[0].Status != domain.ReleaseStatusSuccess || det.Events[0].FinishedAt != nil {
		t.Fatalf("backfill status/finished = %s/%v", det.Events[0].Status, det.Events[0].FinishedAt)
	}
	if len(det.States) != 1 || det.States[0].ActiveRevision != "11" || det.States[0].ActiveReplicaSet != "order-rs-11" {
		t.Fatalf("state = %+v", det.States)
	}
}

func TestDetectStatefulSetAndDaemonSetImageChange(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	prev := []domain.ReleaseWorkloadState{
		{IntegrationAccountID: "acc-1", Region: "cn-southwest-2", CloudClusterID: "cluster-1", Namespace: "prod",
			WorkloadKind: workloadKindStatefulSet, WorkloadName: "mysql", Images: []string{"repo/mysql:5.7"}, ObservedAt: now.Add(-2 * time.Minute)},
		{IntegrationAccountID: "acc-1", Region: "cn-southwest-2", CloudClusterID: "cluster-1", Namespace: "prod",
			WorkloadKind: workloadKindDaemonSet, WorkloadName: "agent", Images: []string{"repo/agent:1"}, ImageDigests: []string{"sha256:aaa"}, ObservedAt: now.Add(-2 * time.Minute)},
	}
	snap := &ReleaseClusterSnapshot{
		Workloads: []ObservedWorkload{
			{Kind: workloadKindStatefulSet, Namespace: "prod", Name: "mysql", Images: []string{"repo/mysql:8.0"}, Desired: 2, Ready: 2},
			{Kind: workloadKindDaemonSet, Namespace: "prod", Name: "agent", Images: []string{"repo/agent:1"}, ImageDigests: []string{"sha256:bbb"}, Desired: 3, Ready: 3},
		},
	}
	det := dsDetect(prev, snap, now)
	if len(det.Events) != 2 {
		t.Fatalf("events = %d, want 2", len(det.Events))
	}
	for _, ev := range det.Events {
		if ev.Kind != domain.ReleaseKindRelease || ev.Status != domain.ReleaseStatusSuccess {
			t.Fatalf("event = %+v", ev)
		}
		if !ev.StartedAt.Equal(now) {
			t.Fatalf("started_at = %v, want observedAt", ev.StartedAt)
		}
	}
}

func TestDetectDuplicateObservationProducesNoEvents(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	snap := &ReleaseClusterSnapshot{
		Workloads: []ObservedWorkload{dsDeployment([]string{"repo/app:v2"}, []string{"sha256:bbb"}, 2, 2, "")},
		ReplicaSets: []ObservedReplicaSet{
			dsReplicaSet("order-rs-11", "11", []string{"repo/app:v2"}, time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC), 2, 2, ""),
			dsReplicaSet("order-rs-10", "10", []string{"repo/app:v1"}, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), 0, 0, ""),
		},
	}
	first := dsDetect([]domain.ReleaseWorkloadState{dsPrev("10", []string{"repo/app:v1"}, []string{"sha256:aaa"})}, snap, now)
	if len(first.Events) != 1 {
		t.Fatalf("first events = %d, want 1", len(first.Events))
	}
	second := dsDetect(first.States, snap, now.Add(2*time.Minute))
	if len(second.Events) != 0 {
		t.Fatalf("second events = %+v, want none", second.Events)
	}
}
