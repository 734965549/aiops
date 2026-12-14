package observability

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeLogAccountLister struct {
	accounts []obsdomain.AccountSnapshot
	err      error
}

func (f *fakeLogAccountLister) ListLogAccounts(context.Context) ([]obsdomain.AccountSnapshot, error) {
	return f.accounts, f.err
}

type fakeApplicationLogSearcher struct {
	entriesByAccount        map[string][]obsdomain.LogEntry
	entriesByAccountService map[string][]obsdomain.LogEntry
	errsByAccount           map[string]error
	errsByAccountService    map[string]error
	queries                 []obsdomain.LogQuery
	actors                  []obsapp.Actor
	mu                      sync.Mutex
}

func (f *fakeApplicationLogSearcher) SearchLogs(_ context.Context, actor obsapp.Actor, q obsdomain.LogQuery) (*obsapp.LogSearchResult, error) {
	f.mu.Lock()
	f.queries = append(f.queries, q)
	f.actors = append(f.actors, actor)
	f.mu.Unlock()
	key := q.AccountID + "|" + q.Service
	if err := f.errsByAccountService[key]; err != nil {
		return nil, err
	}
	if err := f.errsByAccount[q.AccountID]; err != nil {
		return nil, err
	}
	entries := f.entriesByAccountService[key]
	if entries == nil {
		entries = f.entriesByAccount[q.AccountID]
	}
	// 按查询窗口过滤，贴近真实后端行为；服务过滤同样生效（空 service 表示不过滤）。
	windowed := make([]obsdomain.LogEntry, 0, len(entries))
	for _, entry := range entries {
		if q.From > 0 && entry.Timestamp < q.From {
			continue
		}
		if q.To > 0 && entry.Timestamp > q.To {
			continue
		}
		if q.Service != "" && entry.Service != "" && entry.Service != q.Service {
			continue
		}
		windowed = append(windowed, entry)
	}
	return &obsapp.LogSearchResult{Entries: windowed}, nil
}

type fakeApplicationLogAccess struct {
	denied map[string]bool
	refs   []aiapp.AccountRef
}

func (f *fakeApplicationLogAccess) Authorize(_ context.Context, _ string, ref aiapp.AccountRef) error {
	f.refs = append(f.refs, ref)
	if f.denied[ref.AccountID] {
		return apperr.New(apperr.CodePermissionDenied, "denied")
	}
	return nil
}

func applicationLogTestQuery() aiapp.ApplicationLogCollectQuery {
	return aiapp.ApplicationLogCollectQuery{
		ServiceCandidates: []string{"jgcloud-usage"},
		From:              1700000000,
		To:                1700003600,
		Limit:             10,
	}
}

func applicationLogTestAccounts() []obsdomain.AccountSnapshot {
	return []obsdomain.AccountSnapshot{
		{AccountID: "acc-signoz", Provider: "signoz", CredentialRefID: "cred-signoz", OwnerTeam: "sre", Regions: []string{"cn-north-4"}},
	}
}

func TestApplicationLogCollectorAuthorizesAccountAndPassesUserActor(t *testing.T) {
	accounts := applicationLogTestAccounts()
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-signoz": {{Timestamp: 1700000100, Level: "ERROR", Service: "jgcloud-usage", Message: "connection reset"}},
	}}
	access := &fakeApplicationLogAccess{}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, access, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 1 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.AccountID != "acc-signoz" || result.Provider != "signoz" {
		t.Fatalf("evidence must be attributed to the selected log backend: %+v", result)
	}
	if result.Query == nil || result.Query.BackendAccountID != "acc-signoz" || result.Query.BackendProvider != "signoz" {
		t.Fatalf("query context missing backend lineage: %+v", result.Query)
	}
	if len(access.refs) != 1 || access.refs[0].AccountID != "acc-signoz" || access.refs[0].OwnerTeam != "sre" {
		t.Fatalf("account access was not checked: %+v", access.refs)
	}
	if len(searcher.actors) != 1 || searcher.actors[0].UserID != "user-1" {
		t.Fatalf("search actor must inherit user identity: %+v", searcher.actors)
	}
}

func TestApplicationLogCollectorDeniedAccountIsNotQueried(t *testing.T) {
	accounts := applicationLogTestAccounts()
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{}}
	access := &fakeApplicationLogAccess{denied: map[string]bool{"acc-signoz": true}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, access, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusPermissionDenied {
		t.Fatalf("denied accounts must produce permission_denied: %+v", result)
	}
	if len(searcher.queries) != 0 {
		t.Fatalf("denied account must not be queried: %+v", searcher.queries)
	}
}

func TestApplicationLogCollectorExcludesFakeScaffoldAndUsesNextRealBackend(t *testing.T) {
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-fake", Provider: "signoz"},
		{AccountID: "acc-real", Provider: "signoz", CredentialRefID: "cred-real"},
	}
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-fake": {{Timestamp: 1700000100, Level: "INFO", Service: "jgcloud-usage", Message: "scaffold", Labels: map[string]string{"fake": "true"}}},
		"acc-real": {{Timestamp: 1700000200, Level: "WARN", Service: "jgcloud-usage", Message: "real"}},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || result.AccountID != "acc-real" || len(result.Entries) != 1 {
		t.Fatalf("fake scaffold must not become diagnostic evidence: %+v", result)
	}
	if result.Entries[0].BodySummary != "real" {
		t.Fatalf("wrong entries selected: %+v", result.Entries)
	}
	if len(result.Limitations) == 0 {
		t.Fatalf("fake scaffold exclusion must be visible: %+v", result.Limitations)
	}
	for _, query := range searcher.queries {
		if query.AccountID == "acc-fake" {
			t.Fatalf("account without credential material must not be queried: %+v", searcher.queries)
		}
	}
}

func TestApplicationLogCollectorFederatesSameScopeGroup(t *testing.T) {
	// 批次 F6c：同数据范围指纹组（owner_team+regions 一致）的后端全部查询并合并。
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-a", Provider: "signoz", CredentialRefID: "cred-a"},
		{AccountID: "acc-b", Provider: "signoz", CredentialRefID: "cred-b"},
	}
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-a": {{Timestamp: 1700000100, Level: "ERROR", Service: "jgcloud-usage", Message: "first backend"}},
		"acc-b": {{Timestamp: 1700000200, Level: "WARN", Service: "jgcloud-usage", Message: "second backend"}},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 2 {
		t.Fatalf("same-scope backends must federate: %+v", result)
	}
	// 条目逐条携带后端归属。
	byBackend := map[string]string{}
	for _, entry := range result.Entries {
		byBackend[entry.BackendAccountID] = entry.BodySummary
	}
	if byBackend["acc-a"] != "first backend" || byBackend["acc-b"] != "second backend" {
		t.Fatalf("per-entry backend attribution missing: %+v", result.Entries)
	}
	// 主归属为确定性序第一个贡献后端。
	if result.AccountID != "acc-a" || result.Query.BackendAccountID != "acc-a" {
		t.Fatalf("primary attribution must be first contributing backend: %+v", result)
	}
	// 逐后端账本。
	if len(result.Query.Backends) != 2 {
		t.Fatalf("backends ledger missing: %+v", result.Query.Backends)
	}
	statuses := map[string]string{}
	for _, backend := range result.Query.Backends {
		statuses[backend.AccountID] = backend.Status
	}
	if statuses["acc-a"] != "ok" || statuses["acc-b"] != "ok" {
		t.Fatalf("backend contribution statuses wrong: %+v", result.Query.Backends)
	}
	queried := map[string]bool{}
	for _, query := range searcher.queries {
		queried[query.AccountID] = true
	}
	if !queried["acc-a"] || !queried["acc-b"] {
		t.Fatalf("both federated backends must be queried: %+v", searcher.queries)
	}
}

func TestApplicationLogCollectorCrossScopeBackendsNotFederated(t *testing.T) {
	// 不同 owner_team 属于不同指纹组——跨组不合并，对象级校验语义不放大。
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-a", Provider: "signoz", CredentialRefID: "cred-a", OwnerTeam: "sre"},
		{AccountID: "acc-b", Provider: "signoz", CredentialRefID: "cred-b", OwnerTeam: "payment"},
	}
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-a": {{Timestamp: 1700000100, Level: "ERROR", Service: "jgcloud-usage", Message: "sre backend"}},
		"acc-b": {{Timestamp: 1700000200, Level: "ERROR", Service: "jgcloud-usage", Message: "payment backend"}},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(result.Entries) != 1 || result.Entries[0].BodySummary != "sre backend" {
		t.Fatalf("cross-scope backend must not merge: %+v", result)
	}
	for _, query := range searcher.queries {
		if query.AccountID == "acc-b" {
			t.Fatalf("cross-scope backend must not be queried: %+v", searcher.queries)
		}
	}
	found := false
	for _, limitation := range result.Limitations {
		if limitation == "cross_scope_backends_not_federated" {
			found = true
		}
	}
	if !found {
		t.Fatalf("cross-scope exclusion must be disclosed: %+v", result.Limitations)
	}
}

func TestApplicationLogCollectorRegionMismatchNotFederated(t *testing.T) {
	// regions 不同（含空与非空）即不同指纹——region 维度同样不能跨组合并。
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-a", Provider: "signoz", CredentialRefID: "cred-a", OwnerTeam: "sre", Regions: []string{"cn-north-4"}},
		{AccountID: "acc-b", Provider: "signoz", CredentialRefID: "cred-b", OwnerTeam: "sre"},
	}
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-a": {{Timestamp: 1700000100, Level: "ERROR", Service: "jgcloud-usage", Message: "regional"}},
		"acc-b": {{Timestamp: 1700000200, Level: "ERROR", Service: "jgcloud-usage", Message: "global"}},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(result.Entries) != 1 {
		t.Fatalf("region-mismatched backends must not federate: %+v", result)
	}
}

func TestApplicationLogCollectorCrossBackendDedupe(t *testing.T) {
	// 两后端持有同秒同级别同正文条目（双写管道）——合并去重保留确定性序先入库者。
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-a", Provider: "signoz", CredentialRefID: "cred-a"},
		{AccountID: "acc-b", Provider: "signoz", CredentialRefID: "cred-b"},
	}
	shared := obsdomain.LogEntry{Timestamp: 1700000100, Level: "ERROR", Service: "jgcloud-usage", Message: "same line"}
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-a": {shared, {Timestamp: 1700000200, Level: "WARN", Service: "jgcloud-usage", Message: "only-a"}},
		"acc-b": {shared},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(result.Entries) != 2 {
		t.Fatalf("cross-backend duplicate must collapse: %+v", result.Entries)
	}
	for _, entry := range result.Entries {
		if entry.BodySummary == "same line" && entry.BackendAccountID != "acc-a" {
			t.Fatalf("dedupe must keep deterministic-first backend copy: %+v", entry)
		}
	}
}

func TestApplicationLogCollectorPartialBackendFailureStillMerges(t *testing.T) {
	// 联邦内一个后端失败不拖垮其他后端：有条目则 ok + some_backends_failed 披露。
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-a", Provider: "signoz", CredentialRefID: "cred-a"},
		{AccountID: "acc-b", Provider: "signoz", CredentialRefID: "cred-b"},
	}
	searcher := &fakeApplicationLogSearcher{
		entriesByAccount: map[string][]obsdomain.LogEntry{
			"acc-a": {{Timestamp: 1700000100, Level: "ERROR", Service: "jgcloud-usage", Message: "surviving"}},
		},
		errsByAccount: map[string]error{"acc-b": errors.New("backend b down")},
	}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 1 {
		t.Fatalf("partial backend failure must not kill federation: %+v", result)
	}
	found := false
	for _, limitation := range result.Limitations {
		if limitation == "some_backends_failed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("backend failure must be disclosed: %+v", result.Limitations)
	}
	failedLedger := false
	for _, backend := range result.Query.Backends {
		if backend.AccountID == "acc-b" && backend.Status == "failed" {
			failedLedger = true
		}
	}
	if !failedLedger {
		t.Fatalf("failed backend must appear in ledger: %+v", result.Query.Backends)
	}
}

func TestApplicationLogCollectorBackendFailureWithZeroEntriesIsError(t *testing.T) {
	// 联邦零条目 + 任一后端失败 = 不能伪装成确定无日志（v1 单后端语义扩展）。
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-a", Provider: "signoz", CredentialRefID: "cred-a"},
		{AccountID: "acc-b", Provider: "signoz", CredentialRefID: "cred-b"},
	}
	searcher := &fakeApplicationLogSearcher{
		entriesByAccount: map[string][]obsdomain.LogEntry{"acc-a": {}},
		errsByAccount:    map[string]error{"acc-b": errors.New("backend b down")},
	}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status == aiapp.EvidenceStatusOK {
		t.Fatalf("failure with zero entries must not masquerade as empty evidence: %+v", result)
	}
}

func TestApplicationLogCollectorFallbackToNextScopeGroup(t *testing.T) {
	// 首选指纹组无可查询后端（无凭证）时回退下一组——与 v1 逐账号探测语义兼容。
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-nocred", Provider: "signoz", OwnerTeam: "aaa-team"},
		{AccountID: "acc-real", Provider: "signoz", CredentialRefID: "cred-real", OwnerTeam: "zzz-team"},
	}
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-real": {{Timestamp: 1700000100, Level: "ERROR", Service: "jgcloud-usage", Message: "fallback hit"}},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || result.AccountID != "acc-real" {
		t.Fatalf("must fall back to next queryable scope group: %+v", result)
	}
}

func TestApplicationLogCollectorPropagatesCandidateProvenanceAndResolutionLimitations(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{"acc-signoz": {}}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, nil, 0)
	q := applicationLogTestQuery()
	q.ServiceCandidateSources = map[string]string{"svc-payment": "cmdb_alias", "jgcloud-usage": "session_application_name"}
	q.ResolutionLimitations = []string{"cmdb_dependency_missing"}
	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil {
		t.Fatalf("collect application logs: %v", err)
	}
	if result.Query.ServiceCandidateSources["svc-payment"] != "cmdb_alias" {
		t.Fatalf("candidate provenance missing from query context: %+v", result.Query)
	}
	found := false
	for _, limitation := range result.Limitations {
		if limitation == "cmdb_dependency_missing" {
			found = true
		}
	}
	if !found {
		t.Fatalf("resolution limitation missing: %+v", result.Limitations)
	}
}

func TestApplicationLogCollectorZeroEntriesIsSuccessfulEmptyEvidence(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{"acc-signoz": {}}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 0 || result.AccountID != "acc-signoz" {
		t.Fatalf("zero-entry real backend should still be a successful evidence collection: %+v", result)
	}
	if len(result.Limitations) == 0 {
		t.Fatalf("zero-entry exact-match outcome must be explicit: %+v", result.Limitations)
	}
}

func TestApplicationLogCollectorAllQueryFailuresAreError(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{errsByAccount: map[string]error{"acc-signoz": errors.New("backend down")}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusError || result.Reason == "" || len(result.CollectionErrors) == 0 {
		t.Fatalf("query failures must remain explicit: %+v", result)
	}
}

func TestApplicationLogCollectorPartialFailureDoesNotMasqueradeAsEmptyEvidence(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{
		errsByAccountService: map[string]error{
			"acc-signoz|jgcloud-usage": apperr.New(apperr.CodeUnavailable, "signoz query_range returned status 500"),
		},
		entriesByAccountService: map[string][]obsdomain.LogEntry{},
	}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, nil, 0)
	q := applicationLogTestQuery()
	q.ServiceCandidates = []string{"jgcloud-usage", "jgcloud-usage-worker"}

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusError {
		t.Fatalf("partial query failure with zero entries must not be ok empty evidence: %+v", result)
	}
	joined := strings.Join(result.CollectionErrors, " ")
	if !strings.Contains(joined, "signoz query_range returned status 500") {
		t.Fatalf("backend failure detail must remain visible in sanitized form: %+v", result.CollectionErrors)
	}
}

func TestApplicationLogCollectorPartialFailureWithEntriesIsExplicitlyLimited(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{
		errsByAccountService: map[string]error{
			"acc-signoz|bad-service": apperr.New(apperr.CodePermissionDenied, "signoz api token rejected"),
		},
		entriesByAccountService: map[string][]obsdomain.LogEntry{
			"acc-signoz|jgcloud-usage": {{Timestamp: 1700000100, Level: "ERROR", Service: "jgcloud-usage", Message: "connection reset"}},
		},
	}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, nil, 0)
	q := applicationLogTestQuery()
	q.ServiceCandidates = []string{"bad-service", "jgcloud-usage"}

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 1 {
		t.Fatalf("successful candidates should still produce evidence: %+v", result)
	}
	found := false
	for _, limitation := range result.Limitations {
		if limitation == "some_service_queries_failed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("partial failure limitation missing: %+v", result.Limitations)
	}
}

func workloadScopeFixture() aiapp.ApplicationLogWorkloadScope {
	return aiapp.ApplicationLogWorkloadScope{Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "usage-collector", PodName: "usage-collector-7d9f-abcde"}
}

func TestApplicationLogCollectorWorkloadScopeAnchoredRetrieval(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-signoz": {
			{Timestamp: 1700000200, Level: "warn", Service: "usage-collector", Message: "pool wait"},
			{Timestamp: 1700000300, Level: "error", Service: "", Message: "tx aborted"},
		},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, &fakeApplicationLogAccess{}, 0)
	q := applicationLogTestQuery()
	q.WorkloadScopes = []aiapp.ApplicationLogWorkloadScope{workloadScopeFixture()}

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 2 {
		t.Fatalf("result: %+v", result)
	}
	// 工作负载锚定查询先于服务候选发出，且不携带 service 过滤。
	first := searcher.queries[0]
	if first.Service != "" || first.ResourceAttributes["k8s.namespace.name"] != "billing" || first.ResourceAttributes["k8s.deployment.name"] != "usage-collector" {
		t.Fatalf("workload-scoped query shape: %+v", first)
	}
	for _, entry := range result.Entries {
		if entry.MatchedWorkload != "billing/Deployment/usage-collector" {
			t.Fatalf("entries must carry the query-time workload tag: %+v", entry)
		}
	}
	// scope 查询命中后服务候选仍继续（去重后候选命中为空）；查询上下文记录 scope 含 Pod 名。
	if len(result.Query.WorkloadScopes) != 1 || result.Query.WorkloadScopes[0].PodName != "usage-collector-7d9f-abcde" {
		t.Fatalf("query context scopes: %+v", result.Query.WorkloadScopes)
	}
	for _, limitation := range result.Limitations {
		if limitation == "no_entries_for_workload_scopes" {
			t.Fatalf("entries were retrieved via the scope: %+v", result.Limitations)
		}
	}
}

func TestApplicationLogCollectorScopeOnlyWithoutCandidates(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-signoz": {{Timestamp: 1700000200, Level: "warn", Service: "usage-collector", Message: "pool wait"}},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, &fakeApplicationLogAccess{}, 0)
	// 没有任何 service 候选、只有工作负载锚定范围时证据照常采集（不再 skipped）。
	q := applicationLogTestQuery()
	q.ServiceCandidates = nil
	q.WorkloadScopes = []aiapp.ApplicationLogWorkloadScope{workloadScopeFixture()}

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil || result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 1 {
		t.Fatalf("scope-only retrieval must not be skipped: %+v err=%v", result, err)
	}
}

func TestApplicationLogCollectorNoWorkloadEntriesLimitation(t *testing.T) {
	// 候选有日志但锚定检索零命中：limitation 如实区分（k8sattributes 缺失或该窗口工作负载无日志）。
	searcher := &fakeApplicationLogSearcher{entriesByAccountService: map[string][]obsdomain.LogEntry{
		"acc-signoz|jgcloud-usage": {{Timestamp: 1700000200, Level: "warn", Service: "jgcloud-usage", Message: "slow"}},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, &fakeApplicationLogAccess{}, 0)
	q := applicationLogTestQuery()
	q.WorkloadScopes = []aiapp.ApplicationLogWorkloadScope{workloadScopeFixture()}

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil || result.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("collect: %+v err=%v", result, err)
	}
	found := false
	for _, limitation := range result.Limitations {
		if limitation == "no_entries_for_workload_scopes" {
			found = true
		}
	}
	if !found {
		t.Fatalf("workload-scope empty signal must be explicit: %+v", result.Limitations)
	}
}

func TestApplicationLogCollectorDedupeAcrossScopeAndCandidate(t *testing.T) {
	// 同一条日志同时被锚定检索与候选检索命中：只保留锚定检索的标注副本。
	shared := obsdomain.LogEntry{Timestamp: 1700000200, Level: "warn", Service: "jgcloud-usage", Message: "shared line"}
	searcher := &fakeApplicationLogSearcher{
		entriesByAccount:        map[string][]obsdomain.LogEntry{"acc-signoz": {shared}},
		entriesByAccountService: map[string][]obsdomain.LogEntry{"acc-signoz|jgcloud-usage": {shared}},
	}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, &fakeApplicationLogAccess{}, 0)
	q := applicationLogTestQuery()
	q.WorkloadScopes = []aiapp.ApplicationLogWorkloadScope{workloadScopeFixture()}

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(result.Entries) != 1 || result.Entries[0].MatchedWorkload == "" {
		t.Fatalf("duplicate physical lines must collapse to the workload-tagged copy: %+v", result.Entries)
	}
}

func TestApplicationLogCollectorUnusableScopeIgnored(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-signoz": {{Timestamp: 1700000200, Level: "warn", Service: "jgcloud-usage", Message: "slow"}},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, &fakeApplicationLogAccess{}, 0)
	q := applicationLogTestQuery()
	// 未知工作负载类型无法映射属性键：不发出锚定查询，候选路径不受影响。
	q.WorkloadScopes = []aiapp.ApplicationLogWorkloadScope{{Namespace: "billing", WorkloadKind: "BarePod", WorkloadName: "x"}}

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	for _, query := range searcher.queries {
		if len(query.ResourceAttributes) != 0 {
			t.Fatalf("unusable scope must not issue attribute queries: %+v", query)
		}
	}
	if len(result.Query.WorkloadScopes) != 0 {
		t.Fatalf("unusable scope must not be recorded as used: %+v", result.Query.WorkloadScopes)
	}
}
