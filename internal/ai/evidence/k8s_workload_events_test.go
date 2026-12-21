package evidence

import (
	"fmt"
	"testing"
)

func k8sTestScope() K8sWorkloadEventsScope {
	return K8sWorkloadEventsScope{ClusterResourceID: "cr-1", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage"}
}

func TestBuildK8sWorkloadSectionAttributesByOwnerChain(t *testing.T) {
	pods := []K8sPodWorkloadRef{
		{Name: "usage-7d9f-abcde", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage"},
		{Name: "usage-api-6c8e-xyzt", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage-api"},
	}
	replicaSets := []K8sReplicaSetRef{
		{Name: "usage-7d9f", Namespace: "prod", Deployment: "usage", Revision: "7", CreatedAtUnix: 1000, Desired: 3, Ready: 3},
		{Name: "usage-api-6c8e", Namespace: "prod", Deployment: "usage-api", Revision: "2", CreatedAtUnix: 900, Desired: 2, Ready: 2},
	}
	events := []K8sEventFacts{
		{Namespace: "prod", InvolvedKind: "Pod", InvolvedName: "usage-7d9f-abcde", Type: "Warning", Reason: "BackOff", Count: 5, FirstSeenUnix: 100, LastSeenUnix: 200},
		{Namespace: "prod", InvolvedKind: "Deployment", InvolvedName: "usage", Type: "Normal", Reason: "ScalingReplicaSet", Count: 1, FirstSeenUnix: 150, LastSeenUnix: 150},
		{Namespace: "prod", InvolvedKind: "ReplicaSet", InvolvedName: "usage-7d9f", Type: "Normal", Reason: "SuccessfulCreate", Count: 1, FirstSeenUnix: 150, LastSeenUnix: 150},
		// 名称前缀干扰项：usage-api 的 Pod 事件绝不能归属到 usage。
		{Namespace: "prod", InvolvedKind: "Pod", InvolvedName: "usage-api-6c8e-xyzt", Type: "Warning", Reason: "OOMKilling", Count: 1, FirstSeenUnix: 100, LastSeenUnix: 200},
		// 其它命名空间的同名对象事件不归属。
		{Namespace: "staging", InvolvedKind: "Deployment", InvolvedName: "usage", Type: "Warning", Reason: "X", Count: 1, FirstSeenUnix: 100, LastSeenUnix: 200},
	}
	section := BuildK8sWorkloadSection(k8sTestScope(), pods, replicaSets, events, 0, 500)
	if len(section.Events) != 3 {
		t.Fatalf("exactly the three owned events must attribute, got %+v", section.Events)
	}
	byReason := map[string]K8sWorkloadEvent{}
	for _, event := range section.Events {
		byReason[event.Reason] = event
	}
	if byReason["BackOff"].Attribution != K8sEventAttributionPod {
		t.Fatalf("pod event attribution: %+v", byReason["BackOff"])
	}
	if byReason["ScalingReplicaSet"].Attribution != K8sEventAttributionWorkload {
		t.Fatalf("deployment event attribution: %+v", byReason["ScalingReplicaSet"])
	}
	if byReason["SuccessfulCreate"].Attribution != K8sEventAttributionReplicaSet {
		t.Fatalf("replicaset event attribution: %+v", byReason["SuccessfulCreate"])
	}
	// Warning 排在 Normal 前。
	if section.Events[0].Type != "Warning" {
		t.Fatalf("warning events must sort first: %+v", section.Events)
	}
	if section.EventsTotal != 3 {
		t.Fatalf("events_total counts pre-cap rows: %d", section.EventsTotal)
	}
}

func TestBuildK8sWorkloadSectionWindowFiltering(t *testing.T) {
	events := []K8sEventFacts{
		{Namespace: "prod", InvolvedKind: "Deployment", InvolvedName: "usage", Type: "Normal", Reason: "in", FirstSeenUnix: 100, LastSeenUnix: 200},
		{Namespace: "prod", InvolvedKind: "Deployment", InvolvedName: "usage", Type: "Normal", Reason: "before", FirstSeenUnix: 10, LastSeenUnix: 50},
		{Namespace: "prod", InvolvedKind: "Deployment", InvolvedName: "usage", Type: "Normal", Reason: "after", FirstSeenUnix: 900, LastSeenUnix: 950},
		{Namespace: "prod", InvolvedKind: "Deployment", InvolvedName: "usage", Type: "Normal", Reason: "overlap-left", FirstSeenUnix: 50, LastSeenUnix: 150},
		{Namespace: "prod", InvolvedKind: "Deployment", InvolvedName: "usage", Type: "Normal", Reason: "timeless", FirstSeenUnix: 0, LastSeenUnix: 0},
	}
	section := BuildK8sWorkloadSection(k8sTestScope(), nil, nil, events, 100, 500)
	got := map[string]bool{}
	for _, event := range section.Events {
		got[event.Reason] = true
	}
	for _, want := range []string{"in", "overlap-left", "timeless"} {
		if !got[want] {
			t.Errorf("%s must be included: %+v", want, section.Events)
		}
	}
	for _, reject := range []string{"before", "after"} {
		if got[reject] {
			t.Errorf("%s must be filtered out by the window: %+v", reject, section.Events)
		}
	}
}

func TestBuildK8sWorkloadSectionRolloutTimeline(t *testing.T) {
	replicaSets := []K8sReplicaSetRef{
		{Name: "usage-7d9f", Namespace: "prod", Deployment: "usage", Revision: "7", CreatedAtUnix: 300, Desired: 3, Ready: 3, Images: []string{"usage:1.4.0"}},
		{Name: "usage-6c8e", Namespace: "prod", Deployment: "usage", Revision: "6", CreatedAtUnix: 50, Desired: 0, Ready: 0, Images: []string{"usage:1.3.2"}},
		{Name: "usage-5b7c", Namespace: "prod", Deployment: "usage", Revision: "5", CreatedAtUnix: 10, Desired: 2, Ready: 2, Images: []string{"usage:1.3.0"}},
		{Name: "orphan-rs", Namespace: "prod", Deployment: "", Revision: "", CreatedAtUnix: 400, Desired: 1},
		{Name: "other-1a2b", Namespace: "prod", Deployment: "other", Revision: "3", CreatedAtUnix: 400, Desired: 1},
	}
	section := BuildK8sWorkloadSection(k8sTestScope(), nil, replicaSets, nil, 100, 500)
	if len(section.Revisions) != 3 {
		t.Fatalf("only the deployment's own replicasets form the timeline: %+v", section.Revisions)
	}
	if section.Revisions[0].Revision != "7" || !section.Revisions[0].InWindow || !section.Revisions[0].Active {
		t.Fatalf("newest first, in-window and active: %+v", section.Revisions[0])
	}
	// revision 6 创建于窗口前且不再承载副本：既非 in_window 也非 active，但仍在时间线中供回滚比对。
	rev6 := section.Revisions[1]
	if rev6.Revision != "6" || rev6.InWindow || rev6.Active {
		t.Fatalf("retired out-of-window revision: %+v", rev6)
	}
	// revision 5 创建于窗口前但仍承载副本（回滚进行中/部分缩容）：active=true, in_window=false。
	rev5 := section.Revisions[2]
	if rev5.Revision != "5" || rev5.InWindow || !rev5.Active {
		t.Fatalf("active out-of-window revision (rollback shape): %+v", rev5)
	}
}

func TestBuildK8sWorkloadSectionNonDeploymentHasNoRevisions(t *testing.T) {
	scope := K8sWorkloadEventsScope{ClusterResourceID: "cr-1", Namespace: "prod", WorkloadKind: "StatefulSet", WorkloadName: "billing"}
	replicaSets := []K8sReplicaSetRef{
		{Name: "billing-7d9f", Namespace: "prod", Deployment: "billing", Revision: "7", CreatedAtUnix: 300, Desired: 3},
	}
	section := BuildK8sWorkloadSection(scope, nil, replicaSets, nil, 0, 500)
	if len(section.Revisions) != 0 {
		t.Fatalf("replica-set revision derivation is deployment-only: %+v", section.Revisions)
	}
}

func TestBuildK8sWorkloadSectionCapsEventsWithWarningPriority(t *testing.T) {
	var events []K8sEventFacts
	for i := 0; i < K8sEventsPerWorkloadCap+5; i++ {
		events = append(events, K8sEventFacts{
			Namespace: "prod", InvolvedKind: "Pod", InvolvedName: "usage-7d9f-abcde",
			Type: "Normal", Reason: fmt.Sprintf("noise-%d", i), Count: 1, FirstSeenUnix: int64(100 + i), LastSeenUnix: int64(100 + i),
		})
	}
	events = append(events, K8sEventFacts{
		Namespace: "prod", InvolvedKind: "Pod", InvolvedName: "usage-7d9f-abcde",
		Type: "Warning", Reason: "BackOff", Count: 9, FirstSeenUnix: 1, LastSeenUnix: 2,
	})
	pods := []K8sPodWorkloadRef{{Name: "usage-7d9f-abcde", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage"}}
	section := BuildK8sWorkloadSection(k8sTestScope(), pods, nil, events, 0, 500)
	if len(section.Events) != K8sEventsPerWorkloadCap {
		t.Fatalf("events capped at %d, got %d", K8sEventsPerWorkloadCap, len(section.Events))
	}
	if section.EventsTotal != K8sEventsPerWorkloadCap+6 {
		t.Fatalf("events_total keeps the pre-cap count: %d", section.EventsTotal)
	}
	if section.Events[0].Reason != "BackOff" {
		t.Fatalf("the single warning must survive the cap at the head: %+v", section.Events[0])
	}
}
