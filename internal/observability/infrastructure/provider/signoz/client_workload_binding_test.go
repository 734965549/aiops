package signoz

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func workloadTestResponse(seriesJSON string) []byte {
	return []byte(`{"status":"success","data":{"result":[{"queryName":"A","series":` + seriesJSON + `}]}}`)
}

func requestGroupKeys(t *testing.T, body []byte) []filterKey {
	t.Helper()
	var req queryRangeRequest
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("request json: %v", err)
	}
	return req.Req.BuilderSpec["A"].GroupBy
}

func hasGroupKey(keys []filterKey, name string) bool {
	for _, key := range keys {
		if key.Key == name {
			return true
		}
	}
	return false
}

func TestListServiceWorkloadObservationsQueriesEachWorkloadKind(t *testing.T) {
	var requests [][]filterKey
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		keys := requestGroupKeys(t, body)
		requests = append(requests, keys)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case hasGroupKey(keys, "k8s.deployment.name"):
			// EE 构建的聚合数据点在 values；验证 dataPoints() 兼容读取。
			_, _ = w.Write(workloadTestResponse(`[
				{"labels":{"service.name":"usage-api","k8s.cluster.name":"prod-cce","k8s.namespace.name":"billing","k8s.deployment.name":"usage-collector"},"values":[{"timestamp":1,"value":"40"},{"timestamp":2,"value":2}]},
				{"labels":{"service.name":"ledger","k8s.deployment.name":"ledger-api"},"points":[{"timestamp":1,"value":7}]}
			]`))
		case hasGroupKey(keys, "k8s.statefulset.name"):
			_, _ = w.Write(workloadTestResponse(`[
				{"labelsArray":[{"serviceName":"ledger-db","k8s.cluster.name":"prod-cce","k8s.namespace.name":"billing","k8s.statefulset.name":"ledger-db-writer"}],"points":[{"timestamp":1,"value":5}]}
			]`))
		default:
			_, _ = w.Write(workloadTestResponse(`[]`))
		}
	}))
	defer server.Close()

	got, err := NewClient().ListServiceWorkloadObservations(context.Background(), Endpoint{BaseURL: server.URL, Token: "tok"}, "logs", 1_000_000, 1_900_000)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected deployment/statefulset observations only: %+v", got)
	}
	if got[0].ServiceName != "usage-api" || got[0].ClusterName != "prod-cce" || got[0].Namespace != "billing" || got[0].WorkloadKind != "Deployment" || got[0].WorkloadName != "usage-collector" || got[0].Count != 42 {
		t.Fatalf("deployment series values-form parse wrong: %+v", got[0])
	}
	if got[1].ServiceName != "ledger" || got[1].WorkloadKind != "Deployment" || got[1].Count != 7 {
		t.Fatalf("deployment points-form parse wrong: %+v", got[1])
	}
	if got[2].ServiceName != "ledger-db" || got[2].Namespace != "billing" || got[2].WorkloadKind != "StatefulSet" || got[2].WorkloadName != "ledger-db-writer" || got[2].Count != 5 {
		t.Fatalf("statefulset labelsArray parse wrong: %+v", got[2])
	}
	if len(requests) != len(workloadAttributeKeys) {
		t.Fatalf("expected one query per workload kind, got %d requests", len(requests))
	}
	for i, keys := range requests {
		if len(keys) != 4 || keys[0].Key != "service.name" || keys[0].Type != "resource" {
			t.Fatalf("request %d group shape wrong: %+v", i, keys)
		}
		kinds := 0
		for _, key := range keys[3:] {
			for _, attr := range workloadAttributeKeys {
				if key.Key == attr.Key {
					kinds++
				}
			}
		}
		if kinds != 1 {
			t.Fatalf("request %d must group by exactly one workload kind: %+v", i, keys)
		}
	}
}

func TestListServiceWorkloadObservationsFallsBackToServiceBaseline(t *testing.T) {
	var requests [][]filterKey
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		keys := requestGroupKeys(t, body)
		requests = append(requests, keys)
		w.Header().Set("Content-Type", "application/json")
		if len(keys) == 1 && keys[0].Key == "serviceName" {
			_, _ = w.Write(workloadTestResponse(`[
				{"labels":{"serviceName":"vm-service"},"values":[{"timestamp":1,"value":3}]}
			]`))
			return
		}
		_, _ = w.Write(workloadTestResponse(`[]`))
	}))
	defer server.Close()

	got, err := NewClient().ListServiceWorkloadObservations(context.Background(), Endpoint{BaseURL: server.URL}, "traces", 0, 600_000)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 1 || got[0].ServiceName != "vm-service" || got[0].WorkloadName != "" || got[0].Count != 3 {
		t.Fatalf("baseline observation wrong: %+v", got)
	}
	if len(requests) != len(workloadAttributeKeys)+1 {
		t.Fatalf("expected workload kind queries plus baseline fallback, got %d", len(requests))
	}
	last := requests[len(requests)-1]
	if len(last) != 1 || last[0].Key != "serviceName" || last[0].Type != "tag" {
		t.Fatalf("traces baseline must group by serviceName tag: %+v", last)
	}
	for i := 0; i < len(requests)-1; i++ {
		if len(requests[i]) != 4 || requests[i][0].Key != "serviceName" || requests[i][0].Type != "tag" {
			t.Fatalf("traces workload query %d shape wrong: %+v", i, requests[i])
		}
	}
}
