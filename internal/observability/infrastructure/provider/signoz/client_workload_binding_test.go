package signoz

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListServiceWorkloadObservationsGroupsByK8sResourceAttributes(t *testing.T) {
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","series":[
			{"labels":{"service.name":"usage-api","k8s.cluster.name":"prod-cce","k8s.namespace.name":"billing","k8s.deployment.name":"usage-collector","k8s.statefulset.name":""},"points":[{"timestamp":1,"value":"40"},{"timestamp":2,"value":2}]},
			{"labels":{"service.name":"ledger","k8s.namespace.name":"billing","k8s.statefulset.name":"ledger-db-writer"},"points":[{"timestamp":1,"value":5}]},
			{"labels":{"service.name":"vm-service"},"points":[{"timestamp":1,"value":3}]},
			{"labels":{"k8s.namespace.name":"x"},"points":[{"timestamp":1,"value":9}]},
			{"labelsArray":[{"service.name":"arr-svc"},{"k8s.namespace.name":"ns2"},{"k8s.daemonset.name":"agent"}],"points":[{"timestamp":1,"value":1}]}
		]}]}}`))
	}))
	defer server.Close()

	got, err := NewClient().ListServiceWorkloadObservations(context.Background(), Endpoint{BaseURL: server.URL, Token: "tok"}, "logs", 1_000_000, 1_900_000)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 4 {
		t.Fatalf("series without a service name are skipped: %+v", got)
	}
	if got[0].ServiceName != "usage-api" || got[0].ClusterName != "prod-cce" || got[0].Namespace != "billing" || got[0].WorkloadKind != "Deployment" || got[0].WorkloadName != "usage-collector" || got[0].Count != 42 {
		t.Fatalf("deployment series: %+v", got[0])
	}
	if got[1].WorkloadKind != "StatefulSet" || got[1].WorkloadName != "ledger-db-writer" || got[1].ClusterName != "" {
		t.Fatalf("statefulset series: %+v", got[1])
	}
	if got[2].ServiceName != "vm-service" || got[2].WorkloadName != "" || got[2].Namespace != "" {
		t.Fatalf("a service without k8s attributes is reported with an empty workload (k8sattributes absent): %+v", got[2])
	}
	if got[3].ServiceName != "arr-svc" || got[3].WorkloadKind != "DaemonSet" || got[3].Namespace != "ns2" {
		t.Fatalf("labelsArray fallback: %+v", got[3])
	}

	var req queryRangeRequest
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("request json: %v", err)
	}
	spec := req.Req.BuilderSpec["A"]
	if spec.DataSource != "logs" || spec.AggregateOperator != "count" || len(spec.GroupBy) != 3+len(workloadAttributeKeys) {
		t.Fatalf("aggregation shape: %+v", spec)
	}
	if spec.GroupBy[0].Key != "service.name" || spec.GroupBy[0].Type != "resource" {
		t.Fatalf("logs group by the resource service.name: %+v", spec.GroupBy[0])
	}
	for _, key := range spec.GroupBy[1:] {
		if key.Type != "resource" {
			t.Fatalf("k8s attributes are resource attributes: %+v", key)
		}
	}
}

func TestListServiceWorkloadObservationsTracesUseServiceNameColumn(t *testing.T) {
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
	}))
	defer server.Close()
	if _, err := NewClient().ListServiceWorkloadObservations(context.Background(), Endpoint{BaseURL: server.URL}, "traces", 0, 600_000); err != nil {
		t.Fatalf("list: %v", err)
	}
	var req queryRangeRequest
	_ = json.Unmarshal(body, &req)
	if key := req.Req.BuilderSpec["A"].GroupBy[0]; key.Key != "serviceName" || key.Type != "tag" {
		t.Fatalf("traces group by the serviceName column: %+v", key)
	}
}
