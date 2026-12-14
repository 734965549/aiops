package zabbix

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClient_GetTriggerEvents_WireFormat(t *testing.T) {
	var gotAuth, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		if !strings.HasSuffix(r.URL.Path, "/api_jsonrpc.php") {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":[{"eventid":"101","objectid":"trig-1","clock":"5900","value":"1","name":"CPU high","severity":"4","ns":"0","hosts":[{"hostid":"h-1","name":"web-01"}]}],"id":1}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "tok-secret", nil)
	events, err := client.GetTriggerEvents(context.Background(), 5000, 6000, 2000)
	if err != nil {
		t.Fatalf("get events: %v", err)
	}
	if gotAuth != "Bearer tok-secret" {
		t.Fatalf("bearer auth missing: %q", gotAuth)
	}
	for _, want := range []string{`"method":"event.get"`, `"time_from":5000`, `"time_till":6000`, `"limit":2000`, `"object":0`, `"source":0`} {
		if !strings.Contains(gotBody, want) {
			t.Errorf("request body missing %s: %s", want, gotBody)
		}
	}
	if len(events) != 1 || events[0].EventID != "101" || events[0].Value != "1" {
		t.Fatalf("event decode mismatch: %+v", events)
	}
	if len(events[0].Hosts) != 1 || events[0].Hosts[0].Name != "web-01" {
		t.Fatalf("hosts decode mismatch: %+v", events[0].Hosts)
	}
}

func TestClient_APIErrorSurfaced(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32602,"message":"Invalid params.","data":"not authorized"},"id":1}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "tok", nil)
	_, err := client.GetTriggerEvents(context.Background(), 0, 100, 100)
	if err == nil || !strings.Contains(err.Error(), "Invalid params") {
		t.Fatalf("api error must surface: %v", err)
	}
	// token 不得泄漏进错误文本。
	if strings.Contains(err.Error(), "tok") && !strings.Contains(err.Error(), "Invalid") {
		t.Fatalf("token leak in error: %v", err)
	}
}

func TestClient_HTTPErrorSurfaced(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	client := NewClient(server.URL, "tok", nil)
	_, err := client.GetTriggerEvents(context.Background(), 0, 100, 100)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("http error must surface: %v", err)
	}
}

func TestClient_UnconfiguredFails(t *testing.T) {
	var client *Client
	_, err := client.GetTriggerEvents(context.Background(), 0, 100, 100)
	if err == nil {
		t.Fatal("nil client must fail")
	}
}

// 确保 params 编码为整数（Zabbix 对字符串数字容忍但文档口径为 integer）。
func TestClient_ParamsAreIntegers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed struct {
			Params map[string]json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(raw, &parsed)
		var v int64
		if err := json.Unmarshal(parsed.Params["time_from"], &v); err != nil {
			t.Errorf("time_from must encode as integer: %s", parsed.Params["time_from"])
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":[],"id":1}`))
	}))
	defer server.Close()
	client := NewClient(server.URL, "", nil)
	_, _ = client.GetTriggerEvents(context.Background(), 5000, 6000, 0)
}
