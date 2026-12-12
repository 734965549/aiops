package observability

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

type fakeTraceAccountLister struct {
	accounts []obsdomain.AccountSnapshot
	err      error
}

func (f *fakeTraceAccountLister) ListTraceAccounts(context.Context) ([]obsdomain.AccountSnapshot, error) {
	return f.accounts, f.err
}

type fakeTraceSearcher struct {
	spansByAccount map[string][]obsdomain.TraceSpan
	errsByAccount  map[string]error
	queries        []obsdomain.TraceQuery
	mu             sync.Mutex
}

func (f *fakeTraceSearcher) QueryTraces(_ context.Context, _ obsapp.Actor, q obsdomain.TraceQuery) (*obsapp.TraceQueryResult, error) {
	f.mu.Lock()
	f.queries = append(f.queries, q)
	f.mu.Unlock()
	if err := f.errsByAccount[q.AccountID]; err != nil {
		return nil, err
	}
	spans := f.spansByAccount[q.AccountID]
	// traceID 过滤（扩展查询）与服务过滤贴近真实后端行为。
	if q.TraceID != "" {
		out := make([]obsdomain.TraceSpan, 0, len(spans))
		for _, span := range spans {
			if span.TraceID == q.TraceID {
				out = append(out, span)
			}
		}
		return &obsapp.TraceQueryResult{Spans: out}, nil
	}
	windowed := make([]obsdomain.TraceSpan, 0, len(spans))
	for _, span := range spans {
		if q.From > 0 && span.StartTime < q.From {
			continue
		}
		if q.To > 0 && span.StartTime > q.To {
			continue
		}
		if q.Service != "" && span.Service != "" && span.Service != q.Service {
			continue
		}
		windowed = append(windowed, span)
	}
	return &obsapp.TraceQueryResult{Spans: windowed}, nil
}

type fakeTraceCoordinateResolver struct {
	ips []string
	err error
}

func (f *fakeTraceCoordinateResolver) ResolveInstancePrivateIPs(context.Context, aiapp.TraceEvidenceCollectQuery) ([]string, error) {
	return f.ips, f.err
}

func traceTestQuery() aiapp.TraceEvidenceCollectQuery {
	return aiapp.TraceEvidenceCollectQuery{
		AccountID: "acc-cloud", Region: "cn-north-4", InstanceID: "rds-1", ResourceID: "res-1",
		From: 1700000000, To: 1700003600,
		ServiceCandidates: []string{"jgcloud-usage"},
	}
}

func traceTestAccounts() []obsdomain.AccountSnapshot {
	return []obsdomain.AccountSnapshot{
		{AccountID: "acc-signoz", Provider: "signoz", CredentialRefID: "cred-signoz", OwnerTeam: "sre", Regions: []string{"cn-north-4"}},
	}
}

func dbSpanAttrs(address string) map[string]string {
	return map[string]string{
		obsdomain.TraceAttrDBSystem:   "postgresql",
		obsdomain.TraceAttrServerAddr: address,
		obsdomain.TraceAttrDBName:     "usage",
		obsdomain.TraceAttrServerPort: "5432",
	}
}

func newTraceTestCollector(searcher *fakeTraceSearcher, accounts []obsdomain.AccountSnapshot, ips []string) *TraceCollector {
	return NewTraceCollector(
		&fakeTraceAccountLister{accounts: accounts}, searcher,
		&fakeApplicationLogAccess{}, &fakeTraceCoordinateResolver{ips: ips}, 0,
	)
}

func TestTraceCollectorHitsDBSpanAndExpandsTrace(t *testing.T) {
	searcher := &fakeTraceSearcher{spansByAccount: map[string][]obsdomain.TraceSpan{
		"acc-signoz": {
			{TraceID: "tr-1", SpanID: "span-entry", Service: "jgcloud-usage", Operation: "POST /orders", StartTime: 1700000050, DurationMS: 900},
			{TraceID: "tr-1", SpanID: "span-db", ParentSpanID: "span-entry", Service: "jgcloud-usage", Operation: "SELECT pg_sleep", StartTime: 1700000100, DurationMS: 800, Attributes: dbSpanAttrs("10.0.1.5:5432")},
			{TraceID: "tr-1", SpanID: "span-redis", ParentSpanID: "span-entry", Service: "jgcloud-usage", Operation: "redis GET", StartTime: 1700000200, DurationMS: 30},
		},
	}}
	collector := newTraceTestCollector(searcher, traceTestAccounts(), []string{"10.0.1.5"})
	result, err := collector.CollectTraces(context.Background(), "u-1", traceTestQuery())
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("status=%s reason=%s", result.Status, result.Reason)
	}
	if len(result.Spans) != 1 {
		t.Fatalf("exactly one db span must hit: %+v", result.Spans)
	}
	hit := result.Spans[0]
	if hit.TraceID != "tr-1" || hit.SpanID != "span-db" {
		t.Fatalf("wrong hit: %+v", hit)
	}
	if hit.ServerAddressMatch != evidence.TraceMatchPrivateIPLiteral {
		t.Fatalf("match basis must be private ip literal: %+v", hit)
	}
	if hit.Corroboration != evidence.TraceCorroborationServiceNameOnly {
		t.Fatalf("service-only retrieval must be annotated service_name_only: %+v", hit)
	}
	if hit.ServerPort != "5432" || hit.DBSystem != "postgresql" {
		t.Fatalf("db coordinates missing: %+v", hit)
	}
	if hit.Entry == nil || hit.Entry.SpanID != "span-entry" || hit.Entry.Operation != "POST /orders" {
		t.Fatalf("expansion must find the trace entry: %+v", hit.Entry)
	}
	if hit.LongestChild == nil || hit.LongestChild.SpanID != "span-db" {
		t.Fatalf("longest child excludes the entry span: %+v", hit.LongestChild)
	}
	// server.address 原文绝不进入证据。
	if raw, _ := json.Marshal(result); strings.Contains(string(raw), "10.0.1.5") {
		t.Fatalf("raw instance ip must never enter the evidence payload: %s", raw)
	}
	if result.Query.MatchBasis != evidence.TraceMatchPrivateIPLiteral {
		t.Fatalf("query context must record match basis: %+v", result.Query)
	}
}

func hasLimitation(limitations []string, want string) bool {
	for _, item := range limitations {
		if item == want {
			return true
		}
	}
	return false
}

func TestTraceCollectorWorkloadScopeHitCarriesK8sCorroboration(t *testing.T) {
	searcher := &fakeTraceSearcher{spansByAccount: map[string][]obsdomain.TraceSpan{
		"acc-signoz": {
			{TraceID: "tr-1", SpanID: "span-db", Service: "jgcloud-usage", Operation: "UPDATE usage", StartTime: 1700000100, DurationMS: 500, Attributes: dbSpanAttrs("10.0.1.5:5432")},
		},
	}}
	collector := newTraceTestCollector(searcher, traceTestAccounts(), []string{"10.0.1.5"})
	q := traceTestQuery()
	q.ServiceCandidates = nil // 只靠工作负载锚定
	q.WorkloadScopes = []aiapp.ApplicationLogWorkloadScope{{Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage-server", PodName: "usage-server-abc"}}
	result, err := collector.CollectTraces(context.Background(), "u-1", q)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Spans) != 1 {
		t.Fatalf("status=%s spans=%d", result.Status, len(result.Spans))
	}
	hit := result.Spans[0]
	if hit.Corroboration != evidence.TraceCorroborationK8sAttributes {
		t.Fatalf("workload anchored hit must carry k8s_attributes corroboration: %+v", hit)
	}
	if hit.SourceNamespace != "prod" || hit.SourceWorkload != "usage-server" {
		t.Fatalf("k8s identity missing: %+v", hit)
	}
	// 锚定检索必须先于 service.name 候选发出，且带资源属性过滤。
	if len(searcher.queries) == 0 || len(searcher.queries[0].ResourceAttributes) == 0 {
		t.Fatalf("first query must be the workload-anchored resource-attribute filter: %+v", searcher.queries)
	}
	if searcher.queries[0].ResourceAttributes["k8s.namespace.name"] != "prod" || searcher.queries[0].ResourceAttributes["k8s.deployment.name"] != "usage-server" {
		t.Fatalf("resource attributes mismatch: %+v", searcher.queries[0].ResourceAttributes)
	}
}

func TestTraceCollectorDedupePrefersK8sCorroboration(t *testing.T) {
	searcher := &fakeTraceSearcher{spansByAccount: map[string][]obsdomain.TraceSpan{
		"acc-signoz": {
			{TraceID: "tr-1", SpanID: "span-db", Service: "jgcloud-usage", Operation: "UPDATE usage", StartTime: 1700000100, DurationMS: 500, Attributes: dbSpanAttrs("10.0.1.5:5432")},
		},
	}}
	collector := newTraceTestCollector(searcher, traceTestAccounts(), []string{"10.0.1.5"})
	q := traceTestQuery() // service 候选 + 工作负载范围同时存在，同一 span 两阶段都命中
	q.WorkloadScopes = []aiapp.ApplicationLogWorkloadScope{{Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage-server"}}
	result, err := collector.CollectTraces(context.Background(), "u-1", q)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Spans) != 1 {
		t.Fatalf("span must be deduped across phases: %+v", result.Spans)
	}
	if result.Spans[0].Corroboration != evidence.TraceCorroborationK8sAttributes {
		t.Fatalf("dedupe must prefer the k8s anchored annotation: %+v", result.Spans[0])
	}
}

func TestTraceCollectorIgnoresNonDBSpansAndForeignAddresses(t *testing.T) {
	searcher := &fakeTraceSearcher{spansByAccount: map[string][]obsdomain.TraceSpan{
		"acc-signoz": {
			{TraceID: "tr-1", SpanID: "span-http", Service: "jgcloud-usage", Operation: "GET /health", StartTime: 1700000100, DurationMS: 5},
			{TraceID: "tr-1", SpanID: "span-db-other", Service: "jgcloud-usage", Operation: "SELECT x", StartTime: 1700000110, DurationMS: 8, Attributes: dbSpanAttrs("10.0.9.9:5432")}, // 其他实例
			{TraceID: "tr-1", SpanID: "span-db-host", Service: "jgcloud-usage", Operation: "SELECT y", StartTime: 1700000120, DurationMS: 9, Attributes: dbSpanAttrs("rds-xyz.cn-north-4.rds.huaweicloud.com")},
		},
	}}
	collector := newTraceTestCollector(searcher, traceTestAccounts(), []string{"10.0.1.5"})
	result, err := collector.CollectTraces(context.Background(), "u-1", traceTestQuery())
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("status=%s", result.Status)
	}
	if len(result.Spans) != 0 {
		t.Fatalf("no span may hit: %+v", result.Spans)
	}
	if !hasLimitation(result.Limitations, evidence.LimitationTraceHostnameUnresolved) {
		t.Fatalf("hostname form server.address must be registered: %+v", result.Limitations)
	}
	if !hasLimitation(result.Limitations, evidence.LimitationTraceNoDBSpansInWindow) {
		t.Fatalf("zero hits must be registered: %+v", result.Limitations)
	}
}

func TestTraceCollectorSkipsWithoutCandidatesAndScopes(t *testing.T) {
	collector := newTraceTestCollector(&fakeTraceSearcher{}, traceTestAccounts(), []string{"10.0.1.5"})
	q := traceTestQuery()
	q.ServiceCandidates = nil
	result, err := collector.CollectTraces(context.Background(), "u-1", q)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != aiapp.EvidenceStatusSkipped {
		t.Fatalf("status=%s", result.Status)
	}
}

func TestTraceCollectorInstanceCoordinateFailures(t *testing.T) {
	searcher := &fakeTraceSearcher{spansByAccount: map[string][]obsdomain.TraceSpan{
		"acc-signoz": {{TraceID: "tr-1", SpanID: "span-db", StartTime: 1700000100, Attributes: dbSpanAttrs("10.0.1.5:5432")}},
	}}
	// 解析错误：error + limitation，不发起任何后端查询。
	resolver := &fakeTraceCoordinateResolver{err: errors.New("rds api down")}
	collector := NewTraceCollector(&fakeTraceAccountLister{accounts: traceTestAccounts()}, searcher, &fakeApplicationLogAccess{}, resolver, 0)
	result, err := collector.CollectTraces(context.Background(), "u-1", traceTestQuery())
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != aiapp.EvidenceStatusError {
		t.Fatalf("status=%s", result.Status)
	}
	if !hasLimitation(result.Limitations, evidence.LimitationTraceInstanceIPUnknown) {
		t.Fatalf("limitation missing: %+v", result.Limitations)
	}
	if len(searcher.queries) != 0 {
		t.Fatal("no backend query may be issued when coordinates are unknown")
	}
	// 坐标为空：skipped。
	resolverEmpty := &fakeTraceCoordinateResolver{ips: nil}
	collector = NewTraceCollector(&fakeTraceAccountLister{accounts: traceTestAccounts()}, searcher, &fakeApplicationLogAccess{}, resolverEmpty, 0)
	result, err = collector.CollectTraces(context.Background(), "u-1", traceTestQuery())
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != aiapp.EvidenceStatusSkipped {
		t.Fatalf("status=%s", result.Status)
	}
}

func TestTraceCollectorSkipsHuaweiAndCredentiallessAccounts(t *testing.T) {
	searcher := &fakeTraceSearcher{}
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-fake", Provider: "signoz", CredentialRefID: ""},                                  // 无凭证：fake scaffold 风险，前置排除
		{AccountID: "acc-huawei", Provider: "huawei_cloud", CredentialRefID: "cred-hw", AuthType: "ak_sk"}, // APM 无法诚实聚焦
	}
	collector := newTraceTestCollector(searcher, accounts, []string{"10.0.1.5"})
	result, err := collector.CollectTraces(context.Background(), "u-1", traceTestQuery())
	if err != nil {
		t.Fatal(err)
	}
	if len(searcher.queries) != 0 {
		t.Fatalf("no query may be issued to fake/apm backends: %d", len(searcher.queries))
	}
	if !hasLimitation(result.Limitations, limitationTraceBackendScopingUnsupported) {
		t.Fatalf("apm scoping limitation missing: %+v", result.Limitations)
	}
	if !hasLimitation(result.Limitations, "fake_scaffold_results_excluded") {
		t.Fatalf("fake scaffold exclusion must be registered: %+v", result.Limitations)
	}
}

func TestTraceCollectorQueryBudgetCapsAmplification(t *testing.T) {
	searcher := &fakeTraceSearcher{spansByAccount: map[string][]obsdomain.TraceSpan{
		"acc-signoz": {},
	}}
	collector := newTraceTestCollector(searcher, traceTestAccounts(), []string{"10.0.1.5"})
	q := traceTestQuery()
	q.ServiceCandidates = []string{"svc-a", "svc-b", "svc-c", "svc-d", "svc-e"}
	q.Anchors = []aiapp.ApplicationLogAnchor{
		{Unix: 1700001000, Label: "a"}, {Unix: 1700002000, Label: "b"},
		{Unix: 1700003000, Label: "c"}, {Unix: 1700003200, Label: "d"},
	}
	q.AnchorWindowSeconds = 60
	result, err := collector.CollectTraces(context.Background(), "u-1", q)
	if err != nil {
		t.Fatal(err)
	}
	if len(searcher.queries) > traceMaxQueries {
		t.Fatalf("query count %d exceeds budget %d", len(searcher.queries), traceMaxQueries)
	}
	if !hasLimitation(result.Limitations, evidence.LimitationTraceQueryBudgetExhausted) {
		t.Fatalf("budget exhaustion must be registered: %+v", result.Limitations)
	}
}

func TestTraceCollectorExpansionCap(t *testing.T) {
	spans := []obsdomain.TraceSpan{}
	for i := 0; i < traceExpansionMaxTraces+3; i++ {
		spans = append(spans, obsdomain.TraceSpan{
			TraceID: "tr-" + string(rune('a'+i)), SpanID: "span-db-" + string(rune('a'+i)),
			Service: "jgcloud-usage", Operation: "SELECT x", StartTime: 1700000100 + int64(i),
			Attributes: dbSpanAttrs("10.0.1.5:5432"),
		})
	}
	searcher := &fakeTraceSearcher{spansByAccount: map[string][]obsdomain.TraceSpan{"acc-signoz": spans}}
	collector := newTraceTestCollector(searcher, traceTestAccounts(), []string{"10.0.1.5"})
	result, err := collector.CollectTraces(context.Background(), "u-1", traceTestQuery())
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("status=%s reason=%s", result.Status, result.Reason)
	}
	expanded := 0
	for _, hit := range result.Spans {
		if hit.Entry != nil || hit.LongestChild != nil {
			expanded++
		}
	}
	if expanded > traceExpansionMaxTraces {
		t.Fatalf("expansion %d exceeds cap %d", expanded, traceExpansionMaxTraces)
	}
	if !hasLimitation(result.Limitations, evidence.LimitationTraceExpansionBudgetExhausted) {
		t.Fatalf("expansion budget must be registered: %+v", result.Limitations)
	}
}

func TestTraceCollectorBackendFailureFallsThrough(t *testing.T) {
	accounts := append(traceTestAccounts(), obsdomain.AccountSnapshot{AccountID: "acc-signoz-2", Provider: "signoz", CredentialRefID: "cred-2"})
	searcher := &fakeTraceSearcher{
		errsByAccount: map[string]error{"acc-signoz": errors.New("timeout")},
		spansByAccount: map[string][]obsdomain.TraceSpan{
			"acc-signoz-2": {{TraceID: "tr-1", SpanID: "span-db", Service: "jgcloud-usage", StartTime: 1700000100, Attributes: dbSpanAttrs("10.0.1.5:5432")}},
		},
	}
	collector := newTraceTestCollector(searcher, accounts, []string{"10.0.1.5"})
	result, err := collector.CollectTraces(context.Background(), "u-1", traceTestQuery())
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Spans) != 1 {
		t.Fatalf("second backend must serve the evidence: status=%s spans=%d", result.Status, len(result.Spans))
	}
	if result.AccountID != "acc-signoz-2" {
		t.Fatalf("backend identity mismatch: %+v", result.AccountID)
	}
}

func TestPickTraceEntryAndLongestChild(t *testing.T) {
	entry, longest := pickTraceEntryAndLongestChild([]obsdomain.TraceSpan{
		{SpanID: "root", StartTime: 100, DurationMS: 1000},
		{SpanID: "child-1", ParentSpanID: "root", StartTime: 110, DurationMS: 300},
		{SpanID: "child-2", ParentSpanID: "root", StartTime: 120, DurationMS: 700},
	})
	if entry == nil || entry.SpanID != "root" {
		t.Fatalf("entry must be the parentless span: %+v", entry)
	}
	if longest == nil || longest.SpanID != "child-2" {
		t.Fatalf("longest child excludes the entry: %+v", longest)
	}
	// 全部 span 都有父 span（跨窗残缺）时入口为空、最长子仍给出。
	entry, longest = pickTraceEntryAndLongestChild([]obsdomain.TraceSpan{
		{SpanID: "a", ParentSpanID: "missing", StartTime: 100, DurationMS: 100},
		{SpanID: "b", ParentSpanID: "a", StartTime: 110, DurationMS: 50},
	})
	if entry != nil {
		t.Fatalf("no parentless span => no entry: %+v", entry)
	}
	if longest == nil || longest.SpanID != "a" {
		t.Fatalf("longest child still reported: %+v", longest)
	}
}
