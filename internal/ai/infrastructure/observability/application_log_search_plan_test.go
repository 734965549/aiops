package observability

import (
	"context"
	"fmt"
	"strings"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

func TestBuildApplicationLogWindows(t *testing.T) {
	q := aiapp.ApplicationLogCollectQuery{From: 1000, To: 9000}
	if got := buildApplicationLogWindows(q); len(got) != 1 || got[0].From != 1000 || got[0].To != 9000 {
		t.Fatalf("no anchors => whole window: %+v", got)
	}
	q.Anchors = []aiapp.ApplicationLogAnchor{
		{Unix: 1050, Label: "a"}, // 窗口被裁剪到采集窗口起点
		{Unix: 1100, Label: "b"}, // 与 a 重叠，合并
		{Unix: 5000, Label: "c"},
		{Unix: 20000, Label: "outside"}, // 完全在采集窗口外，丢弃
		{Unix: 7000, Label: "d"},
	}
	q.AnchorWindowSeconds = 120
	got := buildApplicationLogWindows(q)
	if len(got) != 3 {
		t.Fatalf("expected 3 merged windows: %+v", got)
	}
	if got[0].From != 1000 || got[0].To != 1220 || got[0].Label != "a" {
		t.Fatalf("first window must be clipped, merged and keep the first label: %+v", got[0])
	}
	if got[1].From != 4880 || got[1].To != 5120 || got[2].From != 6880 {
		t.Fatalf("other windows: %+v", got)
	}
}

func TestBuildApplicationLogWindowsCapsCount(t *testing.T) {
	q := aiapp.ApplicationLogCollectQuery{From: 0, To: 100000, AnchorWindowSeconds: 10}
	for i := 1; i <= 10; i++ {
		q.Anchors = append(q.Anchors, aiapp.ApplicationLogAnchor{Unix: int64(i * 1000), Label: fmt.Sprintf("a%d", i)})
	}
	got := buildApplicationLogWindows(q)
	if len(got) != maxApplicationLogWindows || got[0].Label != "a1" {
		t.Fatalf("windows must be capped keeping the highest-priority anchors: %+v", got)
	}
}

func TestMergeApplicationLogWindowsCascadesBridgingWindow(t *testing.T) {
	// 乱序锚点：第三个窗口桥接前两个已合并窗口，必须级联吸收为一个窗口；
	// 单遍合并不重扫时会留下相互重叠的窗口，重复消耗查询预算。
	got := mergeApplicationLogWindows([]aiapp.ApplicationLogWindow{
		{From: 100, To: 200, Label: "a"},
		{From: 300, To: 400, Label: "b"},
		{From: 150, To: 350, Label: "c"},
	})
	if len(got) != 1 {
		t.Fatalf("bridging window must cascade-merge into one: %+v", got)
	}
	if got[0].From != 100 || got[0].To != 400 || got[0].Label != "a" {
		t.Fatalf("merged window keeps first label and full span: %+v", got[0])
	}

	// 反序同例：桥接窗口先并入靠后的窗口，级联仍须吸收另一侧。
	got = mergeApplicationLogWindows([]aiapp.ApplicationLogWindow{
		{From: 300, To: 400, Label: "b"},
		{From: 100, To: 200, Label: "a"},
		{From: 150, To: 350, Label: "c"},
	})
	if len(got) != 1 || got[0].From != 100 || got[0].To != 400 {
		t.Fatalf("reverse-order cascade must still produce one full window: %+v", got)
	}

	// 不重叠窗口保持独立，顺序即优先级。
	got = mergeApplicationLogWindows([]aiapp.ApplicationLogWindow{
		{From: 100, To: 200, Label: "a"},
		{From: 300, To: 400, Label: "b"},
		{From: 500, To: 600, Label: "c"},
	})
	if len(got) != 3 {
		t.Fatalf("disjoint windows stay separate: %+v", got)
	}
	for i := 1; i < len(got); i++ {
		for j := 0; j < i; j++ {
			if got[i].From <= got[j].To && got[i].To >= got[j].From {
				t.Fatalf("output windows must be pairwise non-overlapping: %+v", got)
			}
		}
	}
}

func TestPrepareApplicationLogEntriesFiltersTagsAndRanks(t *testing.T) {
	entries := []aiapp.ApplicationLogEntry{
		{Severity: "info", BodySummary: "request accepted"},
		{Severity: "warn", BodySummary: "slow response"},
		{Severity: "error", BodySummary: "HikariPool-1 - Connection is not available, request timed out"},
		{Severity: "", BodySummary: "level unknown but kept"},
		{Severity: "error", BodySummary: "unrelated failure"},
	}
	out, dropped := prepareApplicationLogEntries(entries, "WARN", []string{"transaction", " Timed Out "})
	if dropped != 1 || len(out) != 4 {
		t.Fatalf("info must be dropped, unknown level kept: dropped=%d out=%+v", dropped, out)
	}
	if out[0].MatchedKeyword != "Timed Out" || !strings.Contains(out[0].BodySummary, "Hikari") {
		t.Fatalf("keyword hit must lead and carry the whitelist keyword: %+v", out[0])
	}
	if out[1].Severity != "error" || out[1].MatchedKeyword != "" {
		t.Fatalf("then higher severity first: %+v", out[1])
	}
	if got, dropped := prepareApplicationLogEntries(entries, "", nil); dropped != 0 || len(got) != len(entries) || got[0].BodySummary != entries[0].BodySummary {
		t.Fatalf("no hints must be a no-op: %+v", got)
	}
}

func TestApplicationLogAnchorsFromSessions(t *testing.T) {
	out := &aiapp.PostgresEvidenceResult{Sessions: []aiapp.PostgresSession{
		{SessionID: 11, SampleTime: "2026-12-09 15:46:00", SessionStatus: "idle in transaction", TransactionStartTime: "2026-12-09 15:45:50", StateChangeTime: "2026-12-09 15:45:51", TransactionExecutionTime: 600},
		{SessionID: 11, SampleTime: "2026-12-09 15:56:00", SessionStatus: "idle in transaction", TransactionStartTime: "2026-12-09 15:45:50", StateChangeTime: "2026-12-09 15:45:51", TransactionExecutionTime: 610},
	}}
	anchors := applicationLogAnchors(out)
	if len(anchors) != 3 {
		t.Fatalf("expected start/idle/last anchors: %+v", anchors)
	}
	if !strings.Contains(anchors[0].Label, "pid 11 事务开启") || !strings.Contains(anchors[1].Label, "idle in transaction") || !strings.Contains(anchors[2].Label, "最后一次观测") {
		t.Fatalf("anchor labels: %+v", anchors)
	}
	if applicationLogAnchors(&aiapp.PostgresEvidenceResult{}) != nil {
		t.Fatalf("no sessions => no anchors")
	}
	if _, hints := applicationLogSearchPlan(out, aiapp.PostgresEvidenceQuery{}); hints.MinSeverity != "" || len(hints.Keywords) != 0 {
		t.Fatalf("no hints => legacy behavior: %+v", hints)
	}
}

func TestApplicationLogCollectorAnchoredSearch(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-signoz": {
			{Timestamp: 1700000100, Level: "info", Service: "jgcloud-usage", Message: "noise"},
			{Timestamp: 1700000200, Level: "warn", Service: "jgcloud-usage", Message: "slow"},
			{Timestamp: 1700000250, Level: "warn", Service: "jgcloud-usage", Message: "connection pool wait"},
			{Timestamp: 1700000300, Level: "error", Service: "jgcloud-usage", Message: "transaction rollback failed"},
		},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, &fakeApplicationLogAccess{}, 0)
	q := applicationLogTestQuery()
	q.Limit = 2
	q.Anchors = []aiapp.ApplicationLogAnchor{{Unix: 1700000200, Label: "pid 1 事务开启"}, {Unix: 1700003000, Label: "pid 1 最后一次观测"}}
	q.AnchorWindowSeconds = 120
	q.MinSeverity = "WARN"
	q.Keywords = []string{"rollback"}

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(searcher.queries) != 2 {
		t.Fatalf("one query per candidate x window expected: %+v", searcher.queries)
	}
	if searcher.queries[0].From != 1700000080 || searcher.queries[0].To != 1700000320 || searcher.queries[0].MinSeverity != "WARN" || searcher.queries[0].Limit != 2 {
		t.Fatalf("anchored query shape: %+v", searcher.queries[0])
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 2 {
		t.Fatalf("result must be ranked and cut to limit: %+v", result)
	}
	if result.Entries[0].MatchedKeyword != "rollback" || result.Entries[0].Severity != "error" {
		t.Fatalf("keyword hit must lead: %+v", result.Entries)
	}
	for _, entry := range result.Entries {
		if entry.Severity == "info" {
			t.Fatalf("below-threshold entries must be filtered locally: %+v", result.Entries)
		}
	}
	if !result.Truncated {
		t.Fatalf("cutting ranked entries to the limit must mark truncated: %+v", result)
	}
	if result.Query.QueriesIssued != 2 || len(result.Query.Windows) != 2 || result.Query.MinSeverity != "WARN" || len(result.Query.Keywords) != 1 {
		t.Fatalf("query context must describe the plan: %+v", result.Query)
	}
	found := false
	for _, limitation := range result.Limitations {
		found = found || limitation == "min_severity_filtered_locally"
	}
	if !found {
		t.Fatalf("local severity filtering must be recorded: %+v", result.Limitations)
	}
}

func TestApplicationLogCollectorQueryBudget(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, &fakeApplicationLogAccess{}, 0)
	q := applicationLogTestQuery()
	q.ServiceCandidates = nil
	for i := 0; i < 8; i++ {
		q.ServiceCandidates = append(q.ServiceCandidates, fmt.Sprintf("svc-%d", i))
	}
	q.To = q.From + 100000
	q.AnchorWindowSeconds = 10
	for i := 0; i < 4; i++ {
		q.Anchors = append(q.Anchors, aiapp.ApplicationLogAnchor{Unix: q.From + int64(i)*10000 + 5000})
	}
	result, err := collector.CollectApplicationLogs(context.Background(), "u", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(searcher.queries) != applicationLogMaxQueries || result.Query.QueriesIssued != applicationLogMaxQueries {
		t.Fatalf("queries must be capped at %d: issued=%d", applicationLogMaxQueries, len(searcher.queries))
	}
	found := false
	for _, limitation := range result.Limitations {
		found = found || limitation == "query_budget_exhausted"
	}
	if !found || !result.Truncated {
		t.Fatalf("budget exhaustion must be explicit: %+v", result)
	}
}

func TestApplicationLogCollectorLegacyBehaviorWithoutHints(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-signoz": {{Timestamp: 1700000100, Level: "info", Service: "jgcloud-usage", Message: "plain"}},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, &fakeApplicationLogAccess{}, 0)
	result, err := collector.CollectApplicationLogs(context.Background(), "u", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(searcher.queries) != 1 || searcher.queries[0].MinSeverity != "" || searcher.queries[0].From != 1700000000 || searcher.queries[0].To != 1700003600 {
		t.Fatalf("legacy query must cover the whole window without severity filter: %+v", searcher.queries)
	}
	if len(result.Entries) != 1 || result.Entries[0].Severity != "info" || result.Query.Windows != nil {
		t.Fatalf("legacy result unchanged: %+v", result)
	}
}

func TestApplicationLogCollectorSkipsUnconfiguredLTS(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{}
	accounts := []obsdomain.AccountSnapshot{{AccountID: "acc-huawei", Provider: "huawei_cloud", AuthType: "ak_sk", CredentialRefID: "cred-1", OwnerTeam: "sre", ExtraConfig: []byte(`{"lts_auto_discover":false}`)}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, &fakeApplicationLogAccess{}, 0)
	result, err := collector.CollectApplicationLogs(context.Background(), "u", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(searcher.queries) != 0 {
		t.Fatalf("an unconfigured LTS account must not be queried: %+v", searcher.queries)
	}
	if result.Status != aiapp.EvidenceStatusUnsupported || len(result.CollectionErrors) != 0 {
		t.Fatalf("not configured is unsupported, not a query failure: %+v", result)
	}
	found := false
	for _, limitation := range result.Limitations {
		found = found || limitation == "lts_not_configured"
	}
	if !found {
		t.Fatalf("lts_not_configured limitation expected: %+v", result.Limitations)
	}
}

func TestApplicationLogCollectorDefaultsToLTSAutoDiscovery(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{}
	accounts := []obsdomain.AccountSnapshot{{AccountID: "acc-huawei", Provider: "huawei_cloud", AuthType: "ak_sk", CredentialRefID: "cred-1", OwnerTeam: "sre"}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, &fakeApplicationLogAccess{}, 0)
	result, err := collector.CollectApplicationLogs(context.Background(), "u", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(searcher.queries) == 0 {
		t.Fatalf("default LTS auto-discovery account must be queried: %+v", result)
	}
	for _, limitation := range result.Limitations {
		if limitation == "lts_not_configured" {
			t.Fatalf("auto-discovery account must not be reported as lts_not_configured: %+v", result.Limitations)
		}
	}
	if result.Status != aiapp.EvidenceStatusOK || result.AccountID != "acc-huawei" {
		t.Fatalf("auto-discovery empty success must stay ok: %+v", result)
	}
}

func TestApplicationLogCollectorConfiguredLTSAndMixedBackends(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-signoz": {{Timestamp: 1700000100, Level: "error", Service: "jgcloud-usage", Message: "boom"}},
	}}
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-huawei-bad", Provider: "huawei_cloud", AuthType: "ak_sk", CredentialRefID: "cred-1", ExtraConfig: []byte(`{"lts_auto_discover":false}`)},
		{AccountID: "acc-signoz", Provider: "signoz", CredentialRefID: "cred-2"},
		{AccountID: "acc-huawei-ok", Provider: "huawei_cloud", AuthType: "ak_sk", CredentialRefID: "cred-3", ExtraConfig: []byte(`{"lts_log_group_id":"g","lts_log_stream_id":"s"}`)},
	}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, &fakeApplicationLogAccess{}, 0)
	result, err := collector.CollectApplicationLogs(context.Background(), "u", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	for _, query := range searcher.queries {
		if query.AccountID == "acc-huawei-bad" {
			t.Fatalf("unconfigured LTS account was queried")
		}
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 1 || result.AccountID == "acc-huawei-bad" {
		t.Fatalf("a configured backend must still provide evidence: %+v", result)
	}
}
