package domain

import "testing"

func TestAggregateBindableObservations(t *testing.T) {
	got := AggregateBindableObservations([]ObservedServiceWorkload{
		{AccountID: "a", ServiceName: "usage", Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "usage-collector", Count: 40},
		{AccountID: "a", ServiceName: " usage ", Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "usage-collector", Count: 2},
		{AccountID: "a", ServiceName: "usage", ClusterName: "prod", Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "usage-collector", Count: 1},
		{AccountID: "a", ServiceName: "vm-service", Count: 9},
		{AccountID: "a", ServiceName: "no-name", Namespace: "x", WorkloadKind: "Deployment", Count: 1},
		{AccountID: "a", Namespace: "x", WorkloadKind: "Deployment", WorkloadName: "w", Count: 1},
	})
	if len(got) != 2 {
		t.Fatalf("only bindable observations survive and identical identities merge: %+v", got)
	}
	if got[0].Count != 42 || got[0].ServiceName != "usage" {
		t.Fatalf("counts must accumulate across identical identities: %+v", got[0])
	}
	if got[1].ClusterName != "prod" || got[1].Count != 1 {
		t.Fatalf("a different cluster is a different binding: %+v", got[1])
	}
}
