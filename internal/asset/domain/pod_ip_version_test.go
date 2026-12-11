package domain

import (
	"fmt"
	"testing"
	"time"
)

func podVersionTestIDs() func() string {
	n := 0
	return func() string {
		n++
		return fmt.Sprintf("v-%d", n)
	}
}

func podVersionBase() PodIPVersion {
	return PodIPVersion{IntegrationAccountID: "acc-1", ClusterResourceID: "res-cce-1", CloudClusterID: "cluster-1"}
}

func TestReconcilePodVersionsInsertsNewPodWithStartTimeAsFirstSeen(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	started := now.Add(-48 * time.Hour)
	plan := ReconcilePodVersions(podVersionBase(), nil, []ObservedPod{
		{Namespace: "prod", Name: "usage-7d9f-abcde", UID: "uid-1", IP: "10.51.12.7", NodeName: "node-1", Phase: "Running", WorkloadKind: "Deployment", WorkloadName: "usage", StartedAt: started},
		{Namespace: "prod", Name: "late", UID: "uid-2", IP: "10.51.12.8", Phase: "Running", StartedAt: now.Add(time.Hour)}, // 未来时间不得晚于观测时刻
	}, now, podVersionTestIDs())
	if len(plan.Insert) != 2 || len(plan.Touch) != 0 || len(plan.Close) != 0 {
		t.Fatalf("plan: %+v", plan)
	}
	first := plan.Insert[0]
	if first.VersionID != "v-1" || first.IntegrationAccountID != "acc-1" || first.ClusterResourceID != "res-cce-1" || first.WorkloadName != "usage" {
		t.Fatalf("version identity and workload: %+v", first)
	}
	if !first.FirstSeenAt.Equal(started) || !first.LastSeenAt.Equal(now) || first.DeletedAt != nil {
		t.Fatalf("first_seen must be the pod start time (IP assigned then): %+v", first)
	}
	if !plan.Insert[1].FirstSeenAt.Equal(now) {
		t.Fatalf("a start time after the observation must not extend the interval into the future: %+v", plan.Insert[1])
	}
}

func TestReconcilePodVersionsTouchesLiveAndClosesGone(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 1, 0, 0, time.UTC)
	earlier := now.Add(-time.Minute)
	open := []PodIPVersion{
		{VersionID: "v-a", PodUID: "uid-a", PodIP: "10.0.0.1", FirstSeenAt: earlier.Add(-time.Hour), LastSeenAt: earlier, WorkloadName: "old"},
		{VersionID: "v-b", PodUID: "uid-b", PodIP: "10.0.0.2", FirstSeenAt: earlier.Add(-time.Hour), LastSeenAt: earlier},
	}
	plan := ReconcilePodVersions(podVersionBase(), open, []ObservedPod{
		{UID: "uid-a", IP: "10.0.0.1", Phase: "Running", NodeName: "node-2", WorkloadKind: "StatefulSet", WorkloadName: "new"},
	}, now, podVersionTestIDs())
	if len(plan.Touch) != 1 || plan.Touch[0].VersionID != "v-a" || !plan.Touch[0].LastSeenAt.Equal(now) || plan.Touch[0].WorkloadName != "new" || plan.Touch[0].NodeName != "node-2" {
		t.Fatalf("live pod must be touched with refreshed metadata: %+v", plan.Touch)
	}
	if len(plan.Close) != 1 || plan.Close[0].VersionID != "v-b" || plan.Close[0].DeletedAt == nil || !plan.Close[0].DeletedAt.Equal(now) {
		t.Fatalf("vanished pod must be closed at the observation: %+v", plan.Close)
	}
	if len(plan.Insert) != 0 {
		t.Fatalf("no inserts expected: %+v", plan.Insert)
	}
}

func TestReconcilePodVersionsIPChangeOpensNewVersion(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 1, 0, 0, time.UTC)
	open := []PodIPVersion{{VersionID: "v-a", PodUID: "uid-a", PodIP: "10.0.0.1", FirstSeenAt: now.Add(-time.Hour), LastSeenAt: now.Add(-time.Minute)}}
	plan := ReconcilePodVersions(podVersionBase(), open, []ObservedPod{{UID: "uid-a", IP: "10.0.0.9", Phase: "Running"}}, now, podVersionTestIDs())
	if len(plan.Close) != 1 || plan.Close[0].PodIP != "10.0.0.1" || len(plan.Insert) != 1 || plan.Insert[0].PodIP != "10.0.0.9" || plan.Insert[0].VersionID != "v-1" {
		t.Fatalf("IP change must close the old interval and open a new one: %+v", plan)
	}
}

func TestReconcilePodVersionsIgnoresPodsWithoutIndependentIP(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 1, 0, 0, time.UTC)
	open := []PodIPVersion{{VersionID: "v-done", PodUID: "uid-done", PodIP: "10.0.0.3", FirstSeenAt: now.Add(-time.Hour), LastSeenAt: now.Add(-time.Minute)}}
	plan := ReconcilePodVersions(podVersionBase(), open, []ObservedPod{
		{UID: "uid-host", IP: "192.168.1.10", Phase: "Running", HostNetwork: true},
		{UID: "uid-pending", IP: "", Phase: "Pending"},
		{UID: "uid-done", IP: "10.0.0.3", Phase: "Succeeded"},
		{UID: "", IP: "10.0.0.4", Phase: "Running"},
	}, now, podVersionTestIDs())
	if len(plan.Insert) != 0 || len(plan.Touch) != 0 {
		t.Fatalf("hostNetwork/pending/completed/uid-less pods must not create versions: %+v", plan)
	}
	if len(plan.Close) != 1 || plan.Close[0].VersionID != "v-done" {
		t.Fatalf("a pod that completed has released its IP and must be closed: %+v", plan.Close)
	}
}
