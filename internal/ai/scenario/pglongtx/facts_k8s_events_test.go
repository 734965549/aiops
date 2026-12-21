package pglongtx

import (
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func k8sFactTestResult() *evidence.K8sWorkloadEventsResult {
	return &evidence.K8sWorkloadEventsResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-k8s",
		Workloads: []evidence.K8sWorkloadEventsWorkload{
			{
				Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", Status: "ok",
				EventsTotal: 2,
				Events: []evidence.K8sWorkloadEvent{
					{Type: "Warning", Reason: "BackOff", Count: 3, InvolvedKind: "Pod", InvolvedName: "usage-7d9f-abcde", Attribution: evidence.K8sEventAttributionPod, LastSeenUnix: 1734000000},
					{Type: "Normal", Reason: "ScalingReplicaSet", InvolvedKind: "Deployment", InvolvedName: "usage", Attribution: evidence.K8sEventAttributionWorkload, LastSeenUnix: 1733990000},
				},
				Revisions: []evidence.K8sRolloutRevision{
					{ReplicaSetName: "usage-7d9f", Revision: "7", CreatedAtUnix: 1733995000, Desired: 2, Ready: 2, Active: true, InWindow: true},
					{ReplicaSetName: "usage-5c1a", Revision: "5", CreatedAtUnix: 1733000000, Desired: 0, Active: false, InWindow: false},
				},
			},
		},
	}
}

func TestK8sEventsFactsWarningAndRollout(t *testing.T) {
	facts := k8sWorkloadEventsFacts(k8sFactTestResult())
	if len(facts) != 2 {
		t.Fatalf("warning fact + rollout fact expected: %+v", facts)
	}
	for _, fact := range facts {
		if fact.Kind != "k8s_workload_events" || fact.Pointer != "/workloads/0" || len(fact.EvidenceIDs) != 1 || fact.EvidenceIDs[0] != "ev-k8s" {
			t.Fatalf("fact anchor metadata: %+v", fact)
		}
	}
	warning := facts[0].Statement
	for _, want := range []string{"prod/Deployment/usage", "Warning", "BackOff×3", "usage-7d9f-abcde", "保留期"} {
		if !strings.Contains(warning, want) {
			t.Errorf("warning fact missing %q: %s", want, warning)
		}
	}
	rollout := facts[1].Statement
	for _, want := range []string{"ReplicaSet 创建", "revision 7", "usage-7d9f", "仍承载副本", "不区分发布与回滚"} {
		if !strings.Contains(rollout, want) {
			t.Errorf("rollout fact missing %q: %s", want, rollout)
		}
	}
	// 时间戳必须 UTC 渲染，不泄漏原始 unix 值。
	if strings.Contains(rollout, "1733995000") {
		t.Errorf("rollout fact must render time as RFC3339: %s", rollout)
	}
	if !strings.Contains(rollout, time.Unix(1733995000, 0).UTC().Format(time.RFC3339)) {
		t.Errorf("rollout fact must carry creation time: %s", rollout)
	}
}

func TestK8sEventsFactsSilentWhenNoPositiveSignals(t *testing.T) {
	// 零事件零窗内 rollout：不产生事实（"无事发生"由覆盖度表达，不占事实预算）。
	result := &evidence.K8sWorkloadEventsResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-k8s",
		Workloads: []evidence.K8sWorkloadEventsWorkload{
			{Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", Status: "ok"},
		},
	}
	if facts := k8sWorkloadEventsFacts(result); len(facts) != 0 {
		t.Fatalf("no positive signals means no facts: %+v", facts)
	}
	// 窗内无 rollout 但窗口外有 revision：不产生 rollout 事实。
	result.Workloads[0].Revisions = []evidence.K8sRolloutRevision{
		{ReplicaSetName: "usage-5c1a", Revision: "5", CreatedAtUnix: 1733000000, Active: true, InWindow: false},
	}
	if facts := k8sWorkloadEventsFacts(result); len(facts) != 0 {
		t.Fatalf("out-of-window revisions produce no facts: %+v", facts)
	}
	// 仅 Normal 事件不产生 Warning 事实。
	result.Workloads[0].Events = []evidence.K8sWorkloadEvent{
		{Type: "Normal", Reason: "ScalingReplicaSet", LastSeenUnix: 1733990000},
	}
	if facts := k8sWorkloadEventsFacts(result); len(facts) != 0 {
		t.Fatalf("normal-only events produce no facts: %+v", facts)
	}
}

func TestK8sEventsFactsSkipsNonOKAndMissingAnchor(t *testing.T) {
	if facts := k8sWorkloadEventsFacts(nil); facts != nil {
		t.Fatalf("nil result: %+v", facts)
	}
	noID := k8sFactTestResult()
	noID.EvidenceID = ""
	if facts := k8sWorkloadEventsFacts(noID); facts != nil {
		t.Fatalf("non-persisted evidence never enters facts: %+v", facts)
	}
	errored := k8sFactTestResult()
	errored.Workloads[0].Status = "error"
	if facts := k8sWorkloadEventsFacts(errored); len(facts) != 0 {
		t.Fatalf("error section produces no facts: %+v", facts)
	}
}

func TestK8sEventsFactsCapAcrossWorkloads(t *testing.T) {
	result := k8sFactTestResult()
	// 第二个工作负载同样双信号：总量受 maxK8sEventsFacts 约束。
	second := result.Workloads[0]
	second.WorkloadName = "billing"
	result.Workloads = append(result.Workloads, second)
	facts := k8sWorkloadEventsFacts(result)
	if len(facts) != maxK8sEventsFacts {
		t.Fatalf("facts must be capped at %d: %+v", maxK8sEventsFacts, facts)
	}
	if facts[len(facts)-1].Pointer != "/workloads/1" && len(facts) > 2 {
		// 第三节超出预算不出现。
		for _, fact := range facts {
			if fact.Pointer != "/workloads/0" && fact.Pointer != "/workloads/1" {
				t.Fatalf("unexpected pointer: %+v", fact)
			}
		}
	}
}

func TestDeriveFactsIncludesK8sEvents(t *testing.T) {
	activity := &evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-act",
		Sessions:                  []evidence.PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		K8sWorkloadEventsEvidence: k8sFactTestResult(),
	}
	facts := New().DeriveFacts([]engine.Evidence{{EvidenceID: "ev-act", Type: "postgres_activity", Status: "ok", Payload: activity}})
	found := false
	for _, fact := range facts {
		if fact.Kind == "k8s_workload_events" {
			found = true
		}
	}
	if !found {
		t.Fatalf("derive facts must include k8s workload events: %+v", facts)
	}
}
