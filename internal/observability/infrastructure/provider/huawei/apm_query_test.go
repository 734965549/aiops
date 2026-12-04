package huawei

import (
	"context"
	"strings"
	"testing"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	"github.com/734965549/aiops/internal/observability/domain"
)

type mockSpanSearchClient struct {
	rows      []APMSpanRow
	err       error
	gotQuery  APMSpanQuery
	gotRegion string
}

func (m *mockSpanSearchClient) SearchSpans(_ context.Context, _ AKSKCredential, _, region string, query APMSpanQuery) ([]APMSpanRow, error) {
	m.gotQuery = query
	m.gotRegion = region
	return m.rows, m.err
}

type mockEnvTopologyClient struct {
	result   *APMTopologyResult
	err      error
	gotQuery APMTopologyQuery
}

func (m *mockEnvTopologyClient) QueryEnvTopology(_ context.Context, _ AKSKCredential, _, _ string, query APMTopologyQuery) (*APMTopologyResult, error) {
	m.gotQuery = query
	return m.result, m.err
}

func apmTestAdapter(spans SpanSearchClient, topology EnvTopologyClient) *Adapter {
	repo := &fakeCredentialRepo{ref: &integdomain.CredentialRef{CredentialRefID: "ref-1", AccountID: "acc-1", Ciphertext: []byte("cipher")}}
	vault := &fakeVault{material: integdomain.CredentialMaterial{"access_key": "ak", "secret_key": "sk"}}
	adapter := NewAdapter(NewCredentialProvider(repo, vault), NewCESClient(), nil)
	adapter.WithAPMClients(spans, topology)
	return adapter
}

func apmAKSKContext(extraConfig string) domain.ProviderContext {
	return domain.ProviderContext{Account: domain.AccountSnapshot{
		AccountID:       "acc-1",
		AuthType:        string(integdomain.AuthAKSK),
		ProjectID:       "project-1",
		Regions:         []string{"cn-north-4"},
		CredentialRefID: "ref-1",
		ExtraConfig:     []byte(extraConfig),
	}}
}

func TestParseAPMConfig(t *testing.T) {
	cfg := ParseAPMConfig([]byte(`{"apm_business_id":162,"apm_env_id":42}`))
	if cfg.BusinessID != 162 || cfg.EnvID != 42 || !cfg.Configured() || !cfg.TopologyConfigured() {
		t.Fatalf("parse wrong: %+v", cfg)
	}
	if ParseAPMConfig(nil).Configured() {
		t.Fatalf("empty config must not be configured")
	}
	partial := ParseAPMConfig([]byte(`{"apm_business_id":162}`))
	if !partial.Configured() || partial.TopologyConfigured() {
		t.Fatalf("business-only config: traces yes topology no: %+v", partial)
	}
	if ParseAPMConfig([]byte(`not-json`)).Configured() {
		t.Fatalf("invalid json must degrade to zero value")
	}
}

func TestAdapterQueryTracesAPMRealPath(t *testing.T) {
	mock := &mockSpanSearchClient{rows: []APMSpanRow{
		{TraceID: "t1", SpanID: "1", Operation: "POST /orders", StartTimeMS: 1704207845000, TimeUsedMS: 250, HasError: true, ErrorReasons: "deadlock"},
		{TraceID: "t1", SpanID: "1-1", Operation: "SELECT orders", StartTimeMS: 1704207846000, TimeUsedMS: 40, HasError: false},
	}}
	adapter := apmTestAdapter(mock, &mockEnvTopologyClient{})
	pctx := apmAKSKContext(`{"apm_business_id":162,"apm_env_id":42}`)
	spans, err := adapter.QueryTraces(context.Background(), pctx, domain.TraceQuery{
		TraceID: "t1", ErrorOnly: true, MinLatencyMS: 100, From: 1704200000, To: 1704207860, Limit: 50,
	})
	if err != nil {
		t.Fatalf("query traces: %v", err)
	}
	if mock.gotQuery.BusinessID != 162 || mock.gotQuery.EnvID != 42 || mock.gotQuery.TraceID != "t1" || mock.gotQuery.MinLatencyMS != 100 {
		t.Fatalf("apm query wrong: %+v", mock.gotQuery)
	}
	if mock.gotRegion != "cn-north-4" {
		t.Fatalf("region resolution wrong: %s", mock.gotRegion)
	}
	// error_only 本地过滤：两行只留错误行。
	if len(spans) != 1 || !spans[0].Error {
		t.Fatalf("error_only filter wrong: %+v", spans)
	}
	span := spans[0]
	if span.TraceID != "t1" || span.Operation != "POST /orders" || span.DurationMS != 250 || span.ErrorSummary != "deadlock" {
		t.Fatalf("span mapping wrong: %+v", span)
	}
	if span.StartTime != 1704207845 {
		t.Fatalf("start time must convert ms to seconds: %d", span.StartTime)
	}
	if span.Status != "error" {
		t.Fatalf("error span status wrong: %s", span.Status)
	}
	if span.Service != "" {
		t.Fatalf("service must stay empty (no honest source): %q", span.Service)
	}
}

func TestAdapterQueryTracesAPMConfigGates(t *testing.T) {
	adapter := apmTestAdapter(&mockSpanSearchClient{}, &mockEnvTopologyClient{})
	// 缺 apm_business_id 显式失败。
	_, err := adapter.QueryTraces(context.Background(), apmAKSKContext(`{}`), domain.TraceQuery{From: 1, To: 2})
	if err == nil || !strings.Contains(err.Error(), "apm_business_id") {
		t.Fatalf("missing config must fail explicitly: %v", err)
	}
	// service 过滤不支持显式失败。
	_, err = adapter.QueryTraces(context.Background(), apmAKSKContext(`{"apm_business_id":162}`), domain.TraceQuery{Service: "order-api", From: 1, To: 2})
	if err == nil || !strings.Contains(err.Error(), "service name filtering") {
		t.Fatalf("service filter must fail explicitly: %v", err)
	}
}

func TestAdapterQueryTracesAgencyAndNone(t *testing.T) {
	adapter := apmTestAdapter(&mockSpanSearchClient{}, &mockEnvTopologyClient{})
	_, err := adapter.QueryTraces(context.Background(), domain.ProviderContext{Account: domain.AccountSnapshot{
		AccountID: "acc-1", AuthType: string(integdomain.AuthAgency),
	}}, domain.TraceQuery{From: 1, To: 2})
	if err == nil || !strings.Contains(err.Error(), "agency") {
		t.Fatalf("agency must fail unsupported: %v", err)
	}
	spans, err := adapter.QueryTraces(context.Background(), domain.ProviderContext{Account: domain.AccountSnapshot{
		AccountID: "acc-1", AuthType: string(integdomain.AuthNone),
	}}, domain.TraceQuery{From: 1, To: 2})
	if err != nil || len(spans) == 0 {
		t.Fatalf("auth none must stay fake: %v", err)
	}
}

func TestAdapterQueryTopologyAPMRealPath(t *testing.T) {
	mock := &mockEnvTopologyClient{result: &APMTopologyResult{
		Nodes: []APMTopoNode{
			{NodeID: "n1", NodeName: "order-api", NodeType: "service"},
			{NodeID: "n2", NodeName: "user-svc", NodeType: "service"},
		},
		Lines: []APMTopoLine{{FromNode: "n1", ToNode: "n2"}},
	}}
	adapter := apmTestAdapter(&mockSpanSearchClient{}, mock)
	pctx := apmAKSKContext(`{"apm_business_id":162,"apm_env_id":42}`)
	snapshot, err := adapter.QueryTopology(context.Background(), pctx, domain.TopologyQuery{
		ApplicationID: "app-1", From: 1704200000, To: 1704207860,
	})
	if err != nil {
		t.Fatalf("query topology: %v", err)
	}
	if mock.gotQuery.BusinessID != 162 || mock.gotQuery.EnvID != 42 {
		t.Fatalf("topology query wrong: %+v", mock.gotQuery)
	}
	if len(snapshot.Nodes) != 2 || len(snapshot.Edges) != 1 {
		t.Fatalf("snapshot mapping wrong: %+v", snapshot)
	}
	if snapshot.Nodes[0].NodeID != "n1" || snapshot.Nodes[0].Name != "order-api" {
		t.Fatalf("node mapping wrong: %+v", snapshot.Nodes[0])
	}
	if snapshot.Edges[0].From != "n1" || snapshot.Edges[0].To != "n2" {
		t.Fatalf("edge mapping wrong: %+v", snapshot.Edges[0])
	}
	// 无统计来源不臆造。
	if snapshot.Edges[0].CallCount != 0 || snapshot.Nodes[0].ErrorRate != 0 {
		t.Fatalf("stats must stay zero (no honest source): %+v", snapshot)
	}
}

func TestAdapterQueryTopologyAPMConfigGate(t *testing.T) {
	adapter := apmTestAdapter(&mockSpanSearchClient{}, &mockEnvTopologyClient{})
	// 只有 business 无 env 显式失败。
	_, err := adapter.QueryTopology(context.Background(), apmAKSKContext(`{"apm_business_id":162}`), domain.TopologyQuery{From: 1, To: 2})
	if err == nil || !strings.Contains(err.Error(), "apm_env_id") {
		t.Fatalf("missing env id must fail explicitly: %v", err)
	}
}
