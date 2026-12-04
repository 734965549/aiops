package prometheus

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/observability/domain"
)

func promTestServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, Endpoint) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv, Endpoint{BaseURL: srv.URL, Token: "test-token"}
}

func TestQueryRange_OK(t *testing.T) {
	_, ep := promTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query_range" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		if !strings.Contains(q.Get("query"), "node_cpu") || q.Get("step") != "60" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"__name__":"node_cpu","instance":"host-1"},"values":[[1710000000,"0.5"],[1710000060,"0.7"]]}
		]}}`))
	})
	series, err := NewClient().QueryRange(context.Background(), ep, `node_cpu{instance="host-1"}`, 1710000000, 1710003600, 60)
	if err != nil {
		t.Fatalf("QueryRange: %v", err)
	}
	if len(series) != 1 || series[0].Metric != "node_cpu" || len(series[0].Points) != 2 {
		t.Fatalf("series=%+v", series)
	}
	if series[0].Labels["instance"] != "host-1" {
		t.Fatalf("labels=%+v", series[0].Labels)
	}
	if series[0].Points[0].TS != 1710000000 || series[0].Points[0].Value != 0.5 {
		t.Fatalf("points=%+v", series[0].Points)
	}
}

func TestQueryRange_TokenRejected(t *testing.T) {
	_, ep := promTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := NewClient().QueryRange(context.Background(), ep, "up", 1, 2, 60)
	if err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("err=%v", err)
	}
}

func TestQueryRange_ServerError(t *testing.T) {
	_, ep := promTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	_, err := NewClient().QueryRange(context.Background(), ep, "up", 1, 2, 60)
	if err == nil || !strings.Contains(err.Error(), "status 500") {
		t.Fatalf("err=%v", err)
	}
}

func TestQueryRange_Unreachable(t *testing.T) {
	ep := Endpoint{BaseURL: "http://127.0.0.1:1"}
	_, err := NewClient().QueryRange(context.Background(), ep, "up", 1, 2, 60)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestQueryRange_MalformedResponse(t *testing.T) {
	_, ep := promTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`not-json`))
	})
	_, err := NewClient().QueryRange(context.Background(), ep, "up", 1, 2, 60)
	if err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("err=%v", err)
	}
}

func TestListAlertRules_OK(t *testing.T) {
	_, ep := promTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/rules" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"success","data":{"groups":[
			{"name":"host-rules","rules":[
				{"name":"HighCPU","state":"firing","type":"alerting","health":"ok",
				 "labels":{"severity":"critical"},"annotations":{"summary":"cpu high"}},
				{"name":"DiskFull","state":"inactive","type":"alerting","health":"ok",
				 "labels":{"severity":"warning"},"annotations":{"description":"disk full"}}
			]}
		]}}`))
	})
	rules, err := NewClient().ListAlertRules(context.Background(), ep, domain.AlertRuleQuery{})
	if err != nil {
		t.Fatalf("ListAlertRules: %v", err)
	}
	if len(rules) != 2 {
		t.Fatalf("rules=%+v", rules)
	}
	if rules[0].Name != "HighCPU" || rules[0].Namespace != "host-rules" || rules[0].Severity != "critical" {
		t.Fatalf("rule0=%+v", rules[0])
	}
	if rules[0].RuleID != "host-rules/HighCPU" || !rules[0].Enabled {
		t.Fatalf("rule0 id/enabled=%+v", rules[0])
	}
	// keyword 过滤
	rules, err = NewClient().ListAlertRules(context.Background(), ep, domain.AlertRuleQuery{Keyword: "disk"})
	if err != nil || len(rules) != 1 || rules[0].Name != "DiskFull" {
		t.Fatalf("keyword rules=%+v err=%v", rules, err)
	}
	// limit 截断
	rules, err = NewClient().ListAlertRules(context.Background(), ep, domain.AlertRuleQuery{Limit: 1})
	if err != nil || len(rules) != 1 {
		t.Fatalf("limit rules=%+v err=%v", rules, err)
	}
}
