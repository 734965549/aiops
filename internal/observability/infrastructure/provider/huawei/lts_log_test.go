package huawei

import (
	"context"
	"strings"
	"testing"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	"github.com/734965549/aiops/internal/observability/domain"
)

// fakeCredentialRepo / fakeVault 是 AKSK 解析链路的最小测试假件。
type fakeCredentialRepo struct {
	ref *integdomain.CredentialRef
}

func (f *fakeCredentialRepo) Create(_ context.Context, ref *integdomain.CredentialRef) error {
	f.ref = ref
	return nil
}
func (f *fakeCredentialRepo) Update(_ context.Context, ref *integdomain.CredentialRef) error {
	f.ref = ref
	return nil
}
func (f *fakeCredentialRepo) GetByAccountID(_ context.Context, _ string) (*integdomain.CredentialRef, error) {
	if f.ref == nil {
		return nil, integdomain.ErrNotFound
	}
	return f.ref, nil
}
func (f *fakeCredentialRepo) DeleteByAccountID(_ context.Context, _ string) error {
	f.ref = nil
	return nil
}

type fakeVault struct {
	material integdomain.CredentialMaterial
}

func (f *fakeVault) Encrypt(material integdomain.CredentialMaterial) ([]byte, string, error) {
	return []byte("cipher"), "fp", nil
}
func (f *fakeVault) Decrypt(_ []byte) (integdomain.CredentialMaterial, error) {
	return f.material, nil
}
func (f *fakeVault) Fingerprint(_ integdomain.CredentialMaterial) string { return "fp" }

type mockLTSClient struct {
	rows      []LTSLogRow
	err       error
	gotQuery  LTSLogQuery
	gotRegion string
	gotProj   string
}

func (m *mockLTSClient) SearchLogs(_ context.Context, _ AKSKCredential, projectID, region string, query LTSLogQuery) ([]LTSLogRow, error) {
	m.gotQuery = query
	m.gotRegion = region
	m.gotProj = projectID
	return m.rows, m.err
}

func ltsTestAdapter(lts LogSearchClient) *Adapter {
	repo := &fakeCredentialRepo{ref: &integdomain.CredentialRef{CredentialRefID: "ref-1", AccountID: "acc-1", Ciphertext: []byte("cipher")}}
	vault := &fakeVault{material: integdomain.CredentialMaterial{"access_key": "ak", "secret_key": "sk"}}
	adapter := NewAdapter(NewCredentialProvider(repo, vault), NewCESClient(), nil)
	adapter.WithLTSClient(lts)
	return adapter
}

func ltsAKSKContext(extraConfig string) domain.ProviderContext {
	return domain.ProviderContext{Account: domain.AccountSnapshot{
		AccountID:       "acc-1",
		AuthType:        string(integdomain.AuthAKSK),
		ProjectID:       "project-1",
		Regions:         []string{"cn-north-4"},
		CredentialRefID: "ref-1",
		ExtraConfig:     []byte(extraConfig),
	}}
}

func TestParseLTSConfig(t *testing.T) {
	cfg := ParseLTSConfig([]byte(`{"lts_log_group_id":"g1","lts_log_stream_id":"s1","lts_service_name":"order-api"}`))
	if cfg.LogGroupID != "g1" || cfg.LogStreamID != "s1" || cfg.ServiceName != "order-api" || !cfg.Configured() {
		t.Fatalf("parse wrong: %+v", cfg)
	}
	if ParseLTSConfig(nil).Configured() {
		t.Fatalf("empty config must not be configured")
	}
	if ParseLTSConfig([]byte(`{"lts_log_group_id":"g1"}`)).Configured() {
		t.Fatalf("missing stream id must not be configured")
	}
	if ParseLTSConfig([]byte(`not-json`)).Configured() {
		t.Fatalf("invalid json must degrade to zero value")
	}
}

func TestLineNumToEpochSeconds(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"", 0},
		{"abc", 0},
		{"1775871365836000000", 1775871365}, // 纳秒（19 位）
		{"1775871365836000", 1775871365},    // 微秒（16 位）
		{"1775871365836", 1775871365},       // 毫秒（13 位）
		{"1775871365", 1775871365},          // 秒级原样
	}
	for _, tc := range cases {
		if got := lineNumToEpochSeconds(tc.in); got != tc.want {
			t.Fatalf("lineNumToEpochSeconds(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestMapLTSLogRows(t *testing.T) {
	entries := MapLTSLogRows([]LTSLogRow{
		{Content: "2024 ERROR disk full", LineNum: "1775871365836000000", Labels: map[string]string{"host": "web-1"}},
	}, "order-api")
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry: %+v", entries)
	}
	entry := entries[0]
	if entry.Message != "2024 ERROR disk full" || entry.Service != "order-api" || entry.Ref != "1775871365836000000" {
		t.Fatalf("mapping wrong: %+v", entry)
	}
	if entry.Timestamp != 1775871365 {
		t.Fatalf("timestamp must derive from line_num: %d", entry.Timestamp)
	}
	if entry.Level != "" {
		t.Fatalf("level must stay empty (no honest source): %q", entry.Level)
	}
	if entry.Labels["host"] != "web-1" {
		t.Fatalf("labels must carry through: %+v", entry.Labels)
	}
}

func TestAdapterSearchLogsAKSKRealPath(t *testing.T) {
	mock := &mockLTSClient{rows: []LTSLogRow{
		{Content: "trace abc123 error happened", LineNum: "1775871365836000000"},
		{Content: "unrelated log line", LineNum: "1775871365836000001"},
	}}
	adapter := ltsTestAdapter(mock)
	pctx := ltsAKSKContext(`{"lts_log_group_id":"g1","lts_log_stream_id":"s1","lts_service_name":"order-api"}`)
	entries, err := adapter.SearchLogs(context.Background(), pctx, domain.LogQuery{
		Service: "order-api", Keyword: "error", TraceID: "abc123", From: 1704200000, To: 1704207860, Limit: 100,
	})
	if err != nil {
		t.Fatalf("search logs: %v", err)
	}
	if mock.gotQuery.LogGroupID != "g1" || mock.gotQuery.LogStreamID != "s1" || mock.gotQuery.Keyword != "error" {
		t.Fatalf("lts query wrong: %+v", mock.gotQuery)
	}
	if mock.gotQuery.FromMS != 1704200000000 || mock.gotQuery.ToMS != 1704207860000 {
		t.Fatalf("window must convert to ms: %+v", mock.gotQuery)
	}
	if mock.gotRegion != "cn-north-4" || mock.gotProj != "project-1" {
		t.Fatalf("region/project resolution wrong: %s %s", mock.gotRegion, mock.gotProj)
	}
	// trace_id 本地子串过滤：两行只留一行。
	if len(entries) != 1 || !strings.Contains(entries[0].Message, "abc123") {
		t.Fatalf("trace_id local filter wrong: %+v", entries)
	}
	if entries[0].Service != "order-api" {
		t.Fatalf("service must come from configured stream service: %+v", entries[0])
	}
}

func TestAdapterSearchLogsAKSKMissingConfig(t *testing.T) {
	adapter := ltsTestAdapter(&mockLTSClient{})
	pctx := ltsAKSKContext(`{"sync_mode":"ces"}`)
	_, err := adapter.SearchLogs(context.Background(), pctx, domain.LogQuery{From: 1, To: 2})
	if err == nil || !strings.Contains(err.Error(), "lts_log_group_id") {
		t.Fatalf("missing lts config must fail explicitly: %v", err)
	}
}

func TestAdapterSearchLogsServiceMismatch(t *testing.T) {
	adapter := ltsTestAdapter(&mockLTSClient{})
	pctx := ltsAKSKContext(`{"lts_log_group_id":"g1","lts_log_stream_id":"s1","lts_service_name":"order-api"}`)
	_, err := adapter.SearchLogs(context.Background(), pctx, domain.LogQuery{Service: "other-svc", From: 1, To: 2})
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("service mismatch must fail explicitly: %v", err)
	}
}

func TestAdapterSearchLogsAgencyUnsupported(t *testing.T) {
	adapter := ltsTestAdapter(&mockLTSClient{})
	pctx := domain.ProviderContext{Account: domain.AccountSnapshot{
		AccountID: "acc-1", AuthType: string(integdomain.AuthAgency),
	}}
	_, err := adapter.SearchLogs(context.Background(), pctx, domain.LogQuery{From: 1, To: 2})
	if err == nil || !strings.Contains(err.Error(), "agency") {
		t.Fatalf("agency must fail unsupported: %v", err)
	}
}

type multiLTSClient struct {
	rowsByStream map[string][]LTSLogRow
	queries      []LTSLogQuery
}

func (m *multiLTSClient) SearchLogs(_ context.Context, _ AKSKCredential, _, _ string, query LTSLogQuery) ([]LTSLogRow, error) {
	m.queries = append(m.queries, query)
	return m.rowsByStream[query.LogStreamID], nil
}

func TestParseLTSConfigMultiStream(t *testing.T) {
	cfg := ParseLTSConfig([]byte(`{
		"lts_log_group_id":"g1","lts_log_stream_id":"s1","lts_service_name":"order-api",
		"lts_streams":[{"lts_log_group_id":"g2","lts_log_stream_id":"s2","lts_service_name":"pay-api"},{"lts_log_group_id":"g1","lts_log_stream_id":"s1","lts_service_name":"dup"}]
	}`))
	if !cfg.Configured() {
		t.Fatal("multi-stream config must be configured")
	}
	streams := cfg.StreamList()
	if len(streams) != 2 {
		t.Fatalf("dedupe by group/stream expected 2 streams, got %+v", streams)
	}
}

func TestAdapterSearchLogsLTSMultiStreamMergeAndServiceFilter(t *testing.T) {
	client := &multiLTSClient{rowsByStream: map[string][]LTSLogRow{
		"s1": {{Content: "order error older", LineNum: "1775871365000000000"}},
		"s2": {{Content: "pay error newer", LineNum: "1775871366000000000"}},
	}}
	adapter := ltsTestAdapter(client)
	pctx := ltsAKSKContext(`{
		"lts_log_group_id":"g1","lts_log_stream_id":"s1","lts_service_name":"order-api",
		"lts_streams":[{"lts_log_group_id":"g2","lts_log_stream_id":"s2","lts_service_name":"pay-api"}]
	}`)
	entries, err := adapter.SearchLogs(context.Background(), pctx, domain.LogQuery{From: 1, To: 2, Limit: 10})
	if err != nil {
		t.Fatalf("multi-stream search: %v", err)
	}
	if len(client.queries) != 2 {
		t.Fatalf("expected 2 stream queries, got %d", len(client.queries))
	}
	if len(entries) != 2 || entries[0].Service != "pay-api" || entries[1].Service != "order-api" {
		t.Fatalf("merged order/service wrong: %+v", entries)
	}
	// 指定 service 只查询匹配流。
	client.queries = nil
	entries, err = adapter.SearchLogs(context.Background(), pctx, domain.LogQuery{Service: "pay-api", From: 1, To: 2, Limit: 10})
	if err != nil {
		t.Fatalf("service filter search: %v", err)
	}
	if len(client.queries) != 1 || client.queries[0].LogStreamID != "s2" || len(entries) != 1 || entries[0].Service != "pay-api" {
		t.Fatalf("service route wrong: queries=%+v entries=%+v", client.queries, entries)
	}
}

func TestAdapterSearchLogsAuthNoneStaysFake(t *testing.T) {
	adapter := ltsTestAdapter(&mockLTSClient{})
	pctx := domain.ProviderContext{Account: domain.AccountSnapshot{
		AccountID: "acc-1", AuthType: string(integdomain.AuthNone),
	}}
	entries, err := adapter.SearchLogs(context.Background(), pctx, domain.LogQuery{From: 1, To: 2})
	if err != nil {
		t.Fatalf("auth none must stay fake: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("fake entries expected")
	}
}
