package cloudrun

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/execution/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type recordedRequest struct {
	method string
	path   string
	body   string
	auth   string
}

func newCOCTestServer(t *testing.T, handler func(req recordedRequest) (int, string)) (*httptest.Server, *[]recordedRequest) {
	t.Helper()
	requests := &[]recordedRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec := recordedRequest{
			method: r.Method,
			path:   r.URL.Path,
			body:   string(body),
			auth:   r.Header.Get("Authorization"),
		}
		*requests = append(*requests, rec)
		status, payload := handler(rec)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(server.Close)
	return server, requests
}

func testCredential() application.HuaweiCloudCredential {
	return application.HuaweiCloudCredential{AccessKey: "AKTEST", SecretKey: "SKTEST", ProjectID: "proj-1"}
}

func TestEnsureScriptCreatesWhenMissing(t *testing.T) {
	server, requests := newCOCTestServer(t, func(req recordedRequest) (int, string) {
		switch {
		case req.method == http.MethodGet && strings.Contains(req.path, "/v1/job/scripts"):
			return 200, `{"data": {"total": 0, "data": []}}`
		case req.method == http.MethodPost && strings.Contains(req.path, "/v1/job/scripts"):
			return 200, `{"data": "script-uuid-new"}`
		default:
			return 404, `{}`
		}
	})
	client := newCOCClientForTest(server.URL)
	uuid, err := client.EnsureScript(context.Background(), testCredential(), "cn-north-4", "aiops_abc123", "echo hello", "low")
	if err != nil {
		t.Fatalf("ensure script: %v", err)
	}
	if uuid != "script-uuid-new" {
		t.Fatalf("expected new uuid, got %q", uuid)
	}
	var createReq *recordedRequest
	for i := range *requests {
		if (*requests)[i].method == http.MethodPost {
			createReq = &(*requests)[i]
		}
	}
	if createReq == nil {
		t.Fatal("expected create script request")
	}
	if !strings.Contains(createReq.body, `"name":"aiops_abc123"`) {
		t.Fatalf("create body missing name: %s", createReq.body)
	}
	if !strings.Contains(createReq.body, `"content":"echo hello"`) {
		t.Fatalf("create body missing content: %s", createReq.body)
	}
	if !strings.Contains(createReq.body, `"type":"SHELL"`) {
		t.Fatalf("create body missing type: %s", createReq.body)
	}
	if !strings.Contains(createReq.body, `"risk_level":"LOW"`) {
		t.Fatalf("create body missing risk level: %s", createReq.body)
	}
	if createReq.auth == "" {
		t.Fatal("expected Authorization header from SDK signing")
	}
}

func TestEnsureScriptReusesExactNameMatch(t *testing.T) {
	server, requests := newCOCTestServer(t, func(req recordedRequest) (int, string) {
		if req.method == http.MethodGet {
			return 200, `{"data": {"total": 2, "data": [
				{"id": 1, "script_uuid": "uuid-similar", "enterprise_project_id": "0", "name": "aiops_abc1234", "type": "SHELL", "status": "NORMAL", "gmt_created": 1},
				{"id": 2, "script_uuid": "uuid-exact", "enterprise_project_id": "0", "name": "aiops_abc123", "type": "SHELL", "status": "NORMAL", "gmt_created": 1}
			]}}`
		}
		return 500, `{}`
	})
	client := newCOCClientForTest(server.URL)
	uuid, err := client.EnsureScript(context.Background(), testCredential(), "cn-north-4", "aiops_abc123", "echo hello", "low")
	if err != nil {
		t.Fatalf("ensure script: %v", err)
	}
	if uuid != "uuid-exact" {
		t.Fatalf("expected exact-match reuse, got %q", uuid)
	}
	for _, req := range *requests {
		if req.method == http.MethodPost {
			t.Fatal("must not create when exact name exists")
		}
	}
}

func TestExecuteScriptBuildsSingleInstanceBatch(t *testing.T) {
	server, requests := newCOCTestServer(t, func(req recordedRequest) (int, string) {
		if req.method == http.MethodPost && strings.Contains(req.path, "/v1/job/scripts/script-uuid-1") {
			return 200, `{"data": "execute-uuid-1"}`
		}
		return 404, `{}`
	})
	client := newCOCClientForTest(server.URL)
	uuid, err := client.ExecuteScript(context.Background(), testCredential(), "cn-north-4", "script-uuid-1", "i-0abc123", 600)
	if err != nil {
		t.Fatalf("execute script: %v", err)
	}
	if uuid != "execute-uuid-1" {
		t.Fatalf("expected execute uuid, got %q", uuid)
	}
	if len(*requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(*requests))
	}
	body := (*requests)[0].body
	var payload map[string]any
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("execute body not json: %v", err)
	}
	param, ok := payload["execute_param"].(map[string]any)
	if !ok {
		t.Fatalf("missing execute_param: %s", body)
	}
	if param["timeout"].(float64) != 600 {
		t.Fatalf("expected timeout 600, got %v", param["timeout"])
	}
	if param["execute_user"] != "root" {
		t.Fatalf("expected execute_user root, got %v", param["execute_user"])
	}
	batches, ok := payload["execute_batches"].([]any)
	if !ok || len(batches) != 1 {
		t.Fatalf("expected single batch: %s", body)
	}
	batch := batches[0].(map[string]any)
	if batch["batch_index"].(float64) != 1 {
		t.Fatalf("expected batch_index 1, got %v", batch["batch_index"])
	}
	instances := batch["target_instances"].([]any)
	if len(instances) != 1 {
		t.Fatalf("expected single instance: %s", body)
	}
	instance := instances[0].(map[string]any)
	if instance["resource_id"] != "i-0abc123" {
		t.Fatalf("expected instance id, got %v", instance["resource_id"])
	}
	if instance["region_id"] != "cn-north-4" {
		t.Fatalf("expected region id, got %v", instance["region_id"])
	}
}

func TestExecuteScriptRejectsInvalidTimeout(t *testing.T) {
	client := NewCOCClient()
	for _, timeout := range []int{0, 5, 1800, 3600} {
		_, err := client.ExecuteScript(context.Background(), testCredential(), "cn-north-4", "s-1", "i-1", timeout)
		if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
			t.Fatalf("timeout %d: expected invalid argument, got %v", timeout, err)
		}
	}
}

func TestGetScriptOrderMapsStatus(t *testing.T) {
	server, _ := newCOCTestServer(t, func(req recordedRequest) (int, string) {
		if req.method == http.MethodGet && strings.Contains(req.path, "/v1/job/script/orders/") {
			return 200, `{"data": {"execute_uuid": "exec-1", "status": "PROCESSING", "execute_costs": 12}}`
		}
		return 404, `{}`
	})
	client := newCOCClientForTest(server.URL)
	order, err := client.GetScriptOrder(context.Background(), testCredential(), "cn-north-4", "exec-1")
	if err != nil {
		t.Fatalf("get script order: %v", err)
	}
	if order.Status != application.CloudRunStatusProcessing {
		t.Fatalf("expected PROCESSING, got %q", order.Status)
	}
	if order.ExecuteCosts != 12 {
		t.Fatalf("expected costs 12, got %d", order.ExecuteCosts)
	}
}

func TestGetInstanceResultMapsStatusAndMessage(t *testing.T) {
	server, _ := newCOCTestServer(t, func(req recordedRequest) (int, string) {
		if req.method == http.MethodGet && strings.Contains(req.path, "/v1/job/script/orders/exec-1/batches/1") {
			return 200, `{"data": {"batch_index": 1, "total_instances": 1, "execute_instances": [
				{"id": 7, "status": "FINISHED", "message": "hello world", "execute_costs": 3}
			]}}`
		}
		return 404, `{}`
	})
	client := newCOCClientForTest(server.URL)
	result, err := client.GetInstanceResult(context.Background(), testCredential(), "cn-north-4", "exec-1")
	if err != nil {
		t.Fatalf("get instance result: %v", err)
	}
	if result.Status != application.CloudRunStatusFinished {
		t.Fatalf("expected FINISHED, got %q", result.Status)
	}
	if result.Message != "hello world" {
		t.Fatalf("expected message, got %q", result.Message)
	}
}

func TestGetInstanceResultEmptyInstancesFails(t *testing.T) {
	server, _ := newCOCTestServer(t, func(req recordedRequest) (int, string) {
		return 200, `{"data": {"batch_index": 1, "total_instances": 0, "execute_instances": []}}`
	})
	client := newCOCClientForTest(server.URL)
	_, err := client.GetInstanceResult(context.Background(), testCredential(), "cn-north-4", "exec-1")
	if apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("expected unavailable, got %v", err)
	}
}

func TestCOCClientValidatesInput(t *testing.T) {
	client := NewCOCClient()
	if _, err := client.EnsureScript(context.Background(), application.HuaweiCloudCredential{}, "cn-north-4", "n", "c", "low"); apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition for empty creds, got %v", err)
	}
	if _, err := client.EnsureScript(context.Background(), testCredential(), "", "n", "c", "low"); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("expected invalid argument for empty region, got %v", err)
	}
	if _, err := client.GetScriptOrder(context.Background(), testCredential(), "cn-north-4", ""); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("expected invalid argument for empty execute uuid, got %v", err)
	}
}

func TestBuildCOCEndpointRejectsInvalidRegion(t *testing.T) {
	if _, err := buildCOCEndpoint("cn-north-4"); err != nil {
		t.Fatalf("valid region rejected: %v", err)
	}
	endpoint, _ := buildCOCEndpoint("cn-north-4")
	if endpoint != "https://coc.cn-north-4.myhuaweicloud.com" {
		t.Fatalf("unexpected endpoint %q", endpoint)
	}
	for _, bad := range []string{"", "CN-NORTH-4", "cn north", "cn;north", "cn_north"} {
		if _, err := buildCOCEndpoint(bad); err == nil {
			t.Fatalf("region %q should be rejected", bad)
		}
	}
}

func TestToRiskLevelMapping(t *testing.T) {
	for _, input := range []string{"", "low", "medium", "high", "critical"} {
		if _, err := toRiskLevel(input); err != nil {
			t.Fatalf("risk level %q should be accepted: %v", input, err)
		}
	}
	if _, err := toRiskLevel("extreme"); err == nil {
		t.Fatal("unsupported risk level should be rejected")
	}
}
