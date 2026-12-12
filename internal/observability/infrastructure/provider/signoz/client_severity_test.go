package signoz

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/734965549/aiops/internal/observability/domain"
)

func captureLogsRequest(t *testing.T, q domain.LogQuery) builderQuerySpec {
	t.Helper()
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","list":[]}]}}`))
	}))
	defer server.Close()
	if _, err := NewClient().SearchLogs(context.Background(), Endpoint{BaseURL: server.URL, Token: "tok"}, q); err != nil {
		t.Fatalf("search logs: %v", err)
	}
	var req queryRangeRequest
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("request is not valid json: %v", err)
	}
	return req.Req.BuilderSpec["A"]
}

func TestSearchLogsPushesMinSeverityDown(t *testing.T) {
	spec := captureLogsRequest(t, domain.LogQuery{Service: "order-api", From: 1704200000, To: 1704207860, Limit: 50, MinSeverity: "WARN"})
	if spec.Filters == nil || len(spec.Filters.Items) != 2 {
		t.Fatalf("service + severity filters expected: %+v", spec.Filters)
	}
	severity := spec.Filters.Items[1]
	if severity.Key.Key != "severity_text" || severity.Operator != "in" {
		t.Fatalf("severity filter shape: %+v", severity)
	}
	values, ok := severity.Value.([]any)
	if !ok || len(values) == 0 {
		t.Fatalf("severity IN list expected: %#v", severity.Value)
	}
	seen := map[string]bool{}
	for _, value := range values {
		seen[value.(string)] = true
	}
	for _, want := range []string{"WARN", "warning", "ERROR", "Error", "FATAL", "critical"} {
		if !seen[want] {
			t.Errorf("severity variant %q missing from IN list", want)
		}
	}
	for _, unwanted := range []string{"INFO", "info", "DEBUG", "TRACE"} {
		if seen[unwanted] {
			t.Errorf("below-threshold level %q must not be in IN list", unwanted)
		}
	}
}

func TestSearchLogsWithoutMinSeverityKeepsLegacyFilters(t *testing.T) {
	spec := captureLogsRequest(t, domain.LogQuery{Service: "order-api", From: 1704200000, To: 1704207860, Limit: 50})
	if spec.Filters == nil || len(spec.Filters.Items) != 1 {
		t.Fatalf("only the service filter expected: %+v", spec.Filters)
	}
	spec = captureLogsRequest(t, domain.LogQuery{Service: "order-api", From: 1704200000, To: 1704207860, Limit: 50, MinSeverity: "nonsense"})
	if len(spec.Filters.Items) != 1 {
		t.Fatalf("unrecognized severity must not push down a filter: %+v", spec.Filters)
	}
}

func TestSearchLogsPushesResourceAttributeFilters(t *testing.T) {
	spec := captureLogsRequest(t, domain.LogQuery{
		From: 1704200000, To: 1704207860, Limit: 50,
		ResourceAttributes: map[string]string{"k8s.deployment.name": "usage-collector", "k8s.namespace.name": "billing"},
	})
	if spec.Filters == nil || len(spec.Filters.Items) != 2 {
		t.Fatalf("two resource attribute filters expected: %+v", spec.Filters)
	}
	// 键排序后确定性渲染：k8s.deployment.name 在 k8s.namespace.name 前。
	first, second := spec.Filters.Items[0], spec.Filters.Items[1]
	if first.Key.Key != "k8s.deployment.name" || first.Key.Type != "resource" || first.Value != "usage-collector" || first.Operator != "=" {
		t.Fatalf("first resource filter shape: %+v", first)
	}
	if second.Key.Key != "k8s.namespace.name" || second.Value != "billing" {
		t.Fatalf("second resource filter shape: %+v", second)
	}
}
